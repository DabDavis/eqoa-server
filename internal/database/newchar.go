package database

import (
	"database/sql"
	"errors"
	"fmt"
	"log"
	"slices"
	"time"

	"github.com/eqoa/server/internal/content"
)

// NewCharacterRules is what a new character starts with: world.start_level
// and world.start_all_spells, set once at startup, both for testing; and
// world.start_tunar, the purse it is created with.
type NewCharacterRules struct {
	Level     int  // 1 when unset; at most 60
	AllSpells bool // every spell its class has (classspells)
	Tunar     int  // stored in the new row; 0 for none (the shard's config decides)
}

// SetNewCharacterRules sets what CreateNew gives; the GM panel changes it
// while the server runs.
func (s *SQLiteCharacterStore) SetNewCharacterRules(r NewCharacterRules) {
	s.rulesMu.Lock()
	s.newRules = r
	s.rulesMu.Unlock()
}

// NewCharacterRules is what CreateNew gives now.
func (s *SQLiteCharacterStore) NewCharacterRules() NewCharacterRules {
	s.rulesMu.RLock()
	defer s.rulesMu.RUnlock()
	return s.newRules
}

// startLevel is the level a new character starts at.
func (r NewCharacterRules) startLevel() int {
	most := 60
	if n, _ := content.LevelCap(); n > 0 {
		most = min(most, n) // a locked content pack's (content.go)
	}
	return max(1, min(most, r.Level))
}

// CreateNew creates a character as a new one starts, whichever way it was
// made (the game's 0x002B or the account page): at the rules' level, whatever
// the record says, in its home city (startPlace), bound there, carrying its
// race and class's starting items (startitems.go: the reference server's starting weapon
// and rations), with the rules' purse stored in its row from the start (a
// login no longer fills an empty purse: entity/tunar.go), and with its class's
// first abilities, or all its class's spells when the rules say so. It returns
// how many spells it was given.
func (s *SQLiteCharacterStore) CreateNew(c *CharacterRecord) (int, error) {
	rules := s.NewCharacterRules()
	c.Level = rules.startLevel()
	c.Tunar, c.BankTunar = max(0, rules.Tunar), 0
	city, placed := "", false
	if c.X == 0 && c.Y == 0 && c.Z == 0 {
		city, placed = s.startPlace(c)
	}
	if err := s.Create(c); err != nil {
		return 0, err
	}
	// its birth, for the Hardcore choice its first world entry may ask
	// (hardcore.go); a fall's age
	if err := s.db.StampBorn(uint32(c.ServerID), c.Level, time.Now()); err != nil {
		return 0, fmt.Errorf("character %q made, its birth not: %w", c.CharName, err)
	}
	if placed {
		// a new character is bound where it starts until a spiritmaster
		// binds it: Return Home and a death take it home, not to Freeport
		if err := s.SaveBind(c.ServerID, BindRow{World: c.World, X: c.X, Y: c.Y, Z: c.Z,
			Facing: c.Facing, Spiritmaster: city}); err != nil {
			return 0, fmt.Errorf("character %q made, its bind point not: %w", c.CharName, err)
		}
	}
	if _, err := s.giveStartItems(c); err != nil {
		return 0, fmt.Errorf("character %q made, its starting items not: %w", c.CharName, err)
	}
	var n int
	var err error
	if rules.AllSpells {
		n, err = s.GrantClassSpells(c.ServerID, c.TClass)
	} else if c.TClass > MaxClassID {
		// a class of classdefs (the Totemcaller) is granted its spells by
		// level, no scrolls (the owner, 2026-11-28): its classspells to its
		// level, then Return Home
		var ids []int
		if ids, err = s.GrantClassSpellsToLevel(c.ServerID, c.TClass, max(c.Level, 1)); err == nil {
			var home int
			home, err = s.grantSpells(c.ServerID, []int{returnHome})
			n = len(ids) + home
		}
	} else {
		n, err = s.grantSpells(c.ServerID, StartingAbilities(c.TClass))
	}
	if err != nil {
		return n, fmt.Errorf("character %q made, its spells not: %w", c.CharName, err)
	}
	home, err := s.grantRaceHome(c.ServerID, c.Race)
	if err != nil {
		return n, fmt.Errorf("character %q made, its race's home spell not: %w", c.CharName, err)
	}
	if c.TClass == classMonk {
		// every race's monk starts at the western monastery (tools/monk_start.py), so it has the way back there
		monk, err := s.grantSpells(c.ServerID, []int{monasteryHome})
		if err != nil {
			return n + home, fmt.Errorf("character %q made, its monastery spell not: %w", c.CharName, err)
		}
		home += monk
	}
	s.starterBar(c.ServerID)
	return n + home, nil
}

