package entity

import (
	"log"
	"math"
	"time"
)

// openspot.go — a landing nobody stands on (Live petitions 7887 and 7834; the production server's log of
// 2026-12-26 to 28: 84 players hung in the air for five seconds or more, one for thirty minutes, half of them
// where the server had set them down).
//
// Every character is solid to CLIENT's walk and a floor to nobody (claude-notes/creature-collision-20261024.md): a
// capsule two tall and half a unit round, by its size, which the walk's sweep stops at and its floor sweep passes
// by. So a player set down on the very place another body stands on is over that body's head with no floor there:
// it falls, the fall's sweep stops at the head, 1.9 over the floor, and a walk that starts at a touch is pushed off
// it with its way across taken (VIWalkControl::Move), so it never gets off the head by itself. It hangs until the
// body under it goes. A spiritmaster's bind point, a coach's landing and a teleport orb's are each one place for
// everybody: the one in Highpass Hold hung eleven players.
//
// A landing that is taken is therefore moved to the nearest place round it that a body walks to from it and stands
// on free. One nobody stands on is left as it is, and so is one with no free place round it: hang.go looks after
// what is left.

const (
	openBody  float32 = 0.5  // a character's capsule's radius at size 1
	openTall  float32 = 2    // and its height
	openBall  float32 = 0.75 // the walk's ball round the middle (m_parm34, 0.6) and a little more
	openFirst float32 = 1.25 // the first ring looked at: two bodies of size 1 side by side
	openStep  float32 = 0.75 // a ring from the next
	openReach float32 = 6    // the last one
	openDirs          = 16   // places a ring
)

// solidBody is a character in the way: its place, its capsule's radius and its height.
type solidBody struct{ x, y, z, r, tall float32 }

// touches reports whether a body coming down at (x, z) with its middle from hi to lo meets it.
func (b solidBody) touches(x, z, lo, hi float32) bool {
	up := max(0, b.y-hi, lo-(b.y+b.tall))
	dx, dz, r := x-b.x, z-b.z, b.r+openBall
	return dx*dx+dz*dz+up*up < r*r
}

// solidsNearLocked is what is solid to p within r of (x, z) in world: the living characters its client would show
// it there (its own instance's in an instanced world), and the invisible boxes (BlockerBody) that shut a way. Must
// be called with the lock held.
func (w *World) solidsNearLocked(p *Player, world uint8, x, z, r float32, now time.Time) (bodies []solidBody, boxes []*NPC) {
	if w.SpatialIndex == nil {
		return nil, nil
	}
	add := func(bx, by, bz, size float32) {
		if size <= 0 {
			size = 1
		}
		if distXZ(bx, bz, x, z) <= r+openBody*size+openBall {
			bodies = append(bodies, solidBody{bx, by, bz, openBody * size, openTall * size})
		}
	}
	own := Instanced(world)
	for _, id := range w.SpatialIndex.QueryRadius(x, z, r+blockerLook) {
		if o := w.Players[id]; o != nil {
			// a GM's Toggle Invis hides a body that is still there; /gminvis's is in no other client's view
			if o != p && o.World == world && !o.IsDead() && !o.GMVanished && (!own || o.Instance == p.Instance) {
				add(o.X, o.Y, o.Z, o.Size)
			}
			continue
		}
		n := w.NPCs[id]
		if n == nil || n.World != world || n.Dead || n.hiddenAt(now) {
			continue
		}
		if own {
			if i := w.npcInstanceLocked(n); i != 0 && i != p.Instance {
				continue
			}
		}
		if uint32(n.ModelID) == BlockerBody {
			boxes = append(boxes, n)
			continue
		}
		add(n.X, n.Y, n.Z, n.Size)
	}
	return bodies, boxes
}

