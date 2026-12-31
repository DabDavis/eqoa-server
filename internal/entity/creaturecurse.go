package entity

import (
	"log"
	"time"
)

// creaturecurse.go — a damage shield or defensive proc put ON a creature by a
// player's harmful spell: a "reverse damage shield", which hurts the creature
// each time it lands a hit. The druid's Storm Caller's Curse (Thunderous Mark)
// is one in era sources: "2min reverse DS" (Ronson's master class tables,
// eqoa.forumotion.com t347, 2010), "Inflicts Damage on mob when it hits"
// (its line). Its effects JSON writes it as a defensive proc, `{"kind":
// "def_proc","procs":[{"kind":"hp","amount":-400,"resist":"lr","on":
// "defense"}]}`, which readProcsJSON reads as a damage shield (Shield.Min,
// Max) and lasting() puts on the creature as it puts one on a friend. Until
// then nothing read a creature's Shield (dshield.go reads a player's, a pet's
// and a duel foe's), so the curse lasted its time and did nothing.
//
// The rules (ours where it says so):
//   - a curse is an effect on a free creature (no owner: never a pet, a merc or
//     a charmed creature, whose own shields are dshield.go's) that came of a
//     harmful spell (Rules.Harm), for its time, cast by a player still in the
//     creature's world;
//   - each melee hit the creature lands on a player, a merc or a pet that it
//     does not kill is answered after the bearer's own shields and the
//     creature's damage mark (markhit.go): the strongest damage shield of its
//     curses whole, as a damage shield answers (dshield.go), and each
//     defensive proc at defProcChancePct, resisted by the creature's level
//     against its caster's (procResistPct), all of it cut by the creature's
//     strength in the curse's resist (creatureResists);
//   - each answer is its caster's hit as a spell's (spellHitLocked: told to the
//     caster as a shield's or a proc's figure, the creature's hate for the
//     caster, a kill the caster's), with no 0x00B1 (ours, as a mark's answer:
//     the caster may be far off) but its own look where its effects JSON names
//     one (proc_fx: proclook.go), the creature's own and on it;
//   - only the creature's melee hits answer, not its spells, procs or ticks,
//     as with a mark.

// curseShieldsAt is what of npc's effects at now answer its own hit: lasting
// harmful effects of a player's that carry a shield, on a creature no one
// owns.
func (n *NPC) curseShieldsAt(now time.Time) []*ActiveEffect {
	if n.Owner != 0 {
		return nil
	}
	var out []*ActiveEffect
	for _, e := range n.Effects {
		if e.Shield != nil && e.Rules.Harm && now.Before(e.Until) && (e.Shield.Max > 0 || e.Shield.ProcMax > 0) {
			out = append(out, e)
		}
	}
	return out
}

// creatureCurseLocked answers npc's own melee hit, landed, with its curses
// (the file's doc); struck is what it hit. It reports a kill. Must be called
// with the lock held.
func (w *World) creatureCurseLocked(npc *NPC, struck EntityID, now time.Time) bool {
	if npc.Dead || npc.HP <= 0 {
		return false
	}
	curses := npc.curseShieldsAt(now)
	if len(curses) == 0 {
		return false
	}
	casterOf := func(ae *ActiveEffect) *Player {
		c := w.Players[ae.Caster]
		if c == nil || c.IsDead() || c.World != npc.World {
			return nil
		}
		return c
	}
	undead := func() bool { return w.undeadLocked(npc) }
	on := func(ae *ActiveEffect) bool { return !ae.Shield.Undead || undead() }
	roll := func(lo, hi int) int {
		if hi > lo {
			return lo + procIntn(hi-lo+1)
		}
		return lo
	}
	answer := func(c *Player, ae *ActiveEffect, n int, kind numberKind) bool {
		n = -creatureResists(ae.Rules.Resist, npc, -n, now)
		if n <= 0 {
			return false
		}
		log.Printf("Curse: %s hits under %q: %d to it, %s's", npc.Name, ae.Name, n, c.Name)
		w.npcProcLookLocked(npc, struck, ae.Shield.FX, ae.Shield.FXAt.onSelf(true))
		return w.spellHitLocked(c, w.sessionOfLocked(c), npc, n, kind)
	}
	// the strongest damage shield, whole (dshield.go's rule)
	var best *ActiveEffect
	var bestBy *Player
	for _, ae := range curses {
		if ae.Shield.Max <= 0 || !on(ae) || (best != nil && ae.Shield.Max <= best.Shield.Max) {
			continue
		}
		if c := casterOf(ae); c != nil {
			best, bestBy = ae, c
		}
	}
	if best != nil && answer(bestBy, best, roll(best.Shield.Min, best.Shield.Max), numberShield) {
		return true
	}
	// each defensive proc at its chance
	for _, ae := range curses {
		if ae.Shield.ProcMax <= 0 || !on(ae) || npc.Dead {
			continue
		}
		c := casterOf(ae)
		if c == nil || procIntn(100) >= defProcChancePct {
			continue
		}
		n := roll(ae.Shield.ProcMin, ae.Shield.ProcMax)
		if ae.Rules.Resist != StatMind && procIntn(100) < procResistPct(c.Level, npc.Level)-npcResistOffPct(npc, now) {
			n = ae.Shield.ProcMin // resisted, the least it can (dshield.go)
		}
		if answer(c, ae, n, numberProc) {
			return true
		}
	}
	return false
}

// creatureHitAnswersLocked is what npc's own melee hit, landed and leaving its
// target (struck) standing, sets off of what players put on npc: its damage mark
// (markhit.go), then its curses (above). It reports a kill. Must be called
// with the lock held.
func (w *World) creatureHitAnswersLocked(npc *NPC, struck EntityID, now time.Time) bool {
	return w.creatureMarkLocked(npc, now) || w.creatureCurseLocked(npc, struck, now)
}
