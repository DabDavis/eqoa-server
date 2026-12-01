package entity

import "time"

// mercpower.go — a merc's power spells go before its damage while its team is
// low on power (the owner, 2026-12-01: "Enchanters, necromaners or anything
// that gives power should place a little more priority on using their mana
// spells. For example power path necro should use their tap if the group is
// low on mana and its up. Enchanters should prioritize giving power to the
// group and player if sufficiently low").
//
// Low is under mercPowerGiftPct of one's power, of those the spell may land
// on, in its reach (and its sight where its landing asks it). In a merc's turn:
//   - a power gift (merccast.go's mercPowerTurnLocked) after its heals, as
//     before; with two or more low in its reach a group's gift goes first
//     (mercGroupGiftLocked), where a bigger gift to one always did;
//   - then an enchanter's power burst (mercBurstTurnLocked), in a fight or
//     out of one, on the lowest who has none, itself only when no one else is
//     low. Until then it came after its pet's care, in a fight alone, under
//     half power, on itself when it was the lowest, and while the lowest had
//     one the next lowest was given none;
//   - a group power tap (usePowerTap: the necromancer's Power path) at its
//     target before its debuffs, its damage over time and its hits, once one
//     of its team other than itself is low (mercTapTurnLocked). It does its
//     target no damage, so it is not cast otherwise: until then it was one of
//     its hits, cast by its worth among them, with no one in need of it, and
//     on its recast when someone was.
//
// While another of its team wants one of these and its recast is over but the merc cannot pay
// for it, its attacks leave it its power (mercPowerKeepLocked): the cheapest
// of them it can ever pay for. A free attack goes on; so do its heals, buffs
// and debuffs, and its attacks while its power spells are on their recast.

// mercLowPower is a team mate's share of its power, and whether it is low (the
// file's doc): never one with no power.
func mercLowPower(mm mercMate) (share float64, low bool) {
	pw, top := mm.power()
	if top <= 0 {
		return 1, false
	}
	return float64(pw) / float64(top), pw*100 < top*mercPowerGiftPct
}

// mercLowInReachLocked is how many of the merc's heals' team, itself left out,
// are low on power in its group spell's reach and sight, counted up to most.
// The distance is asked before the sight (mercGroupReachesLocked). Must be
// called with the lock held.
func (w *World) mercLowInReachLocked(ms *mercState, s *CastSpell, most int) int {
	n := 0
	for _, mm := range w.mercHealTeamLocked(ms) {
		if mm.id() == ms.npc.ServerID {
			continue
		}
		if _, low := mercLowPower(mm); low && w.mercGroupReachesLocked(ms, s, mm) {
			if n++; n >= most {
				break
			}
		}
	}
	return n
}

// mercGroupGiftLocked is the merc's best group power gift that is ready, with
// two or more low in its reach; nil for none. Its caller has asked whether its
// gifts are held, or one is on its way. Must be called with the lock held.
func (w *World) mercGroupGiftLocked(ms *mercState, now time.Time) *CastSpell {
	for _, sp := range ms.mercBook() {
		if sp.use == usePower && sp.s.Scope == 2 && ms.mercReady(sp.s, now) && w.mercLowInReachLocked(ms, sp.s, 2) >= 2 {
			return sp.s
		}
	}
	return nil
}

// mercIsBurst is whether a spell of the merc's book is an enchanter's power
// burst: short power over time on one (mercKeepsShort).
func (ms *mercState) mercIsBurst(sp mercSpell) bool {
	return ms.kit.Class == classEnchanter && sp.use == useBuff && sp.short && mercGivesPower(sp.s)
}

// mercBurstForLocked is whom the merc's power burst s goes to: the lowest in
// its share of power of its buffs' team (its whole group on assist or
// aggressive: merccall.go) that is low, in its reach, and has no such burst on
// it or on its way; itself only when no other is; 0 for none. Must be called
// with the lock held.
func (w *World) mercBurstForLocked(ms *mercState, s *CastSpell) EntityID {
	var id EntityID
	least, self := 1.0, false
	for _, mm := range w.mercBuffTeamLocked(ms) {
		share, low := mercLowPower(mm)
		if !low || mm.id() != ms.npc.ServerID && share >= least || mm.tooLow(s) {
			continue
		}
		x, y, z := mm.place()
		if !mercReaches(ms.npc, s, x, y, z, 0) || buffOn(mm.effects(), s) || w.mercBuffComingLocked(ms, s, mm.id()) {
			continue
		}
		if mm.id() == ms.npc.ServerID {
			self = true
			continue
		}
		id, least = mm.id(), share
	}
	if id == 0 && self {
		return ms.npc.ServerID
	}
	return id
}

