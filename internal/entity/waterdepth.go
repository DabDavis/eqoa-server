package entity

import "time"

// waterdepth.go — a creature of the water fights at its enemy's depth. It kept its own (the bed's, for
// one spawned on it) and was in reach by the map alone, so a squid on a sea's bed bit a swimmer 23 over
// it (Live petition 6129, 2026-12-15: Marrow Maw, reach 9.5), who could not reach it. Now one in the water
// whose enemy is in the water too swims up or down to it at its run, and is in reach only when the two
// bodies are, their height counted. An enemy out of the water, the slime (its pools are a floor:
// water.go) and a creature that shoots are as they were.

// divesToLocked reports a creature of the water, in it, whose enemy at (x, y, z) is in the water: its
// depth follows its enemy's. Must be called with the lock held.
func (w *World) divesToLocked(npc *NPC, x, y, z float32) bool {
	return w.staysInWaterLocked(npc) && w.waterAtLocked(npc.World, x, y+bodyAbove, z) &&
		!w.slimeOnlyLocked(npc.World, npc.X, npc.Y+bodyAbove, npc.Z) &&
		!w.slimeOnlyLocked(npc.World, x, y+bodyAbove, z)
}

// diveLocked is the creature's step up or down to depth, its enemy's or as near it as its body stays in the water
// (diveDepthLocked), after its step across (inReach its
// answer; last and held its chase's last step and hold before it): in reach only with the height counted.
// One over or under its enemy that can come no nearer gives up at chaseHeld, as a chase the ground holds
// does. Must be called with the lock held.
func (w *World) diveLocked(npc *NPC, x, y, z, depth float32, inReach bool, last, held, now time.Time) (bool, bool) {
	if _, shooting := w.shootReachLocked(npc, distXZ(npc.X, npc.Z, x, z), x, y, z); shooting {
		return inReach, false
	}
	still := npc.rooted(now) || npc.castHeld(now) || w.aggro.holdsFor(npc.Name)
	dt := float32(0)
	if !last.IsZero() {
		dt = min(max(float32(now.Sub(last).Seconds()), 0), 0.5)
	}
	moved := still || dt == 0 || w.depthStepLocked(npc, depth, npc.chaseSpeed()*npc.snareFactor(now)*dt)
	if dist3(npc.X, npc.Y, npc.Z, x, y, z) <= npcReach(npc) {
		return inReach, false
	}
	if !inReach || moved {
		return false, false
	}
	if held.IsZero() {
		held = now
	}
	npc.chase.heldSince = held
	return false, now.Sub(held) >= chaseHeld
}

// depthStepLocked moves the creature up or down to y by at most step, in its water, over the floor under
// it and never up through one; it reports whether it moved. Must be called with the lock held.
func (w *World) depthStepLocked(npc *NPC, y, step float32) bool {
	to := npc.Y + min(max(y-npc.Y, -step), step)
	if f, ok := w.floorLocked(npc.World, npc.X, to, npc.Z); ok && f > to {
		if to > npc.Y {
			return false // a floor over it
		}
		to = min(f, npc.Y)
	}
	if absf(to-npc.Y) < 0.01 || !w.waterAtLocked(npc.World, npc.X, to+bodyAbove, npc.Z) {
		return false
	}
	npc.Y = to
	return true
}

// diveHomeLocked takes a creature on its way home back to the depth it left, step at a time. Must be
// called with the lock held.
func (w *World) diveHomeLocked(npc *NPC, step float32) {
	if npc.diving && !w.depthStepLocked(npc, npc.chase.fromY, step) {
		npc.diving = false
	}
}
