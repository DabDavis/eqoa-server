package entity

import (
	"math"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// Every body of the sea on the real ground and creatures (EQOA_GROUND_DIR, EQOA_REAL_DB; skipped without both) fights
// a swimmer at the surface in each of eight ways round it, 20 off. None is in reach of fewer than before it kept its
// body in the water, and none is out of the water by more than the share that may show, but where the bed or its
// reach holds it up. EQOA_MODELS names the bodies' edges (<worlds>/models.txt), without which none is large.
func TestRealBodiesOfTheSeaReachASwimmerFromTheWater(t *testing.T) {
	w, _, done := landWaterWorld(t)
	defer done()
	models := os.Getenv("EQOA_MODELS")
	if models == "" {
		models = filepath.Join(os.Getenv("EQOA_GROUND_DIR"), "..", "models.txt")
	}
	if r, err := LoadModelRadii(models); err == nil && len(r) > 0 {
		old := modelRadii.Load()
		SetModelRadii(r)
		defer modelRadii.Store(old)
	}
	defer func() { seaBodies = true }()
	w.mu.Lock()
	defer w.mu.Unlock()
	fight := func(n *NPC, x, y, z float32) (reached int, gaveUp bool, showed float32) {
		n.X, n.Y, n.Z = n.SpawnX, n.SpawnY, n.SpawnZ
		n.chase, n.diving, n.HP = chaseState{}, false, n.MaxHP
		now := time.Unix(1_800_000_000, 0)
		for i := 0; i < 150 && !gaveUp; i++ {
			now = now.Add(100 * time.Millisecond)
			w.TickCount++
			var in bool
			if in, gaveUp = w.chaseLocked(n, x, y, z, 0, 0, now); in {
				reached++
			}
		}
		top := seaTops[uint32(n.ModelID)] * NPCSize(n.Size)
		if s, ok := w.waterSurfaceLocked(n.World, n.X, n.Y+bodyAbove, n.Z, 0); ok {
			showed = n.Y + top - s
		}
		return reached, gaveUp, showed
	}
	bodies, fights, held, lower := 0, 0, 0, 0
	for _, n := range w.NPCs {
		top, ok := n.seaBody()
		if !ok || n.Owner != 0 || !w.staysInWaterLocked(n) || w.slimeOnlyLocked(n.World, n.X, n.Y+bodyAbove, n.Z) {
			continue
		}
		bodies++
		for a := 0; a < 8; a++ {
			s, c := math.Sincos(float64(a) * math.Pi / 4)
			x, z := n.SpawnX+20*float32(c), n.SpawnZ+20*float32(s)
			surface, ok := w.waterSurfaceLocked(n.World, x, n.SpawnY+bodyAbove, z, 0)
			if !ok {
				continue
			}
			y := surface - swimDepth
			if f, ok := w.floorLocked(n.World, x, y, z); ok && f > y {
				continue // no swimmer: he stands there
			}
			seaBodies = false
			was, wasUp, wasShowed := fight(n, x, y, z)
			seaBodies = true
			is, isUp, showed := fight(n, x, y, z)
			fights++
			if was > 0 && is == 0 || isUp && !wasUp {
				t.Errorf("%s %d (size %.2f) and a swimmer at (%.0f, %.1f, %.0f): in reach %d of 150 ticks, gave up %v; before %d, %v", n.Name, n.ServerID, n.Size, x, y, z, is, isUp, was, wasUp)
			}
			if is == 0 {
				continue
			}
			if showed < wasShowed-0.5 {
				lower++
			}
			if showed > top*seaShows+0.1 {
				f, on := w.floorLocked(n.World, n.X, y, n.Z)
				under := y - n.Y
				if !(on && n.Y <= f+0.5) && under < seaUnder*npcReach(n)-0.1 {
					near := false // or the bed on its way to him
					for d := float32(0); d <= seaAhead; d++ {
						if f, ok := w.floorLocked(n.World, n.X+(x-n.X)*d/seaAhead, y, n.Z+(z-n.Z)*d/seaAhead); ok && f >= n.Y-0.5 {
							near = true
						}
					}
					if !near {
						t.Errorf("%s %d (size %.2f): %.1f of its %.1f over the water, %.1f under its enemy, its reach %.1f", n.Name, n.ServerID, n.Size, showed, top, under, npcReach(n))
					}
				}
				held++
			}
		}
	}
	if bodies < 100 || fights < 300 || lower == 0 {
		t.Fatalf("%d bodies of the sea, %d fights, %d of them lower in the water than before", bodies, fights, lower)
	}
	t.Logf("%d bodies of the sea, %d fights, %d lower in the water than before, %d held up by the bed or their reach", bodies, fights, lower, held)
}
