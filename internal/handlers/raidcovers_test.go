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
