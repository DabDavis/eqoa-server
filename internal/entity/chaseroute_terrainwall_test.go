package entity

import "testing"

// roomGround is a flat floor at 0 with a room on it whose walls are the
// terrain's own (no placed collision: Placed is not offered), x and z from -10
// to 10, its one door in the east wall (x 10, z -2 to 2), each wall full height:
// a building whose walls are part of the terrain, standing on a floor that is
// flat either side of them.
type roomGround struct{}

func (roomGround) Floor(_ uint8, x, y, z float32) (float32, bool) {
	if y < -2 {
		return y, false
	}
	return 0, true
}

// Wall is whether the way crosses one of the room's walls (from either side).
func (roomGround) Wall(_ uint8, x0, y0, z0, x1, y1, z1 float32) bool {
	cross := func(a0, a1, b0, b1, at, lo, hi float32, door bool) bool {
		if (a0 < at) == (a1 < at) {
			return false
		}
		t := (at - a0) / (a1 - a0)
		b := b0 + (b1-b0)*t
		if b < lo || b > hi {
			return false
		}
		return !(door && b > -2 && b < 2)
	}
	return cross(x0, x1, z0, z1, -10, -10, 10, false) || cross(x0, x1, z0, z1, 10, -10, 10, true) ||
		cross(z0, z1, x0, x1, -10, -10, 10, false) || cross(z0, z1, x0, x1, 10, -10, 10, false)
}

// A creature in a room whose walls are the terrain's (a creature inside
// a building at a city's wall, pulled, ran through the building's wall to a
// player outside rather than out of its door) leaves by
// the door: no step of its chase crosses a wall, and it reaches its enemy
// outside on the far side. The terrain's walls were looked at by a pet's way
// alone; a creature's way round checked only what is placed on the ground.
func TestAChaseLeavesARoomByItsDoor(t *testing.T) {
	w := roamWorld(t)
	g := roomGround{}
	w.SetGround(g)
	npc := addNPC(w, 100, "beetle", 0, 0, creatureModel, 40)
	npc.Y, npc.SpawnY = 0, 0
	ok, at := chaseOver(w, npc, -30, 0, 0, 600)
	for i := 1; i < len(at); i++ {
		a, b := at[i-1], at[i]
		if g.Wall(0, a[0], a[1]+1, a[2], b[0], b[1]+1, b[2]) {
			t.Fatalf("tick %d went through a wall: %v to %v", i, a, b)
		}
	}
	if !ok {
		last := at[len(at)-1]
		t.Fatalf("never reached its enemy: at (%.1f, %.1f, %.1f) after %d ticks", last[0], last[1], last[2], len(at)-1)
	}
	door := false
	for _, p := range at {
		door = door || (p[0] > 9 && p[0] < 11 && p[2] > -2 && p[2] < 2)
	}
	if !door {
		t.Error("never went out by the door")
	}
}