// starterBar puts a new character's abilities on its bar, in its book's order,
// as many as the first two bars take (jib, Slagbreath ticket 9053: "For new
// characters place their starting spells on their ability bar by default").
// The character is made either way: a failure is logged.
func (s *SQLiteCharacterStore) starterBar(serverID uint32) {
	book := NewSpellbookStore(s.db)
	rows, err := book.GetSpellRows(serverID)
	if err != nil {
		log.Printf("CreateNew: %d's bar: %v", serverID, err)
		return
	}
	slices.SortFunc(rows, func(a, b SpellRow) int { return a.AddedOrder - b.AddedOrder })
	for _, r := range rows {
		if _, ok, err := book.PutOnFreeBarSlot(serverID, r.SpellID); err != nil {
			log.Printf("CreateNew: %d's spell %d on its bar: %v", serverID, r.SpellID, err)
		} else if !ok {
			return // the two bars are full
		}
	}
}

// classMonk is the monk's class id; monasteryHome is Return to Monastery, its spellgates row the western human
// monk's start (defaultcharacter, world 0 (5593.7, 58.5, 17626.6)). Every new monk, of any race, has it after its
// race's home spell (the owner, 2026-12-18: "for the monk classes for different races give them monastery home
// teleport by default"). A server without its spellpattern row gives nothing (grantSpells).
const (
	classMonk     = 4
	monasteryHome = 908034
)

// grantRaceHome puts the race's own home spell (racedefs.home_spell: to the spot the race starts on) in the
// book after Return Home; a race with none gets nothing.
func (s *SQLiteCharacterStore) grantRaceHome(serverID uint32, race int) (int, error) {
	var spell int
	err := s.db.QueryRow(`SELECT home_spell FROM racedefs WHERE id = ?`, race).Scan(&spell)
	if errors.Is(err, sql.ErrNoRows) || err == nil && spell <= 0 {
		return 0, nil
	}
	if err != nil {
		return 0, err
	}
	return s.grantSpells(serverID, []int{spell})
}

// raceFroglok is the race slot the froglok takes (handlers.RaceFroglok): a
// human of the east in all but its body.
const raceFroglok = 10

// startPlace puts a new character on its home city's spot, defaultcharacter's
// row for its race, class and city (humType: a human's east 1 or west 2, 0
// for the others), and names the city. defaultcharacter holds the live game's
// spots: the reference server's new characters stand exactly on them (F3 pass 17: a new
// Freeport warrior on the human-east warrior's row, a new Surefall ranger on
// its row), each a few steps from the class's first quest giver. A class the
// table lacks takes a row of its race, a human's of its own city first (a class
// its race never had, now that every class may be open to every race:
// entity/creation.go); a human of no city the east's. A race of racedefs takes
// its own rows, else its wire race's (and a human-passing race's city), and its
// city is its wire race's: it passes as that race, whose quests it can do. False
// when the race has no row at all (the record keeps the origin, and the login
// spawn takes it).
func (s *SQLiteCharacterStore) startPlace(c *CharacterRecord) (string, bool) {
	return s.placeOf(c, true)
}

