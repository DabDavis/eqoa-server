package entity

import (
	"encoding/binary"
	"math"
	"time"
)

// clientupdate.go — what the server takes out of a client's own state
// channel, 0x40, beyond its position.
//
// The 41 bytes are CLIENT's func_00BC2F30 [A] (the Go client's
// internal/game/selfstate.go, byte for byte against 3,348 PS2 buffers): the
// walk camera's committed VIWalkPhysics, each vector quantised by
// WriteQuantized over a fixed box, then the flags, the locomotion state, the
// auto-attack flag and the target. Two things matter here:
//
//   - The velocity is the walker's own, in units a second. A client that
//     stands still sends NO 0x40 at all (connection_send_state never sends a
//     state equal to the last one), so a velocity worked out from the
//     difference between two updates never comes back to zero: the last one
//     before a stop would stay on the player for as long as it stood there,
//     and every other client moves an entity by its velocity each frame.
//   - Byte 36 is m_autoAttack (+0x71E4): the attack button, held or toggled.

// The velocity box, data_00CD7A70 as func_00CC6558 builds it: two bytes an
// axis over (-15.3, -84.5, -15.3)..(15.3, 3, 15.3).
var clientVelLo, clientVelHi = [3]float32{-15.3, -84.5, -15.3}, [3]float32{15.3, 3, 15.3}

// Byte offsets in the 0x40.
const (
	clientUpdateVelocity   = 10 // 3 × u16 big-endian
	clientUpdateFacing     = 22 // the heading, a byte over [-pi, pi]
	clientUpdateWalkFlags  = 31 // u32 little-endian, VIWalkPhysics' flags
	clientUpdateAutoAttack = 36
)

// The walk flags' liquid bits (vi::walk in eqoa-rs, VIWalkControl's): each
// liquid's "in" bit and its "at the surface" bit; and the floor's two, which
// with a liquid's are what VIWalkControl's Walk and Run need to push.
const (
	walkFlagsSubmerged = 0x0854 // in water, lava, slime or mud
	walkFlagsAtSurface = 0x10A8 // at the surface of one of them
	walkFlagsOnFloor   = 0x0003 // on a floor (bits 0 and 1)
	walkFlagFloor      = 0x0001 // the floor's own bit: it stands on one
	walkFlagContact    = 0x0002 // its last step's sweep met something (hang.go)
)

// Standing reports whether walker flags say the body stands somewhere: on a
// floor or in a liquid, not in the air (a fall: the game has no jump).
func Standing(flags uint32) bool {
	return flags&(walkFlagsOnFloor|walkFlagsSubmerged|walkFlagsAtSurface) != 0
}

// noteStood takes the player's place as the last place it stood.
func (p *Player) noteStood() {
	p.StoodX, p.StoodY, p.StoodZ = p.X, p.Y, p.Z
	p.StoodWorld = p.World
	p.HasStood = true
}

// SavePlace is where a logout saves the player: where it is, or, when its
// last report was in the air (a fall: off a ledge, or out of a login's lift)
// and it last stood in this same world, where it last stood, which back
// reports. A login begins where the player stood, never in mid-air: a logout
// in a fall saved the fall's height, the next login fell from there again,
// and a session that ended in a lifted login's fall saved a height over the
// floor, the next login lifted from that: a climb, a lift's height a login
// (F3 20261025-163229, "an abuseable bug to climb"; measured on a copy of the
// server: a session quit half a second in saved 56.7 over a floor at 54.1,
// and the next login arrived at 59.7).
func (p *Player) SavePlace() (x, y, z float32, back bool) {
	if rd := p.tourRide; rd != nil && rd.world == p.World {
		// aboard a tour (npctour.go): where it sets its riders down
		return rd.drop[0], rd.drop[1], rd.drop[2], true
	}
	if p.inAir() && p.HasStood && p.StoodWorld == p.World {
		return p.StoodX, p.StoodY, p.StoodZ, true
	}
	return p.X, p.Y, p.Z, false
}

