package entity

import (
	"testing"

	"github.com/eqoa/server/internal/database"
)

// What the tables say of an NPC's walk is kept on it (movement.go's
// moveKindLocked): each set of a table, and another row, name or body on the
// NPC itself, is read at the next turn.
func TestAnNPCsKeptWalkFollowsTheTables(t *testing.T) {
	defer func(v bool) { moveKindCheck = v }(moveKindCheck)
	moveKindCheck = false // held here
	w := NewWorld()
	rat := addNPC(w, 101, "a large rat", 0, 0, creatureModel, 0)
	guard := addNPC(w, 102, "Guard Bob", 5, 0, humanModel, 0)
	orc := addNPC(w, 103, "an orc", 10, 0, creatureModel, 0)
	all := []*NPC{rat, guard, orc}
	check := func(when string, wander ...*NPC) {
		t.Helper()
		w.mu.Lock()
		defer w.mu.Unlock()
		for _, n := range all {
			want := false
			for _, x := range wander {
				want = want || x == n
			}
			if afresh, _, _ := w.movementLocked(n); afresh != want {
				t.Fatalf("%s: %s wanders %v by the tables, the test wants %v", when, n.Name, afresh, want)
			}
			if got := w.roamsLocked(n); got != want {
				t.Errorf("%s: %s kept as wandering %v, want %v", when, n.Name, got, want)
			}
			if got, want := w.moveKindLocked(n).speed, w.walkSpeedLocked(n); got != want {
				t.Errorf("%s: %s kept at a speed of %v, want %v", when, n.Name, got, want)
			}
		}
	}
	check("no table", rat)
	w.SetPlayerModels(map[uint32]bool{creatureModel: true})
	check("the creatures' body a player's")
	w.SetPlayerModels(map[uint32]bool{humanModel: true})
	check("the players' bodies", rat)
	w.SetMoveRules(map[string]database.NPCMoveRule{"an orc": {Roam: true, Speed: 3}, "guard bob": {ByKind: true, Speed: 4}})
	check("the names' rules", rat, orc)
	w.SetMoveRules(map[string]database.NPCMoveRule{"an orc": {Speed: 2}})
	check("the names' rules again", rat)
	w.SetRowWander(map[EntityID]float32{102: 20, 101: -1})
	check("the rows' own", guard)
	w.SetRowWander(nil)
	check("the rows' own taken away", rat)
	w.SetUndeadTags(map[string]bool{"a large rat": true})
	check("an undead rat")
	w.SetUndeadTags(nil)
	check("a living one", rat)
	orc.Name = "a brown bear"
	check("another name", rat, orc)
	rat.ModelID = humanModel
	check("another body", orc)
	rat.ModelID = creatureModel
	w.SetRowWander(map[EntityID]float32{104: -1})
	check("another's row", rat, orc)
	delete(w.NPCs, rat.ServerID)
	rat.ServerID = 104
	w.NPCs[104] = rat
	check("its row", orc)
	rat.Dead, orc.CurrentEnemy = true, 1
	check("a death and a fight", orc)
}
