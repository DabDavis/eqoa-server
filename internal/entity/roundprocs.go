package entity

import (
	"time"
)

// roundprocs.go — a melee round's procs, rolled at the round's start.
//
// The owner, 2026-12-18: "the procs per round should all be calculated at the
// beginning of the round before quad damage". Until then each landed hit of a
// round rolled its procs after its damage (playerProcsLocked after
// playerHitLocked's hit, a pet's after petHitLocked's, a merc's after its
// mercMeleeHitLocked), so a quad's procs came spread over its 2.4 s, and a hit
// that killed left the round's later hits' procs unrolled.
//
// Now, as the round begins (its swing told), the procs of every hit it will
// swing are rolled and land at once, one hit's after another, each with the
// round's hit number it would have had (RoundHits: which hand's weapon procs,
// handProcLocked; a limited proc's round, procsOfRound; a together proc's one
// roll a hit, beginProcHit), stopping when the creature dies. The hits then
// land their damage alone (the damage, hitLandedLocked, a mark's answer, the
// creature's damage shield, wear, a kill's mystery travel stay per hit).
//
// A round's procs roll only when its first hit would land as the round begins:
// in reach, and none of the gates that keep a hit from landing (hitHeldLocked)
// holding. A round out of reach at its start rolls none, as an out-of-reach hit
// rolled none; a round whose hits come back into reach later lands them with no
// procs.
//
// The same for a pet's round (petRoundProcsLocked) and a merc's
// (mercRoundProcsLocked). A duel's rounds (duel.go, duelfight.go, duelprocs.go)
// keep their procs per hit: their own path.

// hitHeldLocked reports a hit of p's swing that would not land on npc now:
// playerHitLocked's gates, asked without what they do (no word told, no power
// or ammunition spent, no relic strike): the water's edge between (water.go), a
// Metal Moogie's countdown, a target out of sight (sight.go; a shot's quest
// wall too), the Icetomb's shield (icetomb.go), a thrown potion's round that
// cannot be thrown (throwPayableLocked: potion.go), a bow's shot without its
// ammunition or power (rangedpower.go). Must be called with the lock held.
func (w *World) hitHeldLocked(p *Player, npc *NPC) bool {
	return w.apartLocked(p, npc) || npc.duelHeld() || w.hitUnseenLocked(p, npc) || w.icetombTakesHitsLocked(npc) ||
		!w.throwPayableLocked(p) || !w.shotPayableLocked(p)
}

// hitUnseenLocked is shotUnseenLocked's and meleeUnseenLocked's test, untold.
func (w *World) hitUnseenLocked(p *Player, npc *NPC) bool {
	if !w.seesCreatureLocked(p, npc) {
		return true
	}
	return p.Swing.Kind >= swingRange1 && p.Swing.Kind <= swingRange4 && w.playerWalledOffLocked(p, npc, "shot")
}

// icetombTakesHitsLocked is whether icetombRelicHitLocked takes every hit on n
// (its shield up, its immune stage, its wall): no hit's procs follow.
func (w *World) icetombTakesHitsLocked(n *NPC) bool {
	if w.icetombRaidBlockLocked(n) != nil {
		return true
	}
	in, ok := w.icetombBossLocked(n)
	if !ok {
		return false
	}
	if in.icetomb.raid != nil {
		return in.icetomb.raid.immune()
	}
	return in.icetomb.walled
}

// shotPayableLocked is shotPowerLocked's answer with nothing taken.
func (w *World) shotPayableLocked(p *Player) bool {
	if !rangedShot(p) {
		return true
	}
	if !hasAmmo(p) {
		return false
	}
	cost := w.shotPowerCost(p)
	return cost <= 0 || p.Power >= cost
}

// roundProcsLocked rolls and lands the procs of every hit of the player's
// round just begun on npc (the file's doc). It reports a kill (the creature
// dead or gone). Must be called with the lock held.
func (w *World) roundProcsLocked(p *Player, npc *NPC, now time.Time) bool {
	if !inReach(p, npc) || w.hitHeldLocked(p, npc) {
		return false
	}
	sess := w.findSessionByEntityIDLocked(p.ServerID)
	if sess == nil || w.objectIDForEntityLocked(sess, npc.ServerID) == 0 {
		return false // its hits will end the fight (playerRoundHitsLocked)
	}
	start, was := p.RoundStart, p.RoundHits
	n := len(swingHits(p.Swing.Kind))
	for i := 1; i <= n; i++ {
		p.RoundHits = i // the hit whose procs these are: its hand, as it lands (handProcLocked)
		killed := w.playerProcsLocked(sess, p, npc, now)
		if killed || npc.Dead || w.NPCs[npc.ServerID] != npc {
			if p.RoundStart.Equal(start) {
				p.RoundHits = was
			}
			return true
		}
		if p.IsDead() || !p.RoundStart.Equal(start) || p.AttackTarget != npc.ServerID || !inReach(p, npc) {
			break // its procs ended the round its own way (its own death, a travel away)
		}
	}
	if p.RoundStart.Equal(start) {
		p.RoundHits = was
	}
	return false
}

// petRoundProcsLocked rolls and lands the procs of every hit of a pet's round
// just begun on t: its template's (petTemplateProcLocked) and its effects'
// (petProcsLocked), a hit's after a hit's, as petHitLocked rolled them after
// each hit. The pet begins a round only in its reach (petFightLocked); across
// the water's edge none rolls. It reports a kill.
func (w *World) petRoundProcsLocked(ps *petState, t *NPC, hits int, now time.Time) bool {
	pet := ps.npc
	if w.introHeldLocked(t.World, t.Instance) || w.npcsApartLocked(pet, t) {
		return false
	}
	for range hits {
		if w.petTemplateProcLocked(ps, t, now) || w.petProcsLocked(ps, t, now) || t.Dead || w.NPCs[t.ServerID] != t {
			return true
		}
		if pet.Dead {
			return false
		}
	}
	return false
}

// mercRoundProcsLocked rolls and lands the procs of every hit of a merc's
// round just begun on t (bearerProcsLocked's, a hit's after a hit's), when its
// first hit would reach (mercHitReach) and land (not across the water's edge).
// It reports a kill.
func (w *World) mercRoundProcsLocked(ms *mercState, t *NPC, hits int, now time.Time) bool {
	m := ms.npc
	if dist3(m.X, m.Y, m.Z, t.X, t.Y, t.Z) > mercHitReach(t) || w.introHeldLocked(t.World, t.Instance) || w.npcsApartLocked(m, t) {
		return false
	}
	for range hits {
		b := w.mercBearer(ms)
		if b == nil || m.Dead {
			return false
		}
		if w.bearerProcsLocked(b, t, now) || t.Dead || w.NPCs[t.ServerID] != t {
			return true
		}
	}
	return false
}
