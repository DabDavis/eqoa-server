package entity

import "testing"

// A player held by a wall (its gait standing, its velocity still its run's) is passed on
// standing still; one running, or in the air, keeps its velocity (Live petition 6149).
func TestAPlayerHeldByAWallHasNoSpeed(t *testing.T) {
	for _, c := range []struct {
		name  string
		gait  byte
		flags uint32
		want  bool
	}{{"held", 0, walkFlagsOnFloor, false}, {"running", 2, walkFlagsOnFloor, true}, {"in the air", 0, 0, true}} {
		r := newCaster(t)
		r.w.ApplyClientUpdate(r.p.ServerID, ClientUpdate{X: r.p.X, Y: r.p.Y, Z: r.p.Z, Velocity: [3]float32{3, 0, 4}, HasVelocity: true,
			Animation: c.gait, WalkFlags: c.flags, HasWalkFlags: true, At: r.at(0)})
		if moving := r.p.VelX != 0 || r.p.VelZ != 0; moving != c.want {
			t.Errorf("%s: velocity (%g, %g)", c.name, r.p.VelX, r.p.VelZ)
		}
	}
}
