package handlers

import (
	"log"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/eqoa/server/internal/database"
	"github.com/eqoa/server/internal/entity"
	"github.com/eqoa/server/internal/session"
)

// heirloom.go — test gear whose figures follow its wearer, like WoW's
// heirlooms (the user, 2026-11-06: "test armor vendors for starting cities
// armor that scales per level, similar to wow heirloom armor. it will be Best
// in Slot for each class. also give it a healing effect per hit like the
// breastplate of the anointed. the weapons that look like the lvl 60 epics
// that scale also per class. also give them full set of jewelry, belts", then
// "the test armor npc will be next to the starting q npc, the cost is 0
// tunar"). database/heirlooms.go keeps which records are heirlooms (table
// heirlooms: a class and a role); tools/seed_heirlooms.py writes the records,
// those rows and the vendors (an Heirloom Outfitter beside every class's
// first quest giver, selling that class's set for nothing).
//
// An heirloom record keeps its own name, look, wear slot and class; its
// figures (stats, resists, AC, hit points and power, PoT and HoT, a weapon's
// damage and range) are those of the best item of its role (heirloomRoles)
// its class may wear at its wearer's level, of the wearer's race (CLIENT's
// CanUse: database.WearablePatterns), by #template's measures (template.go:
// templateScore for armour and jewellery, a weapon's DMG first: byDamage):
// a warrior of 12's heirloom helm is the best helm a warrior of 12 could
// wear (the user's choice: "BiS of its level"). No conjured item (NO RENT)
// no broken record (a PoT or resist past 500, the simulator's rule, or a
// weapon past 1,000 damage: the epics' most is 928), no prop or test record
// and none of no known level (heirloomUnfit) is taken. The figures are
// put on the record as a character's items are read (database.PatternView,
// set at the start), so the worn gear's stats (wornGear), the login's
// inventory, the merchant's list for its buyer and every record sent carry
// the wearer's; a level up refreshes the worn gear at once (World.OnLevelUp),
// the item windows at the next login (the user's choice). The chest piece
// healed as the Breastplate of the Anointed until the user's "lets turn off
// the healing effect on hit from heirloom" (2026-11-06). The records are NO
// TRADE and worth nothing (the user's choice).
//
// An heirloom weapon may BE an epic (heirlooms.epic; the user, 2026-11-06:
// "the heirloom weapons for every class lets make their lvl 60 epics. also add
// extra choices of weapons to choose from that are epic also. including some
// level 50 epics also", then "also the bow heirloom needs to be epic also";
// tools/heirloom_epics.py): from the epic's own level (60, or 49 for the path
// quests' epics) the wearer's view is that epic's figures (heirloomEpicFigures:
// its stats, damage and reach) and its proc (ItemPatternRecord.ProcName: a
// weapon's proc is read by its name, entity/weaponproc.go); below it the best
// of its role, as every heirloom. The epic record is read as the best are,
// kept heirloomTTL.

// heirloomRole is a role's wear slots and how its best is chosen.
type heirloomRole struct {
	wear   []int
	weapon bool // by the weapon's damage first (byDamage), else by templateScore (byScore)
}

// heirloomRoles are the roles a record may have.
var heirloomRoles = map[string]heirloomRole{
	"head":     {wear: []int{1}},
	"hands":    {wear: []int{19}},
	"ear":      {wear: []int{3}},
	"neck":     {wear: []int{4}},
	"chest":    {wear: []int{5}},
	"bracers":  {wear: []int{7}},
	"bracelet": {wear: []int{6}},
	"ring":     {wear: []int{8}},
	"waist":    {wear: []int{9}},
	"legs":     {wear: []int{10}},
	"feet":     {wear: []int{11}},
	"robe":     {wear: []int{2}},
	"shield":   {wear: []int{13}},
	"main":     {wear: []int{12, 14}, weapon: true},
	"twohand":  {wear: []int{15}, weapon: true},
	"ranged":   {wear: []int{16, 17}, weapon: true},
}

