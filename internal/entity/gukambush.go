package entity

import "math"

const (
	hoptorRow      EntityID = 166014
	gukAssassinRow EntityID = 166216
)

func (w *World) livingGukBossLocked(h *NPC, row EntityID) *NPC {
	for _, id := range w.dungeons.insts[h.Instance].npcs {
		a := w.NPCs[id]
		if a != nil && a.CopyOf == row && !a.stepPlaced && a.Instance == h.Instance && a.World == h.World && !a.Dead && a.HP > 0 {
			return a
		}
	}
	return nil
}

func (w *World) resolveHoptorAmbushLocked(h *NPC) {
	if h.CopyOf != hoptorRow || h.tfight == nil || h.tfight.hoptor == nil {
		return
	}
	f := h.tfight.hoptor
	if f.phase != hoptorCalling {
		return
	}
	a := w.NPCs[f.assassin]
	p := w.hoptorTargetLocked(h)
	if a == nil || a.Dead || p == nil {
		f.phase = hoptorFinal
		return
	}
	if af := w.dungeons.insts[h.Instance].assassin; af != nil && af.boss == a {
		// The living assassin keeps his health gates and poison clock when
		// called out of his own room. His old images cannot fight from there.
		w.clearShadowsLocked(af)
	}
	x, y, z := w.assassinLandingLocked(p)
	facing := p.Facing
	if x != p.X || z != p.Z {
		facing = headingTo(p.X-x, p.Z-z)
	}
	w.recallGukBossLocked(a, x, y, z, facing, "Lord Hoptor calls the assassin back to his service.")
	w.hoptorEngagePlayerLocked(a, p)
	f.phase = hoptorAssassin
	w.hoptorRaiseShieldLocked(h)
	w.gukSayLocked(h, "Assassin, heed the Gravebound Summons! Strike from the shadows!")
	w.mercCallLocked(p, a)
}

// Move the existing boss, taking it out of any player's charm and keeping
// its original camp as the place it returns to after the fight.
func (w *World) recallGukBossLocked(a *NPC, x, y, z, facing float32, charmBreak string) {
	if a.Charm != nil {
		for _, ps := range [...]*petState{w.pets[a.Owner], w.sidePets[a.Owner]} {
			if ps != nil && ps.npc == a {
				w.releaseCharmLocked(ps, w.findSessionByEntityIDLocked(a.Owner), charmBreak, false)
				break
			}
		}
	}
	w.SpatialIndex.Update(a.ServerID, a.X, a.Z, x, z)
	a.X, a.Y, a.Z, a.Facing = x, y, z, facing
	a.roam = roamState{}
	a.stopMoving()
	a.endRound()
	a.chase = chaseState{on: true, fromX: x, fromY: y, fromZ: z, returnToSpawn: true}
}

func (w *World) hoptorEngagePlayerLocked(n *NPC, p *Player) {
	var top int64
	for _, hate := range n.Threats {
		top = max(top, hate)
	}
	n.taunt = tauntHold{}
	w.addThreatLocked(n, p.ServerID, int(top-n.Threats[p.ServerID])+1)
	n.CurrentEnemy = p.ServerID
	w.wakeNPCLocked(n) // npcsets.go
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
			y, ok := w.gukLandingFloorLocked(p.World, p.X, p.Y, p.Z, x, z)
			if !ok {
				continue
			}
			return x, y, z
		}
	}
	return p.X, p.Y, p.Z
}
