package handlers

import (
	"strings"
	"testing"

	"github.com/eqoa/server/internal/database"
	"github.com/eqoa/server/internal/entity"
)

// An Heirloom Rank raises the character's heirloom cap one level a rank past 49: at 60, rank 0 shows
// the best helm of 49, rank 3 the best of 52 that no raid gives (a boss table's helm of 51 and a
// record of 965000+ left out: their PoT is not taken) with the AC of 49's, and adds the AC table's figure to an armour piece, never a weapon.
// The control: with the marks off every rank reads 0.
func TestHeirloomRankRaisesTheCap(t *testing.T) {
	f := newHeirloomFixture(t)
	n := func(v int) *int { return &v }
	items := database.NewItemPatternStore(f.db)
	for _, r := range []database.ItemPatternRecord{
		{PatternID: 900049, ItemName: "helm 49", EquipSlot: 1, LevelReq: 49, AC: n(100)},
		{PatternID: 900051, ItemName: "boss helm 51", EquipSlot: 1, LevelReq: 51, AC: n(400), PoT: n(9)},
		{PatternID: 900052, ItemName: "helm 52", EquipSlot: 1, LevelReq: 52, AC: n(130), PoT: n(4)},
		{PatternID: 965500, ItemName: "raid range helm", EquipSlot: 1, LevelReq: 50, AC: n(500), PoT: n(9)},
		{PatternID: 900055, ItemName: "helm 55", EquipSlot: 1, LevelReq: 55, AC: n(160)},
	} {
		r.ClassUse, r.Rent, r.RaceUse, r.MaxStack = 1, 1, 32767, 1
		if err := items.UpsertItemPattern(&r); err != nil {
			t.Fatal(err)
		}
	}
	for _, q := range []string{
		`INSERT INTO loottables (tablename, patternid) VALUES ('boss nagafen', 900051)`,
		`INSERT INTO heirloomrankac (class, rank, ac) VALUES (0, 3, 101)`,
		`INSERT INTO charmarks (serverid, heirloom_rank) VALUES (?, 3)`,
	} {
		if _, err := f.db.Exec(q, f.sid); err != nil {
			t.Fatal(err)
		}
	}
	f.h.Note(f.sid, 0, 0, 60)
	got := f.held() // marks off: rank 0
	if h := got[hlHelm]; val(h.AC) != 100 {
		t.Fatalf("marks off at 60: helm AC %d, want 100 (the helm of 49)", val(h.AC))
	}
	SetHeirloomMarks(true)
	t.Cleanup(func() { SetHeirloomMarks(false) })
	f.h.ranks = nil
	got = f.held()
	if h := got[hlHelm]; val(h.AC) != 100+101 || val(h.PoT) != 4 {
		t.Fatalf("rank 3 at 60: helm AC %d PoT %d, want 49's AC 100 + 101 and 52's PoT 4", val(h.AC), val(h.PoT))
	}
	if b := got[hlBlade]; val(b.AC) != 0 {
		t.Errorf("the blade took rank AC: %d", val(b.AC))
	}
	if h := got[hlHelm]; val(h.Str) != 13 {
		t.Errorf("rank 3's share past 49: STR %d, want 13", val(h.Str))
	}
	// a level 50 with rank 3: the cap is its level (the helm of 49 the best it may wear)
	f.h.Note(f.sid, 0, 0, 50)
	if h := f.held()[hlHelm]; val(h.AC) != 100+101 {
		t.Errorf("level 50 at rank 3: %d", val(h.AC))
	}
	// the description says the figures' level and the rank (Heirloom petitions 2910/2911): the record's
	// Level 1, its level to wear it, is left as it is
	got = f.held()
	if h := got[hlHelm]; !strings.HasSuffix(h.ItemDesc, "Now of level 50. Heirloom Rank 3: up to level 52, AC +101.") || h.LevelReq != 1 {
		t.Errorf("rank 3 at 50: helm %q level %d", h.ItemDesc, h.LevelReq)
	}
	if b := got[hlBlade]; !strings.HasSuffix(b.ItemDesc, "Now of level 50. Heirloom Rank 3: up to level 52.") {
		t.Errorf("rank 3 at 50: blade %q", b.ItemDesc)
	}
	if _, ok := entity.WeaponProcOf(hlBlade, got[hlBlade].ItemName, got[hlBlade].ItemDesc); ok {
		t.Errorf("the blade's words read as a proc: %q", got[hlBlade].ItemDesc)
	}
}

