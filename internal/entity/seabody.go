package entity

import "math"

// seabody.go — a creature of the water keeps its body in it.
//
// Where a creature of the water may be was judged by a point just over its place (bodyAbove), and in a fight it
// comes to its enemy's own depth (waterdepth.go). A swimmer's feet are swimDepth under the surface, and a squid's
// body hangs from 1 to 5 over its place: it fought a swimmer from the air over his head, and one whose row has it
// 1.2 under the surface hung over the sea whole (Slagbreath ticket 8134, 2026-12-29: "this squid is floating above
// the water line"). Now a body of the sea keeps its top under the surface, all but the share of it that may show
// (seaShows: a shark's fin, a siren's head):
//
//   - in a fight it comes up to its enemy no nearer than that, and as much nearer across the water, so it reaches a
//     swimmer over it and he it. One too big to hide so near him (Megaladon, a kraken) comes up to where it reaches
//     him, its back out of the water; and one over a shelf comes up as the bed does, as it did;
//   - one spawned higher is set down as deep as its body needs, or on the bed where the water is not so deep.
//
// The slime's pools are a floor (water.go): nothing sinks in them.

// seaTops is how far over its place each body of the sea reaches at size 1: the highest it comes standing, moving
// and fighting, off its model with its own animations played.
var seaTops = map[uint32]float32{
	0x0AD3F647: 0.77, // a pike, a trout
	0xE089A5D1: 0.91, // a saw fish
	0x3FEA57BE: 0.84, // a dragon eel
	0x885344E8: 0.81, // a lightning eel
	0xC4DBD0A5: 1.05, // a moray
	0xBEFB4465: 1.13, // a mako shark
	0x1738A692: 1.13, // the guardian serpent
	0x9CAEF765: 1.17, // an angler
	0x7F4B413F: 1.25, // a piranha
	0x7565344B: 1.25, // a swamp piranha
	0x2AEB61A0: 1.25, // a razorgill
	0xE3F33528: 1.35, // a hammerhead
	0xD913FA19: 1.54, // a ray
	0x55EA34E5: 2.10, // a hippocampus
	0x1054249E: 2.66, // a merman
	0x74BA7C3D: 2.70, // a mermaid
	0x8F95C044: 2.74, // a deep mare
	0xA316EB78: 3.23, // a merman noble
	0x69842C02: 3.39, // Megaladon
	0xBF21FEF5: 3.51, // a siren
	0x1740427C: 4.08, // Quintashi's handmaiden
	0xC03536EA: 5.13, // a squid
	0x8DF8EB5E: 7.92, // a kraken
	0xD275EE8F: 8.02, // Quintashi
}

const (
	// seaShows is the share of its top a body of the sea may show over the water.
	seaShows float32 = 0.15
	// seaUnder is the most of its reach one fights from under its enemy: it leaves four fifths across.
	seaUnder float32 = 0.6
	// seaAhead is how far toward its enemy the bed is looked at, every seaStep: past what a chase looks at of its
	// way (routeLook), so it is up over a shelf before it comes to it.
	seaAhead float32 = 9
	seaStep  float32 = 1.5
)

// seaBodies turns the rule on; a test's control turns it off (every body at its enemy's own depth, as before).
var seaBodies = true

// seaBody is a body of the sea's top at the creature's size, false for any other.
func (n *NPC) seaBody() (top float32, ok bool) {
	top, ok = seaTops[uint32(n.ModelID)]
	return top * NPCSize(n.Size), ok && seaBodies
}

// npcLevel is how far over or under it a creature's enemy may be and still be on its level: routeLevel, or what a
// body of the sea fights from under its enemy (and a little: he bobs).
func npcLevel(npc *NPC) float32 {
	if _, ok := npc.seaBody(); ok {
		return max(routeLevel, seaUnder*npcReach(npc)+0.25)
	}
	return routeLevel
}

// seaHighLocked is the highest a body of the sea may be at (x, z) in the water at y and its body still in it; false
// for any other body, or out of the water. Must be called with the lock held.
func (w *World) seaHighLocked(npc *NPC, x, y, z float32) (float32, bool) {
	top, ok := npc.seaBody()
	if !ok {
		return 0, false
	}
	surface, ok := w.waterSurfaceLocked(npc.World, x, y+bodyAbove, z, npc.surface)
	if !ok {
		return 0, false
	}
	npc.surface = surface // where the next look begins (swimLocked's hint; it is no swimmer of the land's)
	return surface - top*(1-seaShows), true
}

// diveDepthLocked is the depth a diving creature (divesToLocked) fights its enemy at (x, y, z) from: his own, or as
// near it as keeps its body in the water (the file's doc). Must be called with the lock held.
func (w *World) diveDepthLocked(npc *NPC, x, y, z float32) float32 {
	high, ok := w.seaHighLocked(npc, npc.X, npc.Y, npc.Z)
	if !ok || y <= high {
		return y
	}
	to := max(high, y-seaUnder*npcReach(npc))
	if w.ground == nil {
		return to
	}
	d := distXZ(npc.X, npc.Z, x, z)
	for off := float32(0); off <= seaAhead; off += seaStep {
		t := float32(1)
		if off < d {
			t = off / d
		}
		if f, ok := w.floorLocked(npc.World, npc.X+(x-npc.X)*t, y, npc.Z+(z-npc.Z)*t); ok && f > to {
			to = min(f, y)
		}
		if t == 1 {
			break
		}
	}
	return to
}

// reachUnder is a reach across the water of one under its enemy by under: what is left of reach, both counted.
func reachUnder(reach, under float32) float32 {
	return float32(math.Sqrt(float64(max(reach*reach-under*under, 0))))
}

// sinkLocked sets a body of the sea whose spawn holds it out of the water down as deep as it needs, or on the bed
// where that is higher. Must be called with the lock held.
func (w *World) sinkLocked(npc *NPC) {
	if w.env == nil || w.ground == nil || npc.Owner != 0 {
		return
	}
	if _, ok := npc.seaBody(); !ok || w.keepsToLocked(npc) != keepsToWater || w.spawnOnGroundLocked(npc) ||
		w.slimeOnlyLocked(npc.World, npc.SpawnX, npc.SpawnY+bodyAbove, npc.SpawnZ) {
		return
	}
	y, ok := w.seaHighLocked(npc, npc.SpawnX, npc.SpawnY, npc.SpawnZ)
	if !ok {
		return
	}
	if f, ok := w.floorLocked(npc.World, npc.SpawnX, npc.SpawnY, npc.SpawnZ); ok {
		y = max(y, f)
	}
	if y >= npc.SpawnY {
		return
	}
	if npc.X == npc.SpawnX && npc.Z == npc.SpawnZ && npc.Y == npc.SpawnY {
		npc.Y = y
	}
	npc.SpawnY = y
}
