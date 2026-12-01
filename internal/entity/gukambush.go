package entity

import "math"

const (
	hoptorRow      EntityID = 166014
	gukAssassinRow EntityID = 166216
)

type ambushPhase byte

const (
	ambushArmed ambushPhase = iota + 1
	ambushSpent
)

// Remember the crossing while the pre-hit HP is still known. Resolve it after
// the hit updates hate, including when the crossing hit kills Hoptor.
func (w *World) armHoptorAmbushLocked(h *NPC, damage int) {
	if h.CopyOf != hoptorRow || h.World != 14 || !w.gukWardEnabled || h.stepPlaced || h.Dead || h.Owner != 0 {
		return
	}
	half := (h.MaxHP + 1) / 2
	if h.HP < half || h.HP-damage >= half {
		return
	}
	in := w.dungeons.insts[h.Instance]
	if in != nil && w.dungeons.defs[in.def].Key == "guk" && h.fight().hoptorAmbush == 0 {
		h.tfight.hoptorAmbush = ambushArmed
	}
}

func (w *World) resolveHoptorAmbushLocked(h *NPC) {
	if h.CopyOf != hoptorRow || h.tfight == nil || h.tfight.hoptorAmbush != ambushArmed {
		return
	}
	h.tfight.hoptorAmbush = ambushSpent
	in := w.dungeons.insts[h.Instance]
	if in == nil {
		return
	}
	for _, id := range in.npcs {
		a := w.NPCs[id]
		if a == nil || a.CopyOf != gukAssassinRow || a.stepPlaced || a.Instance != in.id || a.World != h.World || a.Dead || a.HP <= 0 {
			continue
		}
		p := w.hoptorTargetLocked(h)
		if p == nil {
			return
		}
		x, y, z := w.assassinLandingLocked(p)
		w.SpatialIndex.Update(id, a.X, a.Z, x, z)
		a.X, a.Y, a.Z = x, y, z
		a.Facing = p.Facing
		if x != p.X || z != p.Z {
			a.Facing = headingTo(p.X-x, p.Z-z)
		}
		a.roam = roamState{}
		a.stopMoving()
		if a.Charm == nil {
			a.endRound()
			a.chase = chaseState{on: true, fromX: x, fromY: y, fromZ: z, returnToSpawn: true}
			a.taunt = tauntHold{}
			var top int64
			for _, hate := range a.Threats {
				top = max(top, hate)
			}
			w.addThreatLocked(a, p.ServerID, int(top-a.Threats[p.ServerID])+1)
		}
		return
	}
}

// Rank living players by their own positive threat. When only companions
// have hate, use the owner of the highest-threat living pet or mercenary.
func (w *World) hoptorTargetLocked(h *NPC) *Player {
	var best *Player
	var top int64
	var bestDirect bool
	for id, hate := range h.Threats {
		if hate <= 0 {
			continue
		}
		p := w.Players[id]
		direct := p != nil
		if !direct {
			n := w.NPCs[id]
			if bestDirect || n == nil || n.Dead || !w.npcsShareLocked(h, n) {
				continue
			}
			p = w.npcOwnerLocked(n)
		}
		if p == nil || p.IsDead() || p.respawnPending() || p.World != h.World || p.Instance != h.Instance {
			continue
		}
		if best == nil || direct && !bestDirect || hate > top || (hate == top && p.ServerID < best.ServerID) {
			best, top, bestDirect = p, hate, direct
		}
	}
	return best
}

// Prefer directly behind, then either rear quarter. Tight geometry may
// leave only the target's own standing position on this floor.
func (w *World) assassinLandingLocked(p *Player) (float32, float32, float32) {
	for _, distance := range [...]float32{2.5, 1.25} {
		for _, offset := range [...]float64{0, math.Pi / 4, -math.Pi / 4} {
			s, c := math.Sincos(float64(p.Facing) + offset)
			x, z := p.X-distance*float32(s), p.Z-distance*float32(c)
			y := p.Y
			if w.ground != nil {
				floor, _, roofed, ok := w.standLocked(p.World, x, p.Y, z)
				if !ok || roofed || absf(floor-p.Y) > 1.5 || w.inPlacedLocked(p.World, x, floor, z) || !w.inSightLocked(p.World, p.X, p.Y, p.Z, x, floor, z) {
					continue
				}
				y = floor
			}
			return x, y, z
		}
	}
	return p.X, p.Y, p.Z
}