// The description's words: the control is rank 0 (the level alone); none of them is read as a weapon's
// proc, the longest description is cut to the wire's most.
func TestHeirloomDescSaysTheLevel(t *testing.T) {
	for _, c := range []struct {
		desc            string
		level, rank, ac int
		want            string
	}{
		{"Heirloom gear.", 20, 0, 0, "Heirloom gear. Now of level 20."},
		{"Heirloom gear.", 20, 1, 50, "Heirloom gear. Now of level 20. Heirloom Rank 1: up to level 50, AC +50."},
		{"Heirloom gear. ", 50, 1, 0, "Heirloom gear. Now of level 50. Heirloom Rank 1: up to level 50."},
		{"", 0, 0, 0, "Now of level 1."},
	} {
		got := heirloomDesc(c.desc, c.level, c.rank, c.ac)
		if got != c.want {
			t.Errorf("heirloomDesc(%q, %d, %d, %d) = %q, want %q", c.desc, c.level, c.rank, c.ac, got, c.want)
		}
		if _, ok := entity.WeaponProcFromText(got); ok {
			t.Errorf("%q reads as a proc", got)
		}
	}
	if got := heirloomDesc(strings.Repeat("x", 300), 60, 6, 213); len([]rune(got)) != itemDescMax {
		t.Errorf("a long description: %d runes", len([]rune(got)))
	}
}

