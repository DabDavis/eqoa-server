package entity

import (
	"strings"
	"testing"
)

// jsonPact is a pact read from the workbook's JSON: 25 to its target, a price
// of 50 to its caster whose resist is res ("" for none).
func jsonPact(t *testing.T, res string) CastSpell {
	t.Helper()
	price := `{"id":"02","kind":"hp","amount":-50,"scope":"self"`
	if res != "" {
		price += `,"resist":"` + res + `"`
	}
	price += `}`
	def, err := ParseSpellJSON("Test Pact", "", `{"v":1,"scope":"target","target_type":"Friendly","harmful":false,`+
		`"effects":[{"id":"01","kind":"hp","amount":25},`+price+`]}`)
	if err != nil {
		t.Fatal(err)
	}
	s := gloomPact()
	s.Name, s.Def = "Test Pact", def
	return s
}

// A price is cut by the resist its own effect names, on the pact's scale
// (90% at 315), and taken whole when it names none or "none" (the master
// class audit, jibrish 2026-12-16: "oh yeah thats bad, fix it"; until then
// every price was cut by the caster's arcane resist): Defile's "dr" by the
// disease resist alone, Sacrifice's and a covenant's (no resist) whole,
// Subversion's "none" whole, a pact's "ar" by arcane as before.
func TestAPriceIsCutByItsOwnResist(t *testing.T) {
	defer withResistModel(ResistModel{Version: ResistModelLegacy})()
	defer withDice(0.5)() // a full resist: the dice at the cap are resist.go's
	for _, tc := range []struct {
		res   string
		want  int    // the caster's hit points after (450 + its 50 price at most)
		words string // what the line says after "costs you N hit points"
	}{
		{"ar", 480, " (your resist took 60%)."},
		{"dr", 495, " (your resist took 90%)."},
		{"", 450, "."},
		{"none", 450, "."},
		{"mind", 450, "."}, // no figure a player has against it
	} {
		c, friend, fo := pactRig(t)
		c.p.ArcaneR, c.p.DiseaseR = 210, 315
		msgs := c.landSeen(t, jsonPact(t, tc.res), fo)
		said := false
		for _, m := range msgs {
			txt := chatText(m)
			if strings.HasPrefix(txt, "Test Pact costs you ") && strings.HasSuffix(txt, " hit points"+tc.words) {
				said = true
			}
		}
		if c.p.HP != tc.want || friend.HP != 125 || !said {
			t.Errorf("resist %q: caster %d HP (want %d), friend %d, said %v", tc.res, c.p.HP, tc.want, friend.HP, said)
		}
	}
}

// The Doomseeker's Sacrifice kills its caster, whatever its arcane resist
// ("Large heal, kills caster"): a price of no resist of its own is taken
// whole, and the target is healed all the same.
func TestSacrificeKillsItsCaster(t *testing.T) {
	c, friend, fo := pactRig(t)
	c.p.ArcaneR = 400
	s := jsonPact(t, "")
	s.Def.Effects[0].Amount, s.Def.Effects[0].AmountMax = 300, 300
	s.Def.Effects[1].Amount, s.Def.Effects[1].AmountMax = -20000, -20000
	c.landSeen(t, s, fo)
	if !c.p.respawnPending() || c.p.HP != 0 || friend.HP != 400 {
		t.Errorf("Sacrifice at 400 AR: caster dead %v (%d HP), friend %d", c.p.respawnPending(), c.p.HP, friend.HP)
	}
}

// A merc's price goes by its own resist too (mercpact.go), never below 1
// hit point: priceResist is the one rule.
func TestPriceResistOfAnEffect(t *testing.T) {
	for _, tc := range []struct {
		e  SpellEffect
		st Stat
		ok bool
	}{
		{SpellEffect{Resist: StatAR}, StatAR, true},
		{SpellEffect{Resist: StatDR}, StatDR, true},
		{SpellEffect{Resist: StatFR}, StatFR, true},
		{SpellEffect{Resist: StatNone}, StatNone, false},
		{SpellEffect{Resist: StatAR, Unresistable: true}, StatNone, false},
		{SpellEffect{Resist: StatMind}, StatNone, false},
		{SpellEffect{Resist: StatStr}, StatNone, false},
	} {
		if st, ok := priceResist(tc.e); st != tc.st || ok != tc.ok {
			t.Errorf("priceResist(%+v resist): %v %v, want %v %v", tc.e.Resist, st, ok, tc.st, tc.ok)
		}
	}
}
