package entity

import "time"

// buffwait.go — a weaker buff waits under a stronger one of its line (the
// owner, 2026-12-15: "if a weaker ability like bards lower level power flow
// and mana flow and etc should still be there for the duration, but not take
// effect until the higher is finished. so if higher is cast with 20 dur and is
// down to 4 for example and the lower cast it wont take effect until after the
// 4 secs but still lose the 4 secs"). Until then a line's weaker effect was
// refused while a stronger one was on, and a stronger one took a weaker off
// whatever time it had left (buffline.go), so a bard with Power Vibe and Power
// Jig had gaps between them.
//
// Since then, on a player, a pet and a merc, as heals over time had it already
// (hot.go):
//
//   - a weaker one cast under a stronger goes on when it would outlast it, its
//     time running from its cast, and adds nothing while the stronger is on;
//   - a stronger one landing over a weaker that would outlast it leaves it on,
//     waiting the same way;
//   - the stronger gone, however it ends, the weaker works for what is left.
//
// One that would end first is refused, or taken off, as before: it could never
// do anything but fill a slot of the buff window.
//
// Nothing is marked on the effect: one waits while an effect of its line that
// outranks it is on its bearer (buffWaits), read each time the effects are
// summed, so it is right after a logout, a strip or a cure too. Of a nested
// pair (buffline.go) each shared stat counts its larger once already, so the
// one covered needs no more than to be let on.
//
// It is for effects that are stat changes alone (power and hit points a tick
// as a stat among them) and for the clarity line's power over time
// (enchanter.go). A damage shield, a proc, a speed, an invisibility, a form, a
// ceiling or a rule of its own is refused and replaced as before.
//
// A buff's own slow is no such rule (the owner, 2026-12-25: Sacred Shield
// comes back after Towering Wall): a stat buff that slows its bearer waits as
// any other, and slows nothing while it adds nothing (slowPaused). Until then
// Towering Wall (45 s) or Vanguard took a paladin's Sacred Shield off for good.

// canWait reports an effect that may wait: one of a line, of stat changes (a
// slow of its own aside), no harm and no rule of its own.
func (ae *ActiveEffect) canWait() bool {
	r := ae.Rules
	r.Resist = StatNone             // what a cure reads: nothing it does
	r.SpeedPct = max(r.SpeedPct, 0) // a slow waits with its buff
	return ae.Line != "" && ae.Mods.gives() && r == (EffectRules{}) && ae.HPTick == 0 && ae.PowerTick == 0 &&
		!ae.Root && !ae.Snare && !ae.Speed && !ae.Invis && ae.Proc == 0 && len(ae.MoreProcs) == 0 && len(ae.ProcSpells) == 0 &&
		ae.WereBase == nil && ae.Form == 0 && ae.Shield == nil && !ae.PowerCapped && ae.Food == nil && !ae.petBound
}

// slowPaused reports a buff whose slow is off for now: it waits under a
// stronger of its line, or one nested with it that slows less gives all it
// gives (Vanguard over Sacred Shield). It adds nothing then, so it slows
// nothing either.
func slowPaused(effects []*ActiveEffect, e *ActiveEffect) bool {
	if len(effects) < 2 || !e.canWait() {
		return false
	}
	if buffWaits(effects, e) {
		return true
	}
	for _, o := range effects {
		if o != e && o.Rules.SpeedPct > e.Rules.SpeedPct && nestedLines(o.Line, e.Line) && effectCovers(o, e) {
			return true
		}
	}
	return false
}

// outlasts reports a still on after b ends.
func (ae *ActiveEffect) outlasts(b *ActiveEffect) bool {
	return !b.Until.IsZero() && ae.Until.After(b.Until)
}

// waitsUnder reports ae kept off by over alone as a thing that may wait for
// it: of one line or nested in it, and outlasting it.
func waitsUnder(ae, over *ActiveEffect) bool {
	return ae.canWait() && ae.outlasts(over) && !procRivals(over, ae) && !exclusiveRivals(over, ae) &&
		(sameLine(over.Line, ae.Line) || nestedLines(over.Line, ae.Line))
}

// mayGoUnder reports ae, which something of effects keeps off, going on all
// the same to wait for it: it outlasts every effect that keeps it off.
func mayGoUnder(effects []*ActiveEffect, ae *ActiveEffect) bool {
	return ae.canWait() &&
		lineVerdictBut(effects, ae, func(e *ActiveEffect) bool { return waitsUnder(ae, e) }) == nil
}

// buffWaits reports e waiting: an effect of its line (not one nested with it)
// that outranks it, by the stats they share, is on its bearer too.
func buffWaits(effects []*ActiveEffect, e *ActiveEffect) bool {
	if len(effects) < 2 || !e.canWait() {
		return false
	}
	line := readLine(e.Line)
	for _, o := range effects {
		if o == nil || o == e || o.Line == "" || oneSpell(o.SpellID, e.SpellID) || empathyStacksWith(o.SpellID, e.SpellID) {
			continue
		}
		oLine := readLine(o.Line)
		if o.Line != e.Line && !sameRead(oLine, line) || nestedRead(oLine, line) {
			continue // a nested pair: each shared stat its larger once (sumEffectMods), the rest of both kept
		}
		if so, se := lineStrengths(o, e, oLine, line); so > 0 && (so > se || so == se && o.Rank > e.Rank) { // lineOutranks
			return true
		}
	}
	return false
}

// withoutWaiting is effects without those that wait: the same slice when none
// does. A nil one among them (a tick's held one, ownfight.go) stays.
func withoutWaiting(effects []*ActiveEffect) []*ActiveEffect {
	for i, e := range effects {
		if e == nil || !buffWaits(effects, e) {
			continue
		}
		out := append(make([]*ActiveEffect, 0, len(effects)), effects[:i]...)
		for _, r := range effects[i+1:] {
			if r == nil || !buffWaits(effects, r) {
				out = append(out, r)
			}
		}
		return out
	}
	return effects
}

// clarityWaits reports ae, a clarity line's power over time, waiting: one of
// its slot that gives more a tick is on t.
func clarityWaits(t *Player, ae *ActiveEffect, now time.Time) bool {
	if ae.PowerTick <= 0 || ae.HPTick != 0 || !clarityFamily(ae.Name) {
		return false
	}
	for _, e := range t.Effects {
		if e != ae && clarityRivals(e, ae) && now.Before(e.Until) && e.PowerTick > ae.PowerTick {
			return true
		}
	}
	return false
}

// clarityRivals reports two clarity line effects of one slot.
func clarityRivals(e, ae *ActiveEffect) bool {
	return e.SpellID != ae.SpellID && !empathyStacksWith(ae.SpellID, e.SpellID) &&
		e.PowerTick > 0 && clarityFamily(e.Name) && claritySlot(e.Name) == claritySlot(ae.Name)
}
