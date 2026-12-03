package database

import (
	"database/sql"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"slices"
	"strings"
)

const (
	HeroicMarkStack       = 99
	HeroicTeleportCharges = 50
	HeroicTeleportSeconds = 2
	heroicMarksSource     = "heroic raid marks"
	heroicRingIcon        = -1505803670 // the Forgefire rings' (0xA63F426A)
)

// HeroicRole describes a currency and one physical reward for a class mask.
type HeroicRole struct {
	Name             string      `json:"name"`
	Classes          int         `json:"classes"`
	MarkID           int         `json:"mark_id"`
	MarkName         string      `json:"mark_name"`
	RelicID          int         `json:"relic_id"`
	RelicName        string      `json:"relic_name"`
	RelicDescription string      `json:"relic_description"`
	AttackChance     int         `json:"attack_chance"`
	AttackDamage     int         `json:"attack_damage"`
	SpellChance      int         `json:"spell_chance"`
	SpellDamage      int         `json:"spell_damage"`
	HealCharismaPct  int         `json:"heal_charisma_pct"`
	Taunts           map[int]int `json:"taunts"` // class -> ordinary taunt spell ID
}

// HeroicMarkSet describes the rewards from one boss. Relics keep their own
// pattern IDs by boss, element and class mask so a future recipe can take the
// actual components from the character's inventory.
type HeroicMarkSet struct {
	Boss, Name, Element string
	Board               string // the raid board that spends its marks
	DropCount           int    `json:"drop_count"`
	DropEachRole        bool   `json:"drop_each_role"` // one mark of each role, then random ones up to DropCount
	LootLockoutHours    int    `json:"loot_lockout_hours"`
	Roles               []HeroicRole
	Mastery             struct {
		Base, ID, Cost int
		Name           string
	}
	Teleport struct {
		ID, Spell, World int
		Name, Place      string
		X, Y, Z          float32
	}
}

//go:embed heroicmarks.json
var heroicMarksJSON []byte

var heroicMarkSets = func() []HeroicMarkSet {
	var sets []HeroicMarkSet
	if err := json.Unmarshal(heroicMarksJSON, &sets); err != nil {
		panic(fmt.Sprintf("heroic marks catalog: %v", err))
	}
	return sets
}()

// HeroicMarkSets is every boss's rewards, in the catalog's order.
func HeroicMarkSets() []HeroicMarkSet { return heroicMarkSets }

// HeroicMarkSetsAt is the rewards of the bosses whose marks a raid board
// spends, in the catalog's order.
func HeroicMarkSetsAt(board string) (sets []HeroicMarkSet) {
	for _, set := range heroicMarkSets {
		if set.Board == board {
			sets = append(sets, set)
		}
	}
	return sets
}

func HeroicMarksFor(boss string) *HeroicMarkSet {
	for i := range heroicMarkSets {
		if heroicMarkSets[i].Boss == boss {
			return &heroicMarkSets[i]
		}
	}
	return nil
}

func (r HeroicRole) Matches(class int) bool {
	class = WireClassOf(class) // a class of classdefs takes its wire class's role
	return class >= 0 && r.Classes&(1<<uint(class)) != 0
}

func (s *HeroicMarkSet) RoleFor(class int) *HeroicRole {
	for i := range s.Roles {
		if s.Roles[i].Matches(class) {
			return &s.Roles[i]
		}
	}
	return nil
}

func HeroicMarkPattern(id int) bool {
	return HeroicMarksForPattern(id) != nil
}

func HeroicMarksForPattern(id int) *HeroicMarkSet {
	for i := range heroicMarkSets {
		set := &heroicMarkSets[i]
		for _, role := range set.Roles {
			if role.MarkID == id {
				return set
			}
		}
	}
	return nil
}

