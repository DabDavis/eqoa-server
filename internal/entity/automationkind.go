package entity

import (
	"strings"
	"time"
)

// automationkind.go — what a spell is to the automation limits
// (world.automation_limits, handlers/automation.go; jibrish, 2026-12-22, for
// Vanilla: a client may keep its own player buffed and stocked by itself, and
// may not fight, heal, summon or keep a group up). It is read from what the
// spell does here (SpellDef and its area), never its description, which says
// "increases your hit points" of Roar's instant heal, nor the kind a player
// gave it with /autocast.

// AutoKind is a spell's kind to the automation limits. The numbers go to the
// client (protocol.OpcodeAutomation): never renumber one.
type AutoKind byte

const (
	AutoOther  AutoKind = iota // no lasting buff: a gate, a cure, invisibility, an instant gift of power
	AutoSelf                   // a buff on its caster, or on one friend (cast at the caster alone)
	AutoPet                    // a buff on its caster's pet
	AutoPotion                 // an alchemist's recipe
	AutoAttack                 // at an enemy: damage, a debuff, a taunt, a charm
	AutoHeal                   // gives health, and is no buff of AutoHealBuffLeast
	AutoGroup                  // a friendly spell that reaches more than one
	AutoSummon                 // calls a pet
)

// Allowed is whether a client may cast it by itself where the limits are on
// and nothing exempts its player.
func (k AutoKind) Allowed() bool { return k == AutoSelf || k == AutoPet || k == AutoPotion }

// AutoHealBuffLeast is the shortest a buff that also gives health may last and
// still be a buff: a client casts one again only near its end, so a long one
// (the shaman's forms, Forest's Gift) heals no one by being cast over and
// over; a short one (Roar, Mind & Body) is a heal.
const AutoHealBuffLeast = 300 * time.Second

// autoPotionWords are the last words of what an alchemist's recipe makes, as
// the client knows one (vanilla's autocast.rs potion_product); food, drink and
// other made things are none.
var autoPotionWords = map[string]bool{
	"potion": true, "draught": true, "tonic": true, "corrective": true, "restorative": true, "reconstructive": true,
	"cocktail": true, "vaccine": true, "pill": true, "concoction": true, "flask": true,
}

// AutoKindOf is the spell's kind to the automation limits.
func AutoKindOf(s *CastSpell) AutoKind {
	d := &s.Def
	switch {
	case d.Charms() || d.Harmful && (d.Target != TargetSelf || s.Area.Centre != AreaNone):
		// (a stance's "Decrease STR by 30" on its caster alone reads as harm, and is none)
		return AutoAttack
	case autoMakesPotion(d):
		return AutoPotion
	case d.Summons():
		return AutoSummon
	}
	pet := d.Target == TargetPet || s.Scope == 3
	if !pet && autoReachesMore(s) {
		return AutoGroup
	}
	heals, buff := false, false
	lasts := d.Duration
	for _, e := range d.Effects {
		lasts = max(lasts, e.Duration)
		switch e.Kind {
		case EffectInvis, EffectHide, EffectGate, EffectResurrect, EffectSummonPlayer, EffectEndIllusion, EffectLull, EffectForget:
			// a cast ends the first two; the rest are done when they land
			return AutoOther
		case EffectHate:
			return AutoAttack
		case EffectHP, EffectHPTick:
			heals = heals || autoGives(e)
			buff = buff || e.Kind == EffectHPTick
		case EffectStat:
			heals = heals || e.Stat == StatHoT && autoGives(e)
			buff = true
		case EffectPower, EffectCure, EffectIllusion, EffectDisguise, EffectRaiment, EffectSize, EffectCancel, EffectTrainingPoints:
			// no buff by itself; beside one, part of it
		default:
			buff = true
		}
	}
	buff = buff || len(d.ProcSpells) > 0
	switch {
	case heals && lasts < AutoHealBuffLeast:
		return AutoHeal
	case !buff || lasts <= 0:
		return AutoOther
	case pet:
		return AutoPet
	}
	return AutoSelf
}

// autoGives is whether an effect on health gives it: its figure, or, where that
// is 0, what it grows by (Zoomies' heal over time is all its caster's level).
func autoGives(e SpellEffect) bool {
	return e.Amount > 0 || e.Amount == 0 && (e.LevelPct > 0 || e.AmountTo > 0 || e.ScalePct > 0)
}

// autoReachesMore is whether a friendly spell can land on, or heal, more than
// one: a group's, an area's, a self spell with a share for its group, a buff
// whose procs heal the group.
func autoReachesMore(s *CastSpell) bool {
	if s.Def.Target == TargetGroup || s.Scope == 2 || s.Area.Centre != AreaNone {
		return true
	}
	for _, e := range s.Def.Effects {
		if e.ShareAll || e.ProcHealGroup > 0 {
			return true
		}
	}
	return false
}

// autoMakesPotion is whether all the spell does is make an alchemist's thing.
func autoMakesPotion(d *SpellDef) bool {
	if len(d.Items) == 0 || len(d.Effects) > 0 {
		return false
	}
	for _, it := range d.Items {
		words := strings.Fields(strings.ToLower(it.Name))
		if len(words) == 0 || !autoPotionWords[words[len(words)-1]] {
			return false
		}
	}
	return true
}
