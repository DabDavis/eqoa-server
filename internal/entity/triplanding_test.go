package entity

import "testing"

// Heirloom petition 4631: Goldfeather Eyrie's coach set riders down at 66.5 on a
// floor the ground has at 66.53, and some fell through it. A trip's landing is
// lifted over the floor near it, never lowered, and left alone with no floor near.
func TestATripLandsOverTheFloorNearIt(t *testing.T) {
	w := NewWorld()
	if y := w.TripLandingY(10, 0, 66.5, 0); y != 66.5 {
		t.Errorf("no ground: %.3f, want 66.5", y)
	}
	w.SetGround(flatGround{y: 66.53})
	if y := w.TripLandingY(10, 0, 66.5, 0); y != 66.53+tripLandLift {
		t.Errorf("a hair under the floor: %.3f, want %.3f", y, 66.53+tripLandLift)
	}
	if y := w.TripLandingY(10, 0, 66.9, 0); y != 66.9 {
		t.Errorf("already over the lift: %.3f, want 66.9 (never lowered)", y)
	}
	if y := w.TripLandingY(10, 0, 60, 0); y != 60 {
		t.Errorf("the floor 6.5 over the landing (a roof): %.3f, want 60", y)
	}
	// a cave: the landing on its floor (38.8) is lifted over that, not onto the terrain over it (42.9)
	w.SetGround(caveGround{})
	if y := w.TripLandingY(1, 0, 38.8, 0); y != 38.8+tripLandLift {
		t.Errorf("on the cave's floor: %.3f, want %.3f", y, 38.8+tripLandLift)
	}
}
