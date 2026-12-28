package entity

import "testing"

// An NPC's own words that it is in the world and in a pair (npcsets.go,
// companion.go) are the maps', whatever becomes of the NPC: made a pair, copied,
// put again under its id, taken out, paired anew.
func TestAnNPCsOwnWordsAreTheMaps(t *testing.T) {
	w, owner, pet, other, _ := companionWorld(t)
	w.mu.Lock()
	defer w.mu.Unlock()
	hold := func(when string) {
		t.Helper()
		for id, n := range w.NPCs {
			if !w.inWorldLocked(n) {
				t.Errorf("%s: %d is not in the world by its own word", when, id)
			}
			if got, want := w.walkedByOwnerLocked(n), w.companionOf[id] != 0; got != want {
				t.Errorf("%s: %d is a pet its owner walks by its own word %v, by the map %v", when, id, got, want)
			}
			if got, want := n.ownsPets, len(w.companions[id]) > 0; got != want {
				t.Errorf("%s: %d owns pets by its own word %v, by the map %v", when, id, got, want)
			}
		}
	}
	w.linkCompanionsLocked()
	if w.companionOf[pet.ServerID] != owner.ServerID {
		t.Fatalf("no pair to test: %v", w.companionOf)
	}
	hold("paired")

	// a copy, whole, put under an id of its own is in no pair, and its original still is
	cp := *pet
	cp.ServerID = 9001
	w.putNPCLocked(&cp)
	if cp.petPaired || !pet.petPaired || !cp.inWorld {
		t.Errorf("a pet's copy: paired %v, in the world %v; the pet paired %v", cp.petPaired, cp.inWorld, pet.petPaired)
	}
	own := *owner
	own.ServerID = 9002
	w.putNPCLocked(&own)
	if own.ownsPets || !owner.ownsPets {
		t.Errorf("an owner's copy owns pets: %v; the owner %v", own.ownsPets, owner.ownsPets)
	}
	hold("copied")

	// the panel's remake: another NPC under the pet's id is the pet, and the old one nobody
	again := *pet
	again.petPaired = false
	w.putNPCLocked(&again)
	if !again.petPaired || !again.inWorld || pet.inWorld || w.inWorldLocked(pet) {
		t.Errorf("made again: paired %v, in the world %v; the old one in the world %v", again.petPaired, again.inWorld, pet.inWorld)
	}
	hold("made again")

	// gone, with no other owner beside the pet, and the pairs looked for again
	w.dropNPCLocked(&cp)
	w.dropNPCLocked(&own)
	w.dropNPCLocked(other)
	w.dropNPCLocked(owner)
	if owner.inWorld || w.inWorldLocked(owner) {
		t.Error("taken out, its owner is in the world")
	}
	w.companionOf = nil // as every change of the creatures' pets leaves it
	if w.walkedByOwnerLocked(&again) {
		t.Error("between two looks for the pairs somebody is walked by an owner")
	}
	w.linkCompanionsLocked()
	if again.petPaired {
		t.Error("its owner gone, the pet says it is in a pair")
	}
	hold("its owner gone")
	w.putNPCLocked(owner)
	w.companionOf = nil
	w.linkCompanionsLocked()
	if !again.petPaired || !owner.ownsPets {
		t.Errorf("its owner back: the pet paired %v, the owner's %v", again.petPaired, owner.ownsPets)
	}
	hold("its owner back")
}