func HeroicPersonalPattern(id int) bool {
	if HeroicMarkPattern(id) {
		return true
	}
	if _, _, ok := HeroicRelicOf(id); ok {
		return true
	}
	for _, set := range heroicMarkSets {
		if set.Teleport.ID != 0 && set.Teleport.ID == id {
			return true
		}
	}
	return false
}

func HeroicRelicOf(id int) (HeroicRole, string, bool) {
	for _, set := range heroicMarkSets {
		for _, role := range set.Roles {
			if role.RelicID == id {
				return role, set.Element, true
			}
		}
	}
	return HeroicRole{}, "", false
}

// HeroicRelicFor is the role of the one worn relic that works for a class, and
// its element; the zero role when none does. Relics never stack: of those of
// the class's own role, on whichever fingers, the set listed last wins.
func HeroicRelicFor(class int, worn []int) (HeroicRole, string) {
	for i := len(heroicMarkSets) - 1; i >= 0; i-- {
		set := &heroicMarkSets[i]
		if role := set.RoleFor(class); role != nil && slices.Contains(worn, role.RelicID) {
			return *role, set.Element
		}
	}
	return HeroicRole{}, ""
}

func HeroicMasteryBoss(id int) string {
	for _, set := range heroicMarkSets {
		if set.Mastery.ID == id {
			return set.Boss
		}
	}
	return ""
}

func HeroicTauntSpellIDs() map[int]bool {
	ids := make(map[int]bool)
	for _, set := range heroicMarkSets {
		for _, role := range set.Roles {
			for _, id := range role.Taunts {
				ids[id] = true
			}
		}
	}
	return ids
}

// InstallHeroicMarks stages the catalog in the shard database in one
// transaction. The server calls it only when heroic marks are enabled. A set's
// first install refuses an ID another record holds. Once the set is in, a row
// that differs was edited: it is logged and kept, and the marks go on.
func (db *SQLiteDB) InstallHeroicMarks() error {
	tx, err := db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.Exec(`CREATE TABLE IF NOT EXISTS charheroicrewards (
		serverid INTEGER NOT NULL REFERENCES characters(serverid) ON DELETE CASCADE,
		boss TEXT NOT NULL,
		reward INTEGER NOT NULL,
		PRIMARY KEY (serverid,boss,reward)
	)`); err != nil {
		return err
	}
	for _, set := range heroicMarkSets {
		installed, err := heroicSetInstalled(tx, &set)
		if err != nil {
			return err
		}
		for _, role := range set.Roles {
			mark := heroicItem(role.MarkID, role.MarkName, fmt.Sprintf("A %s mark from Heroic %s. Spend it at the Heroic Raids board.", role.Name, set.Name), role.Classes)
			mark.MaxStack = HeroicMarkStack
			if err := ensureHeroicItem(tx, &mark, installed); err != nil {
				return err
			}
			relic := heroicItem(role.RelicID, role.RelicName, role.RelicDescription, role.Classes)
			relic.EquipSlot, relic.Lore, relic.ItemIcon = 8, 1, heroicRingIcon // ring
			if err := ensureHeroicItem(tx, &relic, installed); err != nil {
				return err
			}
		}
		if set.Mastery.ID != 0 {
			if err := installHeroicMastery(tx, &set, installed); err != nil {
				return err
			}
		}
		if set.Teleport.ID != 0 {
			if err := installHeroicTeleport(tx, &set, installed); err != nil {
				return err
			}
		}
	}
	return tx.Commit()
}

func heroicItem(id int, name, description string, classes int) ItemPatternRecord {
	return ItemPatternRecord{
		PatternID: id, ItemName: name, ItemDesc: description, ItemIcon: 756343796,
		EquipSlot: -1, Trade: 1, Rent: 1, LevelReq: 1, MaxStack: 1, ClassUse: classes,
		RaceUse: 32767, Color: 0xFFFFFFFF,
	}
}

