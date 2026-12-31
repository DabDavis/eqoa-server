package entity

import (
	"testing"
	"time"
)

// An aggressive pet sent by one press of attack at a creature out of reach goes on to it when the swing
// lapses; once that creature has had a fight and it is over, the pet turns back as from any other.
func TestAPressedPetGoesOnUntilItsFightHasBegun(t *testing.T) {
	r := newPetRig(t)
	pet, _ := r.summon(t, fireElemental(), 0)
	ps := r.w.pets[r.p.ServerID]
	ps.stance = petAggressive
	e := r.enemy
	r.w.SpatialIndex.Update(e.ServerID, e.X, e.Z, pet.X+40, pet.Z)
	e.X, e.Z = pet.X+40, pet.Z
	choose := func() {
		r.w.mu.Lock()
		defer r.w.mu.Unlock()
		r.w.petChooseTargetLocked(ps, r.at(time.Second))
	}
	r.p.AttackTarget = e.ServerID
	choose()
	if ps.target != e.ServerID {
		t.Fatalf("the press sent nothing: target %d", ps.target)
	}
	r.p.AttackTarget = 0 // the one swing is over
	choose()
	if ps.target != e.ServerID {
		t.Fatal("turned back before there was any fight")
	}
	e.CurrentEnemy = r.p.ServerID
	choose()
	e.CurrentEnemy = 0
	choose()
	if ps.target != 0 {
		t.Errorf("still at %d, its fight over", ps.target)
	}
}

// A pulled creature whose turns lapsed (a low-health run, a way home) waits afresh before it is put at
// its enemy.
func TestAPulledCreaturesWaitStartsAfreshAfterALapse(t *testing.T) {
	withRoutes(true, func() {
		f := rampRig(t, 76, 84)
		n := f.below
		x, y, z := n.X+40, n.Y, n.Z
		f.w.mu.Lock()
		defer f.w.mu.Unlock()
		turn := func(at time.Duration) bool {
			n.chase.goal, n.chase.heldSince = 101, f.at(at)
			return f.w.pulledArrivesLocked(n, x, y, z, f.at(at))
		}
		turn(0)
		if turn(8 * time.Second) {
			t.Error("put at its enemy on the first turn after a lapse")
		}
	})
}

// A merc's pet is leashed to its merc, so its way is measured from the merc and not the hirer.
func TestAMercsPetsWayIsMeasuredFromItsMerc(t *testing.T) {
	w := NewWorld()
	w.Players[77] = &Player{}
	npc := &NPC{Owner: 77, mercPet: &mercState{body: &Player{X: 500, Z: 500}}}
	if w.routeLosesPetLocked(npc, []routePoint{{x: 500, z: 510}}) {
		t.Error("a way beside its merc is taken for lost")
	}
}