// heirloomTTL is how long a choice and the table's rows are kept before they
// are read again (a GM's item edits count within it).
const heirloomTTL = 10 * time.Minute

// heirloomTestWord is a test record's name.
var heirloomTestWord = regexp.MustCompile(`\btest\b`)

// heirloomBrokenOver and heirloomDamageOver are the broken records' marks
// (tools/fix_broken_records.py's simBroken: a PoT or a resist past 500; no
// real weapon deals past 1,000).
const (
	heirloomBrokenOver = 500
	heirloomDamageOver = 1000
)

// Heirlooms puts each character's heirloom figures on its records.
type Heirlooms struct {
	db  *database.SQLiteDB
	inv *database.InventoryStore
	now func() time.Time

	mu     sync.Mutex
	defs   map[int]database.HeirloomDef
	defsAt time.Time
	best   map[heirloomKey]heirloomPick
	epics  map[int]heirloomPick // an epic heirloom's epic record, by its id
	// known are the characters in the world, by serverid: class, race and
	// level as the World last said them (login, level up); others are read
	// off their rows
	known map[uint32]heirloomWho
	// pool is every record worn in a role's slot (database.WearablePool), read
	// at most once a heirloomTTL: a choice sifts it (FilterWearable) where it
	// read the whole item table each time (2026-11-19: a keep restart's 40-odd
	// characters made hundreds of those reads, most of the restart's pause)
	pool   []database.ItemPatternRecord
	poolAt time.Time
	// the Heirloom Rank (work 1927 8b, heirloomrank.go): each character's rank, the AC table and
	// the records no heirloom takes past heirloomTopLevel, each read again once old
	ranks    map[uint32]heirloomRankOf
	rankAC   map[[2]int]int
	rankACAt time.Time
	weapons  map[database.HeirloomWeaponKey]database.HeirloomWeapon // table heirloomweapon
	weapAt   time.Time
	raidRecs map[int]bool
	raidAt   time.Time
	// relive is the reliving characters' Relive levels, by serverid: their gear's view (relivegear.go)
	relive map[uint32]int
}

type heirloomKey struct {
	class, race, level int
	role               string
}

type heirloomPick struct {
	p  database.ItemPatternRecord
	ok bool
	at time.Time
}

type heirloomWho struct{ class, race, level int }

// NewHeirlooms makes the view over db's items.
func NewHeirlooms(db *database.SQLiteDB) *Heirlooms {
	return &Heirlooms{db: db, inv: database.NewInventoryStore(db), now: time.Now,
		best: map[heirloomKey]heirloomPick{}, epics: map[int]heirloomPick{}, known: map[uint32]heirloomWho{}}
}

// Start sets the view on the database and hears the World's level ups:
// refresh is called off the lock with the player whose level rose.
func (h *Heirlooms) Start(gw *entity.World, refresh func(p *entity.Player)) {
	h.db.SetPatternView(h.View)
	if gw != nil {
		gw.OnLevelUp(func(sess *session.Session, p *entity.Player) {
			h.Note(p.CharServerID, int(p.Class), int(p.Race), p.Level)
			if refresh != nil {
				go refresh(p)
			}
		})
	}
}

// Note is a character's class, race and level as the World has them.
func (h *Heirlooms) Note(serverID uint32, class, race, level int) {
	if h == nil || serverID == 0 {
		return
	}
	h.mu.Lock()
	h.known[serverID] = heirloomWho{class, race, level}
	h.mu.Unlock()
}

// Forget is a character gone from the world (its row is read again).
func (h *Heirlooms) Forget(serverID uint32) {
	if h == nil {
		return
	}
	h.mu.Lock()
	delete(h.known, serverID)
	h.mu.Unlock()
}

// View puts the heirloom's figures for the character on p; any other record
// is left as it is (database.PatternView), but a reliving character's gear
// above its Relive level, scaled down to it (relivegear.go).
func (h *Heirlooms) View(serverID uint32, p *database.ItemPatternRecord) {
	def, ok := h.def(p.PatternID)
	if !ok {
		if level := h.reliveLevel(serverID); level > 0 {
			reliveGearView(p, level) // a reliving character's own gear, scaled (relivegear.go)
		}
		return
	}
	race, level, ok := h.who(serverID)
	if !ok {
		return
	}
	h.figuresFor(def, race, level, h.rankOf(serverID), p)
}

