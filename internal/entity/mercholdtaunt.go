package entity

import (
	"slices"
	"time"
)

// mercholdtaunt.go — a tank merc keeps a lead on the creature fighting it, and keeps the power
// for one round of its quick taunts, while the server's taunt setting is above 0 (tauntadd.go).
//
// With taunts that only add hate (the setting above 0) a tank merc that held its creature cast no
// taunt at it (mercTauntTurnLocked: its power for its attacks), and the creature went to whoever
// passed its hate. Now, for a tank merc (warrior, paladin, shadow knight) with the setting above 0:
//   - holding: while the creature fights it, it casts its best ready quick taunt (the book's order,
//     power and reach, as its other taunts) while its lead is under mercHoldLeadTimes times its
//     strongest quick taunt's hate (mercTauntHateLocked: as the taunt lands). Its lead is its own
//     hate less the highest above 0 of anyone else on the creature's list, not counting the player
//     tanks and tank mercs of its owner's group or raid, nor its owner's other tank mercs (so it does
//     not compete with them); with no one else counted it does not taunt. A loose creature fighting
//     another of its team still comes first (mercLooseFoeLocked), and a creature fighting another
//     is taunted as before;
//   - power: an attack, a damage over time or a debuff that costs power is cast only while what is
//     left after it pays one round of its quick taunts (mercTauntKeepLocked); its best hit has no
//     exception. Free ones, its auto attacks, taunts, heals and buffs are as they were.
//
// A quick taunt is one of its book's taunts (useTaunt) with a recast of mercQuickTauntRecast or
// less that it may cast at that creature (an undead line at undead alone), whether or not it is
// ready, in reach or paid for. At 0, at a dummy or in a challenge, and for every other merc,
// nothing here applies.

// mercQuickTauntRecast is the longest recast of a quick taunt.
const mercQuickTauntRecast = 6 * time.Second

// mercHoldLeadTimes is how many of its strongest quick taunt's hate a holding tank merc keeps as
// its lead.
const mercHoldLeadTimes = 2

// mercHoldsLocked reports whether the file's rules apply to the merc at t: a tank, the setting
// above 0, no dummy and no challenge. Must be called with the lock held.
func (w *World) mercHoldsLocked(ms *mercState, t *NPC) bool {
	return ms.role == roleTank && w.tauntAddPct > 0 && t != nil && t.Dummy == NotDummy && t.challenge == nil
}

// mercQuickTauntsLocked is the merc's quick taunts at t (the file's doc), in its book's order. Must
// be called with the lock held.
func (w *World) mercQuickTauntsLocked(ms *mercState, t *NPC) []mercSpell {
	var out []mercSpell
	for _, sp := range ms.mercBook() {
		if sp.use == useTaunt && sp.s.Recast <= mercQuickTauntRecast && w.petUndeadMayLocked(sp.s, t) {
			out = append(out, sp)
		}
	}
	return out
}

// mercTauntHateLocked is the hate the merc's taunt s adds as it lands with the setting above 0
// (merccast.go mercHarmLocked): each hate of it on its target, a player's taunt's of its class.
// Must be called with the lock held.
func (w *World) mercTauntHateLocked(ms *mercState, s *CastSpell) int64 {
	var n int64
	for _, e := range s.Def.Effects {
		if e.Self || e.Kind != EffectHate {
			continue
		}
		n += pctOf(pctOf(int64(playerTauntHate(max(spellAmount(e, ms.body), 1))), w.tauntAddPct), playerTauntHatePct(ms.body.Class))
	}
	return n
}

// mercTauntKeepLocked is the power the merc keeps from its attacks and debuffs at t: one round of
// its quick taunts' cost while the file's rules apply, else 0. Must be called with the lock held.
func (w *World) mercTauntKeepLocked(ms *mercState, t *NPC) int {
	if !w.mercHoldsLocked(ms, t) {
		return 0
	}
	keep := 0
	for _, sp := range w.mercQuickTauntsLocked(ms, t) {
		keep += sp.s.PowerCost
	}
	return keep
}

// mercKeepsFor reports whether the merc keeps its power from s: s costs power, and what is left
// after it would not pay keep.
func mercKeepsFor(m *NPC, s *CastSpell, keep int) bool {
	return keep > 0 && s.PowerCost > 0 && m.Power-s.PowerCost < keep
}

// mercLeadLocked is the merc's lead on t (the file's doc) and whether anyone else is counted. Must
// be called with the lock held.
func (w *World) mercLeadLocked(ms *mercState, t *NPC) (int64, bool) {
	m := ms.npc
	var top int64
	found := false
	for id, v := range t.Threats {
		if id == m.ServerID || v <= 0 || w.mercLeavesOutLocked(ms, id) {
			continue
		}
		if !found || v > top {
			top, found = v, true
		}
	}
	return t.Threats[m.ServerID] - top, found
}

// mercLeavesOutLocked reports one whose hate a holding tank merc does not count: a player tank or
// a tank merc of its owner's group or raid, or another tank merc of its owner's. Must be called
// with the lock held.
func (w *World) mercLeavesOutLocked(ms *mercState, id EntityID) bool {
	o := ms.owner
	if o == nil {
		return false
	}
	var g *Group
	if o.GroupID != 0 {
		g = w.groups[o.GroupID]
	}
	inGroup := g != nil && slices.Contains(g.Members, id)
	if p := w.Players[id]; p != nil {
		return archetypeOf(p.Class) == archTank && (inGroup || p == o)
	}
	n := w.NPCs[id]
	if !n.isMerc() || n == ms.npc || n.merc.role != roleTank {
		return false
	}
	return inGroup || n.merc.owner == o
}

// mercHoldTauntLocked is a holding tank merc's taunt at t (the file's doc). It reports a cast begun.
// Must be called with the lock held.
func (w *World) mercHoldTauntLocked(ms *mercState, t *NPC, now time.Time) bool {
	quick := w.mercQuickTauntsLocked(ms, t)
	var strongest int64
	for _, sp := range quick {
		strongest = max(strongest, w.mercTauntHateLocked(ms, sp.s))
	}
	lead, others := w.mercLeadLocked(ms, t)
	if !others || strongest <= 0 || lead >= mercHoldLeadTimes*strongest {
		return false
	}
	m := ms.npc
	for _, sp := range quick {
		if !ms.mercReady(sp.s, now) || !mercReaches(m, sp.s, t.X, t.Y, t.Z, npcReachExtra(t)) {
			continue
		}
		w.mercCastLocked(ms, sp.s, t.ServerID, false, now)
		return true
	}
	return false
}