// MainlandPlace puts a character on its race's spot on the disc's worlds: a
// race of racedefs on its wire race's row (and a human-passing race's city), as
// startPlace put one before its own rows sent it to a homeland (a server's own
// world, handlers/serverworlds.go), any other race on its own. For a login into
// a homeland its client cannot load. False when there is no such row, or the
// row is not on the disc's worlds.
func (s *SQLiteCharacterStore) MainlandPlace(c *CharacterRecord) bool {
	at := *c
	if _, ok := s.placeOf(&at, false); !ok || at.World < 0 || at.World >= discWorldCount {
		return false
	}
	c.X, c.Y, c.Z, c.Facing, c.World = at.X, at.Y, at.Z, at.Facing, at.World
	return true
}

// discWorldCount is the disc's worlds (handlers' discWorlds).
const discWorldCount = 6

// placeOf is startPlace, a race of racedefs taking its own rows when own and
// it has any, else its wire race's.
func (s *SQLiteCharacterStore) placeOf(c *CharacterRecord, own bool) (string, bool) {
	race, hum := c.Race, c.HumType
	home := race // whose city it starts in (HomeCity)
	if race == raceFroglok {
		race, hum, home = 0, 1, 0
	}
	if race > raceFroglok {
		if wire, city, ok := s.db.raceDefHome(race); ok {
			home = wire
			var rows int
			if err := s.db.QueryRow(`SELECT COUNT(*) FROM defaultcharacter WHERE race = ?`, race).Scan(&rows); err == nil && (rows == 0 || !own) {
				race, hum = wire, city
			}
		}
	}
	// A class may have two rows: one on a server's own world, where a new
	// character of it starts (the evil dwarves' deep, world 10: the owner,
	// 2026-11-21, tools/evil_dwarf_start_20261121.py), and one on the disc's
	// worlds, for a login whose client lacks that world (own false:
	// MainlandPlace). A new character takes its class's row of the server's
	// world first; MainlandPlace takes the disc's rows alone. A class with no
	// row of its own takes its race's first as ever, whatever its world.
	disc := ""
	if !own {
		disc = fmt.Sprintf(" AND COALESCE(world, 0) < %d", discWorldCount)
	}
	var x, y, z, facing float64
	var world, rowHum, rowClass int
	err := s.db.QueryRow(`SELECT x, y, COALESCE(z, 0), facing, COALESCE(world, 0), humType, tclass
		FROM defaultcharacter WHERE race = ?`+disc+`
		ORDER BY humType = ? DESC, tclass = ? DESC, (tclass = ? AND COALESCE(world, 0) >= ?) DESC, tclass = ? DESC, humType, tclass LIMIT 1`,
		race, hum, c.TClass, c.TClass, discWorldCount, LikeClassOf(c.TClass)).
		Scan(&x, &y, &z, &facing, &world, &rowHum, &rowClass)
	if err != nil {
		if err != sql.ErrNoRows {
			log.Printf("CreateNew: the start place of race %d class %d: %v", c.Race, c.TClass, err)
		}
		return "", false
	}
	c.X, c.Y, c.Z = float32(x), float32(y), float32(z)
	c.Facing, c.World = float32(facing), world
	return HomeCity(home, rowHum, rowClass), true
}

// raceDefHome is a race of racedefs' wire race and city (a human's: 1 east, 2
// west; 0 for a race passing as any other): where it starts when it has no
// start rows of its own. False when the race has no row.
func (db *SQLiteDB) raceDefHome(race int) (wire, city int, ok bool) {
	if err := db.QueryRow(`SELECT wire_race, city FROM racedefs WHERE id = ?`, race).Scan(&wire, &city); err != nil {
		if err != sql.ErrNoRows {
			log.Printf("racedefs: race %d's home: %v", race, err)
		}
		return 0, 0, false
	}
	if wire != 0 {
		city = 0
	}
	return wire, city, true
}

// HomeCity names the city a race (with its human city, humType) and class
// starts in, as EQOA-Data's starting cities list has them: the elves'
// rangers, bards, rogues and druids in Tethelin, the rest in Fayspire; a
// western human's rangers and druids in Surefall Glade.
func HomeCity(race, humType, class int) string {
	switch race {
	case 0:
		if humType == 2 {
			if class == 1 || class == 7 {
				return "Surefall Glade"
			}
			return "Qeynos"
		}
		return "Freeport"
	case 1:
		if class == 1 || class == 5 || class == 6 || class == 7 {
			return "Tethelin"
		}
		return "Fayspire"
	case raceFroglok:
		return "Freeport"
	}
	cities := [...]string{2: "Neriak", 3: "Klik'Anon", 4: "Moradhim", 5: "Grobb", 6: "Halas",
		7: "Rivervale", 8: "Highbourne", 9: "Oggok"}
	if race > 0 && race < len(cities) {
		return cities[race]
	}
	return "its home city"
}

