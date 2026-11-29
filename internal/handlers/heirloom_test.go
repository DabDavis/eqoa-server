package handlers

import (
	"testing"

	"github.com/eqoa/server/internal/database"
	"github.com/eqoa/server/internal/entity"
)

// heirloomFixture is a warrior (class 0, race 0) holding a helm and a blade
// heirloom, among warriors' helms and blades of several levels, a conjured
// helm, a broken one and an outsized weapon.
type heirloomFixture struct {
	t   *testing.T
	db  *database.SQLiteDB
	h   *Heirlooms
	inv *database.InventoryStore
	sid uint32
}

const (
	hlHelm, hlBlade, hlOtherClass = 714001, 714002, 714003
)

func newHeirloomFixture(t *testing.T) *heirloomFixture {
	t.Helper()
	db, err := database.NewSQLite(t.TempDir() + "/heirloom.db")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	store := database.NewSQLiteCharacterStore(db)
	rec := &database.CharacterRecord{CharName: "Heir", AccountID: 1, Level: 10}
	if err := store.Create(rec); err != nil {
		t.Fatal(err)
	}
	f := &heirloomFixture{t: t, db: db, inv: database.NewInventoryStore(db), sid: rec.ServerID}
	n := func(v int) *int { return &v }
	items := database.NewItemPatternStore(db)
	put := func(r database.ItemPatternRecord) {
		t.Helper()
		if r.ClassUse == 0 {
			r.ClassUse = 1 // a warrior's
		}
		switch r.Rent { // -1: NO RENT (rent 0, what a spell conjures); 0: unset, an ordinary item
		case -1:
			r.Rent = 0
		case 0:
			r.Rent = 1
		}
		r.RaceUse, r.MaxStack = 32767, 1
		if err := items.UpsertItemPattern(&r); err != nil {
			t.Fatal(err)
		}
	}
	// helms: AC by level; the conjured one (NO RENT) and the broken one never count
	put(database.ItemPatternRecord{PatternID: 900001, ItemName: "helm 5", EquipSlot: 1, LevelReq: 5, AC: n(10), Sta: n(2)})
	put(database.ItemPatternRecord{PatternID: 900002, ItemName: "helm 10", EquipSlot: 1, LevelReq: 10, AC: n(20), Str: n(5)})
	put(database.ItemPatternRecord{PatternID: 900003, ItemName: "helm 20", EquipSlot: 1, LevelReq: 20, AC: n(40), HPMAX: n(30)})
	put(database.ItemPatternRecord{PatternID: 900004, ItemName: "conjured helm", EquipSlot: 1, LevelReq: 5, AC: n(500), Rent: -1})
	put(database.ItemPatternRecord{PatternID: 900005, ItemName: "broken helm", EquipSlot: 1, LevelReq: 5, AC: n(30), PoT: n(987)})
	put(database.ItemPatternRecord{PatternID: 900006, ItemName: "a monk's helm", EquipSlot: 1, LevelReq: 5, AC: n(90), ClassUse: 16})
	put(database.ItemPatternRecord{PatternID: 900007, ItemName: "prop helm", EquipSlot: 1, LevelReq: 5, AC: n(534)})
	put(database.ItemPatternRecord{PatternID: 900008, ItemName: "Froglok Test Helm", EquipSlot: 1, LevelReq: 1, AC: n(300)})
	put(database.ItemPatternRecord{PatternID: 900009, ItemName: "a helm of no level", EquipSlot: 1, LevelReq: 0, AC: n(250)})
	// one-handers by damage; the outsized one never counts
	put(database.ItemPatternRecord{PatternID: 900011, ItemName: "blade 8", EquipSlot: 12, LevelReq: 8, WeaponDamage: 100, AttackType: 1})
	put(database.ItemPatternRecord{PatternID: 900012, ItemName: "blade 15", EquipSlot: 14, LevelReq: 15, WeaponDamage: 200, AttackType: 1, Dex: n(7)})
	put(database.ItemPatternRecord{PatternID: 900013, ItemName: "smasher", EquipSlot: 12, LevelReq: 9, WeaponDamage: 1276, AttackType: 3})
	// the heirlooms: their own names, slots and looks, no figures of their own
	put(database.ItemPatternRecord{PatternID: hlHelm, ItemName: "Heirloom Helm", EquipSlot: 1, LevelReq: 1, Model: 4})
	put(database.ItemPatternRecord{PatternID: hlBlade, ItemName: "Heirloom Blade", EquipSlot: 14, LevelReq: 1, AttackType: 1})
	put(database.ItemPatternRecord{PatternID: hlOtherClass, ItemName: "Heirloom Helm", EquipSlot: 1, LevelReq: 1, ClassUse: 16})
	for _, r := range []struct {
		id, class int
		role      string
	}{{hlHelm, 0, "head"}, {hlBlade, 0, "main"}, {hlOtherClass, 4, "head"}} {
		if _, err := db.Exec(`INSERT INTO heirlooms (patternid, class, role) VALUES (?, ?, ?)`, r.id, r.class, r.role); err != nil {
			t.Fatal(err)
		}
	}
	for _, id := range []int{hlHelm, hlBlade, hlOtherClass, 900002} {
		if _, err := f.inv.AddCharItem(rec.ServerID, id, 1, 100, 0, 0); err != nil {
			t.Fatal(err)
		}
	}
	f.h = NewHeirlooms(db)
	f.h.Start(nil, nil)
	t.Cleanup(func() { db.SetPatternView(nil) })
	return f
}

