package entity

import "github.com/eqoa/server/internal/ground"

// Ground is where creatures stand (internal/ground): the floor at (x, z)
// under a height, false where it knows none.
type Ground interface {
	Floor(world uint8, x, y, z float32) (float32, bool)
}

// Stands is a Ground that knows the floor as the game's collision has it
// (internal/ground's Stand): the highest surface facing up, the terrain's or
// anything placed on it (a mausoleum's slab, a tower's floors, a house's),
// within the step over a height; whether it is something placed's; and whether
// another floor is over it within a body's height (roofed: a slab's top a
// little higher than a step, which a body standing under it is in). A Ground
// that is also Stands sets a creature on it as it moves (floorLocked) and keeps
// it out of a floor over it (movedUnderLocked); one that is not, on its Floor,
// as before.
type Stands interface {
	Stand(world uint8, x, y, z float32) (y1 float32, placed, roofed, ok bool)
}

// Walls is what stands in a creature's way (internal/ground's Wall): whether
// the way from one point to another passes through a wall, the terrain's or
// anything placed on it (a house, a fence, a tree's trunk). A Ground that is
// also Walls keeps a wander off the walls (movement.go's legOKLocked); one
// that is not leaves every way open, as before.
type Walls interface {
	Wall(world uint8, x0, y0, z0, x1, y1, z1 float32) bool
}

// Placed is what stands in a creature's way of what is placed on the ground
// alone, the terrain left out (internal/ground's Placed). A Ground that is
// also Placed keeps a wander where CLIENT sets the creature down on its own
// floor (movement.go's clearLocked); one that is not, as before.
type Placed interface {
	Placed(world uint8, x0, y0, z0, x1, y1, z1 float32) bool
}

// SetGround gives the world its ground: every move of an NPC (its wander,
// its chase, its way home, a pet's following) then sets it on the floor
// there, so CLIENT, which sets a creature down only on a floor within 1.5 of
// the height it is sent (0x00CBCE40), never shows one walking on air off a
// hill (F3 20261025-165427). Without one an NPC keeps the height it had.
func (w *World) SetGround(g Ground) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.ground = g
	w.groundGen++
}

// floorLocked is the floor a creature at (x, y, z) stands on as it moves: the
// ground's Stand where it has one (placed floors with the terrain's, no
// ceiling), else its Floor. Must be called with the lock held and a ground.
func (w *World) floorLocked(world uint8, x, y, z float32) (float32, bool) {
	f, _, _, ok := w.standLocked(world, x, y, z)
	return f, ok
}

// nearFloorLocked is the floor a creature set down at (x, z) beside something at height y stands on, within reach
// over or under y: the game's collision's first (floorLocked: Stand, what is placed on the terrain too, a step over
// y at most), then the terrain's a little higher (Floor from 3 over y: a spot up a slope); false, y, with none.
// Heirloom petition 4284 (Garrak): the creatures' summons and pets were set down by the terrain's Floor alone, so
// Ambassador Do`Nerua's Howling Death stood on the terrain 3.2 under the tower floor he stands on (Stand 57.37,
// Floor 54.16 at his feet), and 55 of Heirloom's 521 creature pets 1 to 17 under their owners (spiritfeather
// aviaks' Kindred Spirits under their tree platforms). Must be called with the lock held.
func (w *World) nearFloorLocked(world uint8, x, y, z, reach float32) (float32, bool) {
	if w.ground == nil {
		return y, false
	}
	if f, ok := w.floorLocked(world, x, y, z); ok && f-y <= reach && y-f <= reach {
		return f, true
	}
	if f, ok := w.ground.Floor(world, x, y+3, z); ok && f-y <= reach && y-f <= reach {
		return f, true
	}
	return y, false
}

// standLocked is floorLocked's floor, whether it is something placed's and
// whether a floor is over it within a body's height (Stands'; neither, for a
// ground that is not Stands). Must be called with the lock held and a ground.
func (w *World) standLocked(world uint8, x, y, z float32) (f float32, placed, roofed, ok bool) {
	if s, is := w.ground.(Stands); is {
		f, placed, roofed, ok = s.Stand(world, x, y, z)
		if roofed {
			roofed = !w.underARoofLocked(world, x, z, f, y+ground.StepUp+ground.StandHead)
		}
		return f, placed, roofed, ok
	}
	f, ok = w.ground.Floor(world, x, y, z)
	return f, false, false, ok
}

