package handlers

import (
	"math"
	"math/rand"
	"testing"

	"github.com/eqoa/server/internal/database"
	"github.com/eqoa/server/internal/protocol"
)

// Over many kills, 100,75,20 gives one item 20% of kills (the second and
// third both miss: 0.25 x 0.8), two 65% and three 15% (0.75 x 0.2), on
// seeded dice; every kill gives at least one.
func TestChances100_75_20ShareOfKills(t *testing.T) {
	item := database.CharInventoryEntry{Pattern: database.ItemPatternRecord{PatternID: 1}}
	roll := database.LootRoll{Chances: []float64{100, 75, 20}, Choices: []database.LootChoice{{Item: item, Weight: 1}}}
	r := rand.New(rand.NewSource(20261207))
	const kills = 200000
	var by [4]int
	for range kills {
		n := len(rollLoot([]database.LootRoll{roll}, r.Intn))
		if n < 1 || n > 3 {
			t.Fatalf("a kill gave %d items", n)
		}
		by[n]++
	}
	for n, want := range map[int]float64{1: 0.20, 2: 0.65, 3: 0.15} {
		if got := float64(by[n]) / kills; math.Abs(got-want) > 0.005 {
			t.Errorf("%d items: %.4f of kills, want %.2f", n, got, want)
		}
	}
}

// A loot binding's chances (npcloot.chances, "100,75,20"): a roll each, in
// turn, at its own chance, in place of rolls rolls at chance.

// setChances sets the chances of name's binding to table plains.
func setChances(t *testing.T, f *corpseFixture, name, chances string) {
	t.Helper()
	if _, err := f.db.Exec(`UPDATE npcloot SET chances = ? WHERE npc_name = ? AND tablename = 'plains'`, chances, name); err != nil {
		t.Fatal(err)
	}
}

// A binding reads its chances back, a roll each; one without reads as
// before. One whose chances the server cannot read is left out, and the
// creature's other bindings still come.
func TestNPCLootRollsReadsChances(t *testing.T) {
	f := newCorpseFixture(t, 0)
	bindLoot(t, f, "beetle", 0, 9) // chance and rolls the chances replace
	setChances(t, f, "beetle", " 100, 75 ,20 ")
	rolls, err := f.inv.NPCLootRolls("beetle", 15)
	if err != nil {
		t.Fatal(err)
	}
	if len(rolls) != 1 || rolls[0].RollCount() != 3 || rolls[0].RollChance(0) != 100 || rolls[0].RollChance(1) != 75 ||
		rolls[0].RollChance(2) != 20 || len(rolls[0].Choices) != 2 {
		t.Fatalf("with chances: %+v", rolls)
	}

	// the control: a binding without chances rolls rolls times at chance
	bindLoot(t, f, "wasp", 40, 2)
	if rolls, _ := f.inv.NPCLootRolls("wasp", 15); len(rolls) != 1 || rolls[0].RollCount() != 2 ||
		rolls[0].RollChance(0) != 40 || rolls[0].RollChance(1) != 40 || rolls[0].Chances != nil {
		t.Fatalf("without chances: %+v", rolls)
	}

	// an unreadable list leaves that binding out, not the creature's others
	if _, err := f.db.Exec(`INSERT INTO npcloot (npc_name, tablename, chance, rolls) VALUES ('beetle', 'gems', 100, 1)`); err != nil {
		t.Fatal(err)
	}
	for _, bad := range []string{"100,150", "100,-1", "100,x", "100,,20", "NaN"} {
		setChances(t, f, "beetle", bad)
		rolls, err := f.inv.NPCLootRolls("beetle", 15)
		if err != nil || len(rolls) != 1 || rolls[0].Table != "gems" {
			t.Errorf("chances %q: %+v (%v), want plains left out and gems kept", bad, rolls, err)
		}
	}
}

