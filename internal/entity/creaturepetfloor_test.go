package entity

import (
	"strings"
	"testing"
	"time"
)

// basementWallGround is a basement floor at 0 with solid ground east of x 101: there the only floor is a hill's surface
// 76 up, none near the basement's height.
type basementWallGround struct{}

func (basementWallGround) Floor(world uint8, x, y, z float32) (float32, bool) {
	if x > 101 {
		return 76, y >= 74
	}
	return 0, y >= -2
}

// A creature against a wall summons its pet where a floor near its height is, never inside the wall over the hill's
// surface (Heirloom petition 3450: High Priest Vorin's Servant, set 1.5 into the basement wall, rose onto the hill
// at its first chase step). The control: with the floor all round, the pet stands at the usual place, beside it.
func TestACreaturePetStandsOnTheOwnersFloorByAWall(t *testing.T) {
	for _, c := range []struct {
		name   string
		facing float32
		walled bool
	}{
		{"its left in the wall", 3 * 3.14159265 / 2, true},
		{"the control: no wall", 0, false},
	} {
		t.Run(c.name, func(t *testing.T) {
			w, owner, _, _ := creaturePetsWorld(t)
			w.mu.Lock()
			owner.Y, owner.SpawnY, owner.Facing = 0, 0, c.facing
			w.mu.Unlock()
			if c.walled {
				w.SetGround(basementWallGround{})
			} else {
				w.SetGround(flatGround{})
			}
			w.sweepCreaturePets(time.Now())
			pets := w.creaturePetsOf(owner)
			if len(pets) != 1 {
				t.Fatalf("pets: %d", len(pets))
			}
			p := pets[0]
			if c.walled && (p.X > 101 || p.SpawnX > 101) {
				t.Errorf("the pet stands at x %.2f (spawn %.2f), inside the wall past 101", p.X, p.SpawnX)
			}
			if p.Y != 0 {
				t.Errorf("the pet stands at height %.2f, want the basement's 0", p.Y)
			}
			if d := distXZ(p.X, p.Z, owner.X, owner.Z); d < 0.5 || d > creaturePetBeside+0.01 {
				t.Errorf("the pet stands %.2f off its owner, want beside it", d)
			}
		})
	}
}

// towerGround is terrain at 54.2 (Floor, the terrain's alone) under a tower's floor at 57.4 round (100, 100), a thing
// placed on the terrain (Stand, the game's collision): Ambassador Do`Nerua's (Heirloom petition 4284), the real
// ground's Floor 54.16 and Stand 57.37 at his feet.
type towerGround struct{}

func (towerGround) Floor(world uint8, x, y, z float32) (float32, bool) { return 54.2, y >= 52 }

func (towerGround) Stand(world uint8, x, y, z float32) (float32, bool, bool, bool) {
	if x > 90 && x < 110 && z > 90 && z < 110 && y >= 56 {
		return 57.4, true, false, true
	}
	return 54.2, false, false, y >= 52
}

// A creature standing on something placed on the terrain (Heirloom petition 4284: Ambassador Do`Nerua on his tower's
// floor at 57.4, the terrain 3.2 under it) summons its pet on that floor, not on the terrain under it. The control:
// an owner on the terrain beside the tower summons its pet on the terrain.
func TestACreaturePetStandsOnThePlacedFloorItsOwnerDoes(t *testing.T) {
	for _, c := range []struct {
		name string
		x, y float32
	}{
		{"on the tower's floor", 100, 57.4},
		{"the control: on the terrain", 50, 54.2},
		{"by the tower floor's edge (its left off it)", 100, 57.4},
	} {
		t.Run(c.name, func(t *testing.T) {
			w, owner, _, _ := creaturePetsWorld(t)
			w.mu.Lock()
			owner.X, owner.SpawnX, owner.Y, owner.SpawnY = c.x, c.x, c.y, c.y
			if strings.HasPrefix(c.name, "by the tower") {
				// facing 0, its left (+z 1.5) is past the floor's edge at z 110
				owner.Z, owner.SpawnZ = 109.5, 109.5
			}
			w.mu.Unlock()
			w.SetGround(towerGround{})
			w.sweepCreaturePets(time.Now())
			pets := w.creaturePetsOf(owner)
			if len(pets) != 1 {
				t.Fatalf("pets: %d", len(pets))
			}
			if p := pets[0]; p.Y != c.y || p.SpawnY != c.y {
				t.Errorf("the pet stands at %.2f (spawn %.2f), want its owner's floor %.1f", p.Y, p.SpawnY, c.y)
			}
		})
	}
}