// ViewFor is View for a wearer that is no character, of race and level: a
// merc's heirlooms (merc.go). Any other record is left as it is.
func (h *Heirlooms) ViewFor(race, level int, p *database.ItemPatternRecord) {
	h.ViewForOwner(0, race, level, p)
}

// ViewForOwner is ViewFor for a merc whose owner is the character owner: its heirlooms take the
// owner's Heirloom Rank (heirloomrank.go); 0 is no owner.
func (h *Heirlooms) ViewForOwner(owner uint32, race, level int, p *database.ItemPatternRecord) {
	if def, ok := h.def(p.PatternID); ok {
		rank := 0
		if owner != 0 {
			rank = h.rankOf(owner)
		}
		h.figuresFor(def, race, level, rank, p)
	}
}

// figuresFor puts the heirloom's figures for a wearer of race and level, of Heirloom Rank rank,
// on p.
func (h *Heirlooms) figuresFor(def database.HeirloomDef, race, level, rank int, p *database.ItemPatternRecord) {
	level = min(level, heirloomTopLevel+rank) // its figures go no further (heirloomTopLevel, the rank's levels past it)
	epicNow := false
	bare := false // an epic that carries no stat of its own (Downfall, Virtus Ferrum: petition 2521)
	if def.Epic != 0 {
		// an epic heirloom keeps the 49 path epic's figures: never an epic above heirloomTopLevel
		// (work 1927 8b), whatever the rank
		if epic, ok := h.epicOf(def.Epic); ok && level >= max(epic.LevelReq, 1) && epic.LevelReq <= heirloomTopLevel {
			heirloomEpicFigures(p, &epic)
			epicNow, bare = true, epicStatless(&epic)
		}
	}
	if best, ok := h.bestAt(def, race, level); ok {
		if !epicNow {
			heirloomFigures(p, &best)
		} else if best.WeaponDamage > p.WeaponDamage {
			// an epic deals no less than the best of its kind at the level (the
			// user, 2026-11-06: a player's Fistaglin's Bow, 759, out-shot the
			// heirloom bow's Quicksilver, 754: "lets at least match it")
			p.WeaponDamage = best.WeaponDamage
			p.Unk5 = max(p.Unk5, best.Unk5)
		}
	}
	// every heirloom, weapons and shields too (the user: "let heirloom weapon
	// get stats also and shields"), the same figures for every class; an epic
	// from its level keeps the epic's own (the user's choice, 2026-11-06)
	// (petition 2521, 2026-11-20: an epic with no stats of its own, Downfall's,
	// left its heirloom with none; it keeps the heirloom's)
	if !epicNow || bare {
		heirloomStats(p, level, rank)
	}
	if p.EquipSlot == wearHeld {
		// a held heirloom (the casters' Rod of Elemental Union, of the twohand
		// role) never swings (entity.Swing.Held): it shows no damage, whatever
		// its best of the role deals (Heirloom petition 2680, 2026-11-22)
		p.WeaponDamage = 0
	}
	heirloomResists(p, def.Role, rank)
	ac := h.rankArmour(def, rank, p) // the rank's AC on an armour piece (heirloomrank.go)
	p.ItemDesc = heirloomDesc(p.ItemDesc, level, rank, ac)
}

// epicStatless is whether an epic carries none of the stats, hit points or
// power an heirloom gives.
func epicStatless(e *database.ItemPatternRecord) bool {
	for _, v := range []*int{e.Str, e.Sta, e.Agi, e.Dex, e.Wis, e.Intelligence, e.Cha, e.HPMAX, e.POWMAX} {
		if v != nil && *v != 0 {
			return false
		}
	}
	return true
}