// returnHome is Return Home as the reference server numbers it, every fresh character's
// second ability.
const returnHome = 1623

// ReturnHomeSpell is returnHome for the handlers: the Rock of Freeport casts
// in its visual (handlers/rockfreeport.go).
const ReturnHomeSpell = returnHome

// startingAbilities are what a fresh character of each class has on
// the reference server, besides Return Home: one ability. Measured on its fresh
// characters (eqoa harvest dumps and questrec16's warrior, F3 pass 17):
// WAR Quick Strike, RAN Thistlecoat, PAL Divine Strike, SK Chilling Aura,
// MNK Mend (a level 5's book), RGE Hide, DRD and CL Minor Healing, ENC Lull,
// ALC Unstable Mixture. Not measured, ours: SHA Minor Healing (the other
// two priests'), BRD Nimble Strike (the melee classes' strike), MAG Burst of
// Frost and NEC Disease Cloud (their first attack spell, as the alchemist's
// Unstable Mixture is), WIZ Static Bolt, the wizard's level 1 single target
// bolt (petition 1307, 2026-11-08: "im pretty sure wizards start with single
// target spell"; until then Minor Fire Storm, an area spell, first in a level
// 6 wizard's book).
//
// The enchanter also starts with Crawling Skin (499, its first damage over
// time, a level 3 spell: neither the server nor CLIENT refuses a spell above
// the caster's level, CLIENT's ability level only picks its spell book tab):
// jibrish, 2026-12-07, board jib #1243 item 9 (#1155, Live petition 5861):
// "give them their first DoT spell and lull".
var startingAbilities = [15][]int{
	0: {1517}, 1: {1096}, 2: {1006}, 3: {1420}, 4: {785}, 5: {142}, 6: {1213}, 7: {457},
	8: {457}, 9: {457}, 10: {631}, 11: {875}, 12: {231, 499}, 13: {1628}, 14: {4},
}

// StartingAbilities are a fresh character's abilities: its class's own, then
// Return Home, in that order in its book.
func StartingAbilities(class int) []int {
	if class < 0 || class >= len(startingAbilities) {
		return []int{returnHome}
	}
	return append(append([]int(nil), startingAbilities[class]...), returnHome)
}

// grantSpells puts the given spells the character lacks in its book in that
// order after what it has, as GrantClassSpells does; a spell with no
// spellpattern row is passed over (the client would show it blank).
func (s *SQLiteCharacterStore) grantSpells(serverID uint32, spells []int) (int, error) {
	var ids []int
	for _, id := range spells {
		var known int
		if err := s.db.QueryRow(`SELECT (SELECT COUNT(*) FROM spellpattern WHERE spellid = ?) -
			(SELECT COUNT(*) FROM spells WHERE serverid = ? AND spellid = ?)`, id, serverID, id).Scan(&known); err != nil {
			return 0, err
		}
		if spellLocked(serverID, id) {
			log.Printf("CreateNew: spell %d is locked (content.go); not given", id)
		} else if known > 0 {
			ids = append(ids, id)
		} else {
			log.Printf("CreateNew: spell %d is not in spellpattern or already known; not given", id)
		}
	}
	return s.addToBook(serverID, ids)
}

// GrantClassSpells puts every spell of a class (classspells) that the
// character lacks in its book: in level, then name order after what it has,
// off the bar, with no lockout and -1 at VIAbility+0x14, as a scribed spell
// goes in. A were form or a were's ability is not a class's (IsWereAbility),
// and a mastery's, an epic's or a master class's row (Granted: its source)
// is not got by level: neither is ever given this way, nor is a spell
// NoFreeGrant names. It returns how many went in.
func (s *SQLiteCharacterStore) GrantClassSpells(serverID uint32, class int) (int, error) {
	return s.grantClassSpells(serverID, class, false)
}

