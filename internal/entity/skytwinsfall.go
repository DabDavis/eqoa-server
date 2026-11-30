package entity

import (
	"fmt"
	"log"
	"time"

	"github.com/eqoa/server/internal/session"
)

// skytwinsfall.go — a fall off the Sky Twins' isle ends at the raid's landing,
// with all aggro kept (the owner, 2026-11-28: "return them to the raid
// landing, they keep agro unless they die (so they cant use jumping off as a
// means to abuse boss mechanics)"). A second in a pull kills (the owner:
// "Second fall kills"), a Hardcore character for good ("Permanent").
//
// A player in the raid falls while its reports have no ground under them, or
// are below the isle. Those reports do not move it: until one has ground
// again, the server keeps it where it was before the first. So a twin goes on
// hitting it there, a breath lands as if it had not jumped, a rampage reaches
// it until its return, its pets stay on the isle, and no twin is led off the
// edge. After skyTwinsFallAfter it is put at the landing. Nothing else of the
// player or of the fight changes. Its client may go on reporting that fall
// until it hears of the return, so those reports are dropped too, and no other
// fall begins before one has ground. A dead player's body stays where it is in
// the same way.
//
//   - A client that has ground between its reports of a fall, but for no more
//     than skyTwinsFallGap, is still in the fall: it can't put off its return.
//   - A report off the isle after the server has moved the player (a summon)
//     is from before the move, so it starts no fall, and a fall under way is
//     over. The client is sent to where the server has it, first after
//     skyTwinsFallAfter, as its fall may be a real one.
//   - A travel the server has already taken (a summon's Yes) goes first.
//   - A twin whose target falls gives up no fight and takes no step off the
//     isle or past its leash, but once it has been held back so for chaseHeld,
//     it gives up (skyTwinsHeld). A real fall never holds it so long.
//   - Where the ground has no floor at the landing itself (an unreadable or a
//     wrong bake), a fall goes by height alone, as with no ground.
//
// A fall COUNTS, for what a second one does, only with every sign of a real
// one, as lag, a bad floor or a fault of the client must cost no one a life.
// Any other is only a return. The log says why it didn't count, or what it
// counted by. It counts only if
//   - it was in a pull throughout, and its player is no visiting GM;
//   - the server had not moved its player for mcResend, nor sent its client
//     to its place, by its movement check or again, and the client had been
//     seen where it was last put. One late report of ground can come from
//     before the client heard of a move, so a report alone shows nothing;
//   - the ground is known, with no floor at any height where it began;
//   - the client had its floor until then, and said so (every report of
//     CLIENT's has its walker's flags): it had feet on or over one, and was
//     not in the air with a floor at its feet and no jump, nor under one after
//     a jump. CLIENT stands on any floor from mcMiddle over its feet to 0.6
//     under them, but a fast body can be further over ground that falls away
//     (skyTwinsFloorUnder). After a run downhill, a jump's first report can be
//     lower than the last one standing, but a later one shows its rise;
//   - its reports after the first all say it is in the air. They go down step
//     by step, none far from the one before, to well under where the server
//     keeps the player, and still come as it ends. One that says it stands is
//     on a floor the server does not have, as down a slope.
//
// A client that loses its floor within about a report of the edge looks as one
// that ran off it, and counts as one. So can one a little further in, if
// reports are lost or its flags come late.
//
// A player's counted fall that begins less than skyTwinsFallAgain after its
// last counted one ended kills it, by an ordinary death where the server keeps
// it, on the isle: it loses its aggro, and no creature is blamed. Each counted
// fall, deadly or not, starts that time again, and the twins' reset alone
// clears it. A GM's #testmode is returned instead.
//
// The Plane of Sky's own rule (skyfall.go) is world 4's alone, and goes home.

