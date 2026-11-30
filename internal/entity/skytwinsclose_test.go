package entity

import (
	"strings"
	"testing"
	"time"
)

// A visiting GM is no raider: on no pull's roster, and once the raiders are
// dead it doesn't keep the twins from resetting.
func TestSkyTwinsVisitingGMHoldsNoReset(t *testing.T) {
	r := newSkyTwins(t, 2)
	in := enterSkyTwins(t, r, 0)
	w, f, raider, gm := r.w, in.skyTwins, r.ps[0], r.ps[1]
	gm.GM = true
	if line, ok := w.VisitInstanceOf(gm.ServerID, raider.ServerID); !ok || !strings.HasPrefix(line, "You are visiting") {
		t.Fatalf("the GM's visit: %q, %v", line, ok)
	}
	w.mu.Lock()
	w.SpatialIndex.Update(gm.ServerID, gm.X, gm.Z, raider.X, raider.Z)
	gm.World, gm.X, gm.Y, gm.Z = raider.World, raider.X, raider.Y, raider.Z
	w.updateAggro(w.skyTwinLocked(f, 0), raider.ServerID, 10)
	w.encounterSystem(r.now)
	if len(in.raidPull) != 1 || !in.raidPull[raider.CharServerID] || !f.active {
		t.Errorf("the pull (%v) has the roster %v", f.active, in.raidPull)
	}
	raider.HP, raider.DiedAt = 0, r.now
	w.encounterSystem(r.now.Add(100 * time.Millisecond))
	active := f.active
	w.mu.Unlock()
	if active || gm.Instance != in.id {
		t.Fatalf("the GM alone holds the pull (%v), in instance %d", active, gm.Instance)
	}
}