// held is the character's records as read (its own view), by patternid.
func (f *heirloomFixture) held() map[int]database.ItemPatternRecord {
	f.t.Helper()
	items, err := f.inv.GetCharacterItems(f.sid)
	if err != nil {
		f.t.Fatal(err)
	}
	out := map[int]database.ItemPatternRecord{}
	for _, e := range items {
		out[e.Pattern.PatternID] = e.Pattern
	}
	return out
}

func val(v *int) int {
	if v == nil {
		return 0
	}
	return *v
}

// An heirloom's figures are the best of its role its class may wear at its
// wearer's level: a warrior of 10 the helm of 10 and the blade of 8, of 20
// the helm of 20 and the blade of 15 (not the conjured helm, the broken one,
// the prop, the test helm, the helm of no known level, the monk's or the
// outsized smasher); its own name, slot and look kept; the
// same record read through GetCharItem the same; any other record as it is.
// The control: with no view, the records' own (no) figures.
func TestAnHeirloomIsItsLevelsBest(t *testing.T) {
	f := newHeirloomFixture(t)
	at := func(level int) map[int]database.ItemPatternRecord {
		f.h.Note(f.sid, 0, 0, level)
		return f.held()
	}
	got := at(10)
	// (STR and STA 3: every stat's share at 10, heirloomStats, in place of the
	// helm of 10's STR 5)
	if h := got[hlHelm]; val(h.AC) != 20 || val(h.Str) != 3 || val(h.Sta) != 3 || h.ItemName != "Heirloom Helm" || h.EquipSlot != 1 || h.Model != 4 {
		t.Errorf("level 10's helm: AC %d STR %d STA %d, %q slot %d model %d", val(h.AC), val(h.Str), val(h.Sta), h.ItemName, h.EquipSlot, h.Model)
	}
	if b := got[hlBlade]; b.WeaponDamage != 100 || b.EquipSlot != 14 || b.AttackType != 1 {
		t.Errorf("level 10's blade: damage %d slot %d type %d", b.WeaponDamage, b.EquipSlot, b.AttackType)
	}
	if o := got[900002]; val(o.AC) != 20 || o.ItemName != "helm 10" {
		t.Errorf("a plain helm changed: %+v", o)
	}
	got = at(20)
	if h := got[hlHelm]; val(h.AC) != 40 || val(h.HPMAX) != 17 || val(h.Str) != 5 { // HP 17 and STR 5 at 20, not the helm's 30 HP
		t.Errorf("level 20's helm: AC %d HP %d STR %d", val(h.AC), val(h.HPMAX), val(h.Str))
	}
	if b := got[hlBlade]; b.WeaponDamage != 200 || val(b.Dex) != 5 { // DEX 5 at 20, not the blade of 15's 7
		t.Errorf("level 20's blade: damage %d DEX %d", b.WeaponDamage, val(b.Dex))
	}
	// another class's heirloom takes its own class's best (the monk's helm)
	if o := got[hlOtherClass]; val(o.AC) != 90 {
		t.Errorf("the monk's heirloom on a warrior: AC %d, want the monk's helm's 90", val(o.AC))
	}
	items, err := f.inv.GetCharacterItems(f.sid)
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range items {
		if e.Pattern.PatternID == hlHelm {
			one, err := f.inv.GetCharItem(f.sid, e.ItemID)
			if err != nil || val(one.Pattern.AC) != 40 {
				t.Errorf("GetCharItem's helm at 20: AC %d (%v)", val(one.Pattern.AC), err)
			}
		}
	}
	f.db.SetPatternView(nil)
	if h := f.held()[hlHelm]; val(h.AC) != 0 {
		t.Errorf("the control: with no view the heirloom has AC %d", val(h.AC))
	}
}