// OpenLanding is where player id is set down for a landing at (x, y, z) of world: there while no one stands on it,
// else the nearest free place round it. Must be called WITHOUT the lock.
func (w *World) OpenLanding(id EntityID, world uint8, x, y, z float32) (float32, float32, float32) {
	w.mu.Lock()
	defer w.mu.Unlock()
	p := w.Players[id]
	if p == nil {
		return x, y, z
	}
	now := time.Now()
	bodies, boxes := w.solidsNearLocked(p, world, x, z, openReach, now)
	f, ok := w.landFloorLocked(world, x, y, z)
	if !ok || !anyTouches(bodies, x, z, f+mcMiddle, max(f, y)+mcMiddle) {
		return x, y, z
	}
	ox, oy, oz, ok := w.openSpotLocked(world, x, f, z, openFirst, bodies, boxes)
	if !ok {
		log.Printf("Landing: someone stands where %s lands, (%.1f, %.1f, %.1f) world=%d, and no place round it is free", p.Name, x, y, z, world)
		return x, y, z
	}
	log.Printf("Landing: someone stands where %s lands, (%.1f, %.1f, %.1f) world=%d; set down beside, at (%.1f, %.1f, %.1f)",
		p.Name, x, y, z, world, ox, oy, oz)
	return ox, oy, oz
}

func anyTouches(bodies []solidBody, x, z, lo, hi float32) bool {
	for _, b := range bodies {
		if b.touches(x, z, lo, hi) {
			return true
		}
	}
	return false
}

// landFloorLocked is the floor a body at (x, y, z) comes down on: the nearest under it, or a hair over (the ground
// keeps a height to an eighth); false where the ground does not know the world or has none near. Must be called
// with the lock held.
func (w *World) landFloorLocked(world uint8, x, y, z float32) (float32, bool) {
	mg, ok := w.ground.(MoveGround)
	if !ok || !mg.Knows(world) {
		return 0, false
	}
	return mg.Support(world, x, y, z, mcFloorAbove, openTall+2)
}

// openSpotLocked is the nearest place to stand round the floor at (x, f, z) of world, from the ring at from out to
// openReach: a floor a body walks to from there (a pet's way: no wall, no fall, no low roof, no box shut across it),
// in nothing placed, out of the water and out of any teleport orb, that no one of bodies is on; of a ring's, the one
// nearest the landing's height. Its height is tripLandLift over its floor, as every landing's (triplanding.go). Must
// be called with the lock held and the ground set.
func (w *World) openSpotLocked(world uint8, x, f, z, from float32, bodies []solidBody, boxes []*NPC) (ox, oy, oz float32, ok bool) {
	if w.waterAtLocked(world, x, f+bodyAbove, z) {
		return 0, 0, 0, false // it swims there
	}
	eg, _ := w.ground.(embedGround)
	man := &NPC{World: world, Owner: 1, Size: 1, X: x, Y: f, Z: z} // a pet's way over the ground (followWalker)
	for d := from; d <= openReach; d += openStep {
		best := float32(math.Inf(1))
		for i := 0; i < openDirs; i++ {
			sin, cos := math.Sincos(2 * math.Pi * float64(i) / openDirs)
			px, pz := x+d*float32(sin), z+d*float32(cos)
			h, _, _, found := w.standLocked(world, px, f, pz)
			off := absf(h - f)
			if !found || off >= best ||
				anyTouches(bodies, px, pz, h+mcMiddle, h+mcMiddle) ||
				eg != nil && eg.Embedded(world, px, h, pz, mcMiddle, mcClear) ||
				w.waterAtLocked(world, px, h+bodyAbove, pz) || w.orbAtLocked(world, px, h, pz) != nil ||
				boxShut(boxes, x, f+mcMiddle, z, px, h+mcMiddle, pz) ||
				!w.legFromLocked(man, x, f, z, px, pz, nil, legRoute) {
				continue
			}
			ox, oy, oz, ok, best = px, h+tripLandLift, pz, true, off
		}
		if ok {
			return ox, oy, oz, true
		}
	}
	return 0, 0, 0, false
}

// boxShut reports whether the way from (x0, y0, z0) to (x1, y1, z1) goes into one of the boxes.
func boxShut(boxes []*NPC, x0, y0, z0, x1, y1, z1 float32) bool {
	for _, n := range boxes {
		size := n.Size
		if size <= 0 {
			size = 1
		}
		if segmentEntersBox(n, size*blockerHalf, x0, y0, z0, x1, y1, z1) {
			return true
		}
	}
	return false
}