const (
	// skyTwinsFallAfter is how long a fall lasts before the return: more than
	// a jump or a drop onto the isle takes, and far less than the 8 seconds of
	// either reset (chaseHeld, skyTwinsIdleGrace).
	skyTwinsFallAfter = 2500 * time.Millisecond

	// skyTwinsFallGap is how long a client must have ground before a report
	// without it begins a fall of its own.
	skyTwinsFallGap = 250 * time.Millisecond

	// skyTwinsBelow is how far under the landing a player is below the isle.
	// All that can be walked to from the landing is at most 7 under it, and
	// the floors inside the isle's rock are 18 or more. A server with no
	// ground for the world tells a fall by this alone.
	skyTwinsBelow = float32(15)

	// skyTwinsFallAgain is how soon after a counted fall another kills.
	skyTwinsFallAgain = 5 * time.Minute

	// A counted fall's first report is at most skyTwinsFallUnder under where
	// the server keeps the player. skyTwinsFallLower or more are each lower
	// than the one before, down to skyTwinsFallDeep or more under that place.
	// None is further than skyTwinsFallStride from the one before, across or
	// up and down, and the last is no older than skyTwinsFallHeard as it ends.
	// By its return, a real fall is about 35 under, in some 25 reports.
	skyTwinsFallUnder  = float32(2.5)
	skyTwinsFallDeep   = float32(10)
	skyTwinsFallLower  = 5
	skyTwinsFallStride = float32(15)
	skyTwinsFallHeard  = 600 * time.Millisecond

	// A client in the air has lost its floor if it has one at most
	// skyTwinsFloorUnder under its feet, and no jump. A jump is a report
	// higher than the one before and over skyTwinsRise over its floor, or one
	// in the air over skyTwinsJumpRise higher than another in the air.
	skyTwinsFloorUnder = float32(1.2)
	skyTwinsRise       = float32(0.05)
	skyTwinsJumpRise   = float32(0.25)

	// skyTwinsAnyHeight is more than any floor of the world is over or under
	// the landing.
	skyTwinsAnyHeight = float32(4000)

	// skyTwinsHeldGap is how long a twin goes without being held back before
	// the time it has been starts again.
	skyTwinsHeldGap = time.Second
)

// The fall's lines (ours).
const (
	skyTwinsFallLine    = "You fell from the isle. The winds carry you back to the landing."
	skyTwinsFallWarning = " Fall again within 5 minutes and you die."
	skyTwinsFallForGood = " You are Hardcore, so that death is permanent."
	skyTwinsFallDeath   = "You fell from the isle again within 5 minutes, and the fall kills you."
)

// skyTwinsFall is a player's fall off the isle.
type skyTwinsFall struct {
	since time.Time  // when it began, zero while the player does not fall
	why   string     // why it doesn't count, known as it began, "" for nothing
	first [3]float32 // its first report
	last  [3]float32 // its last
	heard time.Time  // when that came
	lower int        // its reports lower than the one before
	torn  bool       // one was too far from the one before
	stood bool       // one after the first did not say it was in the air

	// ended is when a report with ground last ended a fall, which began at
	// began.
	ended, began time.Time

	// sent is mcResend before the client is next sent to where the server has
	// the player, after a return or a move of the server's. Until a report
	// has ground, they are of the old fall.
	sent time.Time

	// at is where the server had the player after its last report
	// (ApplyClientUpdate), and all through a fall. If it's elsewhere now, the
	// server has moved it.
	at [3]float32
}

// skyTwinsStance is what else a fall's count goes by. No report, fall or
// return clears moved.
type skyTwinsStance struct {
	moved  time.Time // when the server was last seen to have moved the player, but for a return
	landed time.Time // when a return last put it at the landing
	away   bool      // its client has not been seen there since

	told bool // its last report on the isle said whether it stood

	// In the air since it last stood, by its client's word:
	y      float32 // how high its last report was
	air    bool    // and whether it was in the air
	jumped bool    // it rose off its floor
	lost   bool    // it had a floor at its feet and no jump, or was under one
}

// skyTwinsHeld is how long a twin has been kept from giving up its falling
// target, or from a step after it.
type skyTwinsHeld struct{ since, last time.Time }