// What a rank may not do (bestAt): the best helm of 50 here has no AC or HoT, the ring of 51 has 63
// PoT, the one-hander of 50 deals 900 with AC, PoT and HoT. The helm keeps 49's AC and HoT, the ring's
// PoT stops at 15 and the one-hander is 49's. A heirloomweapon row sets its damage and HoT by its
// figures' level, not the rank alone; an epic takes the damage, never less than its own, and keeps its
// own HoT. The control is rank 0: 49's figures.
func TestHeirloomRankNeverLowersOrStrays(t *testing.T) {
	f := newHeirloomFixture(t)
	const ring, epicBlade = 714004, 714005
	n := func(v int) *int { return &v }
	items := database.NewItemPatternStore(f.db)
	for _, r := range []database.ItemPatternRecord{
		{PatternID: 900049, ItemName: "helm 49", EquipSlot: 1, LevelReq: 49, AC: n(141), HoT: n(10)},
		{PatternID: 900050, ItemName: "helm 50", EquipSlot: 1, LevelReq: 50, Str: n(150)},
		{PatternID: 900051, ItemName: "ring 51", EquipSlot: 8, LevelReq: 51, PoT: n(63)},
		{PatternID: 900052, ItemName: "blade 49", EquipSlot: 12, LevelReq: 49, WeaponDamage: 666},
		{PatternID: 900053, ItemName: "blade 50", EquipSlot: 12, LevelReq: 50, WeaponDamage: 900, AC: n(300), PoT: n(100), HoT: n(100)},
		{PatternID: 900054, ItemName: "epic blade", EquipSlot: 12, LevelReq: 49, WeaponDamage: 580, HoT: n(8), HPMAX: n(50), ClassUse: 2},
		{PatternID: ring, ItemName: "Heirloom Ring", EquipSlot: 8, LevelReq: 1},
		{PatternID: epicBlade, ItemName: "Heirloom Epic Blade", EquipSlot: 14, LevelReq: 1},
	} {
		if r.ClassUse == 0 {
			r.ClassUse = 1
		}
		r.Rent, r.RaceUse, r.MaxStack = 1, 32767, 1
		if err := items.UpsertItemPattern(&r); err != nil {
			t.Fatal(err)
		}
	}
	for _, q := range []string{
		`INSERT INTO heirlooms (patternid, class, role) VALUES (714004, 0, 'ring')`,
		`INSERT INTO heirlooms (patternid, class, role, epic) VALUES (714005, 0, 'main', 900054)`,
		`INSERT INTO heirloomrankac (class, rank, ac) VALUES (0, 1, 50), (0, 2, 66), (0, 6, 249)`,
	} {
		if _, err := f.db.Exec(q); err != nil {
			t.Fatal(err)
		}
	}
	for _, id := range []int{ring, epicBlade} {
		if _, err := f.inv.AddCharItem(f.sid, id, 1, 100, 0, 0); err != nil {
			t.Fatal(err)
		}
	}
	SetHeirloomMarks(true)
	t.Cleanup(func() { SetHeirloomMarks(false) })
	at := func(level, rank int) map[int]database.ItemPatternRecord {
		f.h.Note(f.sid, 0, 0, level)
		f.h.SetRank(f.sid, rank)
		return f.held()
	}
	for _, c := range []struct{ level, rank, ac, pot int }{
		{60, 0, 141, 0}, {60, 1, 191, 0}, {60, 2, 207, 15}, {60, 6, 390, 15}, {50, 6, 390, 0},
	} {
		got := at(c.level, c.rank)
		if h := got[hlHelm]; val(h.AC) != c.ac || val(h.HoT) != 10 {
			t.Errorf("level %d rank %d: helm AC %d HoT %d, want %d and 10", c.level, c.rank, val(h.AC), val(h.HoT), c.ac)
		}
		if r := got[ring]; val(r.PoT) != c.pot {
			t.Errorf("level %d rank %d: ring PoT %d, want %d", c.level, c.rank, val(r.PoT), c.pot)
		}
		if b := got[hlBlade]; b.WeaponDamage != 666 || val(b.AC) != 0 || val(b.PoT) != 0 || val(b.HoT) != 0 {
			t.Errorf("no row, level %d rank %d: blade %d, AC %d PoT %d HoT %d, want 49's",
				c.level, c.rank, b.WeaponDamage, val(b.AC), val(b.PoT), val(b.HoT))
		}
	}
	if _, err := f.db.Exec(`INSERT INTO heirloomweapon (class, role, level, damage, hot)
		VALUES (0, 'main', 49, 500, 0), (0, 'main', 50, 688, 6), (0, 'main', 55, 800, 0)`); err != nil {
		t.Fatal(err)
	}
	f.h.weapons = nil
	for _, c := range []struct{ level, rank, dmg, hot, epic int }{
		{60, 0, 500, 0, 580}, {60, 1, 688, 6, 688}, {50, 6, 688, 6, 688}, {60, 6, 800, 0, 800},
	} {
		got := at(c.level, c.rank)
		if b := got[hlBlade]; b.WeaponDamage != c.dmg || val(b.HoT) != c.hot || val(b.AC) != 0 {
			t.Errorf("level %d rank %d: blade %d HoT %d AC %d, want %d, %d and 0",
				c.level, c.rank, b.WeaponDamage, val(b.HoT), val(b.AC), c.dmg, c.hot)
		}
		if e := got[epicBlade]; e.WeaponDamage != c.epic || val(e.HoT) != 8 || val(e.HPMAX) != 50 {
			t.Errorf("level %d rank %d: epic %d HoT %d HP %d, want %d, 8 and 50",
				c.level, c.rank, e.WeaponDamage, val(e.HoT), val(e.HPMAX), c.epic)
		}
	}
}

