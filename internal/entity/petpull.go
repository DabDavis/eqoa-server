package entity

import (
	"log"
	"math"
	"time"
)

// petpull.go — a pet sent at a creature gets there, and the creature gets to whoever it hates for it
// (Jibrish, 2026-12-27: a pet sent at a creature in range it does not see "should teleport to it if it
// cant resolve a route within 5 seconds, then hit the mob. Players could use this to pet pull through
// walls, but ... be damn sure the mob will get to whatever it has agro on and hit it").
//
// The pet: one its owner sent (petState.sent) that has had no way to its target for followStuckWindow is
// put at it (followstuck.go's fightUnstuckLocked), when petMayJumpLocked says so.
//
// The creature: until now one that found no way to its enemy ran straight at it, and held by the ground
// for chaseHeld it gave up and was whole again (noreprisal.go). A creature a pet has got to so could be
// called off through a wall and never answer. Now a creature with a player's pet on its hate list, or that
// had one in this fight (petPulled: the hate goes to the pet's master when the pet dies or is dismissed,
// and the mark stays), or that came to the help of one so pulled or was summoned by it:
//   - searches as far as an attacking pet does for its way (petroute.go);
//   - when it has been neither in reach of its enemy nor got on for followStuckWindow, is put at it, and
//     fights. Rooted, or casting, its wait stands still.
//
// It gives up by its leash alone. What cannot leave its place keeps its own rules and no pet is put at it
// (staysPutLocked): a creature of the water, one holding its post, one that ports, a raid boss.

// pullStuck is a pulled creature's watch on its way to its enemy.
type pullStuck struct {
	goal   EntityID
	since  time.Time
	seen   time.Time // its last turn (a pet's)
	x, z   float32   // where it stood then
	ex, ez float32   // and its enemy
	d      float32   // and how far off that was
	put    bool      // a pet put at goal already: at its very place the next time
}

// stands keeps the watch of n on its way to goal, started again when it has moved, and reports whether it
// has stood since the turn before.
func (s *pullStuck) stands(n *NPC, goal EntityID, now time.Time) bool {
	if s.goal != goal || n.rooted(now) || now.Sub(s.seen) > followStuckLapse || distXZ(s.x, s.z, n.X, n.Z) > pullStir {
		*s = pullStuck{goal: goal, since: now, seen: now, x: n.X, z: n.Z, put: s.put && s.goal == goal}
		return false
	}
	s.seen = now
	return true
}

// pullStir is how far a pulled creature moves in a watch and still has not got on.
const pullStir float32 = 1

// petPullsLocked marks npc as pulled when attackerID is a player's pet or merc, and takes the mark of
// its last fight off at the first of this one's hate. Must be called with the lock held.
func (w *World) petPullsLocked(npc *NPC, attackerID EntityID) {
	if len(npc.Threats) == 0 {
		npc.petPulled, npc.pullStuck = false, pullStuck{}
	}
	if a := w.NPCs[attackerID]; a != nil && a.Owner != 0 {
		npc.petPulled = true
	}
}

// staysPutLocked is a creature that does not leave its place for an enemy it cannot get to (the file's
// doc). Must be called with the lock held.
func (w *World) staysPutLocked(npc *NPC) bool {
	// nor a siege's King or gate: a pet put at one through the walls would hit it unanswered (siege.go)
	return w.aggro.holdsFor(npc.Name) || npc.porter() || npc.raidBossCombat() || npc.siege != nil || w.staysInWaterLocked(npc)
}

// reachesPulledLocked is whether npc's fight is one it comes to its enemy in. Must be called with the
// lock held.
func (w *World) reachesPulledLocked(npc *NPC) bool {
	return npc.petPulled && npc.Owner == 0 && !w.staysPutLocked(npc)
}

// petMayJumpLocked is whether a pet its owner sent at t may be put at it: within the range it may be sent
// (petLeash, its height counted too), and t one that can come back for it. Must be called with the lock
// held.
func (w *World) petMayJumpLocked(ps *petState, t *NPC) bool {
	o := ps.owner
	return o.World == t.World && dist3(o.X, o.Y, o.Z, t.X, t.Y, t.Z) <= petLeash && !w.staysPutLocked(t)
}

