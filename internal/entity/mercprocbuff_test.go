package entity

import (
	"testing"
	"time"
)

// Heirloom petition 4590: Tribal Ward (the shaman's Elder Master Class) is a
// friendly five-minute defensive proc that heals its bearer over time when
// hit; its proc is a spell of its own (SpellDef.ProcSpells), no Effects row,
// so a merc read it as nothing it casts and its spell window never listed it.
func TestAMercKeepsUpAFriendlyProcSpellBuff(t *testing.T) {
	ward := CastSpell{SpellID: 701246, Name: "Tribal Ward", Scope: 1, Def: SpellDef{
		Duration: 5 * time.Minute,
		ProcSpells: []ProcSpell{{Defense: true, Chance: 100, Duration: 18 * time.Second,
			Effects: []SpellEffect{{Kind: EffectHPTick, Amount: 550, Self: true}}}},
	}}
	if u := mercUseOf(&ward); u != useBuff {
		t.Errorf("Tribal Ward is %q to a merc, want %q", u.name(), useBuff.name())
	}
	// one put on another whose proc moves hate (a Visage) is still not cast
	visage := ward
	visage.Def.ProcSpells = []ProcSpell{{Effects: []SpellEffect{{Kind: EffectHate, Amount: 20}}}}
	if u := mercUseOf(&visage); u == useBuff {
		t.Error("a friend's hate proc read as a buff")
	}
	// a harmful spell's proc is still no buff
	curse := ward
	curse.Def.Harmful = true
	if u := mercUseOf(&curse); u == useBuff {
		t.Error("a harmful spell with a proc read as a buff")
	}
}
