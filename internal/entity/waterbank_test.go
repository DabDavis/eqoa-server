package entity

import (
	"testing"
	"time"

	"github.com/eqoa/server/internal/database"
	"github.com/eqoa/server/internal/session"
)

// A creature on the dry bank and a player in the water beside it, within its
// reach (the owner, 2026-12-24: "mobs cannot damage him if hes in water ...
// Mobs should be able to hit always"): it stands and fights him, and its hits
// and harmful spells land, whatever it keeps to. His own across the edge are
// still refused.
func TestACreatureOnTheBankHitsWhatIsInTheWater(t *testing.T) {
	for _, keeps := range []string{keepsBySpawn, keepsToBoth} {
		w := beachWorld(t, true)
		w.SessionManager = session.NewManager()
		w.SetMoveRules(map[string]database.NPCMoveRule{"young caiman": {Roam: true, Water: keeps}})
		mob := addNPC(w, 100, "young caiman", 1998.5, 1000, creatureModel, 0)
		mob.Y, mob.SpawnY = beachFloor(1998.5), beachFloor(1998.5)
		p := w.Players[1]
		p.X, p.Y, p.HP, p.MaxHP = 2002, beachFloor(2002), 5000, 5000
		w.mu.Lock()
		if !w.playerInWaterLocked(p) || w.wetAtLocked(mob.World, mob.X, mob.Y, mob.Z) || !w.apartLocked(p, mob) {
			t.Fatal("the fixture: want the player in the water and the creature dry")
		}
		mob.CurrentEnemy = p.ServerID
		now := time.Now()
		for i := 0; i < 20; i++ {
			now = now.Add(100 * time.Millisecond)
			w.TickCount++
			if in, gaveUp := w.chaseLocked(mob, p.X, p.Y, p.Z, 0, 0, now); !in || gaveUp {
				t.Fatalf("keeps %q: in reach %v, gave up %v at (%.1f, %.1f)", keeps, in, gaveUp, mob.X, mob.Y)
			}
		}
		if w.wetAtLocked(mob.World, mob.X, mob.Y, mob.Z) {
			t.Fatalf("keeps %q: it walked into the water: the test proves nothing", keeps)
		}
		for i := 0; i < 50; i++ {
			w.npcAttackPlayer(mob, p.ServerID, now)
		}
		if p.HP == p.MaxHP {
			t.Errorf("keeps %q: fifty hits from the bank on a player in the water did nothing", keeps)
		}
		if !w.templateMayHitLocked(mob, p.ServerID) {
			t.Errorf("keeps %q: its harmful spell may not land on a player in the water", keeps)
		}
		if got := w.waterRefusalLocked(p, []EntityID{mob.ServerID}); got != castTargetOutWater {
			t.Errorf("keeps %q: his cast from the water: %q, want %q", keeps, got, castTargetOutWater)
		}
		w.mu.Unlock()
	}
}

// The same with a pet in the water: the hits of a creature on the bank land on it.
func TestACreatureOnTheBankHitsAPetInTheWater(t *testing.T) {
	r := newTagRig(t)
	r.w.SetEnv(eastSea{})
	r.w.mu.Lock()
	defer r.w.mu.Unlock()
	r.pet.X, r.pet.Y, r.pet.Z = 1007, 0, 1000
	r.npc.X, r.npc.Y, r.npc.Z, r.npc.World = 1003, 0, 1000, r.pet.World
	r.npc.SpawnX, r.npc.SpawnY, r.npc.SpawnZ = 1003, 0, 1000
	r.pet.HP, r.pet.MaxHP = 5000, 5000
	if !r.w.npcsApartLocked(r.pet, r.npc) {
		t.Fatal("the fixture: the pet in the sea and the creature on the shore are not apart")
	}
	for range 50 {
		r.w.npcMeleeOnPetLocked(r.npc, r.pet, 100, false, r.t0)
	}
	if r.pet.HP == r.pet.MaxHP {
		t.Error("fifty hits from the bank on a pet in the water did nothing")
	}
	if !r.w.templateMayHitLocked(r.npc, r.pet.ServerID) {
		t.Error("its harmful spell may not land on a pet in the water")
	}
}
