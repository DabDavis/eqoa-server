package entity

import (
	"testing"
	"time"
)

// A vampire in Bat Form or Mist Form casts none of its class's or masteries'
// abilities, what costs no power too (a Deputy's taunt), and nothing is locked
// out by the refusal; the vampires' own and an item's go on. The controls: the
// same taunt in no form, in Vampire Form and once the form has ended is let go.
func TestTheVampiresFormsCastNoOrdinaryAbility(t *testing.T) {
	taunt := artOf(901846, "Protect the Vale")
	taunt.PowerCost, taunt.Recast = 0, 12*time.Second
	taunt.Def = ParseSpellText("Target, Increase Hate by 954")
	in := func(form string) *caster {
		c := newCaster(t)
		c.p.Level, c.npc.HP, c.npc.MaxHP = 60, 100000, 100000
		if form != "" {
			c.land(t, vampireSpell(vampireAbilityNamed(t, form)), c.me, 0)
		}
		return c
	}
	const later = 6 * time.Second

	for _, form := range []string{"", "Vampire Form"} {
		if c := in(form); !c.w.StartCast(c.sess, taunt, c.npcO, c.at(later)) {
			t.Errorf("the control, a taunt in form %q, was not begun", form)
		}
	}

	for form, line := range map[string]string{"Bat Form": batFormLine, "Mist Form": mistFormLine} {
		c := in(form)
		now := c.at(later)
		if c.w.StartCast(c.sess, taunt, c.npcO, now) {
			t.Errorf("a taunt of no power was cast in %s", form)
		}
		if got := c.p.vampireFormRefusal(&taunt, now); got != line {
			t.Errorf("%s: the refusal says %q, want %q", form, got, line)
		}
		for _, l := range c.p.Lockouts {
			if l.spellID == taunt.SpellID {
				t.Errorf("%s: the refused taunt was locked out", form)
			}
		}
		item := taunt
		item.ItemCast = true
		if got := c.p.vampireFormRefusal(&item, now); got != "" {
			t.Errorf("%s: an item's use is refused: %q", form, got)
		}
		for _, a := range seedAbilities(t) {
			s := vampireSpell(a)
			if got := c.p.vampireFormRefusal(&s, now); got != "" {
				t.Errorf("%s: %s, a vampire's own, is refused: %q", form, a.name, got)
			}
		}
		if gaze := vampireSpell(vampireAbilityNamed(t, "Vampiric Gaze")); !c.w.StartCast(c.sess, gaze, c.npcO, now) {
			t.Errorf("%s: Vampiric Gaze was not begun", form)
		}
		if got := c.p.vampireFormRefusal(&taunt, now.Add(time.Minute)); got != "" {
			t.Errorf("%s: refused after the form has ended: %q", form, got)
		}
	}
}
