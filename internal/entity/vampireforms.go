package entity

import "time"

// A vampire in Bat Form or Mist Form casts no ability but the vampires' own (the
// owner, 2026-12-29: "block abilities in mist form", then "Add Bat Form"). The
// live game's plan for both, as its developers posted it in November 2008: unable
// "to cast normal abilities while in this form". Their maximum power of 1
// (powercap.go) stops only what costs power: a mastery's taunt or drain
// costs none.
//
// The vampires' own abilities, which cost blood or give it, are taken as no
// normal ones and go on, the forms and the way home among them. An item's Use is
// no ability of the book. Melee is left to each form's own figures. Vampire Form
// is a look alone, and refuses nothing.

const (
	batFormSpellID  = 760003 // tools/seed_vampires.py
	mistFormSpellID = 760006
)

// The lines refusing the cast. The words are ours: no recording has them.
const (
	batFormLine  = "You cannot use that ability in Bat Form."
	mistFormLine = "You cannot use that ability in Mist Form."
)

// vampireAbilities are the vampires' own (tools/seed_vampires.py;
// database/content.go's vampireSpells).
var vampireAbilities = map[int]bool{1807: true, 1823: true, 760001: true, 760002: true, batFormSpellID: true,
	760004: true, 760005: true, mistFormSpellID: true, 760007: true}

// vampireFormRefusal is the line refusing p the cast while it is in Bat Form or
// Mist Form, "" when it may cast it.
func (p *Player) vampireFormRefusal(spell *CastSpell, now time.Time) string {
	if spell.ItemCast || spell.Travel != nil || spell.Familiar != nil || vampireAbilities[spell.SpellID] {
		return ""
	}
	for _, e := range p.Effects {
		if !now.Before(e.Until) {
			continue
		}
		switch e.SpellID {
		case batFormSpellID:
			return batFormLine
		case mistFormSpellID:
			return mistFormLine
		}
	}
	return ""
}