// The heirlooms' stats (the user, 2026-11-06: "lets tone down the heirloom to
// +10 all stats 40 hp", then his choices: power 40 too, scaled up to it at 60,
// since 2026-11-08 at 49,
// an epic keeping its own from its level): each piece, armour, jewellery, a
// shield or a weapon, carries heirloomStatTop of every stat (STR, STA, AGI,
// DEX, WIS, INT, CHA) and heirloomPoolTop hit points and power at
// heirloomTopLevel, its share below (rounded up: 1 of each at level 1), for
// every class, whatever its level's best carries. Until then a piece took its
// best's stats, hit points and power, raised to its class's (HP and power 1.25
// a level, STR, STA and two of the class's stats one per 5 levels: 75, 75 and
// 12 at 60).
//
// heirloomTopLevel is also where an heirloom stops (the user, 2026-11-08: "lets
// caps heirloom scale to level 49 and not 60"; it was 60): from it on, a
// wearer's heirloom is a level 49's, its best of its role, its stats and its
// epic (a path quest's epic of 49, never a level 60's) those of 49 (View).
const (
	heirloomTopLevel = 49
	heirloomStatTop  = 10
	heirloomPoolTop  = 40
)

// heirloomStatRanks is the top of each stat by the wearer's Heirloom Rank (0-6): heirloomStatTop with
// none, then one more a rank, 16 at the highest (jibrish, 2026-12-09: "have them give +1 to all per
// level, capping at 16"; it was 12, 13, 15, 17, 18 and 20 from 2026-11-29). As the rank's AC and
// resists, it counts at every level, by heirloomShare. Hit points and power do not change.
var heirloomStatRanks = [HeirloomRankMost + 1]int{heirloomStatTop, 11, 12, 13, 14, 15, 16}

// heirloomShare is top's share at the wearer's level: top at heirloomTopLevel
// and over, rounded up below it.
func heirloomShare(top, level int) int {
	lv := min(max(level, 1), heirloomTopLevel)
	return (top*lv + heirloomTopLevel - 1) / heirloomTopLevel
}

// heirloomStats sets an heirloom's stats, hit points and power for its
// wearer's level and Heirloom Rank, in place of its best's: the share of
// heirloomStatRanks[rank] of each stat and heirloomPoolTop's of hit points
// and power (with no rank 10, 40 and 40 at 49 and
// on; 7, 25 and 25 at 30; 1, 1 and 1 at 1).
func heirloomStats(p *database.ItemPatternRecord, level, rank int) {
	top := heirloomStatRanks[min(max(rank, 0), HeirloomRankMost)]
	stat, pool := heirloomShare(top, level), heirloomShare(heirloomPoolTop, level)
	n := func(v int) *int { return &v }
	p.Str, p.Sta, p.Agi, p.Dex = n(stat), n(stat), n(stat), n(stat)
	p.Wis, p.Intelligence, p.Cha = n(stat), n(stat), n(stat)
	p.HPMAX, p.POWMAX = n(pool), n(pool)
}

// epicOf is an epic heirloom's epic record, kept heirloomTTL.
func (h *Heirlooms) epicOf(id int) (database.ItemPatternRecord, bool) {
	h.mu.Lock()
	e, cached := h.epics[id]
	h.mu.Unlock()
	if cached && h.now().Sub(e.at) <= heirloomTTL {
		return e.p, e.ok
	}
	e = heirloomPick{at: h.now()}
	if r, err := database.NewItemPatternStore(h.db).GetItemPattern(id); err != nil {
		log.Printf("Heirlooms: the epic %d: %v", id, err)
	} else if r != nil {
		e.p, e.ok = *r, true
	}
	h.mu.Lock()
	h.epics[id] = e
	h.mu.Unlock()
	return e.p, e.ok
}