// over notes the twin held back now, and reports whether it has been for too
// long.
func (h *skyTwinsHeld) over(now time.Time) bool {
	if now.Sub(h.last) > skyTwinsHeldGap {
		h.since = now
	}
	h.last = now
	return now.Sub(h.since) >= chaseHeld
}

// skyTwinsRoomLocked is the raid's instance that p is in, nil for none.
func (w *World) skyTwinsRoomLocked(p *Player) *dungeonInst {
	in := w.dungeons.insts[p.Instance]
	if in == nil || in.skyTwins == nil || w.dungeons.defs[in.def].World != p.World {
		return nil
	}
	return in
}

// skyTwinsGroundLocked is the ground of the raid's world, nil unless it has a
// floor at the landing.
func (w *World) skyTwinsGroundLocked(in *dungeonInst) MoveGround {
	d := &w.dungeons.defs[in.def]
	mg, ok := w.ground.(MoveGround)
	if !ok || !mg.Knows(d.World) {
		return nil
	}
	if _, ok := mg.Support(d.World, d.Entrance.X, d.Entrance.Y, d.Entrance.Z, mcMiddle, skyTwinsBelow); !ok {
		return nil
	}
	return mg
}

// skyTwinsOffLocked reports a place off the isle: CLIENT's own look for its
// floor starts at the body's middle, so one a little under its floor is on it.
func (w *World) skyTwinsOffLocked(in *dungeonInst, x, y, z float32) bool {
	d := &w.dungeons.defs[in.def]
	bottom := d.Entrance.Y - skyTwinsBelow
	return w.overNothingLocked(d.World, x, y, z, mcMiddle, bottom) && (y < bottom || w.skyTwinsGroundLocked(in) != nil)
}

// skyTwinsTorn reports two reports in a row too far apart to be a fall's.
func skyTwinsTorn(a, b [3]float32) bool {
	return distXZ(a[0], a[2], b[0], b[2]) > skyTwinsFallStride || absf(a[1]-b[1]) > skyTwinsFallStride
}

// skyTwinsStandLocked notes what a report on the isle says of its client: that
// it is at the landing, or in the air, and how it got there. Must be called
// with the lock held.
func (w *World) skyTwinsStandLocked(in *dungeonInst, p *Player, u *ClientUpdate) {
	s, d := &p.twinsStance, &w.dungeons.defs[in.def]
	if distXZ(u.X, u.Z, d.Entrance.X, d.Entrance.Z) <= mcArriveAcr {
		s.away = false
	}
	y, air := s.y, s.air
	s.y, s.told, s.air = u.Y, u.HasWalkFlags, u.HasWalkFlags && !Standing(u.WalkFlags)
	if !u.HasWalkFlags || Standing(u.WalkFlags) {
		s.jumped, s.lost = false, false
		return
	}
	mg := w.skyTwinsGroundLocked(in)
	if mg == nil {
		return
	}
	floor, near := mg.Support(d.World, u.X, u.Y, u.Z, mcMiddle, skyTwinsFloorUnder)
	switch {
	case air && u.Y > y+skyTwinsJumpRise:
		s.jumped, s.lost = true, false // nothing else goes up in the air
	case u.Y > y && (!near || u.Y > floor+skyTwinsRise):
		s.jumped = true
	}
	s.lost = s.lost || near && (!s.jumped || u.Y < floor-skyTwinsRise)
}

// skyTwinsMovedAt is when the server was last seen to have moved p, or sent its
// client to its place, but for a return's first sending.
func (p *Player) skyTwinsMovedAt() time.Time {
	s := &p.twinsStance
	// the movement check's, sent again or not. An arrival does not clear
	// pendFixAt, as it does pending: an old report near the place can be
	// taken for one
	if p.mv.init && p.mv.pendFixAt.After(s.moved) && !p.mv.pendFixAt.Equal(s.landed) {
		return p.mv.pendFixAt
	}
	return s.moved
}