// Each roll lands below its own chance and takes an item by weight; a roll at
// or above its chance takes nothing. The dice are those of rolls at chance:
// one die a roll, and a pick only for one that lands.
func TestRollLootAtEachRollsOwnChance(t *testing.T) {
	sword := database.CharInventoryEntry{Pattern: database.ItemPatternRecord{PatternID: 1}}
	bait := database.CharInventoryEntry{Pattern: database.ItemPatternRecord{PatternID: 2}}
	roll := database.LootRoll{Table: "boss", Chance: 0, Rolls: 9, Chances: []float64{100, 75, 20},
		Choices: []database.LootChoice{{Item: sword, Weight: 3}, {Item: bait, Weight: 1}}}
	for _, c := range []struct {
		name string
		dice []int
		want []int // patternids
	}{
		// 99 lands at 100 (the sword), 75 misses at 75, 19 lands at 20 (the bait)
		{"first and third", []int{99, 0, 75, 19, 3}, []int{1, 2}},
		// 74 lands at 75, 20 misses at 20
		{"first and second", []int{0, 3, 74, 1, 20}, []int{2, 1}},
		{"all three", []int{50, 0, 0, 0, 0, 0}, []int{1, 1, 1}},
		{"the sure one alone", []int{99, 2, 99, 99}, []int{1}},
	} {
		dice := append([]int(nil), c.dice...)
		intn := func(n int) int {
			v := dice[0]
			dice = dice[1:]
			if v >= n {
				t.Fatalf("%s: die %d for intn(%d)", c.name, v, n)
			}
			return v
		}
		got := rollLoot([]database.LootRoll{roll}, intn)
		ids := []int{}
		for _, it := range got {
			ids = append(ids, int(it.Pattern.PatternID))
		}
		if len(ids) != len(c.want) || len(dice) != 0 {
			t.Errorf("%s: got %v, want %v; dice left %v", c.name, ids, c.want, dice)
			continue
		}
		for i := range ids {
			if ids[i] != c.want[i] {
				t.Errorf("%s: got %v, want %v", c.name, ids, c.want)
				break
			}
		}
	}
	// a chance of 0 never lands, whatever the die
	zero := database.LootRoll{Chances: []float64{0, 0}, Choices: roll.Choices}
	if got := rollLoot([]database.LootRoll{zero}, func(int) int { return 0 }); len(got) != 0 {
		t.Errorf("chances 0,0 gave %+v", got)
	}
}

// A corpse holds its npcitem row and what its binding's chances rolled:
// 100,75,20 with the second roll missing gives two items. The negative
// control: the binding without chances rolls its 9 rolls at chance 0 and
// gives nothing, the npcitem row alone.
func TestACorpseRollsItsBindingsChances(t *testing.T) {
	f := newCorpseFixture(t, 1)
	f.npc.Level = 12
	bindLoot(t, f, "beetle", 0, 9)
	setChances(t, f, "beetle", "100,75,20")
	dice := []int{99, 0, 75, 19, 3}
	f.h.lootIntn = func(n int) int {
		if len(dice) == 0 {
			t.Fatalf("a die past the chances' (intn(%d))", n)
		}
		v := dice[0]
		dice = dice[1:]
		return v
	}
	f.h.OpenCorpse(f.sess, f.npc)
	got := f.sent()
	mustOps(t, got, protocol.OpcodePlayerTunar, protocol.OpcodeClientMessage, protocol.OpcodeLoot)
	if n := lootCount(t, got[2]); n != 3 || len(dice) != 0 {
		t.Fatalf("%d records (dice left %v), want the npcitem row, the sure roll's and the third's", n, dice)
	}

	g := newCorpseFixture(t, 1)
	g.npc.Level = 12
	bindLoot(t, g, "beetle", 0, 9)
	g.h.lootIntn = func(n int) int { return 0 }
	g.h.OpenCorpse(g.sess, g.npc)
	got = g.sent()
	if n := lootCount(t, got[len(got)-1]); n != 1 {
		t.Fatalf("chance 0 without chances: %d records, want the npcitem row alone", n)
	}
}

// The loot chart's chance a kill of a table with chances: an item is missed
// only when every roll misses it, 1 - the product of (1 - chance x its
// share). A table whose chances are all 0 shows nothing.
func TestTableChartWithChances(t *testing.T) {
	sword := database.CharInventoryEntry{Pattern: database.ItemPatternRecord{PatternID: 1, ItemName: "sword"}}
	bait := database.CharInventoryEntry{Pattern: database.ItemPatternRecord{PatternID: 2, ItemName: "bait"}}
	choices := []database.LootChoice{{Item: sword, Weight: 3}, {Item: bait, Weight: 1}}
	rows := tableChart([]database.LootRoll{{Chance: 0, Rolls: 9, Chances: []float64{100, 75, 20}, Choices: choices}}, lootFromTable)
	want := map[int]float64{
		1: 1 - (1-1*0.75)*(1-0.75*0.75)*(1-0.2*0.75),
		2: 1 - (1-1*0.25)*(1-0.75*0.25)*(1-0.2*0.25),
	}
	if len(rows) != 2 {
		t.Fatalf("rows %+v", rows)
	}
	for _, r := range rows {
		if math.Abs(r.Chance-want[r.Pattern]) > 1e-12 {
			t.Errorf("%s: %v, want %v", r.Text, r.Chance, want[r.Pattern])
		}
	}
	// the control: the same table at 50% x 2 reads as before
	if rows := tableChart([]database.LootRoll{{Chance: 50, Rolls: 2, Choices: choices}}, lootFromTable); len(rows) != 2 ||
		math.Abs(rows[0].Chance-(1-math.Pow(1-0.5*0.75, 2))) > 1e-12 {
		t.Errorf("50%% x 2: %+v", rows)
	}
	if rows := tableChart([]database.LootRoll{{Chance: 100, Rolls: 1, Chances: []float64{0, 0}, Choices: choices}}, lootFromTable); len(rows) != 0 {
		t.Errorf("chances 0,0: %+v", rows)
	}
}