// roofSurfaces is every surface of the ground over a place between two
// heights (internal/ground's Surfaces).
type roofSurfaces interface {
	Surfaces(world uint8, x, z, lo, hi float32) []ground.Surface
}

// roofGap is how far under the floor over a creature a ceiling may be and
// still be that floor's own underside, and roofFeet how far over its feet one
// must be to be over it at all.
const (
	roofGap  float32 = 0.05
	roofFeet float32 = 0.15
)

// underARoofLocked reports the floor over a creature standing at f at (x, z)
// (Stand's roofed, to hi) a roof it stands under, open beneath: a ceiling
// (a surface facing down) between its feet and that floor, a roof's or a
// lintel's underside. Stand's roofed is a body in a slab, a floor over it with
// nothing beneath (Collonridge's mausoleum, a slab at 56.4 over the terrain's
// 54.1 with no underside); a hut's roof has one. Heirloom petition 5073
// (Smokinmana, 2026-12-21: "coldpaws in the huts do not run out if attacked
// and they reset if you are not in the hut with them"): the coldpaws' huts'
// roofs come down to 2.6 over the floor at the walls and over the door, both
// sides of the roof a surface, so every cell of the doorway was roofed and no
// chase or way round left a hut. Must be called with the lock held.
func (w *World) underARoofLocked(world uint8, x, z, f, hi float32) bool {
	g, ok := w.ground.(roofSurfaces)
	if !ok {
		return false
	}
	surfaces := g.Surfaces(world, x, z, f+roofFeet, hi)
	roof, found := float32(0), false
	for _, s := range surfaces {
		if s.Up && (!found || s.Y < roof) {
			roof, found = s.Y, true
		}
	}
	if !found {
		return false
	}
	for _, s := range surfaces {
		if !s.Up && s.Y <= roof+roofGap {
			return true
		}
	}
	return false
}

// How near the terrain a creature's spawn must be for it to stand on the
// ground as it moves: below it CLIENT's own reach (0x00CBCE40), above it a
// little more, for the spawns recorded a little high. Of the production server's
// 22,750 spawns about 20,000 lie within half a unit of the terrain, 613
// between half a unit and 1.5 above it, 148 between 1.5 and 2 and 72
// between 2 and 2.5, against a tail of 30 to 70 a half unit beyond, the NPCs
// that stand on what the ground leaves out (a bridge, a dock, a house, a
// keep's floor). The 1.5 it was until F3 20261026-021425 left a crocodile
// recorded 1.68 above the sand off the ground, and it wandered down the
// beach at its spawn's height, 3.9 above the sand: "Mobs are still floating
// in the air".
const (
	spawnedBelow float32 = 1.5
	spawnedAbove float32 = 2.5
)

// platformReach is how far from its spawn a creature that stands off the
// ground (on what the ground leaves out) keeps its spawn's height in a
// chase or on its way home; further off it has left whatever it stood on,
// and stands on the terrain.
const platformReach float32 = 10

// spawnOnGroundLocked reports whether a creature spawned on the terrain of
// the world's ground (within spawnedBelow below to spawnedAbove above it),
// so its moves take the floor; false with no ground. Must be called with the
// lock held.
func (w *World) spawnOnGroundLocked(npc *NPC) bool {
	if w.ground == nil {
		return false
	}
	if !npc.groundKnown {
		npc.groundKnown = true
		y, placed, _, ok := w.standLocked(npc.World, npc.SpawnX, npc.SpawnY, npc.SpawnZ)
		npc.onGround = ok && y-npc.SpawnY <= spawnedBelow && npc.SpawnY-y <= spawnedAbove
		npc.spawnLift, npc.spawnFloor = 0, y
		if ok && !placed && npc.SpawnY > y && (!npc.onGround || npc.SpawnY-y > slimeLevel) && w.slimeSettlesLocked(npc, y) {
			// a creature of the water placed up in the slime's leaf, over its
			// surface: set on the surface (water.go)
			if npc.X == npc.SpawnX && npc.Z == npc.SpawnZ && npc.Y == npc.SpawnY {
				npc.Y = y
			}
			npc.SpawnY, npc.onGround = y, true
		}
		if npc.onGround && w.slimeOnlyLocked(npc.World, npc.SpawnX, y+bodyAbove, npc.SpawnZ) {
			npc.spawnFloor = w.slimeSurfaceLocked(npc.World, npc.SpawnX, y, npc.SpawnZ) // water.go
		}
		npc.spawnPlaced = npc.onGround && placed
		npc.spawnDeck = false
		if npc.spawnPlaced {
			t, on := w.ground.Floor(npc.World, npc.SpawnX, y, npc.SpawnZ)
			npc.spawnDeck = !on || y-t > spawnedAbove
		}
		if npc.onGround && npc.SpawnY > y {
			npc.spawnLift = npc.SpawnY - y
		}
	}
	return npc.onGround
}

