package entity

import (
	"log"
	"time"
)

// hang.go — a player hung in the air is set down (Live petitions 7887 and 7834; openspot.go has the numbers).
//
// CLIENT's walk hangs a body two ways. On another's head (openspot.go). And wedged: by a stair's end wall in Halas,
// between two rocks in Blackburrow, the walk's ball touches on more than one side with no floor under it and no
// headroom over the one it would take, and a step that finds that room too low puts the body back where it was
// (VIWalkControl::Move: `if (head.y - floor.y < m_parm30) to = from`). Either way the walk sets no floor bit (0x1)
// and, its sweep stopped, sets the contact bit (0x2), at the same place report after report, some ten a second for
// the first ten seconds and then hardly any. The player can do nothing about it but /stuck, or wait.
//
// A body that hangs so for hangFor is set down beside it: out of what it is wedged in (ground's Free), or on the
// nearest free place round it (openSpotLocked), further out if that did not free it, then where it last stood. One
// that none of these frees is told of /stuck. A body the walk has a floor for is never touched.

const (
	hangFor     = 2 * time.Second  // a fall slides along what it touches, and is past it sooner
	hangReports = 5                // in that time, at least
	hangAcross  = 0.3              // how far a hung body moves across...
	hangUp      = 1                // ...and up and down: it bounces on a head
	hangAgain   = 30 * time.Second // hung again this soon: the same hang
	hangTries   = 3
	hangTell    = time.Minute
)

// hangLine is said to a player nothing sets down (ours).
const hangLine = "You seem to be stuck. Type /stuck to be taken home."

// hangState is a player's hang as its reports show it.
type hangState struct {
	since   time.Time // since when at (x, y, z); zero: it does not hang
	n       int       // reports of it
	x, y, z float32
	tries   int // times it was set down for this hang
	triedAt time.Time
	toldAt  time.Time
}

// footing reports walker flags of a body with a floor of its own or in a liquid: the contact bit alone is neither.
func footing(flags uint32) bool {
	return flags&(walkFlagFloor|walkFlagsSubmerged|walkFlagsAtSurface) != 0
}

// hangStepLocked follows a report just taken (its place is the player's): a body that has hung at one place for
// hangFor is set down. One that flies is not judged (st.init). Must be called with the lock held.
func (w *World) hangStepLocked(p *Player, u *ClientUpdate, take bool, now time.Time) {
	st := &p.mv
	h := &st.hang
	if !take || !st.init || st.pending || !u.HasWalkFlags || u.WalkFlags&walkFlagContact == 0 || footing(u.WalkFlags) ||
		p.IsDead() || w.onDeckLocked(p.World, p.X, p.Y, p.Z) {
		h.since = time.Time{}
		return
	}
	if h.since.IsZero() || distXZ(h.x, h.z, p.X, p.Z) > hangAcross || absf(h.y-p.Y) > hangUp {
		h.since, h.n, h.x, h.y, h.z = now, 0, p.X, p.Y, p.Z
	}
	h.n++
	hung := now.Sub(h.since)
	if hung < hangFor || h.n < hangReports {
		return
	}
	if now.Sub(h.triedAt) > hangAgain {
		h.tries = 0
	}
	x, y, z, where, ok := w.unhangLocked(p, h.tries, now)
	if !ok {
		if now.Sub(h.toldAt) >= hangTell {
			h.toldAt = now
			log.Printf("MOVECHECK hangs: %s for %.1f s (%d reports, flags %#x) at (%.1f, %.1f, %.1f) world %d, nowhere to set it down (try %d)",
				p.Name, hung.Seconds(), h.n, u.WalkFlags, p.X, p.Y, p.Z, p.World, h.tries+1)
			if sess := w.sessionOfLocked(p); sess != nil {
				w.sendChatToSession(sess, hangLine)
			}
		}
		return
	}
	log.Printf("MOVECHECK set down: %s hung %.1f s (%d reports, flags %#x) at (%.1f, %.1f, %.1f) world %d, to (%.1f, %.1f, %.1f) %s",
		p.Name, hung.Seconds(), h.n, u.WalkFlags, p.X, p.Y, p.Z, p.World, x, y, z, where)
	h.since, h.tries, h.triedAt = time.Time{}, h.tries+1, now
	w.setDownLocked(p, x, y, z, "hung in the air", now)
}

// unhangLocked is where p, hung where it is, is set down on the try-th go (0 first). Must be called with the lock
// held.
func (w *World) unhangLocked(p *Player, try int, now time.Time) (x, y, z float32, where string, ok bool) {
	if try >= hangTries {
		return 0, 0, 0, "", false
	}
	world := p.World
	bodies, boxes := w.solidsNearLocked(p, world, p.X, p.Z, openReach, now)
	if eg, is := w.ground.(embedGround); is && try == 0 && eg.Embedded(world, p.X, p.Y, p.Z, mcMiddle, mcClear) {
		if fx, fy, fz, _, free := eg.Free(world, p.X, p.Y, p.Z, mcMiddle, mcClear, 0); free &&
			!anyTouches(bodies, fx, fz, fy+mcMiddle, fy+mcMiddle) && !boxShut(boxes, p.X, p.Y+mcMiddle, p.Z, fx, fy+mcMiddle, fz) {
			return fx, fy + tripLandLift, fz, "clear of what held it", true
		}
	}
	if f, on := w.landFloorLocked(world, p.X, p.Y, p.Z); on && try < hangTries-1 {
		if x, y, z, ok = w.openSpotLocked(world, p.X, f, p.Z, openFirst+2*openStep*float32(try), bodies, boxes); ok {
			return x, y, z, "beside it", true
		}
	}
	if p.HasStood && p.StoodWorld == world && (distXZ(p.StoodX, p.StoodZ, p.X, p.Z) > hangAcross || absf(p.StoodY-p.Y) > hangUp) {
		there, _ := w.solidsNearLocked(p, world, p.StoodX, p.StoodZ, 0, now)
		if !anyTouches(there, p.StoodX, p.StoodZ, p.StoodY+mcMiddle, p.StoodY+mcMiddle) {
			return p.StoodX, p.StoodY + tripLandLift, p.StoodZ, "where it last stood", true
		}
	}
	return 0, 0, 0, "", false
}
