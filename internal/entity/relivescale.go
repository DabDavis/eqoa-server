package entity

import "math"

// A Relive's own spells, scaled (the owner, 2026-12-03, Heirloom petition 3890: "when scaling down lvls, still
// seeing a lot of spell blocks"). Until then a reliving character was refused any spell above its
// Relive level and any a mastery adds (marks.go's reliveCastRefusalLocked). The owner's answer (2026-12-03): allow
// the character's own spells while reliving, their effects scaled down to the Relive level. So a
// spell its true level may cast is cast, and one above the Relive level lands with its figures
// times the Relive level over the spell's level (a level 60 heal of 600 at Relive 20 heals 200):
// hit points and power now and per tick, stats, hate, procs, damage shields and a mark's heal, each
// at least 1 where it did anything; its power cost and the lowest level it takes on are the same
// share, and it is a spell of the Relive level. What is no figure of strength is left whole: percentages (a
// rez's, a ward's, a snare's, a run speed), caps, durations, a set figure (Set), summons and
// charms (their own level rules). The proportion is ours. The masteries' passive stats still sleep
// (refreshCMLocked); only their spells are cast.

// reliveScaleSpell scales spell's figures to p's Relive level when it is above it (StartCast, after
// reliveCastRefusalLocked); anything else is left as it is. The spell is the cast's own copy; its
// effect lists are copied before they change.
func reliveScaleSpell(p *Player, spell *CastSpell) {
	if p == nil || p.Relive == nil || spell.ItemCast || spell.Travel != nil || spell.Familiar != nil ||
		spell.Level <= p.Level || p.Level <= 0 {
		return
	}
	f := float64(p.Level) / float64(spell.Level)
	spell.Def.Effects = reliveScaledEffects(spell.Def.Effects, f)
	if a := spell.Def.Area; a != nil && len(a.Effects) > 0 {
		c := *a
		c.Effects = reliveScaledEffects(a.Effects, f)
		spell.Def.Area = &c
	}
	if len(spell.Area.Effects) > 0 {
		spell.Area.Effects = reliveScaledEffects(spell.Area.Effects, f)
	}
	// and it is cast as a spell of the Relive level: its power the same share, its lowest level
	// a target may be (workbook.go's tooLowLocked) the same share, its level the Relive level's
	if spell.PowerCost > 0 {
		spell.PowerCost = reliveScaled(spell.PowerCost, f)
	}
	if spell.Def.MinLevel > 0 {
		spell.Def.MinLevel = reliveScaled(spell.Def.MinLevel, f)
	}
	spell.Level = p.Level
}

// reliveScaledEffects is a copy of es with each figure of strength times f (reliveScaleSpell).
func reliveScaledEffects(es []SpellEffect, f float64) []SpellEffect {
	if len(es) == 0 {
		return es
	}
	out := make([]SpellEffect, len(es))
	copy(out, es)
	for i := range out {
		e := &out[i]
		if e.Set || !reliveScales(e.Kind) {
			continue
		}
		e.Amount = reliveScaled(e.Amount, f)
		e.AmountMax = reliveScaled(e.AmountMax, f)
		e.Cap = reliveScaled(e.Cap, f)
		e.DrainFlat = reliveScaled(e.DrainFlat, f)
	}
	return out
}

// reliveScales is whether an effect's Amount is a figure of strength (reliveScaleSpell's doc).
func reliveScales(k EffectKind) bool {
	switch k {
	case EffectHP, EffectHPTick, EffectPower, EffectPowerTick, EffectStat, EffectHate, EffectProc,
		EffectShield, EffectDefProc, EffectProcHeal, EffectMarkHeal:
		return true
	}
	return false
}

// reliveScaled is n times f, rounded, at least 1 (of its sign) where n was not 0.
func reliveScaled(n int, f float64) int {
	if n == 0 {
		return 0
	}
	v := int(math.Round(float64(n) * f))
	switch {
	case v == 0 && n > 0:
		return 1
	case v == 0 && n < 0:
		return -1
	}
	return v
}