// pulledArrivesLocked keeps the watch of a pulled creature out of reach of its enemy at (x, y, z), and
// puts it at it when it has not got on for followStuckWindow: it reports whether it did. Must be called
// with the lock held.
func (w *World) pulledArrivesLocked(npc *NPC, x, y, z float32, now time.Time) bool {
	s := &npc.pullStuck
	if npc.rooted(now) || npc.castHeld(now) {
		*s = pullStuck{}
		return false
	}
	// it gets on when it moves and its enemy does too (a kiter is run after, never jumped at), or it is
	// nearer for it, or it is on a way it found; to and fro under an enemy that stands is not getting on
	d := dist3(npc.X, npc.Y, npc.Z, x, y, z)
	if !s.since.IsZero() && s.goal != npc.chase.goal {
		// another enemy, measured against from here on. The wait goes on: two taking turns (casters on a
		// ledge) would otherwise keep it from ever arriving
		s.goal, s.ex, s.ez, s.d = npc.chase.goal, x, z, d
	}
	moved := distXZ(s.x, s.z, npc.X, npc.Z) > pullStir && npc.chase.heldSince.IsZero()
	gotOn := moved && (distXZ(s.ex, s.ez, x, z) > pullStir || d < s.d-pullStir || len(npc.chase.route.pts) > 0)
	// a lapse in its turns (a low-health run, a return) starts the wait afresh
	if s.since.IsZero() || now.Sub(s.seen) > followStuckLapse || gotOn {
		*s = pullStuck{goal: npc.chase.goal, since: now, seen: now, x: npc.X, z: npc.Z, ex: x, ez: z, d: d}
		return false
	}
	s.seen = now
	if now.Sub(s.since) < followStuckWindow {
		return false
	}
	ox, oy, oz := npc.X, npc.Y, npc.Z
	npc.X, npc.Y, npc.Z = w.placeAtLocked(npc.World, x, y, z, ox, oz, npcStop(npc))
	npc.stopMoving()
	npc.under, npc.swimming = false, false
	npc.chase.route = chaseRoute{}
	npc.chase.heldSince = time.Time{}
	*s = pullStuck{}
	if w.SpatialIndex != nil {
		w.SpatialIndex.Update(npc.ServerID, ox, oz, npc.X, npc.Z)
	}
	log.Printf("Chase: %s, pulled by a pet, had no way to its enemy for %v at (%.0f, %.0f, %.0f): put at it (%.0f, %.0f, %.0f)",
		npc.Name, followStuckWindow, ox, oy, oz, npc.X, npc.Y, npc.Z)
	return true
}

// apartInHeightLocked is npc over or under its enemy at (x, y, z) past a floor's height: near across the
// ground and out of its melee all the same. One that shoots or dives reaches there. Must be called with
// the lock held.
func (w *World) apartInHeightLocked(npc *NPC, x, y, z float32) bool {
	if absf(y-npc.Y) <= max(routeLevel, npcReach(npc)) || npc.diving {
		return false
	}
	_, shoots := w.shootReachLocked(npc, distXZ(npc.X, npc.Z, x, z), x, y, z)
	return !shoots
}

// placeAtLocked is a place off off (x, y, z), on its floor and in sight of it, the one toward (fx, fz)
// first; (x, y, z) itself when there is none. Must be called with the lock held.
func (w *World) placeAtLocked(world uint8, x, y, z, fx, fz, off float32) (float32, float32, float32) {
	a := math.Atan2(float64(fx-x), float64(fz-z))
	for _, k := range []float64{0, 1, -1, 2, -2, 3, -3, 4} {
		px := x + off*float32(math.Sin(a+k*math.Pi/4))
		pz := z + off*float32(math.Cos(a+k*math.Pi/4))
		if py, ok := w.creaturePetFloorNearLocked(world, px, y, pz); ok && absf(py-y) <= routeFloorStep && w.inSightLocked(world, px, py, pz, x, y, z) {
			return px, py, pz
		}
	}
	return x, y, z
}
