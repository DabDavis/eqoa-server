package entity

import (
	"testing"
	"time"
)

// A pet-pulled creature held where it cannot get at either of two enemies comes to one of them, however
// often the two take turns at the top of its hate list.
func TestAHeldPulledCreatureArrivesWhileItsEnemiesTakeTurns(t *testing.T) {
	withRoutes(true, func() {
		f := rampRig(t, 76, 84)
		n := f.below
		at := [2][3]float32{{n.X + 40, n.Y, n.Z}, {n.X - 40, n.Y, n.Z}}
		f.w.mu.Lock()
		defer f.w.mu.Unlock()
		for tick := 0; tick < 100; tick++ {
			now := f.at(time.Duration(tick) * 100 * time.Millisecond)
			turn := tick / 30 % 2 // the other one every three seconds
			n.chase.goal, n.chase.heldSince = EntityID(101+turn), now
			if f.w.pulledArrivesLocked(n, at[turn][0], at[turn][1], at[turn][2], now) {
				return
			}
		}
		t.Error("held for ten seconds and put at neither")
	})
}

// A stall timed against one goal is not the next one's: the pet searches for its way afresh.
func TestAPetsStallIsForgottenAtANewGoal(t *testing.T) {
	withRoutes(true, func() {
		f := rampRig(t, 76, 84)
		pet := f.ps.npc
		f.w.mu.Lock()
		defer f.w.mu.Unlock()
		pet.way = petWay{goal: f.other.ServerID}
		pet.fightStuck, pet.pullStuck = f.at(time.Second), pullStuck{goal: f.other.ServerID, put: true}
		f.w.movePetLocked(pet, f.below.ServerID, pet.X, pet.Z, f.below.X, f.below.Y, f.below.Z, 8, 0.1, f.at(2*time.Second), true)
		if !pet.fightStuck.IsZero() || pet.pullStuck.put {
			t.Errorf("stuck since %v, put %v: carried over to another goal", pet.fightStuck, pet.pullStuck.put)
		}
	})
}

// With no target no order stands, and the next fight's stall is timed from its own start.
func TestAPetWithNoTargetHoldsNoOrderAndNoStall(t *testing.T) {
	withRoutes(true, func() {
		f := rampRig(t, 76, 84)
		f.ps.target, f.ps.sent, f.ps.stance = 0, f.other.ServerID, petPassive
		f.ps.npc.fightStuck = f.at(time.Second)
		f.ps.last = f.at(2 * time.Second)
		f.w.mu.Lock()
		f.w.petSystem(f.at(2*time.Second + 100*time.Millisecond))
		f.w.mu.Unlock()
		if f.ps.sent != 0 || !f.ps.npc.fightStuck.IsZero() {
			t.Errorf("sent %d, stuck since %v: want neither", f.ps.sent, f.ps.npc.fightStuck)
		}
	})
}

// A helper a pet has already pulled keeps that mark when it joins a fight no pet is in.
func TestAPulledHelperKeepsItsMarkWhenItJoinsAnother(t *testing.T) {
	f := rampRig(t, 76, 84)
	add, by := f.below, f.other
	f.w.mu.Lock()
	defer f.w.mu.Unlock()
	add.petPulled, by.petPulled = true, false
	by.newHateList(1)
	by.Threats[f.p.ServerID] = 50
	f.w.joinAddLocked(add, by)
	if !add.petPulled {
		t.Error("the helper lost its mark")
	}
}
