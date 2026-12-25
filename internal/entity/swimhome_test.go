package entity

import (
	"testing"
	"time"
)

// dockGround is a lake bed at 40 with a deck at 51.5 over it west of x 1000,
// seaWater's surface (50) between them and running on under the deck: the ledge
// on the north side of Fayspires Pothlin Navellyan stands on.
type dockGround struct{}

func (dockGround) Floor(_ uint8, x, y, _ float32) (float32, bool) {
	if x <= 1000 && y+2 >= 51.5 {
		return 51.5, true
	}
	if y+2 >= 40 {
		return 40, true
	}
	return y, false
}

// A creature of the land that chased a swimmer off its deck swims home under
// it, and stands on it again once there: no longer swimming, no longer playing
// the water's treading (Slagbreath ticket 7009, 2026-12-25: "pothlin navellyan
// on the north side of fay is swimming on land"). The control: one whose fight
// began in the water treads it once home.
func TestACreatureHomeOnItsDeckNoLongerSwims(t *testing.T) {
	w := roamWorld(t)
	w.SetGround(dockGround{})
	w.SetEnv(seaWater{})
	npc := addNPC(w, 100, "pariah of Xrag", 995, 1000, creatureModel, 0)
	npc.Y, npc.SpawnY = 51.5, 51.5
	chaseOver(w, npc, 1008, 48.5, 1000, 60)
	if !npc.swimming || npc.X <= 1000 {
		t.Fatalf("the fixture: it did not swim after its enemy: at (%.1f, %.1f), swimming %v", npc.X, npc.Y, npc.swimming)
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	w.giveUpLocked(npc)
	now := time.Unix(1_800_000_100, 0)
	for i := 0; i < 300 && npc.chase.returning; i++ {
		now = now.Add(100 * time.Millisecond)
		w.TickCount++
		w.homeSystem(now)
	}
	if npc.chase.returning || npc.X != npc.SpawnX || npc.Z != npc.SpawnZ || npc.Y != 51.5 {
		t.Fatalf("not home: at (%.1f, %.1f, %.1f), returning %v", npc.X, npc.Y, npc.Z, npc.chase.returning)
	}
	if npc.swimming || npc.Loco != LocoStand {
		t.Errorf("home on the deck: swimming %v, animation %d; want standing (%d)", npc.swimming, npc.Loco, LocoStand)
	}

	npc.X, npc.Y, npc.swimming = 1008, 48.5, true
	npc.chase = chaseState{returning: true, fromX: 1008, fromY: 48.5, fromZ: 1000}
	w.atHomeLocked(npc)
	if !npc.swimming || npc.Loco != LocoTread || npc.Y != 48.5 {
		t.Errorf("home in the water: swimming %v, animation %d at height %.1f; want treading (%d) at 48.5", npc.swimming, npc.Loco, npc.Y, LocoTread)
	}
}

// A restart puts a swimmer back swimming only in water: one the old build left
// treading on its deck stands (ticket 7009).
func TestARestartStandsOneKeptSwimmingOnDryLand(t *testing.T) {
	for _, c := range []struct {
		y    float32
		swim bool
	}{{60, false}, {48.5, true}} {
		db := keepNPCDB(t)
		old := keepNPCProcess(t, db)
		npc := old.NPCs[keepWolf]
		moveNPC(old, npc, npc.SpawnX+5, c.y, npc.SpawnZ, 1)
		npc.swimming, npc.surface = true, 50
		kept := keepFile(t, old.KeepNPCs())
		w := keepNPCProcess(t, db)
		w.SetEnv(seaWater{})
		w.RestoreNPCs(kept)
		npc = w.NPCs[keepWolf]
		if npc.swimming != c.swim || (npc.Loco == LocoTread) != c.swim {
			t.Errorf("at height %v: swimming %v, animation %d; want swimming %v", c.y, npc.swimming, npc.Loco, c.swim)
		}
	}
}
