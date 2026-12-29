package handlers

import (
	"testing"

	"github.com/eqoa/server/internal/database"
	"github.com/eqoa/server/internal/entity"
)

// setAnyLevel sets npcloot.anylevel on name's binding to table plains.
func setAnyLevel(t *testing.T, f *corpseFixture, name string, v int) {
	t.Helper()
	if _, err := f.db.Exec(`UPDATE npcloot SET anylevel = ? WHERE npc_name = ? AND tablename = 'plains'`, v, name); err != nil {
		t.Fatal(err)
	}
}

// A level 12 creature's table holds a level 45 sword, past its reach (12 +
// lootLevelReach). Bound with anylevel its corpse can hold the sword and its
// loot chart lists it, for that creature only: another bound to the same table
// without it, and the creature's own items, are judged as before.
func TestAnyLevelTableDropsEquipmentPastTheReach(t *testing.T) {
	f := newCorpseFixture(t, 1) // an npcitem row: the same sword
	if _, err := f.db.Exec(`UPDATE itempattern SET levelreq = 45 WHERE patternid = ?`, f.sword); err != nil {
		t.Fatal(err)
	}
	bindLoot(t, f, "beetle", 100, 1)
	if _, err := f.db.Exec(`INSERT INTO npcloot (npc_name, tablename, chance, rolls) VALUES ('wasp', 'plains', 100, 1)`); err != nil {
		t.Fatal(err)
	}
	f.h.lootIntn = func(int) int { return 0 } // lands, and takes the table's first choice left

	// swords is how many the corpse holds, and how many rows of the chart name it
	swords := func(name string) (corpse, chart int) {
		npc := &entity.NPC{ServerID: 5001, Name: name, NPCID: corpseNPCID, Level: 12, HP: 90, MaxHP: 90}
		items, _ := f.h.rollSpawn(npc, npc.Level, false)
		for _, it := range items {
			if it.Pattern.PatternID == f.sword {
				corpse++
			}
		}
		_, rows := f.h.lootChart(npc)
		for _, r := range rows {
			if r.Pattern == f.sword {
				chart++
			}
		}
		return corpse, chart
	}
	for _, c := range []struct {
		name     string
		anyLevel int
		want     int
	}{
		{"beetle", 0, 0},
		{"beetle", 1, 1}, // the table's; the npcitem sword stays out
		{"beetle", 2, 1}, // any number but 0
		{"beetle", 0, 0}, // and off again, at once
	} {
		setAnyLevel(t, f, "beetle", c.anyLevel)
		if corpse, chart := swords(c.name); corpse != c.want || chart != c.want {
			t.Errorf("%s, anylevel %d: %d on the corpse and %d in the chart, want %d", c.name, c.anyLevel, corpse, chart, c.want)
		}
	}
	setAnyLevel(t, f, "beetle", 1)
	if corpse, chart := swords("wasp"); corpse != 0 || chart != 0 {
		t.Errorf("wasp, bound without anylevel: %d on the corpse and %d in the chart, want none", corpse, chart)
	}
}

// anylevel lifts the equipment's reach only: a class's spell scroll far below
// its creature is still left out.
func TestAnyLevelTableStillJudgesScrolls(t *testing.T) {
	scroll := func(level int) database.LootChoice {
		return database.LootChoice{Weight: 1, Item: database.CharInventoryEntry{Pattern: database.ItemPatternRecord{
			ItemIcon: scrollIcon, EquipSlot: -1, LevelReq: level, ClassUse: 1 << 6}}}
	}
	robe := database.LootChoice{Weight: 1, Item: database.CharInventoryEntry{Pattern: database.ItemPatternRecord{EquipSlot: 2, LevelReq: 60}}}
	cs := []database.LootChoice{scroll(13), scroll(30), robe}
	kept, cut := fitTable(database.LootRoll{AnyLevel: true}, cs, 28)
	if cut != 1 || len(kept) != 2 || kept[0].Item.Pattern.LevelReq != 30 || kept[1].Item.Pattern.LevelReq != 60 {
		// 13 is more than lootScrollReach below 28
		t.Errorf("kept %+v, cut %d, want the level 30 scroll and the robe", kept, cut)
	}
	if kept, cut := fitTable(database.LootRoll{}, cs, 28); cut != 2 || len(kept) != 1 {
		t.Errorf("without anylevel kept %+v, cut %d, want the level 30 scroll alone", kept, cut)
	}
}