// GrantEveryClassSpell is GrantClassSpells with what no level gives as well: a
// mastery's, an epic's, a master class's (the user, 2026-11-07: "template on a player
// should grant all spells also"; since 2026-12-01, board #704, #template gives these
// on the GM's own character alone, GrantClassSpells on any other). A were's stays out: that is a line of its own,
// which a form or a bite gives; and so does a spell NoFreeGrant names (the
// owner, 2026-11-30: the Plateau Fingers and Wiggling Fingers are earned, not
// given by a template either).
func (s *SQLiteCharacterStore) GrantEveryClassSpell(serverID uint32, class int) (int, error) {
	return s.grantClassSpells(serverID, class, true)
}

func (s *SQLiteCharacterStore) grantClassSpells(serverID uint32, class int, every bool) (int, error) {
	n, _, err := s.grantClassSpellsTo(serverID, class, every, 1<<30)
	return n, err
}

// GrantClassSpellsToLevel is GrantClassSpells of the spells its level has
// reached (spellpattern.abilitylvl at most level): a class of classdefs'
// grant at creation and at each level up (the Totemcaller learns no scrolls).
// It returns the ids put in the book.
func (s *SQLiteCharacterStore) GrantClassSpellsToLevel(serverID uint32, class, level int) ([]int, error) {
	_, ids, err := s.grantClassSpellsTo(serverID, class, false, level)
	return ids, err
}

func (s *SQLiteCharacterStore) grantClassSpellsTo(serverID uint32, class int, every bool, level int) (int, []int, error) {
	rows, err := s.db.Query(`SELECT c.spellid, p.spellname, COALESCE(p.spelldesc, ''), COALESCE(c.source, '') FROM classspells c
		JOIN spellpattern p ON p.spellid = c.spellid
		WHERE c.class = ? AND COALESCE(p.abilitylvl, 0) <= ? AND c.spellid NOT IN (SELECT spellid FROM spells WHERE serverid = ?)
		ORDER BY p.abilitylvl, p.spellname, c.spellid`, class, level, serverID)
	if err != nil {
		return 0, nil, err
	}
	var ids []int
	for rows.Next() {
		var id int
		var name, desc, source string
		if err := rows.Scan(&id, &name, &desc, &source); err != nil {
			rows.Close()
			return 0, nil, err
		}
		if !IsWereAbility(name, desc) && (every || Granted(source)) && !NoFreeGrant(id) && !spellLocked(serverID, id) {
			ids = append(ids, id)
		}
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return 0, nil, err
	}
	n, err := s.addToBook(serverID, ids)
	return n, ids[:min(n, len(ids))], err
}

// addToBook writes spells into a character's book after what it holds, in the
// order given, as a scribed spell goes in: off the bar, no lockout, -1 at
// VIAbility+0x14. It returns how many went in (the book shows display indices
// below 252).
func (s *SQLiteCharacterStore) addToBook(serverID uint32, ids []int) (int, error) {
	if len(ids) == 0 {
		return 0, nil
	}
	var next int
	if err := s.db.QueryRow(`SELECT COALESCE(MAX(addedorder) + 1, 0) FROM spells WHERE serverid = ? AND addedorder < 252`, serverID).Scan(&next); err != nil {
		return 0, err
	}
	tx, err := s.db.Begin()
	if err != nil {
		return 0, err
	}
	for i, id := range ids {
		if next+i >= 252 {
			break // the book shows display indices below 252
		}
		if _, err := tx.Exec(`INSERT INTO spells (serverid, spellid, addedorder, onHotBar, whereonBar, unk1, showhide)
			VALUES (?, ?, ?, 0, -1, 0, -1)`, serverID, id, next+i); err != nil {
			tx.Rollback()
			return 0, err
		}
	}
	if err := tx.Commit(); err != nil {
		return 0, err
	}
	return min(len(ids), 252-next), nil
}
