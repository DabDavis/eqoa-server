package entity

// triplanding.go — where a trip sets its rider down (Heirloom petition 4631).
//
// A coach lands its rider on its coachman's own spot, and a spot is written to
// a tenth at best: Goldfeather Eyrie's coachman stands at y 66.5 on a floor the
// ground has at 66.53, and the ground keeps a height only to an eighth (ground
// package's qY), so the disc's own floor is anywhere within 1/16 of that. A
// rider set down a hair under the floor starts with the client's floor sphere
// already through it (CalcFloor sweeps a sphere down from the feet and meets a
// face only from its front), finds no floor and falls to the world's bottom:
// three players of five, at random, went "through terrain floor" a second after
// that coach. Every trip's landing is lifted a little over the floor near it,
// more than the ground's rounding, and the client drops the rider onto it.

// tripLandReach is how far over or under a landing a floor is its own (a stair's
// step, never the terrain over a cave or a roof over a room).
const tripLandReach float32 = 1

// tripLandLift is how far over its floor a rider is set down: more than the
// ground's rounding of a height (1/16), a drop the client makes at once.
const tripLandLift float32 = 0.25

// TripLandingY is the height a trip sets its rider down at (x, y, z) of world:
// tripLandLift over the floor within tripLandReach of y (a floor placed there
// before the terrain's), or y itself where that is higher, or no floor is near.
func (w *World) TripLandingY(world uint8, x, y, z float32) float32 {
	w.mu.RLock()
	g := w.ground
	w.mu.RUnlock()
	if g == nil {
		return y
	}
	fy, ok := float32(0), false
	if s, is := g.(supportGround); is {
		fy, ok = s.Support(world, x, y, z, tripLandReach, tripLandReach)
	}
	if !ok {
		if f, found := g.Floor(world, x, y+tripLandReach, z); found && f-y <= tripLandReach && y-f <= tripLandReach {
			fy, ok = f, true
		}
	}
	if ok && fy+tripLandLift > y {
		return fy + tripLandLift
	}
	return y
}