// heroicSetInstalled is whether an earlier start put the set in: its mastery is
// there, or without one its stone's spell, written in the items' transaction.
func heroicSetInstalled(tx *sql.Tx, set *HeroicMarkSet) (in bool, err error) {
	if set.Mastery.ID != 0 {
		err = tx.QueryRow(`SELECT EXISTS (SELECT 1 FROM cmcatalog WHERE id = ? AND source = ?)`,
			set.Mastery.ID, heroicMarksSource).Scan(&in)
	} else if set.Teleport.ID != 0 {
		err = tx.QueryRow(`SELECT EXISTS (SELECT 1 FROM itemspell WHERE patternid = ? AND source = ?)`,
			set.Teleport.ID, heroicMarksSource).Scan(&in)
	}
	return in, err
}

func ensureHeroicItem(tx *sql.Tx, rec *ItemPatternRecord, installed bool) error {
	var existing ItemPatternRecord
	err := tx.QueryRow(`SELECT itemname, itemdesc, trade, rent, maxstack, classuse, equipslot, lore
		FROM itempattern WHERE patternid = ?`, rec.PatternID).Scan(&existing.ItemName, &existing.ItemDesc, &existing.Trade,
		&existing.Rent, &existing.MaxStack, &existing.ClassUse, &existing.EquipSlot, &existing.Lore)
	if errors.Is(err, sql.ErrNoRows) {
		return insertItemRecord(tx, rec.PatternID, rec)
	}
	if err != nil {
		return err
	}
	var differs []string
	for _, c := range []struct {
		column    string
		is, wants any
	}{
		{"itemname", existing.ItemName, rec.ItemName}, {"itemdesc", existing.ItemDesc, rec.ItemDesc},
		{"trade", existing.Trade, rec.Trade}, {"rent", existing.Rent, rec.Rent},
		{"maxstack", existing.MaxStack, rec.MaxStack}, {"classuse", existing.ClassUse, rec.ClassUse},
		{"equipslot", existing.EquipSlot, rec.EquipSlot}, {"lore", existing.Lore, rec.Lore},
	} {
		if c.is != c.wants {
			differs = append(differs, fmt.Sprintf("%s is %#v, not %#v", c.column, c.is, c.wants))
		}
	}
	switch {
	case len(differs) == 0:
	case !installed:
		return fmt.Errorf("heroic item %d conflicts with %q", rec.PatternID, existing.ItemName)
	default:
		log.Printf("Heroic marks: WARNING: item %d is kept as edited: %s", rec.PatternID, strings.Join(differs, "; "))
	}
	return nil
}

func installHeroicMastery(tx *sql.Tx, set *HeroicMarkSet, installed bool) error {
	m := set.Mastery
	res, err := tx.Exec(`INSERT INTO cmcatalog
		(id, category, classes, races, mastery, rank, name, parent, cost, level, spent,
		minstats, requires, require_spells, require_ranks, require_quests, effects,
		adds, add_spells, removes, remove_spells, description, enabled, source)
		SELECT ?, category, classes, races, mastery, rank+1, ?, id, ?, level, spent,
		minstats, requires, require_spells, require_ranks, require_quests, effects,
		adds, add_spells, removes, remove_spells, description, enabled, ?
		FROM cmcatalog WHERE id = ? AND enabled = 1
		ON CONFLICT(id) DO UPDATE SET category=excluded.category, classes=excluded.classes, races=excluded.races,
		mastery=excluded.mastery, rank=excluded.rank, name=excluded.name, parent=excluded.parent, cost=excluded.cost,
		level=excluded.level, spent=excluded.spent, minstats=excluded.minstats, requires=excluded.requires,
		require_spells=excluded.require_spells, require_ranks=excluded.require_ranks, require_quests=excluded.require_quests,
		effects=excluded.effects, adds=excluded.adds, add_spells=excluded.add_spells, removes=excluded.removes,
		remove_spells=excluded.remove_spells, description=excluded.description, enabled=excluded.enabled
		WHERE cmcatalog.source=excluded.source`, m.ID, m.Name, m.Cost, heroicMarksSource, m.Base)
	return heroicInstalled(res, err, fmt.Sprintf("mastery %d (base %d)", m.ID, m.Base), installed)
}

