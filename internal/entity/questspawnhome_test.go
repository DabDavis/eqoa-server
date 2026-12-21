package entity

import "testing"

// A quest's copy of a creature that was fighting, or walking home, when the
// copy was made takes none of that fight's movement: its fights begin where it
// stands (Heirloom petition 5033: three Jal Raeth Librarians spawned for The
// Dead Hills' Blight, copies of Envar's, set off for Envar's spot and could not
// be fought). The control: the original keeps its own way home.
func TestAQuestCopyKeepsNoneOfItsOriginalsChase(t *testing.T) {
	SetModelRadii(map[uint32]float32{humanBody: humanRadius})
	t.Cleanup(func() { SetModelRadii(nil) })
	f := newAggroFix(t, 10)
	f.p.Facing = 0
	orig := f.npc(2101, "Jal Raeth Librarian", 11, humanBody, 1300, 1300)
	orig.chase = chaseState{on: true, returning: true, fromX: 5160, fromY: 44, fromZ: 9360, evaded: true}

	id, _, ok := f.w.SpawnForQuestOf("jal raeth librarian", f.p, true, 0, 1)
	if !ok {
		t.Fatal("no copy")
	}
	c := f.w.NPCs[id]
	if c.chase.on || c.chase.returning || c.chase.evaded || c.chase.fromX != 0 || c.chase.fromZ != 0 {
		t.Errorf("the copy took its original's chase: %+v", c.chase)
	}
	if !f.attacks(c) {
		t.Error("the copy is not at the player")
	}
	if !orig.chase.returning || orig.chase.fromX != 5160 {
		t.Errorf("the original lost its own way home: %+v", orig.chase)
	}
}
