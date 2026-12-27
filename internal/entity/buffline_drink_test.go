package entity

import (
	"strings"
	"testing"
	"time"
)

// A drink's resists are a self buff's (buffline.go; petition 7423; SOE's update
// notes of March 9 and 10, 2006): they count beside a ward cast on the drinker,
// whichever came first, and not twice over beside another drink's or a self
// buff's.
func TestADrinksResistsStackWithAWard(t *testing.T) {
	noResist(t)
	drink := func(item int, name, line string) CastSpell {
		pe := PotionEffect{PatternID: item, ItemName: name, Name: name, Def: ParseSpellText(line)}
		return pe.castSpell()
	}
	tonic := drink(50036, "Tonic", "Self, Increase AR by 45, 30min")
	lesser := drink(50035, "Lesser Tonic", "Self, Increase AR by 30, 30min")
	vaccine := drink(50107, "Wonderous Vaccine", "Self, Increase Resist Poison by 65, Increase Resist Disease by 65, 30min")
	disease := buffOf(700184, 20, 1, "Disease Ward", "Target, buff DR, AR by 100, 30min")
	poison := buffOf(700339, 30, 1, "Poison Ward", "Target, buff DR, PR, AR by 100, 30min")

	for _, order := range [][]CastSpell{{tonic, disease}, {disease, tonic}} {
		c := newCaster(t)
		c.castOn(t, order[0], 0)
		c.castOn(t, order[1], 10*time.Second)
		if got := c.effectNames(); len(got) != 2 || c.p.Mods.AR != 145 || c.p.Mods.DR != 100 {
			t.Errorf("%s then %s: %v, AR %d DR %d (want both, AR 145, DR 100)", order[0].Name, order[1].Name, got, c.p.Mods.AR, c.p.Mods.DR)
		}
		if red := redLines(c.sess); len(red) != 0 {
			t.Errorf("%s then %s: told %q", order[0].Name, order[1].Name, red)
		}
	}

	c := newCaster(t)
	c.castOn(t, poison, 0)
	c.castOn(t, tonic, 10*time.Second)
	c.castOn(t, vaccine, 20*time.Second)
	if got := c.effectNames(); len(got) != 3 || c.p.Mods.AR != 145 || c.p.Mods.PR != 165 || c.p.Mods.DR != 165 {
		t.Errorf("Poison Ward, Tonic and Vaccine: %v, AR %d PR %d DR %d (want 145, 165, 165)", got, c.p.Mods.AR, c.p.Mods.PR, c.p.Mods.DR)
	}

	// a second tonic and the drinker's own resist buff share with the first
	c = newCaster(t)
	c.castOn(t, tonic, 0)
	c.castOn(t, lesser, 10*time.Second)
	if c.p.Mods.AR != 45 {
		t.Errorf("Tonic and Lesser Tonic: %v, AR %d (want the stronger's 45)", c.effectNames(), c.p.Mods.AR)
	}
	guard := wbSpell(700947, 30, 0, "Elemental Guard", `{"v":1,"scope":"self","stack":2,"level":30,"duration_s":300,"effects":[{"kind":"stat","stat":"fr","amount":20},{"kind":"stat","stat":"ar","amount":20}]}`)
	c = newCaster(t)
	c.castOn(t, tonic, 0)
	c.castOn(t, guard, 10*time.Second)
	if c.p.Mods.AR != 45 || c.p.Mods.FR != 20 {
		t.Errorf("Tonic and the self Elemental Guard: %v, AR %d FR %d (want 45, 20)", c.effectNames(), c.p.Mods.AR, c.p.Mods.FR)
	}

	// other drinks keep the lines they had
	for _, line := range []string{"Self, Increase AC by 200, 3min", "Self, Increase WIS by 300, 20sec", "Self, Increase AC by 5, Increase AR by 5, 3min"} {
		s := drink(767601, "Ice Totem", line)
		if l := EffectLine(&s); strings.HasPrefix(l, stackLinePrefix) || !strings.HasSuffix(l, "^s2") {
			t.Errorf("%q: line %q", line, l)
		}
	}
}