// Each of the seven stats climbs from 10 to 16 with the rank, one a rank, by its wearer's level's share,
// on armour and on a weapon; hit points and power stay 40. The control is rank 0: 10 of each.
func TestHeirloomRankRaisesTheStats(t *testing.T) {
	for _, c := range []struct{ level, rank, stat, pool int }{
		{60, 0, 10, 40}, {60, 1, 11, 40}, {60, 2, 12, 40}, {60, 3, 13, 40}, {60, 4, 14, 40}, {60, 5, 15, 40},
		{60, 6, 16, 40}, {49, 6, 16, 40}, {20, 0, 5, 17}, {20, 6, 7, 17}, {1, 6, 1, 1}, {60, 9, 16, 40}, {60, -1, 10, 40},
	} {
		var p database.ItemPatternRecord
		heirloomStats(&p, c.level, c.rank)
		for i, v := range []*int{p.Str, p.Sta, p.Agi, p.Dex, p.Wis, p.Intelligence, p.Cha} {
			if val(v) != c.stat {
				t.Errorf("level %d rank %d: stat %d is %d, want %d", c.level, c.rank, i, val(v), c.stat)
			}
		}
		if val(p.HPMAX) != c.pool || val(p.POWMAX) != c.pool {
			t.Errorf("level %d rank %d: HP %d power %d, want %d", c.level, c.rank, val(p.HPMAX), val(p.POWMAX), c.pool)
		}
	}
	f := newHeirloomFixture(t)
	SetHeirloomMarks(true)
	t.Cleanup(func() { SetHeirloomMarks(false) })
	for rank, want := range map[int]int{0: 10, 6: 16} {
		f.h.Note(f.sid, 0, 0, 60)
		f.h.SetRank(f.sid, rank)
		got := f.held()
		if h, b := got[hlHelm], got[hlBlade]; val(h.Intelligence) != want || val(b.Dex) != want {
			t.Errorf("rank %d: helm INT %d, blade DEX %d, want %d", rank, val(h.Intelligence), val(b.Dex), want)
		}
	}
}

// The Keeper's words at a rank bought: the AC each piece gains over the rank before, not the rank's whole
// AC again, the rank's stats and resists, and the level the heirlooms grow to (a level 20) or are now (a
// level 60).
func TestKeeperRankWords(t *testing.T) {
	for _, c := range []struct {
		level, rank, gain, total int
		start                    string
		has                      []string
	}{
		{20, 1, 50, 50, "Each piece of your heirloom armour gains 50 AC now. Each heirloom's stats go up to 11,",
			[]string{"give 1 of each resist", "Your heirlooms grow with you up to level 50."}},
		{60, 2, 3, 53, "Each piece of your heirloom armour gains 3 AC now (53 from your rank in all). Each heirloom's stats go up to 12,",
			[]string{"give 3 of each resist", "Your heirlooms are now of level 51.", "Every character on your account has this rank."}},
		{60, 2, 0, 0, "Each heirloom's stats go up to 12,", []string{"Your heirlooms are now of level 51.", "next login"}},
	} {
		got := keeperRankWords(c.level, c.rank, c.gain, c.total)
		if !strings.HasPrefix(got, c.start) {
			t.Errorf("level %d rank %d: %q, want it to start %q", c.level, c.rank, got, c.start)
		}
		for _, h := range c.has {
			if !strings.Contains(got, h) {
				t.Errorf("level %d rank %d: %q, want %q in it", c.level, c.rank, got, h)
			}
		}
	}
}