// Off the World's word a character's level is its row's (an offline
// character); the World's level up is heard and the gear refreshed with the
// player whose level rose.
func TestAnHeirloomFollowsALevelUp(t *testing.T) {
	f := newHeirloomFixture(t)
	if h := f.held()[hlHelm]; val(h.AC) != 20 {
		t.Fatalf("the row's level 10: AC %d", val(h.AC))
	}
	gw := entity.NewWorld()
	refreshed := make(chan *entity.Player, 1)
	f.h.Start(gw, func(p *entity.Player) { refreshed <- p })
	p := &entity.Player{ServerID: 77, CharServerID: f.sid, Name: "Heir", Level: 10}
	gw.Players[p.ServerID] = p
	if !gw.SetPlayerLevel(f.sid, 20) {
		t.Fatal("no player to set")
	}
	if got := <-refreshed; got != p {
		t.Fatalf("refreshed %v", got)
	}
	if h := f.held()[hlHelm]; val(h.AC) != 40 {
		t.Errorf("after the level up to 20: AC %d, want 40", val(h.AC))
	}
}

// The chest piece heals at each hit as the Breastplate of the Anointed.
func TestTheHeirloomChestguardHealsNoMore(t *testing.T) {
	// the user, 2026-11-06: "lets turn off the healing effect on hit from
	// heirloom"; the control, the Anointed's own, still heals
	if c, ok := entity.WornShieldOf(714001, "Heirloom Chestguard"); ok {
		t.Errorf("the heirloom chestguard still answers a hit: %+v", c)
	}
	if a, ok := entity.WornShieldOf(0, "Breastplate of the Anointed"); !ok || a.Heal == 0 {
		t.Errorf("the control: the Anointed's %+v (%v)", a, ok)
	}
}