// groundNPCLocked sets an NPC that moved at the height it stands at now: on
// the floor there if it spawned on the ground; one that spawned swimming
// keeps its height, above the floor, while it is in its water; one that stands on something the ground
// leaves out keeps its spawn's height near its spawn and takes the terrain
// once it has left it (a creature that never wanders off it: roam.go). It
// reports a place the ground was asked for a floor and had none for it, its
// height kept (intoGroundLocked's question). Must be called with the lock
// held.
func (w *World) groundNPCLocked(npc *NPC) (noFloor bool) {
	if w.ground == nil {
		return false
	}
	npc.wasUnder, npc.under = npc.under, false
	if w.spawnOnGroundLocked(npc) {
		y, _, roofed, ok := w.floorOrBankRoofLocked(npc.World, npc.X, npc.Y, npc.Z)
		if ok && !(npc.diving && npc.Y > y && w.npcInWaterLocked(npc)) { // off the bed after its enemy: waterdepth.go
			npc.Y = y
		}
		w.swimLocked(npc) // water.go: in deep water it swims at the surface
		npc.under = ok && roofed && !npc.swimming
		return !ok
	}
	if w.spawnInWaterLocked(npc) {
		y, ok := w.floorOrBankLocked(npc.World, npc.X, npc.Y, npc.Z)
		// out of its water it stands on the floor: one a fight took up a bank kept the highest height it
		// had climbed to, and hung in the air over the lower ground past it (Heirloom petition 4600,
		// 2026-12-14, the Plane of Disease: "flying goo", a slime 18 over the floor)
		if ok && (y > npc.Y || !w.npcInWaterLocked(npc)) {
			npc.Y = y
		}
		return !ok
	}
	if distXZ(npc.X, npc.Z, npc.SpawnX, npc.SpawnZ) <= platformReach {
		npc.Y = npc.SpawnY
		return false
	}
	y, ok := w.floorOrBankLocked(npc.World, npc.X, npc.Y, npc.Z)
	if ok {
		npc.Y = y
	}
	w.swimLocked(npc)
	return !ok
}

// Under the ground (petition 1500: "Players are able to run monsters
// into the water, swim down, then run quickly on land and the mobs can end up
// underneath the world floor, unable to hit the player"). The ground's floor
// at a place is the highest within its step (floorStepUp) over the height it
// is asked from, and a creature that moved where none was kept the height it
// had: a swimmer, its feet swimDepth under the surface, that came to a bank
// rising more than half a unit over the water went on under it, and any
// creature that ran into a face steeper than the step (a chase stepping a unit
// a tick, five after a stalled tick) went on inside the rock, its height left
// as it was, until the ground came down to it again. CLIENT sets a creature
// down only on a floor within 1.5 under the height it is sent, so it showed
// it under the terrain, out of every player's reach.
//
// Now a creature's floor is the one within its step under it, else the one
// over it within bankClimb (a swimmer out onto a bank, a step a little higher
// than the ground's); and a move that would still leave it in the ground (no
// floor under it, the ground over it: inGroundLocked) is not taken (chase.go,
// chaseroute.go, npcmove.go), and one found there already is set on the floor
// over it (liftOutLocked).
const (
	// floorStepUp is the ground's own step (ground.StepUp): how far over the
	// height it is asked from a floor may be
	floorStepUp float32 = 2
	// bankClimb is how far over its height a creature with no floor under it
	// climbs onto one: a swimmer's depth and a step on a route (routeClimb), a
	// bank 2.5 over the water's surface
	bankClimb float32 = swimDepth + routeClimb
	// groundOver is how far over a creature the ground is looked for when it
	// has no floor under it
	groundOver float32 = 400
)

