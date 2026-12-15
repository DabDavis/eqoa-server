package entity

import (
	"testing"
	"time"
)

// Live petition 6129: a squid on the sea's bed bit a swimmer far over it. Now it swims up to its enemy and
// is in reach only there, and goes back to its bed on its way home. The controls: an enemy that stays out
// of the water leaves it at its depth; one rooted on the bed never reaches.
func TestACreatureOfTheWaterFightsAtItsEnemysDepth(t *testing.T) {
	run := func(py float32, rooted bool, ticks int) (w *World, squid *NPC, tooFar, reached int) {
		w = beachWorld(t, true)
		squid = addNPC(w, 100, "squid", 2030, 1000, creatureModel, 0)
		squid.Y, squid.SpawnY = 40, 40
		now := time.Now()
		w.mu.Lock()
		defer w.mu.Unlock()
		if rooted {
			squid.portBound = true
		}
		for i := 0; i < ticks; i++ {
			now = now.Add(100 * time.Millisecond)
			in, _ := w.chaseLocked(squid, 2033, py, 1000, 0, 0, now)
			if in {
				reached++
				if dist3(squid.X, squid.Y, squid.Z, 2033, py, 1000) > npcReach(squid)+0.01 {
					tooFar++
				}
			}
		}
		return w, squid, tooFar, reached
	}
	w, squid, tooFar, reached := run(48, false, 40)
	if tooFar > 0 || reached == 0 || squid.Y < 44 {
		t.Errorf("an enemy 8 over it: in reach %d times, %d of them too far; it ended at y %.1f", reached, tooFar, squid.Y)
	}
	w.mu.Lock()
	now := time.Now()
	squid.CurrentEnemy = 0
	squid.chase.on, squid.chase.returning, squid.chase.last = false, true, now
	w.returning = append(w.returning, squid)
	for i := 0; i < 100 && squid.chase.returning; i++ {
		now = now.Add(100 * time.Millisecond)
		w.homeSystem(now)
	}
	if squid.Y != 40 || squid.diving || squid.chase.returning {
		t.Errorf("home: y %.1f, diving %v, returning %v, want its bed, 40", squid.Y, squid.diving, squid.chase.returning)
	}
	w.mu.Unlock()
	if _, squid, _, reached = run(48, true, 40); reached != 0 || squid.Y != 40 {
		t.Errorf("rooted on the bed: in reach %d times, y %.1f", reached, squid.Y)
	}
	if _, squid, _, _ = run(60, false, 10); squid.Y != 40 || squid.diving {
		t.Errorf("an enemy out of the water: it went to y %.1f (diving %v)", squid.Y, squid.diving)
	}
}
