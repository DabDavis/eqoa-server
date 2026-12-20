package entity

import (
	"slices"
	"time"
)

// mercfightbuff.go — a merc's Master Class's short self buffs, put up in a
// fight (Heirloom petition 4987, Segenbah: "the mercenary troll i made, when i
// grant it the mc of savage it doesnt actuallly get the spells enrage and
// battle regeneration"; the owner, 2026-12-20, yes to work #3461: the merc
// casting its Master Class's short self buffs in fights).
//
// Its book kept a buff only when it lasted mercBuffLasts or more, so the
// Savage's Enrage (a minute: STR and DEX 250, 3,500 health) and Battle
// Regeneration (two minutes, 400 health a tick) never went: a fight's buffs.
// A self buff (scope 0) a rank of its Master Class adds (MasterRanks' Adds)
// that lasts less is kept now, as a fight buff: cast on itself while it
// fights a target (mercCastTurnLocked's harmful half, after a tank's taunt,
// before its debuffs and attacks), ready and paid for, while it is not
// already on it; never out of a fight (mercBuffTurnLocked passes it by). Its
// class's own short self buffs are as they were: a fight's, left out.

// mercFightBuff is whether a buff of under mercBuffLasts is one the merc puts
// up in a fight: a self buff of its Master Class's (the file's doc).
func (ms *mercState) mercFightBuff(s *CastSpell) bool {
	if s.Scope != 0 || s.Def.Duration <= 0 {
		return false
	}
	for _, r := range ms.kit.MasterRanks {
		if r == nil {
			continue
		}
		for _, a := range r.Adds {
			if a.SpellID == s.SpellID || slices.Contains(a.Alts, s.SpellID) {
				return true
			}
		}
	}
	return false
}

// mercFightBuffTurnLocked is a fight buff the merc puts on itself, if one is
// due (the file's doc). It reports a cast begun. Must be called with the lock
// held.
func (w *World) mercFightBuffTurnLocked(ms *mercState, now time.Time) bool {
	m := ms.npc
	for _, sp := range ms.mercBook() {
		s := sp.s
		if !sp.fight || !ms.mercReady(s, now) || w.mercCastingLocked(ms, s) {
			continue
		}
		if buffOn(m.Effects, s) || w.mercBuffComingLocked(ms, s, m.ServerID) {
			continue
		}
		w.mercCastLocked(ms, s, m.ServerID, false, now)
		return true
	}
	return false
}