// skyTwinsDoubtLocked is why p's fall, which begins at since with a report of
// here, does not count (the file's doc), "" for nothing known yet. Must be
// called with the lock held.
func (w *World) skyTwinsDoubtLocked(in *dungeonInst, p *Player, here [3]float32, since time.Time) string {
	f, s, d, mg := &p.twinsFall, &p.twinsStance, &w.dungeons.defs[in.def], w.skyTwinsGroundLocked(in)
	switch {
	case !in.skyTwins.active || in.skyTwins.completed:
		return "no pull throughout"
	case p.visitsRaid(in.id):
		return "a visiting GM"
	case since.Sub(p.skyTwinsMovedAt()) < mcResend || s.away || p.mv.init && p.mv.pending:
		return "moved by the server too shortly before"
	case mg == nil:
		return "no ground known"
	case !s.told:
		return "its client doesn't say whether it stood"
	}
	if _, floor := mg.Support(d.World, here[0], d.Entrance.Y, here[2], skyTwinsAnyHeight, skyTwinsAnyHeight); floor {
		return "a floor somewhere over or under it"
	}
	lost := s.lost && !(s.air && here[1] > s.y+skyTwinsJumpRise) // but for a jump it first shows now
	if _, footed := mg.Support(d.World, f.at[0], f.at[1], f.at[2], mcFloorAbove, f.at[1]-d.Entrance.Y+skyTwinsBelow); lost || !footed {
		return "its client had lost its floor"
	}
	if skyTwinsTorn(f.at, here) || f.at[1]-here[1] > skyTwinsFallUnder {
		return "its first report is too far off"
	}
	return ""
}

// skyTwinsFallStepLocked reports whether u is from a fall off the isle, and so
// does not move p. It starts the fall, goes on with it, or ends it. A burst
// the movement check is dropping itself is left to it. Must be called with the
// lock held.
func (w *World) skyTwinsFallStepLocked(p *Player, u *ClientUpdate, now time.Time) bool {
	in, f := w.skyTwinsRoomLocked(p), &p.twinsFall
	if in == nil {
		*f = skyTwinsFall{}
		return false
	}
	moved := f.at != [3]float32{p.X, p.Y, p.Z}
	if moved {
		p.twinsStance.moved = now
	}
	here := !u.HasWorld || u.World == p.World
	if !here || !w.skyTwinsOffLocked(in, u.X, u.Y, u.Z) {
		if here {
			w.skyTwinsStandLocked(in, p, u)
		}
		ended, began := f.ended, f.began
		if !f.since.IsZero() {
			ended, began = now, f.since
		}
		*f = skyTwinsFall{ended: ended, began: began}
		return false
	}
	if p.IsDead() || p.respawnPending() {
		*f = skyTwinsFall{}
		return true
	}
	if p.flyingNow(now) {
		*f = skyTwinsFall{}
		return false
	}
	if !f.sent.IsZero() {
		if now.Sub(f.sent) >= mcResend {
			f.sent = now
			w.skyTwinsSendLocked(in, p, now)
		}
		return true
	}
	if moved {
		log.Printf("Sky twins: %s reports a fall from before the server moved it to (%.1f, %.1f, %.1f), instance %d",
			p.Name, p.X, p.Y, p.Z, in.id)
		*f = skyTwinsFall{sent: now.Add(skyTwinsFallAfter - mcResend)}
		return true
	}
	sess := w.findSessionByEntityIDLocked(p.ServerID)
	if sess == nil || sess.StateChannelsHeld() || // loading the world
		p.mv.init && p.mv.snapping {
		*f = skyTwinsFall{}
		return false
	}
	at := [3]float32{u.X, u.Y, u.Z}
	if !f.since.IsZero() {
		f.torn = f.torn || skyTwinsTorn(f.last, at)
		f.stood = f.stood || !u.HasWalkFlags || Standing(u.WalkFlags)
		if at[1] < f.last[1] {
			f.lower++
		}
		f.last, f.heard = at, now
		return true
	}
	since := now
	if !f.ended.IsZero() && now.Sub(f.ended) <= skyTwinsFallGap {
		since = f.began
	}
	*f = skyTwinsFall{since: since, why: w.skyTwinsDoubtLocked(in, p, at, since), first: at, last: at, heard: now, at: f.at}
	log.Printf("Sky twins: %s falls from (%.1f, %.1f, %.1f), instance %d", p.Name, p.X, p.Y, p.Z, in.id)
	return true
}

