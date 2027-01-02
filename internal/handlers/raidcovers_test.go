package handlers

import (
	"strings"
	"testing"

	"github.com/eqoa/server/internal/database"
	"github.com/eqoa/server/internal/entity"
)

// A boss's priceless piece (a quest ring, a key) is rolled; a boss's sellable junk is
// not (the owner, 2026-11-13: the Ascended Ring of Veeshan went to the first looter).
func TestABossesPricelessPieceIsRolled(t *testing.T) {
	ring := &database.ItemPatternRecord{ItemName: "Ascended Ring of Veeshan", MaxStack: 1, EquipSlot: -1}
	if !raidCovers(ring, true) {
		t.Error("a boss's priceless ring is not rolled")
	}
	if raidCovers(ring, false) {
		t.Error("a common creature's priceless piece is rolled")
	}
	junk := &database.ItemPatternRecord{ItemName: "rusty bone", MaxStack: 1, EquipSlot: -1, ItemCost: 12}
	if raidCovers(junk, true) {
		t.Error("a boss's sellable junk is rolled")
	}
}

// Junk gear, what the junk loot categories give, is not rolled though its damage or AC is a
// stat (jibrish, 2026-12-28: "need before greed is popping up for junk items"): it lies on the
// corpse for anyone, a boss's too, and a master looter's hold is not for it. The same plain
// piece out of any other pool is rolled, and so is a junk category's with a bonus, No Trade
// or Lore. A pool row written or taken away counts at the next kill.
func TestJunkGearIsNotRolled(t *testing.T) {
	setup := func(t *testing.T) *raidLootRig {
		r := newRaidLootRig(t, 2)
		exec := func(q string, args ...any) {
			t.Helper()
			if _, err := r.f.db.Exec(q, args...); err != nil {
				t.Fatal(err)
			}
		}
		for _, it := range []struct {
			name, category, set string
			str                 int
		}{
			{"steel battleaxe", "junk weapon", "weapondamage = 300", 0},
			{"silk boots", "named junk gear", "AC = 13", 0},
			{"Cleaver of the Gods", "rare", "weapondamage = 300", 0},
			{"Mithril Breastplate", "", "AC = 387", 0},
			{"Strong Axe", "junk weapon", "weapondamage = 300", 5},
			{"Lore Axe", "junk weapon", "weapondamage = 300, lore = 1", 0},
			{"Bound Axe", "junk weapon", "weapondamage = 300, trade = 1", 0},
		} {
			id := r.item(it.name, 1, 12, 0, it.str, 0, 1)
			exec(`UPDATE itempattern SET `+it.set+` WHERE patternid = ?`, id)
			if it.category != "" {
				exec(`INSERT INTO lootpool (category, npc_name, patternid) VALUES (?, 'no one', ?)`, it.category, id)
			}
		}
		return r
	}
	rolled := []string{"Cleaver of the Gods", "Mithril Breastplate", "Strong Axe", "Lore Axe", "Bound Axe"}
	for _, boss := range []bool{false, true} {
		r := setup(t)
		r.boss = boss
		r.kill(entity.LootNeedGreed)
		if free := strings.Join(r.freeNames(), ","); free != "steel battleaxe,silk boots" {
			t.Errorf("boss %v: free %q, want the junk alone", boss, free)
		}
		for _, n := range rolled {
			if r.rollOf(n) == nil {
				t.Errorf("boss %v: no roll on %s", boss, n)
			}
		}
	}

	// a master looter's: junk alone on it is anyone's
	r := setup(t)
	for _, n := range rolled {
		if _, err := r.f.db.Exec(`DELETE FROM npcitem WHERE patternid = ?`, r.pat[n]); err != nil {
			t.Fatal(err)
		}
	}
	r.kill(entity.LootMaster)
	if c := r.corpse(); c.raid != nil {
		t.Error("a corpse of junk alone is the master looter's")
	}

	// out of the pool, it is rolled as any
	r = setup(t)
	p := &database.ItemPatternRecord{PatternID: r.pat["steel battleaxe"], ItemName: "steel battleaxe", MaxStack: 1, EquipSlot: 12, WeaponDamage: 300}
	if r.f.h.raidHolds(p, false) {
		t.Error("the junk axe is held")
	}
	if _, err := r.f.db.Exec(`DELETE FROM lootpool WHERE patternid = ?`, p.PatternID); err != nil {
		t.Fatal(err)
	}
	if !r.f.h.raidHolds(p, false) {
		t.Error("the axe is still junk with its pool row gone")
	}
}

