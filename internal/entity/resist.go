package entity

import (
	"fmt"
	"math/rand"
)

// resist.go — the LEGACY model of what a player's resist takes off a spell's
// damage (combat.resist_model "legacy"): elemental.go is the one owner of
// elemental hit-point damage and calls RollResist, rollResist and
// RollPactResist only under that model, for a rollback. resistDebuffShare
// (a debuff's points off a creature's chance: charm, procs, shields) is no
// damage and holds in either model.
//
// As it was: what a player's resist takes off a spell's damage, as a GM has
// the live game's (F3 20261026-015346): "if you have 315 cap, it hits you
// for 75%", and at that cap "a 2.5% chance to completely fail and hit for
// full, and an additional 5% shot to roll a partial", the partial "between
// 74% and 45%". Read here as: a resist counts up to ResistCap and takes
// ResistCapShare of the damage there, in proportion below it (the line below
// the cap is ours); at the cap a spell's resist fails altogether 2.5% of the
// time (all of it lands) and in part another 5% (it takes a share between
// 45% and 74%), else it takes its 75%. His dice ("if both dice hit, the full
// failure works. Otherwise, the partial failure") come to the same odds.
// Used where a resist cuts a spell: a sparring dummy's element strike
// (sparring.go); a pact's price on its caster (lifetap.go) has its own scale
// below (RollPactResist: 90% at 315). Until then the
// share was resist / (resist + 200), with no cap (200 took half, 600 took 75%).

const (
	// ResistCap is the most of a resist that counts (a GM's "315 cap").
	ResistCap = 315
	// ResistCapShare is the share of a spell's damage of its element a resist
	// at the cap takes: 90% (the owner, 2026-11-11: "if resist is 315+ it
	// should stop 90% damage for its element"; a GM's 75% before).
	ResistCapShare = 0.90

	resistFullFailure    = 0.025 // a resist at the cap fails altogether
	resistPartialFailure = 0.05  // and, besides, in part
	// a partial failure's share, from and to: a GM's 45-74% of his 75% cap
	// share, kept in that proportion to ResistCapShare (54-88.8% at 90%)
	resistPartialLow  = 0.45 / 0.75 * ResistCapShare
	resistPartialHigh = 0.74 / 0.75 * ResistCapShare

	// resistDebuffCapShare is the old line (75% at the cap) a resist debuff on
	// a creature still reads for the points it takes off its chance to resist
	// (enchanter.go, workbook.go): that is no spell's damage, so the owner's
	// 90% left it as it was.
	resistDebuffCapShare = 0.75
)

// ResistOutcome is how a resist went on one spell.
type ResistOutcome int

const (
	ResistHeld    ResistOutcome = iota // it took its share
	ResistPartial                      // it failed in part (the legacy model at the cap; resistance_scaled's second roll)
	ResistFailed                       // it failed altogether: the hit landed whole
	ResistLowered                      // a resist below 0 added to the hit (elemental.go): the share is negative
)

// resistRand is the resist's dice (tests replace it).
var resistRand = rand.Float64

// ResistShare is the share of a spell's damage a resist takes: in
// proportion up to ResistCapShare at ResistCap, no more past it.
func ResistShare(resist int) float64 {
	r := min(max(resist, 0), ResistCap)
	return ResistCapShare * float64(r) / ResistCap
}

// resistDebuffShare is a resist debuff's points off a creature's chance to
// resist, as a share: the old line, resistDebuffCapShare at ResistCap.
func resistDebuffShare(off int) float64 {
	r := min(max(off, 0), ResistCap)
	return resistDebuffCapShare * float64(r) / ResistCap
}

// RollResist is the share a resist takes off one spell's damage: its
// ResistShare, but at the cap the dice may fail it, wholly or in part.
func RollResist(resist int) (float64, ResistOutcome) {
	share := ResistShare(resist)
	if resist < ResistCap {
		return share, ResistHeld
	}
	switch d := resistRand(); {
	case d < resistFullFailure:
		return 0, ResistFailed
	case d < resistFullFailure+resistPartialFailure:
		return resistPartialLow + resistRand()*(resistPartialHigh-resistPartialLow), ResistPartial
	}
	return share, ResistHeld
}

// A pact's price (lifetap.go payPriceLocked) has its own scale (petition
// 1532, a player: "id say cut by 90%" at 350 arcane resist; the owner,
// 2026-11-11: "max ar is 315 for 90%"): the caster's
// resist cuts it in proportion up to PactResistCap, where it takes
// PactResistCapShare, no more past it. Which resist is the price effect's
// own (payPriceLocked's priceResist, 2026-12-16; until then always arcane),
// and a price that names none is taken whole. The shared scale above (75% at 315)
// is left as it is for every other spell.
const (
	// PactResistCap is the most resist that counts against a pact's price.
	PactResistCap = 315
	// PactResistCapShare is the share of the price a resist at PactResistCap takes.
	PactResistCapShare = 0.90
)

// PactResistShare is the share of a pact's price a caster's resist
// takes: in proportion up to PactResistCapShare at PactResistCap.
func PactResistShare(resist int) float64 {
	r := min(max(resist, 0), PactResistCap)
	return PactResistCapShare * float64(r) / PactResistCap
}

// RollPactResist is RollResist on the pact's scale: its PactResistShare,
// and at PactResistCap the same dice (2.5% it fails altogether, another 5%
// in part), a partial failure's share in the same proportion to the cap's
// share as RollResist's (45-74% of 75% there, so 54-88.8% of the price here).
func RollPactResist(resist int) (float64, ResistOutcome) {
	share := PactResistShare(resist)
	if resist < PactResistCap {
		return share, ResistHeld
	}
	switch d := resistRand(); {
	case d < resistFullFailure:
		return 0, ResistFailed
	case d < resistFullFailure+resistPartialFailure:
		scale := PactResistCapShare / ResistCapShare
		return scale * (resistPartialLow + resistRand()*(resistPartialHigh-resistPartialLow)), ResistPartial
	}
	return share, ResistHeld
}

// rollResist is RollResist against a creature of the template: a template's
// resist_fail (Lord Nagafen's, petition 1170: "Resist failure sshould be slightly
// higher") says how often it fails, at any figure of the resist, altogether and
// twice as often in part; its part stays in the proportion a partial failure has
// at the cap, so it never takes more than the resist would have. A resist of 0
// has nothing to fail.
func (t *ClassTemplate) rollResist(resist int) (float64, ResistOutcome) {
	if t == nil || t.ResistFail <= 0 {
		return RollResist(resist)
	}
	share := ResistShare(resist)
	if share <= 0 {
		return 0, ResistHeld
	}
	fail := t.ResistFail / 100
	switch d := resistRand(); {
	case d < fail:
		return 0, ResistFailed
	case d < 3*fail:
		low, high := resistPartialLow/ResistCapShare, resistPartialHigh/ResistCapShare
		return share * (low + resistRand()*(high-low)), ResistPartial
	}
	return share, ResistHeld
}

// resistWords says in the chat what a resist took.
func resistWords(share float64, how ResistOutcome) string {
	switch how {
	case ResistFailed:
		return "your resist failed"
	case ResistPartial:
		return fmt.Sprintf("your resist took only %.0f%%", share*100)
	case ResistLowered:
		return fmt.Sprintf("your lowered resist added %.0f%%", -share*100)
	}
	return fmt.Sprintf("your resist took %.0f%%", share*100)
}