// skyTwinsUncountedLocked is why p's fall, ending now, does not count (the
// file's doc), "" when it does. Must be called with the lock held.
func (w *World) skyTwinsUncountedLocked(in *dungeonInst, p *Player, now time.Time) string {
	f := &p.twinsFall
	switch {
	case f.why != "":
		return f.why
	case !in.skyTwins.active || in.skyTwins.completed:
		return "no pull throughout"
	case f.torn:
		return "its reports jump about"
	case f.stood:
		return "its client doesn't say it is in the air"
	case f.lower < skyTwinsFallLower || f.last[1] > f.at[1]-skyTwinsFallDeep:
		return "too little of it reported"
	case now.Sub(f.heard) > skyTwinsFallHeard:
		return "its client has gone quiet"
	}
	return ""
}

// skyTwinsFallsLocked ends the instance's falls that have lasted
// skyTwinsFallAfter, whether or not their players still report. Must be called
// with the lock held.
func (w *World) skyTwinsFallsLocked(in *dungeonInst, now time.Time) {
	for _, p := range w.Players {
		f := &p.twinsFall
		if f.since.IsZero() || w.skyTwinsRoomLocked(p) != in {
			continue
		}
		at := [3]float32{p.X, p.Y, p.Z}
		switch {
		case p.IsDead() || p.respawnPending() || p.flyingNow(now):
			*f = skyTwinsFall{at: at}
			continue
		case f.at != at: // the server has moved it: what it still reports is from before
			p.twinsStance.moved = now
			*f = skyTwinsFall{sent: now.Add(skyTwinsFallAfter - mcResend), at: at}
			continue
		case now.Sub(f.since) < skyTwinsFallAfter || w.travelDueLocked(p):
			continue
		}
		sess := w.findSessionByEntityIDLocked(p.ServerID)
		if sess == nil || sess.StateChannelsHeld() {
			continue // gone, or loading a world
		}
		twins, why, fall := in.skyTwins, w.skyTwinsUncountedLocked(in, p, now), *f
		log.Printf("Sky twins: %s's fall of %v, instance %d: kept at %.1f, reports %.1f to %.1f, %d of them lower, the last %v ago, the server's last move %s",
			p.Name, now.Sub(fall.since), in.id, fall.at, fall.first, fall.last, fall.lower, now.Sub(fall.heard), skyTwinsAgo(p.skyTwinsMovedAt(), fall.since))
		*f = skyTwinsFall{sent: now, at: at}
		line, note := skyTwinsFallLine, "not counted: "+why
		if why == "" {
			last, again := twins.fell[p.CharServerID]
			if twins.fell == nil {
				twins.fell = map[uint32]time.Time{}
			}
			twins.fell[p.CharServerID] = now
			if again && fall.since.Sub(last) < skyTwinsFallAgain && w.skyTwinsFallKillsLocked(sess, p, in, now) {
				continue
			}
			note = "counted"
			if line += skyTwinsFallWarning; p.HardcoreBound() {
				line += skyTwinsFallForGood
			}
		}
		if c := twins.areaCast; c != nil && c.target == p.ServerID {
			c.caught = true
		}
		w.skyTwinsLandLocked(in, p, now)
		w.sendColoredLocked(sess, line, dungeonColour)
		log.Printf("Sky twins: %s returned to the landing, instance %d (%s)", p.Name, in.id, note)
	}
}

// skyTwinsAgo says how long before a fall that began at since something was.
func skyTwinsAgo(at, since time.Time) string {
	if at.IsZero() {
		return "not known"
	}
	return fmt.Sprintf("%v before it", since.Sub(at).Round(time.Millisecond))
}

