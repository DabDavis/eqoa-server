package entity

import "testing"

// A trigger's untouchable spawn (MarkSpawn) carries the NPC bit, so it attacks
// no one, even when the creature it copies had already been judged hostile by
// nature. The copy took the original's remembered nature with the rest of its
// fields, and the NPC bit set after it did not count, so the Khal Viceroy a
// raid hails attacked the raid on sight and could not be hurt back.
func TestUntouchableCopyAttacksNoOneWhateverItsOriginalWasJudged(t *testing.T) {
	f := newAggroFix(t, 60)
	orig := f.npc(9001, "Khal Viceroy", 63, bearBody, 1200, 1200) // far from the player
	if got := f.face(orig); got != FaceHostile {
		t.Fatalf("the original's face = %d, want the hostile face (its nature judged and remembered)", got)
	}

	id, _, ok := f.w.SpawnNPCCopy("Khal Viceroy", 1010, 10, 1000, 0, 0)
	if !ok {
		t.Fatal("no copy spawned")
	}
	f.w.MarkSpawn(id, true, false)
	c := f.w.NPCs[id]

	f.look()
	if f.attacks(c) {
		t.Fatal("the untouchable copy attacked a player on sight")
	}
	if got := f.face(c); got == FaceHostile {
		t.Fatalf("the untouchable copy shows the hostile face (%d)", got)
	}

	// an ordinary copy of the same creature still attacks on sight
	id2, _, _ := f.w.SpawnNPCCopy("Khal Viceroy", 1000, 10, 1010, 0, 0)
	c2 := f.w.NPCs[id2]
	f.look()
	if !f.attacks(c2) {
		t.Fatal("an ordinary copy of a hostile creature did not attack on sight")
	}
}
