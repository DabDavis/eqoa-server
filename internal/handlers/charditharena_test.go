package handlers

import (
	"math"
	"path/filepath"
	"testing"

	"github.com/eqoa/server/internal/database"
	"github.com/eqoa/server/internal/entity"
	"github.com/eqoa/server/internal/worlds"
)

// Chardith's Ritual Arena (Live petition 6017, work board #3077): Lord Chardith's ritual room as world 21, a hidden
// dungeon of the Test Heroic Raids board, its rows written by tools/chardith_arena_20261210.py.

// The recipe: the ritual room's cell, entered from the test board only, Chardith's spot and the entrance in its box,
// the entrance out of his notice.
func TestChardithArenaRecipe(t *testing.T) {
	r, err := worlds.ReadRecipe(filepath.Join("..", "..", "tools", "worlds", "chardith.json"))
	if err != nil {
		t.Fatal(err)
	}
	if r.World != 21 || len(r.Zones) != 1 || r.Zones[0].From != "TUNARIA.ESF" || r.Zones[0].Zone != 146 {
		t.Fatalf("the arena's source cell: world %d zones %+v", r.World, r.Zones)
	}
	defs, err := ReadDungeons(worlds.Built{Recipe: r})
	if err != nil || len(defs) != 1 {
		t.Fatalf("the arena's dungeon: %v %+v", err, defs)
	}
	d := defs[0]
	if d.Key != "chardith" || d.World != 21 || d.Via != entity.HeroicRaidTestBoardName || !d.Hidden() ||
		d.Encounter != "" || len(d.Spawned) != 0 {
		t.Fatalf("the arena's dungeon: %+v", d)
	}
	in := func(x, z float32) bool {
		for _, b := range d.Boxes {
			if x >= b.X0 && x <= b.X1 && z >= b.Z0 && z <= b.Z1 {
				return true
			}
		}
		return false
	}
	const cx, cz = 19507.9, 27393.6 // row 114277, the open world's Lord Chardith
	if !in(cx, cz) || !in(d.Entrance.X, d.Entrance.Z) || !in(19501, 27478) {
		t.Fatalf("Chardith, the entrance or the warden outside the box %+v", d.Boxes)
	}
	if far := math.Hypot(float64(d.Entrance.X-cx), float64(d.Entrance.Z-cz)); far < 3*float64(entity.DefaultAggroRadius) {
		t.Errorf("the entrance is %.0f from Chardith: inside his notice on arrival", far)
	}
}

// The arena's copy is his echo, under its own name: every Chardith quest's loot step takes a "Lord Chardith" anywhere,
// so a copy of that name would credit the quest (and drop the bone of Chardith) in every test.
func TestChardithArenaEchoCreditsNoQuest(t *testing.T) {
	for _, q := range []int{100911, 100926, 100950} {
		st := &database.QuestStep{Quest: q, Step: 9, Kind: database.StepLoot, Target: "Lord Chardith", Radius: 15}
		if !stepKill(st, entity.KillCredit{NPCName: "Lord Chardith", World: 21, X: 19507.9, Z: 27393.6}) {
			t.Fatalf("quest %d: a Lord Chardith in world 21 does not count (the echo's name is then needless)", q)
		}
		if stepKill(st, entity.KillCredit{NPCName: "Echo of Lord Chardith", World: 21, X: 19507.9, Z: 27393.6}) {
			t.Errorf("quest %d: the arena's echo counts on step 9", q)
		}
	}
}