func heroicInstalled(res sql.Result, err error, name string, installed bool) error {
	if err != nil {
		return fmt.Errorf("heroic %s: %w", name, err)
	}
	n, err := res.RowsAffected()
	if err == nil && n != 1 {
		if !installed {
			return fmt.Errorf("heroic %s: missing base record or conflicting ID", name)
		}
		log.Printf("Heroic marks: WARNING: %s was edited, or its base is missing or off; its row is kept", name)
	}
	return err
}

func installHeroicTeleport(tx *sql.Tx, set *HeroicMarkSet, installed bool) error {
	to := set.Teleport
	rec := heroicItem(to.ID, to.Name,
		fmt.Sprintf("Use to travel to %s. %d charges. %d-second cast.", to.Place, HeroicTeleportCharges, HeroicTeleportSeconds), 32767)
	rec.ItemIcon = 414194432   // travel stone
	rec.ProcAnim = ItemTypeGem // at 0 CLIENT files it as loot, with no Use
	if err := ensureHeroicItem(tx, &rec, installed); err != nil {
		return err
	}
	line := "Self, Teleport to " + to.Place
	res, err := tx.Exec(`INSERT INTO spellpattern (spellid, abilitylvl, unk2, unk3, range, casttime,
		power, iconColor, icon, scope, recast, eqprequire, spellname, spelldesc)
		VALUES (?,1,0,0,0,?,0,0,0,0,0,0,?,?)
		ON CONFLICT(spellid) DO UPDATE SET casttime=excluded.casttime, spelldesc=excluded.spelldesc
		WHERE spellpattern.spellname=excluded.spellname AND spellpattern.scope=0`, to.Spell, HeroicTeleportSeconds, to.Name, line)
	if err := heroicInstalled(res, err, "teleport spell", installed); err != nil {
		return err
	}
	res, err = tx.Exec(`INSERT INTO spelleffect (spellid,line,fxdict,source) VALUES (?,?,?,?)
		ON CONFLICT(spellid) DO UPDATE SET line=excluded.line, fxdict=excluded.fxdict WHERE spelleffect.source=excluded.source`,
		to.Spell, line, 0x8FB28233, heroicMarksSource)
	if err := heroicInstalled(res, err, "teleport effect", installed); err != nil {
		return err
	}
	res, err = tx.Exec(`INSERT INTO spellgates (spell,kind,place,world,x,y,z,source) VALUES (?,'self',?,?,?,?,?,?)
		ON CONFLICT(spell) DO UPDATE SET place=excluded.place,world=excluded.world,x=excluded.x,y=excluded.y,z=excluded.z
		WHERE spellgates.source=excluded.source AND spellgates.kind='self'`,
		SpellGateKey(to.Name), to.Place, to.World, to.X, to.Y, to.Z, heroicMarksSource)
	if err := heroicInstalled(res, err, "teleport destination", installed); err != nil {
		return err
	}
	res, err = tx.Exec(`INSERT INTO itemeffect (patternid,line,charges,source) VALUES (?,?,?,?)
		ON CONFLICT(patternid) DO UPDATE SET charges=excluded.charges WHERE itemeffect.source=excluded.source`, to.ID, line, HeroicTeleportCharges, heroicMarksSource)
	if err := heroicInstalled(res, err, "teleport charges", installed); err != nil {
		return err
	}
	res, err = tx.Exec(`INSERT INTO itemspell (patternid,spellid,source) VALUES (?,?,?)
		ON CONFLICT(patternid) DO UPDATE SET spellid=excluded.spellid WHERE itemspell.source=excluded.source`, to.ID, to.Spell, heroicMarksSource)
	return heroicInstalled(res, err, "teleport item spell", installed)
}