// floorOrBankLocked is the floor a creature at (x, y, z) stands on: the
// ground's within its step under y, else the one over it within bankClimb;
// false with neither. Must be called with the lock held.
func (w *World) floorOrBankLocked(world uint8, x, y, z float32) (float32, bool) {
	f, _, _, ok := w.floorOrBankRoofLocked(world, x, y, z)
	return f, ok
}

// floorOrBankRoofLocked is floorOrBankLocked's floor, and whether a floor is
// over it within a body's height (standLocked's roofed). Must be called with
// the lock held.
func (w *World) floorOrBankRoofLocked(world uint8, x, y, z float32) (f float32, placed, roofed, ok bool) {
	if f, placed, roofed, ok := w.standLocked(world, x, y, z); ok {
		return f, placed, roofed, true
	}
	if f, placed, roofed, ok := w.standLocked(world, x, y+bankClimb-floorStepUp, z); ok && f > y {
		return f, placed, roofed, true
	}
	return y, false, false, false
}

// Under a floor (Collonridge Cemetery, 2026-11-13): a creature whose step took
// it where another floor stands over its own within its body (a slab whose top
// is a little higher than a step: the mausoleum's, 2.3 over the terrain round
// it) stood in that floor, and CLIENT showed it there. Such a step is not
// taken in a fight or on the way home after one, as one into the ground is not
// (intoGroundLocked); a creature already under a floor (spawned under a stair)
// may step on, and out. A wander's legs keep out from under one as they are
// checked (movement.go), and a GM's path is walked as it was laid.

// movedUnderLocked reports a creature in a fight or on its way home after one
// that its last grounding (groundNPCLocked) set under a floor from a place that
// was not. Never a pet: a charmed creature keeps its last fight's chase until it
// is free (charm.go), and walks as a summoned one does. Must be called with the
// lock held.
func (w *World) movedUnderLocked(npc *NPC) bool {
	return npc.under && !npc.wasUnder && npc.Owner == 0 && (npc.chase.on || npc.chase.returning)
}

// inGroundLocked reports a place in the ground: no floor within the step under
// it, and the ground over it. Must be called with the lock held.
func (w *World) inGroundLocked(world uint8, x, y, z float32) bool {
	if w.ground == nil {
		return false
	}
	if _, ok := w.floorLocked(world, x, y, z); ok {
		return false
	}
	_, over := w.ground.Floor(world, x, y+groundOver, z) // the terrain's rock over it
	return over
}

// intoGroundLocked reports a creature that moved into the ground: its
// grounding found no floor for it (noFloor, groundNPCLocked's) and it stands
// under the ground there. A summoned pet's and a mercenary's height is their
// own walk's (petwalk.go, pet.go's petStepLocked), not judged so. Must be
// called with the lock held.
func (w *World) intoGroundLocked(npc *NPC, noFloor bool) bool {
	return noFloor && !npc.walksTerrain() && w.inGroundLocked(npc.World, npc.X, npc.Y, npc.Z)
}

// liftKeep is how near its own spawn's height a creature spawned off the
// ground is left where it stands by liftOutLocked: a climb's (bankClimb).
const liftKeep float32 = 4

// liftOutLocked sets a creature found in the ground on the floor over it, the
// lowest one (a creature put there before this rule, or by anything else), and
// reports whether it moved it. Must be called with the lock held.
func (w *World) liftOutLocked(npc *NPC) bool {
	if npc.walksTerrain() || !w.inGroundLocked(npc.World, npc.X, npc.Y, npc.Z) {
		return false
	}
	// one whose own spawn is off the ground (it stands on what the ground leaves
	// out: a temple's lower hall, a keep's floor) and that stands at its
	// spawn's height is where it belongs, not in the ground: lifted, it went up
	// onto the terrain over the hall and into its walls (Heirloom petition 3572:
	// the Cazic Thule trial's thoughtbleeders, spawned on the hall's floor at
	// 36.9, set on the terrain at 54.1 over it, "stuck inside the walls")
	if !w.spawnOnGroundLocked(npc) && absf(npc.Y-npc.SpawnY) <= liftKeep {
		return false
	}
	for up := floorStepUp; up <= groundOver; up += floorStepUp {
		if f, ok := w.ground.Floor(npc.World, npc.X, npc.Y+up, npc.Z); ok && f > npc.Y {
			npc.Y = f
			w.swimLocked(npc)
			return true
		}
	}
	return false
}
