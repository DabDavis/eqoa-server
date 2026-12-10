package entity

import (
	"testing"
	"time"
)

// Heirloom petition 4347: a creature's pet's body (one of nothing) goes as a player's pet's does, and it
// comes back no sooner than it did when its body lay a lootable corpse's time.
func TestACreaturesPetsBodyGoesSoonItsRespawnUnchanged(t *testing.T) {
	world := 3 * time.Minute
	t0 := time.Date(2026, 12, 10, 1, 22, 11, 0, time.UTC)

	pet := &NPC{Dead: true, DeathTime: t0, masterPet: true}
	if got := pet.decayOf(world); got != petCorpseTime {
		t.Fatalf("pet's body lies %v, want %v", got, petCorpseTime)
	}
	pet.CorpseGone = pet.corpseEnds(world)
	if want := t0.Add(world); !pet.respawnFrom(world).Equal(want) {
		t.Fatalf("pet's respawn counts from %v, want %v (as before)", pet.respawnFrom(world), want)
	}

	plain := &NPC{Dead: true, DeathTime: t0}
	if got := plain.decayOf(world); got != world {
		t.Fatalf("a creature's corpse lies %v, want %v", got, world)
	}
	plain.CorpseGone = t0.Add(30 * time.Second) // emptied and closed
	if !plain.respawnFrom(world).Equal(plain.CorpseGone) {
		t.Fatalf("a looted corpse's respawn counts from %v, want its going %v", plain.respawnFrom(world), plain.CorpseGone)
	}

	held := &NPC{Dead: true, DeathTime: t0, masterPet: true, corpseHeld: t0.Add(5 * time.Minute)}
	held.CorpseGone = t0.Add(petCorpseTime)
	if want := t0.Add(5 * time.Minute); !held.respawnFrom(world).Equal(want) {
		t.Fatalf("a held pet's respawn counts from %v, want %v", held.respawnFrom(world), want)
	}

	dismissed := &NPC{Dead: true, DeathTime: t0, masterPet: true, withMaster: true}
	if got := dismissed.decayOf(world); got != petDismissedLies {
		t.Fatalf("a pet dead with its master lies %v, want %v", got, petDismissedLies)
	}
}
