package entity

import (
	"io"
	"log"
	"math"
	"os"
	"sort"
	"testing"
	"time"

	"github.com/eqoa/server/internal/ground"
)

// The Isle of Dread's sea on the real ground (EQOA_GROUND_DIR; skipped without
// it): a swimmer of a huge body, as Megaladon's, at its spawn 45 over the sea
// chases a player wading at each shallow spot within 300 of it (his feet in the
// water, his middle out). Where it cannot come into his reach (across, or under
// his shelf past routeLevel) it gives up, and while held at its edge nothing
// passes between them. Before the fix (Heirloom, 2026-12-03) at the shelves
// north-east of it the swimmer came up to 50.7 and stood 20 off the wader for
// ever, never giving up and never hitting him, while every hit of his landed;
// under the shelves elsewhere it stood 9 off and 5 under him, unhitting for its
// 8 s, while his spells landed.
func TestRealSwimmerHeldByAWaderGivesUp(t *testing.T) {
	dir := os.Getenv("EQOA_GROUND_DIR")
	if dir == "" {
		t.Skip("EQOA_GROUND_DIR names a baked ground")
	}
	g, err := ground.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer g.Close()
	env, err := ground.OpenEnv(dir)
	if err != nil {
		t.Fatal(err)
	}
	log.SetOutput(io.Discard)
	defer log.SetOutput(os.Stderr)
	const model = 0x7E57AA01 // a body of a man's edge: at size 4 a huge one (reach.go)
	old := modelRadii.Load()
	SetModelRadii(map[uint32]float32{model: 1.395})
	defer modelRadii.Store(old)
	const sx, sy, sz = 25720.43, 45.27, 3595.05
	type spot struct{ x, y, z, r float32 }
	var spots []spot
	{
		w := NewWorld()
		w.SetGround(g)
		w.SetEnv(env)
		w.mu.Lock()
		for r := float32(4); r <= 300; r += 3 {
			for a := 0; a < 180; a++ {
				s, c := math.Sincos(float64(a) * math.Pi / 90)
				px, pz := sx+r*float32(c), sz+r*float32(s)
				py, ok := w.ground.Floor(0, px, 400, pz)
				if ok && w.wetAtLocked(0, px, py, pz) && !w.waterAtLocked(0, px, py+bodyAbove, pz) {
					spots = append(spots, spot{px, py, pz, r})
				}
			}
		}
		w.mu.Unlock()
	}
	sort.Slice(spots, func(i, j int) bool { return spots[i].r < spots[j].r })
	if len(spots) == 0 {
		t.Fatal("no wading spot within 300 of the sea's point: is it the Isle of Dread's ground?")
	}
	var far, heldFar int
	for _, sp := range spots {
		w := NewWorld()
		w.SetGround(g)
		w.SetEnv(env)
		fish := addNPC(w, 100, "a swimmer", sx, sz, model, 0)
		fish.Y, fish.SpawnY, fish.Size, fish.Level, fish.HP, fish.MaxHP = sy, sy, 4, 65, 600000, 600000
		p := &Player{ServerID: 1, Name: "Wader", X: sp.x, Y: sp.y, Z: sp.z}
		w.Players[p.ServerID] = p
		w.SpatialIndex.Insert(p.ServerID, p.X, p.Z)
		w.mu.Lock()
		start := time.Unix(1_800_000_000, 0)
		now := start
		fish.chase.on, fish.chase.fromX, fish.chase.fromY, fish.chase.fromZ = true, fish.X, fish.Y, fish.Z
		fish.CurrentEnemy = p.ServerID
		var gaveUp time.Duration
		var in, apartHeld, wasHeld bool
		for k := 0; k < 900 && gaveUp == 0; k++ {
			now = now.Add(100 * time.Millisecond)
			w.TickCount++
			fish.chase.last = now.Add(-100 * time.Millisecond)
			var give bool
			in, give = w.chaseLocked(fish, p.X, p.Y, p.Z, 0, 0, now)
			if fish.chase.edgeHeld && !wasHeld {
				wasHeld, apartHeld = true, w.apartLocked(p, fish)
			}
			if give {
				gaveUp = now.Sub(start)
			}
		}
		d := distXZ(fish.X, fish.Z, p.X, p.Z)
		w.mu.Unlock()
		if in {
			continue // it came to him: a fight
		}
		far++
		if wasHeld {
			heldFar++
			if !apartHeld {
				t.Errorf("wader at (%.1f, %.2f, %.1f): the swimmer held at its edge %.2f off, not apart from him", sp.x, sp.y, sp.z, d)
			}
		}
		if gaveUp == 0 {
			t.Errorf("wader at (%.1f, %.2f, %.1f): the swimmer stood at (%.1f, %.2f, %.1f), %.2f off (reach %.2f), and never gave up in 90 s",
				sp.x, sp.y, sp.z, fish.X, fish.Y, fish.Z, d, npcReach(fish))
		}
	}
	t.Logf("%d wading spots; %d out of its reach, %d of them held at its edge; every one given up", len(spots), far, heldFar)
	if heldFar == 0 {
		t.Error("no wader held the swimmer at its edge: the case this guards is gone from the ground")
	}
}