// ClientUpdateFacing is byte 22 of a 0x40, the heading: SendPosition
// quantizes the walker's angles into a byte each over [-pi, pi] (its HPR box;
// eqoa-rs vi::selfstate), so 0 is -pi and 128 is 0. It was read over [0,
// 2pi], half a turn out: every player faced backwards in everyone else's
// view, running away from where it looked (F3 20261021-012739).
func ClientUpdateFacing(b []byte) (facing float32, ok bool) {
	if len(b) <= clientUpdateFacing {
		return 0, false
	}
	return float32(b[clientUpdateFacing])/256*2*math.Pi - math.Pi, true
}

// ClientUpdateWalkFlags is bytes 31-34 of a 0x40: the walker's flags.
func ClientUpdateWalkFlags(b []byte) (flags uint32, ok bool) {
	if len(b) < clientUpdateWalkFlags+4 {
		return 0, false
	}
	return binary.LittleEndian.Uint32(b[clientUpdateWalkFlags:]), true
}

// UnderLiquid is VIWalkControl::IsUnderLiquid on the flags a client sent: in
// a liquid and not at its surface. It is what the client's breath gauge shows
// under (DrawStatus), so it is what breath runs out under; a player swimming
// at the surface has the swim animation too, but breathes.
func UnderLiquid(flags uint32) bool {
	return flags&walkFlagsSubmerged != 0 && flags&walkFlagsAtSurface == 0
}

// ClientUpdateVelocity is the walker's velocity out of a reconstructed 0x40,
// in units a second: each axis the centre of its WriteQuantized bucket.
func ClientUpdateVelocity(b []byte) (v [3]float32, ok bool) {
	if len(b) < clientUpdateVelocity+6 {
		return v, false
	}
	for i := 0; i < 3; i++ {
		q := uint32(b[clientUpdateVelocity+2*i])<<8 | uint32(b[clientUpdateVelocity+2*i+1])
		rng := clientVelHi[i] - clientVelLo[i]
		v[i] = clientVelLo[i] + (float32(q)+0.5)*rng/65536
	}
	return v, true
}

// ClientUpdateAutoAttack is byte 36 of a 0x40: whether the attack button is
// down (CLIENT's ToggleAutoAttack sets it on the press; MaybeStopAutoAttack
// clears it on the release unless the auto-attack option makes it a toggle).
func ClientUpdateAutoAttack(b []byte) (on, ok bool) {
	if len(b) <= clientUpdateAutoAttack {
		return false, false
	}
	return b[clientUpdateAutoAttack] != 0, true
}

// ClientUpdate is what ApplyClientUpdate takes out of one 0x40.
type ClientUpdate struct {
	X, Y, Z, Facing float32
	HasFacing       bool       // byte 22 (ClientUpdateFacing)
	Velocity        [3]float32 // units a second
	HasVelocity     bool
	Animation       byte   // byte 35, the locomotion state
	WalkFlags       uint32 // bytes 31-34
	HasWalkFlags    bool
	AutoAttack      bool // byte 36
	HasAutoAttack   bool
	World           byte // byte 0, the client's own world
	HasWorld        bool
	At              time.Time // when it came (zero: now)
}

// locoStates are the locomotion states CLIENT's walk makes
// (VIWalkControl::UpdateLocomotion: 0-6 on land and in the air, 10-13
// sideways and swimming); the byte goes to every client that sees the
// player (statesync.go), so another value is not passed on.
var locoStates = [256]bool{0: true, 1: true, 2: true, 3: true, 4: true, 5: true, 6: true, 10: true, 11: true, 12: true, 13: true}