// skyTwinsFallKillsLocked is a second fall's death. It reports whether the
// player died. Must be called with the lock held.
func (w *World) skyTwinsFallKillsLocked(sess *session.Session, p *Player, in *dungeonInst, now time.Time) bool {
	w.sendColoredLocked(sess, skyTwinsFallDeath, dungeonColour)
	p.setDeathCause(CauseFall, "a fall") // hardcore.go
	w.playerDiedLocked(sess, p, now)
	if !p.respawnPending() {
		p.setDeathCause("", "") // stopped (#testmode): not its next death's
		return false
	}
	p.twinsFall = skyTwinsFall{at: p.twinsFall.at}
	log.Printf("Sky twins: %s died of a second fall within %v, instance %d", p.Name, skyTwinsFallAgain, in.id)
	return true
}

// skyTwinsLandLocked puts p at the landing, and its client with it. Must be
// called with the lock held.
func (w *World) skyTwinsLandLocked(in *dungeonInst, p *Player, now time.Time) {
	e := w.dungeons.defs[in.def].Entrance
	p.Facing = e.Facing
	w.putAtLocked(p, p.World, e.X, e.Y, e.Z)
	p.twinsFall.at = [3]float32{p.X, p.Y, p.Z}
	p.twinsStance.landed, p.twinsStance.away = now, true
	p.noteStood()
	p.mv.serverMoved(p, now, true)
	p.mv.snapping = true // nothing but its arrival is taken
	w.sendMoveBackLocked(p, p.World, e.X, e.Y, e.Z)
}

// skyTwinsSendLocked sends p's client to where the server has it, or both to
// the landing if that is off the isle. Must be called with the lock held.
func (w *World) skyTwinsSendLocked(in *dungeonInst, p *Player, now time.Time) {
	if w.skyTwinsOffLocked(in, p.X, p.Y, p.Z) {
		w.skyTwinsLandLocked(in, p, now)
		return
	}
	p.twinsStance.moved = now
	w.sendMoveBackLocked(p, p.World, p.X, p.Y, p.Z)
}

// skyTwinsFallenLocked reports that n is a twin and p, its target, is falling.
func (w *World) skyTwinsFallenLocked(n *NPC, p *Player) bool {
	return n.skyTwins != nil && !p.twinsFall.since.IsZero() && w.npcSharesLocked(n, p)
}

// skyTwinsChaseFallLocked is a twin's chase of a falling target, to where the
// server keeps it. It reports whether the target is in reach, and whether the
// twin gives up, which it does only once it has been held back too long (the
// file's doc). An unreachable target's count (chaseHeld) goes on, so falling
// doesn't stop it. Must be called with the lock held.
func (w *World) skyTwinsChaseFallLocked(npc *NPC, p *Player, now time.Time) (inReach, giveUp bool) {
	x, y, z, swimming, under, wasUnder := npc.X, npc.Y, npc.Z, npc.swimming, npc.under, npc.wasUnder
	inReach, giveUp = w.chaseLocked(npc, p.X, p.Y, p.Z, 0, 0, now)
	in := w.skyTwinsRoomLocked(p)
	if in != nil && w.skyTwinsOffLocked(in, npc.X, npc.Y, npc.Z) ||
		distXZ(npc.X, npc.Z, npc.chase.fromX, npc.chase.fromZ) > w.leashLocked(npc) {
		w.SpatialIndex.Update(npc.ServerID, npc.X, npc.Z, x, z)
		npc.X, npc.Y, npc.Z, npc.swimming, npc.under, npc.wasUnder = x, y, z, swimming, under, wasUnder
		npc.chase.route = chaseRoute{} // it led from where the step ended
		npc.stopMoving()
		inReach = distXZ(x, z, p.X, p.Z) <= npcReach(npc)
	} else if !giveUp {
		return inReach, false
	}
	f := npc.skyTwins
	return inReach, f.held[f.index(npc)].over(now)
}