// mercBurstTurnLocked is an enchanter's power burst now, if any (the file's
// doc), held as its gifts are. It reports a cast begun. Must be called with
// the lock held.
func (w *World) mercBurstTurnLocked(ms *mercState, now time.Time) bool {
	if ms.kit.Class != classEnchanter || w.ownFightLocked(ms.owner) {
		return false
	}
	for _, sp := range ms.mercBook() {
		if !ms.mercIsBurst(sp) || !ms.mercReady(sp.s, now) {
			continue
		}
		if id := w.mercBurstForLocked(ms, sp.s); id != 0 {
			if w.mercHealHeldLocked(ms) { // its owner's fight not called yet (merccall.go)
				return false
			}
			w.mercCastLocked(ms, sp.s, id, false, now)
			return true
		}
	}
	return false
}

// mercTapReachesLocked is whether the merc's power tap s may go at t: its
// reach and its kind of creature. Must be called with the lock held.
func (w *World) mercTapReachesLocked(ms *mercState, s *CastSpell, t *NPC) bool {
	return mercReaches(ms.npc, s, t.X, t.Y, t.Z, npcReachExtra(t)) && w.petUndeadMayLocked(s, t)
}

// mercTapTurnLocked is a group power tap at t now, if any (the file's doc):
// the best that is ready, one at a time. It reports a cast begun. Must be
// called with the lock held.
func (w *World) mercTapTurnLocked(ms *mercState, t *NPC, now time.Time) bool {
	if t == nil || t.Dead || !ms.mercReactedLocked(t, now) { // a moment before it turns on a new foe (mercoffbeat.go)
		return false
	}
	for _, c := range w.mercCasts {
		if c.ms == ms && c.life == ms.life && mercUseOf(&c.spell) == usePowerTap {
			return false // what it gives is on its way
		}
	}
	for _, sp := range ms.mercBook() {
		if sp.use == usePowerTap && ms.mercReady(sp.s, now) && w.mercTapReachesLocked(ms, sp.s, t) &&
			w.mercLowInReachLocked(ms, sp.s, 1) > 0 {
			w.mercCastLocked(ms, sp.s, t.ServerID, false, now)
			return true
		}
	}
	return false
}

// mercGiftWantedLocked is whether one of the merc's heals' team, itself left
// out, is low in its power gift s's reach and sight. Must be called with the
// lock held.
func (w *World) mercGiftWantedLocked(ms *mercState, s *CastSpell) bool {
	if s.Scope == 2 {
		return w.mercLowInReachLocked(ms, s, 1) > 0
	}
	for _, mm := range w.mercHealTeamLocked(ms) {
		if mm.id() == ms.npc.ServerID {
			continue
		}
		x, y, z := mm.place()
		if _, low := mercLowPower(mm); low && mercReaches(ms.npc, s, x, y, z, 0) && w.mercSeesLocked(ms, mm) {
			return true
		}
	}
	return false
}

// mercPowerKeepLocked is the power the merc's attacks at t leave it for its
// power spells (the file's doc), 0 for none: nothing is looked for unless one
// of them waits on its power alone. Must be called with the lock held.
func (w *World) mercPowerKeepLocked(ms *mercState, t *NPC, now time.Time) int {
	m := ms.npc
	keep := 0
	for _, sp := range ms.mercBook() {
		s, burst := sp.s, ms.mercIsBurst(sp)
		if sp.use != usePower && sp.use != usePowerTap && !burst {
			continue
		}
		if s.PowerCost <= m.Power || s.PowerCost > m.MaxPower || keep > 0 && s.PowerCost >= keep || !ms.mercOffLockout(s, now) {
			continue
		}
		wanted := false
		switch {
		case burst:
			id := w.mercBurstForLocked(ms, s)
			wanted = id != 0 && id != m.ServerID && !w.ownFightLocked(ms.owner)
		case sp.use == usePowerTap:
			wanted = w.mercTapReachesLocked(ms, s, t) && w.mercLowInReachLocked(ms, s, 1) > 0
		default:
			wanted = w.mercGiftWantedLocked(ms, s)
		}
		if wanted {
			keep = s.PowerCost
		}
	}
	return keep
}
