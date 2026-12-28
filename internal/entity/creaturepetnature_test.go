package entity

import (
	"testing"
	"time"
)

// A creature's own pet attacks on sight whom its owner does, and leaves alone whom its owner leaves alone (Live
// petition 7960: a bear a level 20 quest has its callers talk to had a spirit, which killed them).
func TestACreaturesPetLeavesAloneWhomItsOwnerDoes(t *testing.T) {
	for _, c := range []struct {
		name            string
		owner, dead     bool
		attacks, faceHo bool
	}{
		{name: "the owner attacks on sight", owner: true, attacks: true, faceHo: true},
		{name: "the owner leaves people alone"},
		{name: "a dead owner's, by its own nature", dead: true, attacks: true, faceHo: true},
	} {
		f := newAggroFix(t, 20)
		owner := f.npc(2001, "Honey Bear", 45, bearBody, 1006, 1000)
		pet := f.npc(2002, "Vigilant Spirit", 40, bearBody, 1003, 1000)
		pet.petOf = owner.ServerID
		pet.Temporary, pet.CopyOf = true, 113493 // a copy of its template row, as every creature's pet
		f.w.SetAggroRules(map[string]AggroRule{"honey bear": {Aggressive: c.owner}, "vigilant spirit": {Aggressive: true}})
		owner.Dead = c.dead
		f.w.mu.Lock()
		if f.w.natureKnownLocked(pet) {
			t.Errorf("%s: the pet's nature is taken as known before anyone has asked", c.name)
		}
		f.w.hostileLocked(pet)
		if known := f.w.natureKnownLocked(pet); known != c.dead {
			t.Errorf("%s: with its own nature kept alone it is known %v, want %v: a worker would write its owner's", c.name, known, c.dead)
		}
		f.w.mu.Unlock()
		if got := f.w.TargetFace(f.p, pet) == FaceHostile; got != c.faceHo {
			t.Errorf("%s: the pet's red face is %v, want %v", c.name, got, c.faceHo)
		}
		f.look()
		if got := pet.CurrentEnemy == f.p.ServerID; got != c.attacks {
			t.Errorf("%s: the pet attacks %v, want %v", c.name, got, c.attacks)
		}
	}
}

// Its owner struck, a quiet owner's pet fights beside it as before.
func TestAQuietOwnersPetJoinsItsFight(t *testing.T) {
	w, owner, _, _ := creaturePetsWorld(t)
	w.SetAggroRules(map[string]AggroRule{"freezeblood mystic": {}, "kindred spirit": {Aggressive: true}})
	now := time.Now()
	w.sweepCreaturePets(now)
	pets := w.creaturePetsOf(owner)
	if len(pets) != 1 {
		t.Fatalf("the mystic's pets: %d, want 1", len(pets))
	}
	p := &Player{ServerID: 9001, Name: "Striker", Level: 24, HP: 500, MaxHP: 500, X: 101, Y: 5, Z: 100}
	w.mu.Lock()
	defer w.mu.Unlock()
	w.Players[p.ServerID] = p
	if w.threatensLocked(pets[0], p) {
		t.Fatal("the pet of a mystic that leaves people alone attacks on sight")
	}
	w.linkCompanionsLocked()
	w.addThreatLocked(owner, p.ServerID, 50)
	w.companionJoinLocked(owner, p.ServerID)
	if pets[0].CurrentEnemy != p.ServerID {
		t.Errorf("its owner struck, the pet fights %d, want the striker", pets[0].CurrentEnemy)
	}
}
