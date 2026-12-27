package entity

import "math"

// An NPC moving, as CLIENT moves one (VICreatureEntity: decomp
// vicreatureentity.cpp, viaiextrapolate.cpp). A creature that does not run
// its own walk control (byte 141, m_p255, 0: every NPC) is carried along its
// velocity (bytes 40-42) between updates and dropped onto the ground within
// 1.5 above or below the height it was sent (ExtrapolateMove,
// ExtrapolateGround), and its sprite plays byte 58 as a VICSpriteAnimID
// (UpdateCreatures' SetLocomotion): 0 standing, 1 walking, 3 running, 14
// dead. The reference server's wandering creatures walk at 5.0 units a second with 1
// and stand with 0, the velocity zero
// (pcaps/ps2_sandstorm_1min10secs.pcap: bears, a lioness, a lavacrawler).

// The animations byte 58 plays (anim-slot-semantics.md, the CPlayList
// slots shared by the humanoid sets).
const (
	LocoStand byte = 0
	LocoWalk  byte = 1
	LocoRun   byte = 3
	// LocoSwim and LocoTread are the liquid's, as CLIENT's own walk plays
	// them (VIWalkControl::UpdateLocomotion's liquid branch): 12 swimming
	// (moving or turning), 13 treading water (water.go's swimmers)
	LocoSwim  byte = 12
	LocoTread byte = 13
)

// NPCWalkSpeed is a creature's walking pace, the reference server's (5.0 to 5.2 units a
// second on every wandering creature recorded), and a man's; a body with a shorter
// stride goes slower (bodywalk.go). NPCRunFrom is the speed from which a move plays
// the run instead.
const (
	NPCWalkSpeed float32 = 5.0
	NPCRunFrom   float32 = 7.0
)

// stepNPCToward moves npc dt seconds at speed (units a second) toward (x, z)
// on the ground plane, set on the floor there when the world has its ground
// (groundnpc.go), else its height kept: its velocity, facing and animation
// those of the move (a walk, or the run from NPCRunFrom), the spatial index
// updated. Within this step's reach it stops there and reports true. Must
// be called with the lock held.
func (w *World) stepNPCToward(npc *NPC, x, z, speed, dt float32) (arrived bool) {
	oldX, oldZ := npc.X, npc.Z
	arrived, moved := w.stepAloneLocked(npc, x, z, speed, dt)
	if moved && w.SpatialIndex != nil {
		w.SpatialIndex.Update(npc.ServerID, oldX, oldZ, npc.X, npc.Z)
	}
	return arrived
}

// stepAloneLocked is stepNPCToward's step, all but the spatial index's, its
// caller's to keep when it reports a step taken: of the world it only reads,
// and it writes npc alone (the wander's workers: roam.go). Must be called with
// the lock held.
func (w *World) stepAloneLocked(npc *NPC, x, z, speed, dt float32) (arrived, moved bool) {
	dx, dz := x-npc.X, z-npc.Z
	dist := float32(math.Sqrt(float64(dx*dx + dz*dz)))
	oldX, oldZ := npc.X, npc.Z
	if speed <= 0 || dt <= 0 {
		npc.stopMoving()
		return dist == 0, false
	}
	oldY, oldSwim := npc.Y, npc.swimming
	step := speed * dt
	if dist <= step {
		npc.X, npc.Z = x, z
		if w.intoGroundLocked(npc, w.groundNPCLocked(npc)) || w.movedUnderLocked(npc) {
			// into the ground, or under a floor (groundnpc.go): not taken
			npc.X, npc.Y, npc.Z, npc.swimming, npc.under = oldX, oldY, oldZ, oldSwim, npc.wasUnder
			npc.stopMoving()
			return false, false
		}
		if dist > 0 {
			npc.Facing = headingTo(dx, dz)
		}
		npc.stopMoving()
		return true, true
	}
	ux, uz := dx/dist, dz/dist
	npc.X += ux * step
	npc.Z += uz * step
	if w.intoGroundLocked(npc, w.groundNPCLocked(npc)) || w.movedUnderLocked(npc) {
		// into the ground, or under a floor (groundnpc.go): not taken
		npc.X, npc.Y, npc.Z, npc.swimming, npc.under = oldX, oldY, oldZ, oldSwim, npc.wasUnder
		npc.stopMoving()
		return false, false
	}
	npc.setMoving(ux, uz, dx, dz, speed)
	return false, true
}

// legStepLocked is a wandering creature's step along the leg it walks
// (roam.go): stepAloneLocked's, its height read off the leg's floor as the
// leg's check found it (roamState.legY) rather than asked of the ground at
// each step, which was most of a step's cost with players about
// (claude-notes/server-tick-profile-20261103.md); the ground is still asked
// at the leg's end, and wherever the leg cannot say. Must be called with the
// lock held.
func (w *World) legStepLocked(npc *NPC, speed, dt float32) (arrived, moved bool) {
	if npc.strideOnLeg(speed, dt) {
		return false, true
	}
	return w.stepAloneLocked(npc, npc.roam.toX, npc.roam.toZ, speed, dt)
}

// strideOnLeg is legStepLocked's step short of the leg's end with its height
// read off the leg: it reads and writes npc alone. False for any other step,
// npc left as it was.
func (npc *NPC) strideOnLeg(speed, dt float32) bool {
	leg := &npc.roam
	dx, dz := leg.toX-npc.X, leg.toZ-npc.Z
	dist := float32(math.Sqrt(float64(dx*dx + dz*dz)))
	step := speed * dt
	if speed <= 0 || dt <= 0 || dist <= step {
		return false
	}
	oldX, oldZ := npc.X, npc.Z
	ux, uz := dx/dist, dz/dist
	npc.X += ux * step
	npc.Z += uz * step
	y, ok := leg.legY(npc)
	if !ok {
		npc.X, npc.Z = oldX, oldZ
		return false
	}
	npc.Y = y // its leg's floor, checked whole (roam.go)
	npc.setMoving(ux, uz, dx, dz, speed)
	return true
}

// setMoving gives it the velocity, facing and animation of a move at speed
// along (ux, uz), by (dx, dz).
func (n *NPC) setMoving(ux, uz, dx, dz, speed float32) {
	n.VelX, n.VelY, n.VelZ = ux*speed, 0, uz*speed
	n.Facing = headingTo(dx, dz)
	n.Loco = LocoWalk
	if speed >= NPCRunFrom {
		n.Loco = LocoRun
	}
	if n.swimming {
		n.Loco = LocoSwim
	}
}

// stopMoving leaves it standing: no velocity, the standing animation (a
// swimmer treading water).
func (n *NPC) stopMoving() {
	n.VelX, n.VelY, n.VelZ = 0, 0, 0
	n.Loco = LocoStand
	if n.swimming {
		n.Loco = LocoTread
	}
}

// moving reports an NPC with a velocity.
func (n *NPC) moving() bool {
	return n.VelX != 0 || n.VelY != 0 || n.VelZ != 0
}

// headingTo is the heading of a move by (dx, dz) as CLIENT reads one
// (VIVect3::HPR: atan2(x, z), the direction (sin h, cos h)), within
// [0, 2pi): the state channel's facing byte is h × 128/pi as a signed char.
func headingTo(dx, dz float32) float32 {
	h := math.Atan2(float64(dx), float64(dz))
	if h < 0 {
		h += 2 * math.Pi
	}
	return float32(h)
}
