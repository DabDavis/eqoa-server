package entity

import (
	"math"
	"os"
	"testing"

	"github.com/eqoa/server/internal/ground"
)

// stairGround is a tower's stairs: a floor at 0 that rises a unit a unit east of
// x 1003 to 6 (the stairs' own body under them, no room to stand in it), a pit
// 20 deep north of z 990, and no floor known past x 1200.
type stairGround struct{}

func (stairGround) Floor(_ uint8, x, y, z float32) (float32, bool) {
	switch {
	case x > 1200:
		return 0, false
	case z < 990:
		return -20, y+2 >= -20
	}
	f := min(max(x-1003, 0), 6)
	if f <= y+2 {
		return f, true
	}
	return 0, y+2 >= 0 // under the stairs
}

func (s stairGround) Stand(world uint8, x, y, z float32) (float32, bool, bool, bool) {
	f, ok := s.Floor(world, x, y, z)
	top := min(max(x-1003, 0), 6)
	return f, false, ok && x < 1200 && z >= 990 && f < top && top-f <= ground.StandHead, ok
}

// Slagbreath petition 7414: a quest's creature raised before a tower's stairs
// stood in them, at its player's height. It stands on the floor of its spot, or
// at another where it can: up the stairs a few steps, never in them nor down a
// drop; and at its player's height as before where the ground knows no floor
// under the player.
func TestQuestSpawnStandsOnItsFloor(t *testing.T) {
	east, north := float32(math.Pi/2), float32(math.Pi) // the facings of +x and -z (npcmove.go)
	for _, c := range []struct {
		name              string
		x, y, z, facing   float32
		wantY, wantX      float32 // its height; east of the player by so much (NaN: any)
		minAway, notNorth float32
	}{
		{name: "level", x: 1050 - 100, y: 0, z: 1000, facing: east, wantY: 0, wantX: 4},
		{name: "before the stairs", x: 1001, y: 0, z: 1000, facing: east, wantY: 2, wantX: 4},
		{name: "at the stairs' foot", x: 1002.9, y: 0, z: 1000, facing: east, wantY: -1, wantX: float32(math.NaN())},
		{name: "before a drop", x: 950, y: 0, z: 992, facing: north, wantY: 0, wantX: float32(math.NaN()), notNorth: 990},
		{name: "on what the ground lacks", x: 950, y: 9, z: 1000, facing: east, wantY: 9, wantX: 4},
		{name: "off the known ground", x: 1300, y: 3, z: 1000, facing: east, wantY: 3, wantX: 4},
	} {
		w := NewWorld()
		w.SetGround(stairGround{})
		p := &Player{ServerID: 7, Name: "Finder", X: c.x, Y: c.y, Z: c.z, Facing: c.facing, HP: 100, MaxHP: 100}
		w.Players[p.ServerID] = p
		bandit := &NPC{ServerID: 900, Name: "Nanik", ModelID: 0x70D898C6, Level: 11, HP: 100, MaxHP: 100}
		w.NPCs[bandit.ServerID] = bandit
		id, _, ok := w.SpawnForQuest("Nanik", p, true)
		if !ok {
			t.Fatalf("%s: no spawn", c.name)
		}
		n := w.NPCs[id]
		if c.wantY >= 0 && n.Y != c.wantY {
			t.Errorf("%s: it stands at height %.2f, want %.2f", c.name, n.Y, c.wantY)
		}
		if !math.IsNaN(float64(c.wantX)) && absf(n.X-c.x-c.wantX) > 0.01 {
			t.Errorf("%s: it stands %.2f east of its player, want %.2f", c.name, n.X-c.x, c.wantX)
		}
		if c.notNorth != 0 && n.Z < c.notNorth {
			t.Errorf("%s: it stands at z %.2f, over the drop", c.name, n.Z)
		}
		if c.y == 0 {
			if f, _, roofed, ok := (stairGround{}).Stand(0, n.X, n.Y, n.Z); !ok || roofed || f != n.Y {
				t.Errorf("%s: at (%.2f, %.2f, %.2f) it stands in something (floor %.2f, roofed %v)", c.name, n.X, n.Y, n.Z, f, roofed)
			}
		}
		if n.SpawnX != n.X || n.SpawnY != n.Y || n.SpawnZ != n.Z {
			t.Errorf("%s: its spawn is not where it stands", c.name)
		}
	}
}

// The tower of petition 7414 on the real ground: from everywhere a player may
// walk round Nanik Novandear, facing any way, his hostile copy stands on a floor
// with room for it, near its player.
func TestRealQuestSpawnRoundNaniksTower(t *testing.T) {
	dir := os.Getenv("EQOA_GROUND_DIR")
	if dir == "" {
		t.Skip("EQOA_GROUND_DIR names a baked ground")
	}
	g, err := ground.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer g.Close()
	w := NewWorld()
	w.SetGround(g)
	const cx, cz = 25042, 13556
	was, is, asked, moved := 0, 0, 0, 0
	inIt := func(x, y, z float32) bool { // its feet under a floor, or in the ground
		f, _, roofed, ok := w.standLocked(0, x, y, z)
		return !ok || roofed || absf(f-y) > 0.6
	}
	for dx := float32(-40); dx <= 40; dx += 2 {
		for dz := float32(-40); dz <= 40; dz += 2 {
			for _, from := range []float32{54, 58, 62} {
				y, _, roofed, ok := w.standLocked(0, cx+dx, from, cz+dz)
				if !ok || roofed || absf(y-from) > 4 {
					continue // no place for a player
				}
				for k := range 8 {
					facing := float64(k) * math.Pi / 4
					asked++
					ox, oz := cx+dx+4*float32(math.Sin(facing)), cz+dz+4*float32(math.Cos(facing))
					if inIt(ox, y, oz) {
						was++
					}
					sx, sy, sz := w.questSeenSpotLocked(0, cx+dx, y, cz+dz, 4, humanRadius, facing)
					if inIt(sx, sy, sz) {
						is++
					}
					if absf(sx-ox) > 0.1 || absf(sz-oz) > 0.1 {
						moved++
					}
					if absf(sy-y) > questFloorReach || distXZ(sx, sz, cx+dx, cz+dz) > 4.1 {
						t.Fatalf("a player at (%.0f, %.1f, %.0f) facing %.2f: its spawn at (%.1f, %.1f, %.1f)", cx+dx, y, cz+dz, facing, sx, sy, sz)
					}
				}
			}
		}
	}
	t.Logf("%d places and facings: 4 ahead at the player's height %d are in something or over nothing; now %d, %d of them elsewhere than ahead", asked, was, is, moved)
	if asked < 1000 || is > 0 {
		t.Errorf("%d of %d stand in something", is, asked)
	}
}