// ApplyClientUpdate puts one 0x40 on the player, under one lock so the state
// sync never sees the position without its velocity. Its place is judged
// first (movecheck.go): a place the judge does not take leaves the player
// where it was, standing still. A place taken in a teleport orb sends the
// player on (orbs.go); one through a door it may not pass turns it back
// (questdoors.go).
func (w *World) ApplyClientUpdate(id EntityID, u ClientUpdate) {
	w.mu.Lock()
	defer w.mu.Unlock()

	p, ok := w.Players[id]
	if !ok {
		return
	}
	now := u.At
	if now.IsZero() {
		now = time.Now()
	}
	if p.tourRide != nil {
		// aboard a tour (npctour.go): the tour's place, not the client's
		return
	}
	if w.arenaStepLocked(p, u) {
		return
	}
	before := [3]float32{p.X, p.Y, p.Z}
	var take bool
	var at *[3]float32
	// a report of a fall off the Sky Twins' isle is not taken (skytwinsfall.go)
	if p.gukEffects != nil && p.gukSpeed() == 0 {
		w.holdGukPlayerLocked(p, u.X, u.Z, now)
	} else if !w.skyTwinsFallStepLocked(p, &u, now) {
		take, at = w.judgeMoveLocked(p, &u, now)
	}
	if take {
		x, y, z := u.X, u.Y, u.Z
		if at != nil {
			x, y, z = at[0], at[1], at[2] // as far as its speed reached
		}
		oldX, oldZ := p.X, p.Z
		p.X, p.Y, p.Z = x, y, z
		w.SpatialIndex.Update(id, oldX, oldZ, x, z)
	}
	p.twinsFall.at = [3]float32{p.X, p.Y, p.Z} // skytwinsfall.go
	// a door an NPC keeps that the report steps through (questdoors.go)
	if w.doorStepLocked(p, before, &u, now) {
		take = false
	}
	p.mv.tookMove(p, now, take)
	if take && p.World == 14 && p.Instance != 0 {
		w.noteGukStepLocked(p, now)
	}
	w.afkMovedLocked(p, before) // a walk away ends an away tag (afk.go)
	w.attendMovedLocked(p, before, now)
	if u.HasFacing {
		p.Facing = u.Facing
	}
	mode := MoveCheck()
	switch {
	case !take:
		p.VelX, p.VelY, p.VelZ = 0, 0, 0
	case u.HasVelocity && (mode == MoveCheckEnforce || mode == MoveCheckSpeed):
		// no faster than the speed it has: every client that sees it moves
		// it along this between reports, and a creature chasing it leads it
		v := u.Velocity
		top := p.mv.speed(p, now) * mcSlack
		if h := float32(math.Hypot(float64(v[0]), float64(v[2]))); h > top && h > 0 {
			v[0], v[2] = v[0]*top/h, v[2]*top/h
		}
		p.VelX, p.VelY, p.VelZ = v[0], v[1], v[2]
	case u.HasVelocity:
		p.VelX, p.VelY, p.VelZ = u.Velocity[0], u.Velocity[1], u.Velocity[2]
	}
	// on its feet and not moving, whatever it pushes against: a walker held by a
	// wall keeps its run's velocity while its own gait says it stands, and every
	// client carried it on through the wall (Live petition 6149)
	if u.Animation == 0 && u.HasWalkFlags && Standing(u.WalkFlags) {
		p.VelX, p.VelZ = 0, 0
	}
	if mode == MoveCheckOff || locoStates[u.Animation] {
		p.Animation = u.Animation
	} else {
		p.Animation = 0
	}
	if u.HasWalkFlags {
		p.WalkFlags, p.HasWalkFlags = u.WalkFlags, true
	}
	w.updateBuggupMudLocked(p)
	w.seaSpeedLocked(p) // a sea folk race swims at SoW's speed (seaspeed.go)
	// a report standing (or one with no flags, which says nothing of it) is
	// where it stood; where the judge enforces and knows the ground, its own
	// word, not the walker's
	if take && !p.inAir() && p.mv.inAt.IsZero() {
		p.noteStood()
	}
	if u.HasAutoAttack {
		if u.AutoAttack && !p.AutoAttack {
			p.buttonUpAt = now
		}
		p.AutoAttack = u.AutoAttack
	}
	// a teleport orb the report brings it into (orbs.go)
	w.orbStepLocked(p, before, now)
	// a banner, a stand or a power-up of the arena's match it touches (ctfflag.go)
	w.ctfStepLocked(p, now)
	// a fall off the Plane of Sky's islands (skyfall.go)
	w.skyFallStepLocked(p, now)
	if take && before != [3]float32{p.X, p.Y, p.Z} {
		w.lavaStepLocked(p, now)
	}
	// hung in the air, on a head or between two rocks: set down (hang.go)
	w.hangStepLocked(p, &u, take, now)
}
