package entity

import (
	"math"
	"os"
	"strings"
	"testing"

	"github.com/eqoa/server/internal/ground"
)

// The Coldpaw camp's huts on the real ground (Heirloom petition 5073, Smokinmana,
// 2026-12-21: "coldpaws in the huts do not run out if attacked and they reset if
// you are not in the hut with them"): each hut's roof comes down to 2.6 over its
// floor at its walls and over its door, so every cell of the door was roofed
// (Stand's: a body in a floor) and a coldpaw in a hut found no way out (the live
// log: "coldpaw shaman finds no way to ... (24 points tried)"), then held, gave up.
// Now each coldpaw at its spawn reaches an enemy 20 off in each of eight
// directions where one can stand, through no floor: the hut's shaman at
// (22472.9, 6699.0), which reached none of them before, too. Skipped without
// EQOA_GROUND_DIR and EQOA_REAL_DB.
func TestColdpawsRunOutOfTheirHuts(t *testing.T) {
	dir := os.Getenv("EQOA_GROUND_DIR")
	if dir == "" || os.Getenv("EQOA_REAL_DB") == "" {
		t.Skip("EQOA_GROUND_DIR and EQOA_REAL_DB name a baked ground and a server database")
	}
	g, err := ground.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer g.Close()
	w := realWorld(t)
	w.SetGround(g)
	var coldpaws []*NPC
	shut := false
	for _, npc := range w.NPCs {
		if strings.HasPrefix(npc.Name, "coldpaw") && npc.World == 0 && distXZ(npc.SpawnX, npc.SpawnZ, 22450, 6750) < 200 {
			coldpaws = append(coldpaws, npc)
			shut = shut || distXZ(npc.SpawnX, npc.SpawnZ, 22472.9, 6699.0) < 1
		}
	}
	if len(coldpaws) < 10 || !shut {
		t.Fatalf("%d coldpaws at the camp, the hut's shaman among them %v", len(coldpaws), shut)
	}
	for _, c := range coldpaws {
		reached, tried := 0, 0
		for k := 0; k < 8; k++ {
			a := float64(k) * math.Pi / 4
			tx, tz := c.SpawnX+20*float32(math.Cos(a)), c.SpawnZ+20*float32(math.Sin(a))
			w.mu.Lock()
			ty, ok := w.floorLocked(0, tx, c.SpawnY+5, tz)
			w.mu.Unlock()
			if !ok || absf(ty-c.SpawnY) > routeLevel {
				continue
			}
			tried++
			c.X, c.Y, c.Z = c.SpawnX, c.SpawnY, c.SpawnZ
			c.chase = chaseState{}
			got, at := chaseOver(w, c, tx, ty, tz, 400)
			if got {
				reached++
			}
			if i, bad := fallsOrClimbs(at); bad {
				t.Errorf("%s (row %d) to (%.0f, %.0f): tick %d went from %v to %v", c.Name, c.ServerID, tx, tz, i, at[i-1], at[i])
			}
		}
		if reached < tried-1 || reached == 0 {
			t.Errorf("%s (row %d) at (%.1f, %.1f): reached %d of %d enemies 20 off", c.Name, c.ServerID, c.SpawnX, c.SpawnZ, reached, tried)
		}
	}
}
