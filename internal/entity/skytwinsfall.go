package entity

import (
	"log"
	"time"
)

// skytwinsfall.go — a fall off the Sky Twins' isle ends at the raid's landing,
// with all aggro kept (the owner, 2026-11-28: "return them to the raid
// landing, they keep agro unless they die (so they cant use jumping off as a
// means to abuse boss mechanics)").
//
// A player in the raid falls while its reports have no ground under them, or
// are below the isle. Those reports do not move it: until one has ground
// again, the server keeps it where it was before the first. So a twin goes on
// hitting it there, a breath or a rampage lands as if it had not jumped, its
// pets stay on the isle, and no twin is led off the edge. After
// skyTwinsFallAfter it is put at the landing. Nothing else of the player or
// of the fight changes. Its client may go on reporting that fall until it
// hears of the return, so those reports are dropped too, and no other fall
// begins before one has ground.
//
// The Plane of Sky's own rule (skyfall.go) is world 4's alone, and goes home.

const (
	// skyTwinsFallAfter is how long a fall lasts before the return: more than
	// a jump or a drop onto the isle takes, and far less than the 8 seconds of
	// either reset (chaseHeld, skyTwinsIdleGrace).
	skyTwinsFallAfter = 2500 * time.Millisecond

	// skyTwinsBelow is how far under the landing a player is below the isle.
	// All that can be walked to from the landing is at most 7 under it, and
	// the floors inside the isle's rock are 18 or more. A server with no
	// ground for the world tells a fall by this alone.
	skyTwinsBelow = float32(15)

	skyTwinsFallLine = "You fell from the isle. The winds carry you back to the landing."
)

// skyTwinsRoomLocked is the raid's instance that p is in, nil for none.
func (w *World) skyTwinsRoomLocked(p *Player) *dungeonInst {
	in := w.dungeons.insts[p.Instance]
	if in == nil || in.skyTwins == nil || w.dungeons.defs[in.def].World != p.World {
		return nil
	}
	return in
}

// skyTwinsOffLocked reports a place off the isle.
func (w *World) skyTwinsOffLocked(in *dungeonInst, x, y, z float32) bool {
	d := &w.dungeons.defs[in.def]
	return w.overNothingLocked(d.World, x, y, z, d.Entrance.Y-skyTwinsBelow)
}

// skyTwinsFallStepLocked reports whether u is from a fall off the isle, and so
// does not move p. It starts the fall's count, or ends it. Those from after
// the return start none, whatever the movement check's mode: the client has
// not heard of it, and is sent there again every mcResend. A burst the check
// is dropping itself is left to it. Must be called with the lock held.
func (w *World) skyTwinsFallStepLocked(p *Player, u *ClientUpdate, now time.Time) bool {
	in := w.skyTwinsRoomLocked(p)
	falls := in != nil && !p.IsDead() && !p.respawnPending() && !p.flyingNow(now) &&
		(!u.HasWorld || u.World == p.World) && w.skyTwinsOffLocked(in, u.X, u.Y, u.Z)
	if falls && p.twinsFallSent.IsZero() {
		sess := w.findSessionByEntityIDLocked(p.ServerID)
		falls = sess != nil && !sess.StateChannelsHeld() && // not loading the world
			!(p.mv.init && p.mv.snapping)
	}
	if !falls {
		p.twinsFallSince, p.twinsFallSent = time.Time{}, time.Time{}
		return false
	}
	if !p.twinsFallSent.IsZero() {
		if now.Sub(p.twinsFallSent) >= mcResend {
			p.twinsFallSent = now
			e := w.dungeons.defs[in.def].Entrance
			w.sendMoveBackLocked(p, p.World, e.X, e.Y, e.Z)
		}
		return true
	}
	if p.twinsFallSince.IsZero() {
		p.twinsFallSince = now
		log.Printf("Sky twins: %s falls from (%.1f, %.1f, %.1f), instance %d", p.Name, p.X, p.Y, p.Z, in.id)
	}
	return true
}

// skyTwinsFallsLocked returns the instance's players who have fallen for
// skyTwinsFallAfter, whether or not they still report. Must be called with the
// lock held.
func (w *World) skyTwinsFallsLocked(in *dungeonInst, now time.Time) {
	for _, p := range w.Players {
		if p.twinsFallSince.IsZero() || w.skyTwinsRoomLocked(p) != in {
			continue
		}
		if p.IsDead() || p.respawnPending() || p.flyingNow(now) {
			p.twinsFallSince = time.Time{}
			continue
		}
		if now.Sub(p.twinsFallSince) < skyTwinsFallAfter {
			continue
		}
		sess := w.findSessionByEntityIDLocked(p.ServerID)
		if sess == nil || sess.StateChannelsHeld() {
			continue // gone, or loading a world
		}
		p.twinsFallSince, p.twinsFallSent = time.Time{}, now
		if c := in.skyTwins.areaCast; c != nil && c.target == p.ServerID {
			c.caught = true
		}
		e := w.dungeons.defs[in.def].Entrance
		p.Facing = e.Facing
		w.putAtLocked(p, p.World, e.X, e.Y, e.Z)
		p.noteStood()
		p.mv.serverMoved(p, now, true)
		p.mv.snapping = true // nothing but its arrival is taken
		w.sendMoveBackLocked(p, p.World, e.X, e.Y, e.Z)
		w.sendColoredLocked(sess, skyTwinsFallLine, dungeonColour)
		log.Printf("Sky twins: %s returned to the landing, instance %d", p.Name, in.id)
	}
}

// skyTwinsFallenLocked reports that n is a twin and p, its target, is falling.
func (w *World) skyTwinsFallenLocked(n *NPC, p *Player) bool {
	return n.skyTwins != nil && !p.twinsFallSince.IsZero() && w.npcSharesLocked(n, p)
}

// skyTwinsChaseFallLocked is a twin's chase of a falling target, to where the
// server keeps it. The twin takes no step off the isle or past its leash, and
// does not give up. An unreachable target's count (chaseHeld) goes on, so
// falling doesn't stop it, but only runs out after the fall. It reports
// whether the target is in reach. Must be called with the lock held.
func (w *World) skyTwinsChaseFallLocked(npc *NPC, p *Player, now time.Time) bool {
	x, y, z, swimming := npc.X, npc.Y, npc.Z, npc.swimming
	inReach, _ := w.chaseLocked(npc, p.X, p.Y, p.Z, 0, 0, now)
	in := w.skyTwinsRoomLocked(p)
	off := in != nil && w.skyTwinsOffLocked(in, npc.X, npc.Y, npc.Z)
	if !off && distXZ(npc.X, npc.Z, npc.chase.fromX, npc.chase.fromZ) <= w.leashLocked(npc) {
		return inReach
	}
	w.SpatialIndex.Update(npc.ServerID, npc.X, npc.Z, x, z)
	npc.X, npc.Y, npc.Z, npc.swimming = x, y, z, swimming
	npc.chase.route = chaseRoute{} // it led from where the step ended
	npc.stopMoving()
	return distXZ(x, z, p.X, p.Z) <= npcReach(npc)
}