// The Keeper's question says what each rank gives, and CLIENT's box holds it whole; the AC is the
// table's step from the rank before (its rows are totals).
func TestKeeperRankQuestion(t *testing.T) {
	f := newHeirloomFixture(t)
	m := &HeirloomMarks{heir: f.h}
	totals := []int{50, 53, 56, 61, 69, 80} // a rogue's
	for i, ac := range totals {
		if _, err := f.db.Exec(`INSERT INTO heirloomrankac (class, rank, ac) VALUES (6, ?, ?)`, i+1, ac); err != nil {
			t.Fatal(err)
		}
	}
	want := []string{
		"Heirloom Rank 1, to level 50: armour +50 AC each, stats to 11, ring/wrist/neck/belt resists to 1. Spend 150 of 783 marks?",
		"Heirloom Rank 2, to level 51: armour +3 AC each, stats to 12, ring/wrist/neck/belt resists to 3. Spend 300 of 783 marks?",
		"Heirloom Rank 3, to level 52: armour +3 AC each, stats to 13, ring/wrist/neck/belt resists to 4. Spend 600 of 783 marks?",
		"Heirloom Rank 4, to level 53: armour +5 AC each, stats to 14, ring/wrist/neck/belt resists to 5. Spend 700 of 783 marks?",
		"Heirloom Rank 5, to level 54: armour +8 AC each, stats to 15, ring/wrist/neck/belt resists to 7. Spend 900 of 783 marks?",
		"Heirloom Rank 6, to level 55: armour +11 AC each, stats to 16, ring/wrist/neck/belt resists to 8. Spend 1,000 of 783 marks?",
	}
	for i := range totals {
		rank := i + 1
		gain, total := m.rankACGain(6, rank)
		if total != totals[i] {
			t.Errorf("rank %d: %d AC in all, want %d", rank, total, totals[i])
		}
		if got := keeperRankQuestion(rank, gain, heirloomRankPrices[i], 783); got != want[i] {
			t.Errorf("rank %d: %q, want %q", rank, got, want[i])
		}
		// the widest figures: a two-figure step and five figures of marks
		if got := keeperRankQuestion(rank, 99, heirloomRankPrices[i], 99_999); len([]rune(got)) > keeperQuestionMost {
			t.Errorf("rank %d: %d characters, a question holds %d: %q", rank, len([]rune(got)), keeperQuestionMost, got)
		}
	}
	if got := keeperRankQuestion(2, 0, 300, 783); strings.Contains(got, "AC") {
		t.Errorf("no AC row: %q", got)
	}
}

// A merc's own heirlooms (Mercs.heirlooms, what its kit wears) take its owner's Heirloom Rank, as
// what the owner hands it does (Heirloom petition 4193, Waldorf: "If I hire mercenaries, shouldn't
// there Heirloom gear be at the same level as mine?"): at 60 with rank 3, the helm of 52's PoT and
// 49's AC + the rank's 101, as the owner's own helm. The control: no owner (0), the figures of 49.
func TestMercHeirloomsTakeTheOwnersRank(t *testing.T) {
	f := newHeirloomFixture(t)
	n := func(v int) *int { return &v }
	items := database.NewItemPatternStore(f.db)
	for _, r := range []database.ItemPatternRecord{
		{PatternID: 900049, ItemName: "helm 49", EquipSlot: 1, LevelReq: 49, AC: n(100)},
		{PatternID: 900052, ItemName: "helm 52", EquipSlot: 1, LevelReq: 52, AC: n(130), PoT: n(4)},
	} {
		r.ClassUse, r.Rent, r.RaceUse, r.MaxStack = 1, 1, 32767, 1
		if err := items.UpsertItemPattern(&r); err != nil {
			t.Fatal(err)
		}
	}
	for _, q := range []string{
		`INSERT INTO heirloomrankac (class, rank, ac) VALUES (0, 3, 101)`,
		`INSERT INTO charmarks (serverid, heirloom_rank) VALUES (?, 3)`,
	} {
		if _, err := f.db.Exec(q, f.sid); err != nil {
			t.Fatal(err)
		}
	}
	SetHeirloomMarks(true)
	t.Cleanup(func() { SetHeirloomMarks(false) })
	f.h.ranks = nil
	m := &Mercs{db: f.db, heir: f.h}
	helm := func(owner uint32) database.ItemPatternRecord {
		t.Helper()
		worn, err := m.heirlooms(owner, 0, 0, 60)
		if err != nil {
			t.Fatal(err)
		}
		for _, e := range worn {
			if e.Pattern.PatternID == hlHelm {
				return e.Pattern
			}
		}
		t.Fatalf("no helm worn: %+v", worn)
		return database.ItemPatternRecord{}
	}
	if h := helm(0); val(h.AC) != 100 || val(h.PoT) != 0 {
		t.Errorf("no owner: helm AC %d PoT %d, want 49's 100 and 0", val(h.AC), val(h.PoT))
	}
	if h := helm(f.sid); val(h.AC) != 100+101 || val(h.PoT) != 4 {
		t.Errorf("owner of rank 3: helm AC %d PoT %d, want 100 + 101 and 52's 4", val(h.AC), val(h.PoT))
	}
}
