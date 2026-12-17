package entity

import (
	"testing"
	"time"

	"github.com/eqoa/server/internal/session"
)

// charmedCompanion is a mystic whose Kindred Spirit a player holds charmed.
func charmedCompanion(t *testing.T) (w *World, owner, pet *NPC, ps *petState, now time.Time) {
	t.Helper()
	w, owner, _, _ = creaturePetsWorld(t)
	w.SessionManager = session.NewManager()
	now = time.Now()
	w.sweepCreaturePets(now)
	pet = w.creaturePetsOf(owner)[0]
	p := &Player{ServerID: 1001, Name: "Charmer", Level: 30, HP: 900, MaxHP: 900, X: pet.X, Y: pet.Y, Z: pet.Z}
	w.mu.Lock()
	defer w.mu.Unlock()
	w.Players[p.ServerID] = p
	w.SpatialIndex.Insert(p.ServerID, p.X, p.Z)
	w.holdCharmLocked(p, nil, pet, &charmHold{npcType: pet.NPCType, faction: pet.Faction, world: pet.World}, now)
	ps = w.pets[p.ServerID]
	if ps == nil || ps.npc != pet || pet.Charm == nil {
		t.Fatal("the spirit is not charmed")
	}
	return w, owner, pet, ps, now
}

func (w *World) hasNPC(n *NPC) bool {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.NPCs[n.ServerID] == n
}

// Live petition 6174: the owner's respawn, out of view while its loot is
// rolled, took the spirit its charmer held out of the world.
func TestACharmedCompanionStaysThroughItsOwnersRespawn(t *testing.T) {
	w, owner, pet, ps, now := charmedCompanion(t)
	w.mu.Lock()
	w.spawnLoot.on = true
	owner.Dead, owner.DeathTime = true, now
	owner.HiddenUntil = now.Add(time.Minute) // as askSpawnLootLocked holds it
	w.respawnNPCLocked(owner)
	w.mu.Unlock()
	if !w.hasNPC(pet) {
		t.Fatal("the owner's respawn took its charmed spirit out of the world")
	}
	w.sweepCreaturePets(now.Add(2 * time.Second))
	if !w.hasNPC(pet) {
		t.Fatal("the sweep took the charmed spirit of an owner out of view")
	}
	w.mu.Lock()
	owner.HiddenUntil = time.Time{}
	w.mu.Unlock()
	w.sweepCreaturePets(now.Add(4 * time.Second))
	if pets := w.creaturePetsOf(owner); len(pets) != 1 || pets[0] != pet {
		t.Errorf("the owner back in view has %d spirits, want the charmed one alone", len(pets))
	}
	// the control: let go, with its owner out of view, it goes as any does
	w.mu.Lock()
	w.releaseCharmLocked(ps, nil, "", false)
	owner.HiddenUntil = now.Add(time.Hour)
	w.mu.Unlock()
	w.sweepCreaturePets(now.Add(6 * time.Second))
	if w.hasNPC(pet) {
		t.Error("the freed spirit of an owner out of view stays")
	}
}

func TestACharmedCompanionOutlivesItsOwnerUntilFreed(t *testing.T) {
	w, owner, pet, ps, now := charmedCompanion(t)
	w.mu.Lock()
	w.removeNPCLocked(owner)
	w.mu.Unlock()
	w.sweepCreaturePets(now.Add(2 * time.Second))
	if !w.hasNPC(pet) {
		t.Fatal("the owner gone took its charmed spirit with it")
	}
	w.mu.Lock()
	w.releaseCharmLocked(ps, nil, "", false)
	w.mu.Unlock()
	w.sweepCreaturePets(now.Add(4 * time.Second))
	if w.hasNPC(pet) {
		t.Error("the freed spirit of an owner gone stays")
	}
	if len(w.cpets.owners) != 0 {
		t.Errorf("%d owners still kept", len(w.cpets.owners))
	}
}

// A pet whose creature left the world some other way is forgotten, not fought
// on with unseen.
func TestAPetTakenOutOfTheWorldIsForgotten(t *testing.T) {
	w, _, pet, ps, now := charmedCompanion(t)
	w.mu.Lock()
	defer w.mu.Unlock()
	w.petSystem(now)
	if w.pets[ps.owner.ServerID] != ps {
		t.Fatal("the control: a pet in the world is forgotten")
	}
	w.removeNPCLocked(pet)
	w.petSystem(now.Add(50 * time.Millisecond))
	if w.pets[ps.owner.ServerID] != nil {
		t.Error("a pet out of the world is still its owner's")
	}
}