// Need is the class's and the race's, never the level's (jibrish, 2026-12-28): a level 10 may
// Need gear and a scroll of level 50 that it can use one day, though it cannot wear or scribe
// them yet; the wrong class or race still may not.
func TestNeedIsByClassAndRaceNotLevel(t *testing.T) {
	const class, race = 1, 2
	gear := &database.ItemPatternRecord{ItemName: "Late Axe", MaxStack: 1, EquipSlot: 1, LevelReq: 50, ClassUse: 1 << class, RaceUse: 1 << race}
	scroll := &database.ItemPatternRecord{ItemName: "Late Scroll", MaxStack: 1, EquipSlot: -1, LevelReq: 50, ClassUse: 1 << class, RaceUse: 1 << race}
	scroll.ItemIcon = scrollIcon
	if !isScroll(scroll) {
		t.Fatal("the scroll is no scroll")
	}
	for _, p := range []*database.ItemPatternRecord{gear, scroll} {
		for _, c := range []struct {
			class, race, level int
			want               bool
		}{
			{class, race, 10, true},
			{class, race, 50, true},
			{class, race, 60, true},
			{class + 1, race, 60, false},
			{class, race + 1, 60, false},
			{class + 1, race, 10, false},
			{class, race + 1, 10, false},
		} {
			if got := mayNeed(entity.RaidSeat{Class: c.class, Race: c.race, Level: c.level}, p); got != c.want {
				t.Errorf("%s: class %d race %d level %d Need %t, want %t", p.ItemName, c.class, c.race, c.level, got, c.want)
			}
		}
	}
	if why := cannotWear(&entity.Player{Class: class, Race: race, Level: 10}, gear); why != scribeTooLow {
		t.Errorf("a level 10 wearing the level 50 axe: %q, want %q", why, scribeTooLow)
	}
	if why := scrollRefusal(scroll.ClassUse, scroll.RaceUse, scroll.LevelReq, class, race, 10); why != scribeTooLow {
		t.Errorf("a level 10 scribing the level 50 scroll: %q, want %q", why, scribeTooLow)
	}
}

// The crafts' ultra rare gems and modifiers are rolled though they stack, and any class may
// Need one (jibrish, 2027-01-01); the tiers below them, and any other stack, lie on the corpse
// for anyone.
func TestTopCraftGemsAreRolled(t *testing.T) {
	for _, boss := range []bool{false, true} {
		r := newRaidLootRig(t, 2)
		r.boss = boss
		r.p[1].Class, r.p[1].Race = 14, 9
		for _, it := range []struct {
			name, category string
			classes        int
		}{
			{"Black Sapphire", "top gems 60+", 32767},
			{"Heartsblood Alloy", "top modifiers 30", 0},
			{"Diamond", "gems", 32767},
			{"Malign Alloy", "modifiers", 32767},
			{"bone chips", "", 0},
		} {
			id := r.item(it.name, 50, -1, 0, 0, it.classes, 8)
			if _, err := r.f.db.Exec(`UPDATE npcitem SET stackleft = 1 WHERE patternid = ?`, id); err != nil {
				t.Fatal(err)
			}
			if it.category != "" {
				if _, err := r.f.db.Exec(`INSERT INTO lootpool (category, patternid) VALUES (?, ?)`, it.category, id); err != nil {
					t.Fatal(err)
				}
			}
		}
		r.kill(entity.LootNeedGreed)
		if free := strings.Join(r.freeNames(), ","); free != "Diamond,Malign Alloy,bone chips" {
			t.Errorf("boss %v: free %q, want all but the ultra rare", boss, free)
		}
		for _, n := range []string{"Black Sapphire", "Heartsblood Alloy"} {
			roll := r.rollOf(n)
			if roll == nil {
				t.Fatalf("boss %v: no roll on %s", boss, n)
			}
			for _, s := range roll.seats {
				if !s.mayNeed {
					t.Errorf("boss %v: class %d may not Need %s", boss, s.Class, n)
				}
			}
			r.dice = []int{90, 10} // the Need wins over a higher Greed
			r.f.h.RaidRollChoice(r.sess[0], roll.id, rollGreed)
			r.f.h.RaidRollChoice(r.sess[1], roll.id, rollNeed)
			if got := r.owns(1, n); got != 1 {
				t.Errorf("boss %v: the Need holds %d %s, want 1", boss, got, n)
			}
		}
	}
}