// def is a record's row, the table read again past heirloomTTL.
func (h *Heirlooms) def(patternID int) (database.HeirloomDef, bool) {
	h.mu.Lock()
	stale := h.defs == nil || h.now().Sub(h.defsAt) > heirloomTTL
	h.mu.Unlock()
	if stale {
		defs, err := h.db.Heirlooms()
		if err != nil {
			log.Printf("Heirlooms: the table: %v", err)
			defs = map[int]database.HeirloomDef{}
		}
		h.mu.Lock()
		h.defs, h.defsAt = defs, h.now()
		h.mu.Unlock()
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	d, ok := h.defs[patternID]
	return d, ok
}

// who is the character's race and level: the World's word, else its row.
func (h *Heirlooms) who(serverID uint32) (race, level int, ok bool) {
	h.mu.Lock()
	k, known := h.known[serverID]
	h.mu.Unlock()
	if known {
		return k.race, k.level, true
	}
	if err := h.db.QueryRow(`SELECT race, level FROM characters WHERE serverid = ?`, serverID).Scan(&race, &level); err != nil {
		return 0, 0, false
	}
	return race, level, true
}

// bestOf is the best real item of the role a character of class and race may
// wear at level, kept heirloomTTL.
func (h *Heirlooms) bestOf(class, race, level int, role string) (database.ItemPatternRecord, bool) {
	r, ok := heirloomRoles[role]
	if !ok {
		return database.ItemPatternRecord{}, false
	}
	key := heirloomKey{class, race, max(level, 1), role}
	h.mu.Lock()
	b, cached := h.best[key]
	h.mu.Unlock()
	if cached && h.now().Sub(b.at) <= heirloomTTL {
		return b.p, b.ok
	}
	// an item's mask is asked about the race the character passes as (race.go), as
	// the equip rule asks it: 1023, every race of the game's, has no custom race's bit
	items, err := h.wearable(entity.WireClass(class), entity.WireRace(race), key.level, r.wear)
	if err != nil {
		log.Printf("Heirlooms: the items of %s for class %d at %d: %v", role, class, key.level, err)
		return database.ItemPatternRecord{}, false
	}
	h.mu.Lock()
	defs := h.defs
	h.mu.Unlock()
	var raid map[int]bool
	if key.level > heirloomTopLevel {
		raid = h.raidRecords() // past 49 no raid's, boss's, dungeon's or epic's record (heirloomrank.go)
	}
	items = slices.DeleteFunc(items, func(it database.ItemPatternRecord) bool {
		_, heirloom := defs[it.PatternID]
		return heirloom || heirloomUnfit(&it) || raid[it.PatternID] || (raid != nil && heirloomRaidID(it.PatternID))
	})
	order := byScore
	if r.weapon {
		order = byDamage
	}
	slices.SortStableFunc(items, order)
	b = heirloomPick{at: h.now()}
	if len(items) > 0 {
		b.p, b.ok = items[0], true
	}
	h.mu.Lock()
	h.best[key] = b
	h.mu.Unlock()
	return b.p, b.ok
}

// heirloomUnfit is an item no heirloom takes its figures from: a conjured
// one (NO RENT), a broken record, a prop (the "prop shield" of AC 534 no
// player was meant to wear), a test record (the "Froglok Test" blade and mace
// of level 1 and damage 561) or one whose level is not known (levelreq 0: 74
// real items, the Kiktar Nin Kukri's 497 damage among them, that a level 1
// would otherwise take).
func heirloomUnfit(p *database.ItemPatternRecord) bool {
	name := strings.ToLower(p.ItemName)
	if p.Rent == 0 || p.LevelReq < 1 || p.WeaponDamage > heirloomDamageOver || strings.HasPrefix(name, "prop ") ||
		heirloomTestWord.MatchString(name) {
		return true
	}
	for _, v := range []*int{p.PoT, p.PR, p.DR, p.FR, p.CR, p.LR, p.AR} {
		if v != nil && *v > heirloomBrokenOver {
			return true
		}
	}
	return false
}

// heirloomFigures puts best's figures on p: stats, resists, AC, hit points
// and power, PoT and HoT, a weapon's damage and range.
func heirloomFigures(p, best *database.ItemPatternRecord) {
	cp := func(v *int) *int {
		if v == nil {
			return nil
		}
		n := *v
		return &n
	}
	p.Str, p.Sta, p.Agi, p.Dex = cp(best.Str), cp(best.Sta), cp(best.Agi), cp(best.Dex)
	p.Wis, p.Intelligence, p.Cha = cp(best.Wis), cp(best.Intelligence), cp(best.Cha)
	p.HPMAX, p.POWMAX, p.PoT, p.HoT, p.AC = cp(best.HPMAX), cp(best.POWMAX), cp(best.PoT), cp(best.HoT), cp(best.AC)
	p.PR, p.DR, p.FR, p.CR, p.LR, p.AR = cp(best.PR), cp(best.DR), cp(best.FR), cp(best.CR), cp(best.LR), cp(best.AR)
	if best.WeaponDamage > 0 {
		p.WeaponDamage = best.WeaponDamage
		// a ranged weapon's reach: the best's, or the record's own when longer
		// (the ranger's heirloom bows reach 55, the user's)
		p.Unk5 = max(p.Unk5, best.Unk5)
	}
}

// heirloomResistRanks are the resists an heirloom of a jewellery role (heirloomResistRoles) gives, by
// its wearer's Heirloom Rank (0-6): the same to all six (jibrish, owner-approved, jib board 435,
// Heirloom petition 3499: "rank 0 none; rings, wrists, neck and belt ... ranks 1-6: 1, 3, 4, 5, 7, 8").
var heirloomResistRanks = [...]int{0, 1, 3, 4, 5, 7, 8}

// heirloomResistRoles are the roles whose heirlooms give resists by rank: rings, the wrists (the
// bracelet role), the neck and the belt (waist).
var heirloomResistRoles = map[string]bool{"ring": true, "bracelet": true, "neck": true, "waist": true}

// heirloomResists sets an heirloom's resists by its role and its wearer's rank, in place of the ones
// its best of the role (or its epic) carried, which gave a belt several and most pieces none (Heirloom
// petition 3499): a jewellery role's heirloomResistRanks[rank] to each of the six, every other armour
// role none at any rank; a weapon's (main, twohand, ranged) are left as they were.
func heirloomResists(p *database.ItemPatternRecord, role string, rank int) {
	if r, ok := heirloomRoles[role]; ok && r.weapon {
		return
	}
	n := 0
	if heirloomResistRoles[role] {
		n = heirloomResistRanks[min(max(rank, 0), len(heirloomResistRanks)-1)]
	}
	if n == 0 {
		p.PR, p.DR, p.FR, p.CR, p.LR, p.AR = nil, nil, nil, nil, nil, nil
		return
	}
	v := func() *int { x := n; return &x }
	p.PR, p.DR, p.FR, p.CR, p.LR, p.AR = v(), v(), v(), v(), v(), v()
}

// heirloomEpicFigures puts the epic's figures on p, as heirloomFigures puts a
// best's, and its proc: p fights as the epic does.
func heirloomEpicFigures(p, epic *database.ItemPatternRecord) {
	heirloomFigures(p, epic)
	p.ProcName, p.ProcDesc = epic.ItemName, epic.ItemDesc
}

// heirloomSlots are every role's wear slots: the pool's.
func heirloomSlots() []int {
	var out []int
	for _, r := range heirloomRoles {
		for _, w := range r.wear {
			if !slices.Contains(out, w) {
				out = append(out, w)
			}
		}
	}
	slices.Sort(out)
	return out
}

// wearable is InventoryStore.WearablePatterns(class, race, level, wear) of the
// pool, read again once it is a heirloomTTL old.
func (h *Heirlooms) wearable(class, race, level int, wear []int) ([]database.ItemPatternRecord, error) {
	h.mu.Lock()
	pool, at := h.pool, h.poolAt
	h.mu.Unlock()
	if at.IsZero() || h.now().Sub(at) > heirloomTTL {
		p, err := h.inv.WearablePool(heirloomSlots())
		if err != nil {
			return nil, err
		}
		h.mu.Lock()
		h.pool, h.poolAt = p, h.now()
		h.mu.Unlock()
		pool = p
	}
	return database.FilterWearable(pool, class, race, level, wear), nil
}
