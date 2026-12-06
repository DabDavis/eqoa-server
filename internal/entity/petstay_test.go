package entity

import (
	"testing"
	"time"
)

// Live petition 5865 (jibrish, 2026-12-06): a pet in a fight stays in it when its owner
// walks past the send range (petLeash, from the target), and lets go only once its owner
// is past the pet break distance (petLost, from the pet).
func TestPetKeepsItsFightUntilTheBreakDistance(t *testing.T) {
	r := newPetRig(t)
	r.summon(t, fireElemental(), 0)
	r.w.mu.Lock()
	defer r.w.mu.Unlock()
	ps := r.w.pets[r.p.ServerID]
	pet := ps.npc
	pet.X, pet.Z = r.enemy.X+2, r.enemy.Z
	ps.target = r.enemy.ServerID

	// the owner past the send range from the target, well within the break distance of the pet
	r.p.X, r.p.Z = r.enemy.X+petLeash+10, r.enemy.Z
	r.w.petChooseTargetLocked(ps, r.at(time.Second))
	if ps.target != r.enemy.ServerID {
		t.Fatal("the pet let its fight go at the send range")
	}
	// the owner past the break distance from the pet: let go
	r.p.X = pet.X + petLost + 5
	r.w.petChooseTargetLocked(ps, r.at(2*time.Second))
	if ps.target == r.enemy.ServerID {
		t.Fatal("the pet kept its fight past the break distance")
	}
}
