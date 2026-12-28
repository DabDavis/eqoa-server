package entity

import (
	"math"
	"os"
	"testing"
	"time"

	"github.com/eqoa/server/internal/database"
	"github.com/eqoa/server/internal/ground"
)

// TestRealHangs hangs a player where players of the production server hung (MOVECHECK's "held up in the air" lines
// of 2026-12-26 to 28), on the baked ground: each is set down within two and a half seconds, on a floor, clear of
// everything placed and of whoever stood under it.
//
//	EQOA_GROUND_DIR=<the baked ground of worlds 0 and 2> go test ./internal/entity/ -run TestRealHangs -v
func TestRealHangs(t *testing.T) {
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
	was := MoveCheck()
	SetMoveCheck(MoveCheckSpeed)
	t.Cleanup(func() { SetMoveCheck(was) })
	for _, c := range []struct {
		what    string
		world   uint8
		x, y, z float32
		head    float32 // the size of the body whose head it is on; 0 wedged
	}{
		{"Highpass Hold's bind point", 0, 16790.3, 189.7, 15331.0, 1},
		{"Highpass Hold's coach", 0, 16776.5, 189.7, 15354.2, 1},
		{"Freeport's bind point", 0, 25523.9, 55.2, 15695.1, 0.42},
		{"at 18374, 7389", 0, 18374.0, 71.3, 7388.6, 1},
		{"at 19662, 19365", 0, 19661.7, 65.9, 19365.0, 1},
		{"Saerk's Tower's orb", 0, 21245.8, 246.9, 13516.7, 1},
		{"Halas's stairs", 0, 13293.0, 59.1, 4313.9, 0},
		{"Halas's stairs, over them", 0, 13294.1, 64.6, 4311.9, 0},
		{"Blackburrow", 0, 12957.5, -4.2, 12407.9, 0},
		{"at 18888, 6528", 0, 18887.7, 54.5, 6527.9, 0},
		{"at 18380, 7379", 0, 18379.6, 75.0, 7379.0, 0},
		{"at 22586, 8823", 0, 22585.8, 56.9, 8822.7, 0},
		{"at 24949, 29270", 0, 24949.0, 29.9, 29270.2, 0},
		{"at 4465, 21575", 0, 4464.7, 55.5, 21574.6, 0},
		{"by Highpass Hold's coach", 0, 16791.3, 188.5, 15350.3, 0},
		{"by its bind point", 0, 16793.9, 188.5, 15333.0, 0},
		{"at 14795, 4863", 0, 14795.4, 58.5, 4863.0, 0},
		{"in Odus, at 11585, 11839", 2, 11585.0, 9.0, 11839.0, 0},
	} {
		w := NewWorld()
		w.SetGround(g)
		w.SetEnv(env)
		p := w.CreatePlayer(nil, &database.CharacterRecord{CharName: "Hung", Level: 30, World: int(c.world), X: c.x, Y: c.y, Z: c.z})
		w.UpdatePosition(p.ServerID, c.x, c.y, c.z, 0)
		r := &mcRig{t: t, w: w, p: p, now: time.Date(2026, 12, 28, 12, 0, 0, 0, time.UTC)}
		var under *NPC
		if c.head > 0 {
			f, ok := w.landFloorLocked(c.world, c.x, c.y, c.z)
			if !ok {
				t.Errorf("%s: no floor", c.what)
				continue
			}
			under = r.standsAt(900001, c.x, f, c.z, c.head)
			under.World = c.world
		}
		if !r.hangs(c.x, c.y, c.z, 0x102, 2600) {
			t.Errorf("%s: never set down", c.what)
			continue
		}
		t.Logf("%-28s hung (%.1f, %.1f, %.1f) set down at %+.2f %+.2f %+.2f (tries %d)", c.what, c.x, c.y, c.z, p.X-c.x, p.Y-c.y, p.Z-c.z, p.mv.hang.tries)
		if g.Embedded(c.world, p.X, p.Y-tripLandLift, p.Z, mcMiddle, mcClear-0.01) {
			t.Errorf("%s: set down in something", c.what)
		}
		if h, ok := g.Support(c.world, p.X, p.Y, p.Z, mcFloorAbove, mcFloorDepth); !ok || math.Abs(float64(p.Y-h)) > 0.4 {
			t.Errorf("%s: set down at %.2f with the floor at %.2f (%v)", c.what, p.Y, h, ok)
		}
		if under != nil && distXZ(p.X, p.Z, under.X, under.Z) < openBody*c.head+openBall-0.01 {
			t.Errorf("%s: set down on the body again", c.what)
		}
		// from the server's own landing there, it is let down beside in the first place
		if under != nil {
			if x, y, z := w.OpenLanding(p.ServerID, c.world, c.x, under.Y+tripLandLift, c.z); x == c.x && z == c.z {
				t.Errorf("%s: a landing on it is kept at (%.1f, %.1f, %.1f)", c.what, x, y, z)
			}
		}
	}
}
