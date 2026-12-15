package entity

import "slices"

// ownfight.go — the fights a player wins or loses alone (the shard's GM
// a GM's petition 1491: "Correct it so mercenarys and healbot did not
// assist you in duels, pvp, or for mr moogies challenge").
//
// A mercenary (merc*.go) and a familiar (familiar.go: Healbot) already kept out
// of a duel and of a PvP fight as far as their own turns went: neither fights a
// player or a duel's pet, a merc never takes on a Metal Moogie, and no heal or
// buff of theirs was begun on a player flagged for PvP or in a duel. What still
// helped:
//   - Mr. Moogie's challenge (metalmoogie.go) was no duel to them: Healbot's
//     600 and a merc's heals and buffs landed on the challenger all through it
//     (Mr. Moogie himself refuses his challenger his buffs: MetalLineDueling);
//   - a merc's heal begun before the fight landed in it (a cast lands its cast
//     time and 1.4 s after it began: mercHelpLocked looked at nothing);
//   - a merc's heal over time put on before the fight went on healing through
//     it, tick by tick.
// Now one test says whose fight is its own (ownFightLocked): a player flagged
// for PvP, in a duel that is on, or dueling a Metal Moogie; and on such a
// player Healbot heals nothing, a merc begins no heal or buff (its own or
// another group member's merc: mercTeamLocked), a merc's cast on its way lands
// nothing, and a merc's heal over time already on it ticks nothing until the
// fight is over (the effect stays and runs out in its own time). What a player
// cast on itself, its own class pet (a duel's and a PvP fight's by their own
// rules: duelfight.go, pvp.go; Metal Moogie's challenger's own pet may hurt
// him) and other players' heals are as they were.

//
// a GM's petition 1901 (2026-11-13): "Mercenaries should not assist
// you in duels, or attack your target while in a duel." A duel is its two's own
// from its accept: its countdown (DuelCountdown, when each side readies itself)
// as well as its fight, so no merc's or familiar's heal or buff lands on a
// duelist then either (ownFightLocked: duelEngagedLocked); and a duelist's mercs
// stand down for it, taking on nothing, its owner's target or any other, and
// letting go of what they fought (mercChooseTargetLocked), /merc attack refused
// (MercLineDueling), until the duel is over.

// MercLineDueling is /merc attack's refusal while its owner is in a duel (ours).
const MercLineDueling = "Your mercenary will not fight while you are in a duel."

// ownFightLocked reports a player in a fight no mercenary or familiar helps in:
// flagged for PvP, in a duel accepted (its countdown or its fight), or dueling a
// Metal Moogie (Mr. Moogie's challenge). Must be called with the lock held.
func (w *World) ownFightLocked(p *Player) bool {
	return p != nil && (p.pvp.on || w.duelEngagedLocked(p.ServerID) || w.metalDuelOfLocked(p.ServerID))
}

// duelEngagedLocked reports a player in a duel accepted: counting down to its
// fight, or fighting it (petition 1901). An invitation and the wager window are
// not yet a duel. Must be called with the lock held.
func (w *World) duelEngagedLocked(id EntityID) bool {
	d := w.duels.of[id]
	return d != nil && (d.Phase == duelOn || d.Phase == duelCountdown)
}

// helperTickHeldLocked reports a heal over time's tick that does nothing now:
// a mercenary's, on a player whose fight is its own (ownFightLocked). Must be
// called with the lock held.
func (w *World) helperTickHeldLocked(t *Player, ae *ActiveEffect) bool {
	return w.mercEffectLocked(ae) && w.ownFightLocked(t)
}

// mercEffectLocked uses the spell's saved source when its caster has left.
// The caster lookup also covers buffs saved before source tags were recorded.
func (w *World) mercEffectLocked(ae *ActiveEffect) bool {
	return ae.figures == figuresMerc || w.NPCs[ae.Caster].isMerc()
}

// playerStatHoTEffectsLocked holds the stat-based heals from mercenary spells
// such as Flowering Health. The same effects are omitted from the heal figures.
func (w *World) playerStatHoTEffectsLocked(p *Player) (effects []*ActiveEffect, held int) {
	effects = p.Effects
	if !w.ownFightLocked(p) {
		return effects, 0
	}
	for i, ae := range p.Effects {
		if !hasSpellStatHoT(ae) || !w.mercEffectLocked(ae) || buffWaits(p.Effects, ae) {
			continue
		}
		if held == 0 {
			effects = slices.Clone(p.Effects)
		}
		effects[i] = nil
		held += ae.Mods.HoT
	}
	return effects, held
}