// An epic heirloom (heirlooms.epic; the user, 2026-11-06: "the heirloom
// weapons for every class lets make their lvl 60 epics") is the best of its
// role below its epic's level and the epic itself from it: the epic's damage
// and stats, and its proc (read by the epic's name: Selo's Jeweled Rapier's
// 140), its own name, slot and class kept. The controls: the plain heirloom
// blade at the same level is still its level's best, and the epic's own
// record (a bard's) is never a warrior's best.
func TestAnEpicHeirloomIsItsEpicFromItsLevel(t *testing.T) {
	f := newHeirloomFixture(t)
	n := func(v int) *int { return &v }
	items := database.NewItemPatternStore(f.db)
	for _, r := range []database.ItemPatternRecord{
		{PatternID: 900020, ItemName: "Selo's Jeweled Rapier", EquipSlot: 14, LevelReq: 49, WeaponDamage: 561, AttackType: 5,
			Dex: n(10), Agi: n(5), ClassUse: 32, Rent: 1, RaceUse: 32767, MaxStack: 1},
		{PatternID: 714004, ItemName: "Heirloom Selo's Jeweled Rapier", EquipSlot: 14, LevelReq: 1, AttackType: 5,
			ClassUse: 1, Rent: 1, RaceUse: 32767, MaxStack: 1},
	} {
		if err := items.UpsertItemPattern(&r); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := f.db.Exec(`INSERT INTO heirlooms (patternid, class, role, epic) VALUES (714004, 0, 'main', 900020)`); err != nil {
		t.Fatal(err)
	}
	if _, err := f.inv.AddCharItem(f.sid, 714004, 1, 100, 0, 0); err != nil {
		t.Fatal(err)
	}
	f.h = NewHeirlooms(f.db) // the table read anew
	f.h.Start(nil, nil)
	at := func(level int) map[int]database.ItemPatternRecord {
		f.h.Note(f.sid, 0, 0, level)
		return f.held()
	}
	got := at(20)
	if e := got[714004]; e.WeaponDamage != 200 || val(e.Dex) != 5 || e.ProcName != "" {
		t.Errorf("at 20: damage %d DEX %d proc %q; want the level's best blade's 200, the share's 5 and none", e.WeaponDamage, val(e.Dex), e.ProcName)
	}
	got = at(49)
	e := got[714004]
	// (the epic's own stats from its level, the user's choice: the rapier's DEX
	// 10 and AGI 5, no share of the heirlooms' over them; HP none)
	if e.WeaponDamage != 561 || val(e.Dex) != 10 || val(e.Agi) != 5 || val(e.HPMAX) != 0 || e.ItemName != "Heirloom Selo's Jeweled Rapier" ||
		e.EquipSlot != 14 || e.ClassUse != 1 {
		t.Errorf("at 49: damage %d DEX %d AGI %d HP %d, %q slot %d class %d; want the rapier's 561, 10, 5 and none under its own name",
			e.WeaponDamage, val(e.Dex), val(e.Agi), val(e.HPMAX), e.ItemName, e.EquipSlot, e.ClassUse)
	}
	name, desc := e.ProcSource()
	if wp, ok := entity.WeaponProcOf(e.PatternID, name, desc); !ok || wp.Kind != entity.ProcHit || wp.Damage != 140 {
		t.Errorf("at 49 its proc: %+v %v; want the rapier's 140 hit", wp, ok)
	}
	if b := got[hlBlade]; b.WeaponDamage != 200 || b.ProcName != "" {
		t.Errorf("the plain heirloom blade at 49: damage %d proc %q; want the level's best, 200, none", b.WeaponDamage, b.ProcName)
	}
	if _, ok := entity.WeaponProcOf(hlBlade, got[hlBlade].ItemName, got[hlBlade].ItemDesc); ok {
		t.Error("the plain heirloom blade procs")
	}
}

// Petition 2521 (2026-11-20): an epic with no stats of its own (Downfall, the
// shadow knight's: its damage and its proc alone) leaves its heirloom the
// heirlooms' stats from the epic's level: the epic's damage and proc, and 10 of
// every stat, 40 HP and power at 49. The control (the test above): an epic with
// stats keeps its own.
func TestAStatlessEpicHeirloomKeepsTheHeirloomsStats(t *testing.T) {
	f := newHeirloomFixture(t)
	items := database.NewItemPatternStore(f.db)
	for _, r := range []database.ItemPatternRecord{
		{PatternID: 900021, ItemName: "Downfall", EquipSlot: 15, LevelReq: 49, WeaponDamage: 666, AttackType: 2,
			ClassUse: 8, Rent: 1, RaceUse: 32767, MaxStack: 1},
		{PatternID: 714006, ItemName: "Heirloom Downfall", EquipSlot: 15, LevelReq: 1, AttackType: 2,
			ClassUse: 1, Rent: 1, RaceUse: 32767, MaxStack: 1},
	} {
		if err := items.UpsertItemPattern(&r); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := f.db.Exec(`INSERT INTO heirlooms (patternid, class, role, epic) VALUES (714006, 0, 'twohand', 900021)`); err != nil {
		t.Fatal(err)
	}
	if _, err := f.inv.AddCharItem(f.sid, 714006, 1, 100, 0, 0); err != nil {
		t.Fatal(err)
	}
	f.h = NewHeirlooms(f.db)
	f.h.Start(nil, nil)
	f.h.Note(f.sid, 0, 0, 49)
	e := f.held()[714006]
	if e.WeaponDamage < 666 || val(e.Str) != 10 || val(e.Wis) != 10 || val(e.HPMAX) != 40 || val(e.POWMAX) != 40 || e.ProcName != "Downfall" {
		t.Errorf("at 49: damage %d STR %d WIS %d HP %d power %d proc %q; want the epic's 666 and proc, and the heirlooms' 10, 40, 40",
			e.WeaponDamage, val(e.Str), val(e.Wis), val(e.HPMAX), val(e.POWMAX), e.ProcName)
	}
}

// Every heirloom carries the same stats at its wearer's level, whatever its
// best carries (the user, 2026-11-06: "lets tone down the heirloom to +10 all
// stats 40 hp", power 40 too, scaled up to it at 60, since 2026-11-08 at 49):
// a warrior of 10's helm AC 20 (the helm of 10's) with 3 of every stat (not
// the helm's STR 5) and 9 HP and power; the blade, a weapon, the same; a level
// 49's piece 10 of each and 40 and 40, a level 60's and 65's no more, a level
// 1's 1 of each.
func TestEveryHeirloomCarriesTheSameStats(t *testing.T) {
	f := newHeirloomFixture(t)
	f.h.Note(f.sid, 0, 0, 10)
	got := f.held()
	h := got[hlHelm]
	if val(h.AC) != 20 || val(h.Str) != 3 || val(h.HPMAX) != 9 || val(h.POWMAX) != 9 || val(h.Sta) != 3 ||
		val(h.Dex) != 3 || val(h.Agi) != 3 || val(h.Intelligence) != 3 || val(h.Wis) != 3 || val(h.Cha) != 3 {
		t.Errorf("a warrior of 10's helm: AC %d STR %d HP %d POW %d STA %d DEX %d AGI %d INT %d WIS %d CHA %d", val(h.AC), val(h.Str),
			val(h.HPMAX), val(h.POWMAX), val(h.Sta), val(h.Dex), val(h.Agi), val(h.Intelligence), val(h.Wis), val(h.Cha))
	}
	// a weapon too (the user: "let heirloom weapon get stats also and shields")
	if b := got[hlBlade]; val(b.HPMAX) != 9 || val(b.Str) != 3 || val(b.Sta) != 3 || val(b.Agi) != 3 || val(b.Cha) != 3 {
		t.Errorf("the blade at 10: HP %d STR %d STA %d AGI %d CHA %d; want 9, 3, 3, 3, 3", val(b.HPMAX), val(b.Str), val(b.Sta), val(b.Agi), val(b.Cha))
	}
	for _, c := range []struct{ level, stat, pool int }{{60, 10, 40}, {65, 10, 40}, {30, 7, 25}, {49, 10, 40}, {45, 10, 37}, {1, 1, 1}} {
		big := func(v int) *int { return &v }
		p := database.ItemPatternRecord{Str: big(25), Wis: big(30), HPMAX: big(150), POWMAX: big(200)} // a best's, cut
		heirloomStats(&p, c.level, 0)
		for i, v := range []*int{p.Str, p.Sta, p.Agi, p.Dex, p.Wis, p.Intelligence, p.Cha} {
			if val(v) != c.stat {
				t.Errorf("level %d: stat %d is %d, want %d", c.level, i, val(v), c.stat)
			}
		}
		if val(p.HPMAX) != c.pool || val(p.POWMAX) != c.pool {
			t.Errorf("level %d: HP %d power %d, want %d", c.level, val(p.HPMAX), val(p.POWMAX), c.pool)
		}
	}
}

// An epic heirloom deals no less than the best weapon of its kind at its
// wearer's level (the user, 2026-11-06, of a player's 759 bow out-shooting the
// heirloom bow's 754: "lets at least match it"): with a 700 blade of level 45
// in reach, the rapier heirloom at 49 deals 700 with the rapier's stats and
// proc. The control: with nothing better, the epic's own 561.
func TestAnEpicHeirloomDealsAtLeastTheBest(t *testing.T) {
	f := newHeirloomFixture(t)
	n := func(v int) *int { return &v }
	items := database.NewItemPatternStore(f.db)
	for _, r := range []database.ItemPatternRecord{
		{PatternID: 900020, ItemName: "Selo's Jeweled Rapier", EquipSlot: 14, LevelReq: 49, WeaponDamage: 561, AttackType: 5,
			Dex: n(10), ClassUse: 32, Rent: 1, RaceUse: 32767, MaxStack: 1},
		{PatternID: 714004, ItemName: "Heirloom Selo's Jeweled Rapier", EquipSlot: 14, LevelReq: 1, AttackType: 5,
			ClassUse: 1, Rent: 1, RaceUse: 32767, MaxStack: 1},
	} {
		if err := items.UpsertItemPattern(&r); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := f.db.Exec(`INSERT INTO heirlooms (patternid, class, role, epic) VALUES (714004, 0, 'main', 900020)`); err != nil {
		t.Fatal(err)
	}
	if _, err := f.inv.AddCharItem(f.sid, 714004, 1, 100, 0, 0); err != nil {
		t.Fatal(err)
	}
	at49 := func() database.ItemPatternRecord {
		f.h = NewHeirlooms(f.db)
		f.h.Start(nil, nil)
		f.h.Note(f.sid, 0, 0, 49)
		return f.held()[714004]
	}
	if e := at49(); e.WeaponDamage != 561 || e.ProcName != "Selo's Jeweled Rapier" {
		t.Fatalf("the control: damage %d proc %q; want the rapier's 561", e.WeaponDamage, e.ProcName)
	}
	if err := items.UpsertItemPattern(&database.ItemPatternRecord{PatternID: 900021, ItemName: "blade 45", EquipSlot: 14,
		LevelReq: 45, WeaponDamage: 700, AttackType: 1, ClassUse: 1, Rent: 1, RaceUse: 32767, MaxStack: 1}); err != nil {
		t.Fatal(err)
	}
	if e := at49(); e.WeaponDamage != 700 || val(e.Dex) < 10 || e.ProcName != "Selo's Jeweled Rapier" {
		t.Errorf("with a 700 blade in reach: damage %d DEX %d proc %q; want 700 with the rapier's DEX and proc", e.WeaponDamage, val(e.Dex), e.ProcName)
	}
}

// An heirloom stops at heirloomTopLevel (the user, 2026-11-08: "lets caps
// heirloom scale to level 49 and not 60"): a warrior of 60's heirloom helm is
// the best helm of 49 (the helm of 45's AC 200), not the helm of 55's 300, with
// the heirlooms' 10 and 40; an epic heirloom of a level 60 epic is at 60 still
// its level 49's best blade (200, no proc), not the epic's 900. The controls:
// below the cap it follows its level as before (the helm of 20's at 20), and an
// epic of 49 (a path quest's) is its epic from 49, at 60 too.
func TestAnHeirloomStopsAt49(t *testing.T) {
	f := newHeirloomFixture(t)
	n := func(v int) *int { return &v }
	items := database.NewItemPatternStore(f.db)
	for _, r := range []database.ItemPatternRecord{
		{PatternID: 900030, ItemName: "helm 45", EquipSlot: 1, LevelReq: 45, AC: n(200), ClassUse: 1},
		{PatternID: 900031, ItemName: "helm 55", EquipSlot: 1, LevelReq: 55, AC: n(300), ClassUse: 1},
		{PatternID: 900032, ItemName: "Blade of the Sixtieth", EquipSlot: 14, LevelReq: 60, WeaponDamage: 900, AttackType: 1, ClassUse: 32},
		{PatternID: 900020, ItemName: "Selo's Jeweled Rapier", EquipSlot: 14, LevelReq: 49, WeaponDamage: 561, AttackType: 5,
			Dex: n(10), Agi: n(5), ClassUse: 32},
		{PatternID: 714005, ItemName: "Heirloom Blade of the Sixtieth", EquipSlot: 14, LevelReq: 1, AttackType: 1, ClassUse: 1},
		{PatternID: 714004, ItemName: "Heirloom Selo's Jeweled Rapier", EquipSlot: 14, LevelReq: 1, AttackType: 5, ClassUse: 1},
	} {
		r.Rent, r.RaceUse, r.MaxStack = 1, 32767, 1
		if err := items.UpsertItemPattern(&r); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := f.db.Exec(`INSERT INTO heirlooms (patternid, class, role, epic) VALUES (714005, 0, 'main', 900032), (714004, 0, 'main', 900020)`); err != nil {
		t.Fatal(err)
	}
	for _, id := range []int{714005, 714004} {
		if _, err := f.inv.AddCharItem(f.sid, id, 1, 100, 0, 0); err != nil {
			t.Fatal(err)
		}
	}
	f.h = NewHeirlooms(f.db) // the table read anew
	f.h.Start(nil, nil)
	at := func(level int) map[int]database.ItemPatternRecord {
		f.h.Note(f.sid, 0, 0, level)
		return f.held()
	}
	for _, level := range []int{49, 60} {
		got := at(level)
		if h := got[hlHelm]; val(h.AC) != 200 || val(h.Str) != 10 || val(h.HPMAX) != 40 {
			t.Errorf("at %d the helm: AC %d STR %d HP %d; want the helm of 45's 200, 10 and 40", level, val(h.AC), val(h.Str), val(h.HPMAX))
		}
		if b := got[714005]; b.WeaponDamage != 200 || b.ProcName != "" || val(b.Str) != 10 {
			t.Errorf("at %d the heirloom of a level 60 epic: damage %d proc %q STR %d; want its level 49's best blade's 200, none, 10",
				level, b.WeaponDamage, b.ProcName, val(b.Str))
		}
		if r := got[714004]; r.WeaponDamage != 561 || val(r.Dex) != 10 {
			t.Errorf("at %d the control, the epic of 49: damage %d DEX %d; want the rapier's 561 and 10", level, r.WeaponDamage, val(r.Dex))
		}
	}
	if h := at(20)[hlHelm]; val(h.AC) != 40 {
		t.Errorf("the control at 20: the helm's AC %d, want the helm of 20's 40", val(h.AC))
	}
}

// Heirloom petition 2680 (2026-11-22): a held heirloom of a weapon's role (the
// casters' Rod of Elemental Union, of the twohand role) shows no damage, the
// level's best of the role's notwithstanding; its stats are the heirlooms'.
func TestAHeldHeirloomShowsNoDamage(t *testing.T) {
	f := newHeirloomFixture(t)
	items := database.NewItemPatternStore(f.db)
	for _, r := range []database.ItemPatternRecord{
		{PatternID: 900030, ItemName: "staff 9", EquipSlot: 15, LevelReq: 9, WeaponDamage: 300, AttackType: 3,
			ClassUse: 1, Rent: 1, RaceUse: 32767, MaxStack: 1},
		{PatternID: 714005, ItemName: "Heirloom Rod", EquipSlot: wearHeld, LevelReq: 1, ClassUse: 1, Rent: 1, RaceUse: 32767, MaxStack: 1},
	} {
		if err := items.UpsertItemPattern(&r); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := f.db.Exec(`INSERT INTO heirlooms (patternid, class, role) VALUES (714005, 0, 'twohand')`); err != nil {
		t.Fatal(err)
	}
	if _, err := f.inv.AddCharItem(f.sid, 714005, 1, 100, 0, 0); err != nil {
		t.Fatal(err)
	}
	f.h = NewHeirlooms(f.db)
	f.h.Start(nil, nil)
	f.h.Note(f.sid, 0, 0, 20)
	if e := f.held()[714005]; e.WeaponDamage != 0 || val(e.Str) != 5 {
		t.Errorf("the held heirloom at 20: damage %d STR %d; want none and the share's 5", e.WeaponDamage, val(e.Str))
	}
}

// An heirloom's resists by its role and its wearer's Heirloom Rank (jib board 435, owner-approved,
// Heirloom petition 3499: a belt carried its best's several, most pieces none): rings, wrists, neck
// and belt give each of the six 1, 3, 4, 5, 7, 8 at ranks 1-6 and none at rank 0; every other armour
// piece none at any rank, whatever its best carried; a weapon keeps its own.
func TestHeirloomResistsByRoleAndRank(t *testing.T) {
	n := func(v int) *int { return &v }
	withBest := func() *database.ItemPatternRecord {
		return &database.ItemPatternRecord{PR: n(12), DR: n(12), FR: n(30), CR: n(0), LR: n(5), AR: n(9)}
	}
	six := func(p *database.ItemPatternRecord) []int {
		out := []int{}
		for _, v := range []*int{p.PR, p.DR, p.FR, p.CR, p.LR, p.AR} {
			out = append(out, val(v))
		}
		return out
	}
	for _, role := range []string{"ring", "bracelet", "neck", "waist"} {
		for rank, want := range []int{0, 1, 3, 4, 5, 7, 8} {
			p := withBest()
			heirloomResists(p, role, rank)
			for _, got := range six(p) {
				if got != want {
					t.Fatalf("%s at rank %d: resists %v, want %d each", role, rank, six(p), want)
				}
			}
			if rank == 0 && p.PR != nil {
				t.Fatalf("%s at rank 0 carries a resist field", role)
			}
		}
		p := withBest()
		heirloomResists(p, role, 9) // past the top rank: the top's
		if val(p.FR) != 8 {
			t.Errorf("%s past rank 6: FR %d", role, val(p.FR))
		}
	}
	for _, role := range []string{"head", "hands", "chest", "robe", "bracers", "legs", "feet", "shield", "ear"} {
		p := withBest()
		heirloomResists(p, role, 6)
		if p.PR != nil || p.DR != nil || p.FR != nil || p.CR != nil || p.LR != nil || p.AR != nil {
			t.Errorf("%s at rank 6: resists %v, want none", role, six(p))
		}
	}
	for _, role := range []string{"main", "twohand", "ranged"} {
		p := withBest()
		heirloomResists(p, role, 6)
		if got := six(p); got[2] != 30 || got[0] != 12 {
			t.Errorf("the weapon %s's resists changed: %v", role, got)
		}
	}
}
