package entity

import (
	"math"
	"reflect"
)

// werescale.go — a were form's stats grow with its bearer's level (the owner,
// 2026-12-10, board 1627; Live petition 5990, #1600/#1601): every were form
// (wereownbody.go's IsWereForm: the five lines' forms and the Feral masteries'
// two ranks of each) gives two thirds of its stats, hit points and the rest at
// level 30, rising in a straight line to all of them at 60 (Wolfwere's +45 STR
// and STA: +30 at 30, +45 at 60). Below 30 it is two thirds, at 60 and over the
// whole. EQOA-Data's wolfwere guide gives the forms' figures as "Form Stats (Level
// 60)" and says they scale, with no curve; the curve is the owner's, from a
// player's memory of 30/30 at 30.
//
// The form keeps its full figures (ActiveEffect.WereBase) and is scaled from
// them at its landing and again at each level its bearer reaches, and at a login
// (RecalcStats, RestoreEffects), so a form kept on for months follows its bearer up.
// Every figure of the form is scaled, its INT loss too (ours).

const (
	wereScaleFrom = 30 // two thirds at this level and below
	wereScaleTo   = 60 // all from this level up
)

// wereScaled is base at level: each figure times (2/3 at 30 ... 1 at 60),
// rounded to the nearest.
func wereScaled(base StatMods, level int) StatMods {
	level = min(max(level, wereScaleFrom), wereScaleTo)
	// 2/3 + 1/3 * (level-30)/30 = (level+30)/90
	f := float64(level+wereScaleFrom) / float64(wereScaleTo+wereScaleFrom)
	out := base
	v := reflect.ValueOf(&out).Elem()
	for i := 0; i < v.NumField(); i++ {
		if fv := v.Field(i); fv.Kind() == reflect.Int && fv.CanSet() {
			fv.SetInt(int64(math.Round(float64(fv.Int()) * f)))
		}
	}
	return out
}

// scaleWereForm makes a were form's lasting effect its bearer's level's: its
// full figures kept, its own scaled.
func (ae *ActiveEffect) scaleWereForm(level int) {
	if ae.WereBase == nil {
		base := ae.Mods
		ae.WereBase = &base
	}
	ae.Mods = wereScaled(*ae.WereBase, level)
	ae.wereLevel = level
}

// rescaleWereForms brings every were form on p to its level, reporting whether
// one changed (p.Mods then summed again).
func (p *Player) rescaleWereForms() bool {
	changed := false
	for _, e := range p.Effects {
		if e.WereBase != nil && e.wereLevel != p.Level {
			e.scaleWereForm(p.Level)
			changed = true
		}
	}
	if changed {
		p.Mods = sumEffectMods(p.Effects)
		p.StatsDirty = true
	}
	return changed
}
