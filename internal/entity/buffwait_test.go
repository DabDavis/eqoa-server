package entity

import (
	"testing"
	"time"
)

// A bard's Power Vibe (134) with about 4 seconds left and Power Jig (90) cast
// under it: the Jig is on, adds nothing until the Vibe ends, then works for
// what is left of its own 24 seconds.
func TestAWeakerBuffWaitsForTheStrongerToEnd(t *testing.T) {
	vibe := buffOf(9101, 49, 2, "Power Vibe", "Group, Increase Power per tic by 134, 24sec")
	jig := buffOf(9102, 40, 2, "Power Jig", "Group, Increase Power per tic by 90, 24sec")
	for _, d := range []*SpellDef{&vibe.Def, &jig.Def} {
		d.Workbook, d.Stack = true, 3
		for i := range d.Effects {
			d.Effects[i].Kind, d.Effects[i].Stat = EffectStat, StatPoT // the workbook's power a tick (spelljson.go)
		}
	}
	c := newCaster(t)
	c.castOn(t, vibe, 0)
	vibeEnds := c.p.Effects[0].Until
	c.castOn(t, jig, 18*time.Second)
	if got := c.effectNames(); len(got) != 2 || c.p.Mods.PoT != 134 {
		t.Fatalf("the Jig under the Vibe: effects %v, PoT %d; want both on and the Vibe's 134", got, c.p.Mods.PoT)
	}
	jigEnds := c.p.Effects[1].Until
	if d := jigEnds.Sub(vibeEnds); d < 15*time.Second || d > 22*time.Second {
		t.Fatalf("the Jig ends %v after the Vibe: its time is to run from its cast", d)
	}
	c.tick(vibeEnds.Sub(c.at(0)) + 100*time.Millisecond)
	if got := c.effectNames(); len(got) != 1 || got[0] != "Power Jig" || c.p.Mods.PoT != 90 {
		t.Fatalf("the Vibe over: effects %v, PoT %d; want the Jig's 90", got, c.p.Mods.PoT)
	}
	c.tick(jigEnds.Sub(c.at(0)) + 100*time.Millisecond)
	if got := c.effectNames(); len(got) != 0 || c.p.Mods.PoT != 0 {
		t.Fatalf("the Jig over: effects %v, PoT %d", got, c.p.Mods.PoT)
	}
}

// A stronger buff over a weaker leaves it on when it would outlast the
// stronger, and takes it off when it would not; a weaker one that would end
// first is refused; nothing but stat changes waits (a shield is replaced).
func TestWhatWaitsAndWhatDoesNot(t *testing.T) {
	long := buffOf(9111, 20, 1, "Long", "Target, Increase STR by 20, 10min")
	short := buffOf(9112, 40, 1, "Short", "Target, Increase STR by 50, 1min")
	c := newCaster(t)
	c.castOn(t, long, 0)
	c.castOn(t, short, 10*time.Second)
	if got := c.effectNames(); len(got) != 2 || c.p.Mods.Str != 50 {
		t.Fatalf("a short stronger over a long weaker: %v, STR +%d; want both, 50", got, c.p.Mods.Str)
	}
	c.tick(90 * time.Second)
	if got := c.effectNames(); len(got) != 1 || c.p.Mods.Str != 20 {
		t.Fatalf("the stronger over: %v, STR +%d; want the weaker's 20 again", got, c.p.Mods.Str)
	}
	c = newCaster(t)
	c.castOn(t, short, 0)
	long.Def.Duration, short.Def.Duration = time.Minute, 10*time.Minute
	c.castOn(t, short, 10*time.Second)
	c.castOn(t, long, 20*time.Second) // the weaker, a minute, under ten
	if got := c.effectNames(); len(got) != 1 || got[0] != "Short" || c.p.Mods.Str != 50 {
		t.Fatalf("a weaker that ends first: %v, STR +%d; want it refused", got, c.p.Mods.Str)
	}
	a := &ActiveEffect{SpellID: 1, Line: "stack1 player +STR", Rank: 1, Mods: StatMods{Str: 5}, Until: c.at(time.Hour)}
	b := &ActiveEffect{SpellID: 2, Line: "stack1 player +STR", Rank: 2, Mods: StatMods{Str: 9}, Until: c.at(time.Minute)}
	if lineDrops([]*ActiveEffect{a}, b) != nil || !buffWaits([]*ActiveEffect{a, b}, a) || buffWaits([]*ActiveEffect{a, b}, b) {
		t.Error("the weaker of two stat buffs is to stay and wait, the stronger not")
	}
	a.Shield = &Shield{}
	if lineDrops([]*ActiveEffect{a}, b) == nil || buffWaits([]*ActiveEffect{a, b}, a) {
		t.Error("the control: a damage shield waits")
	}
}

// A nested pair keeps what only the weaker gives: an all-resist buff (55)
// under a PR/DR one (65) still gives its FR.
func TestANestedBuffDoesNotWait(t *testing.T) {
	all := &ActiveEffect{SpellID: 1, Line: "stack1 player +FR +PR", Rank: 1, Mods: StatMods{FR: 55, PR: 55}}
	pr := &ActiveEffect{SpellID: 2, Line: "stack1 player +PR", Rank: 2, Mods: StatMods{PR: 65}}
	if m := sumEffectMods([]*ActiveEffect{all, pr}); m.FR != 55 || m.PR != 65 {
		t.Errorf("FR %d PR %d, want 55 and 65", m.FR, m.PR)
	}
}

// A pet's the same: the weaker's hit points count once the stronger is gone.
func TestAPetsWeakerBuffWaits(t *testing.T) {
	now := time.Unix(1000, 0)
	weak := buffOf(9121, 20, 1, "Weak", "Target, Increase MaxHP by 100, 10min")
	strong := buffOf(9122, 40, 1, "Strong", "Target, Increase MaxHP by 300, 1min")
	pet := &NPC{Owner: 1, Level: 50, HP: 1000, MaxHP: 1000}
	on := func(s *CastSpell, id, hp int, d time.Duration) {
		ae := &ActiveEffect{SpellID: id, Name: s.Name, Mods: StatMods{MaxHP: hp}, Until: now.Add(d)}
		if over := putOnPetLocked(pet, s, ae); over != nil {
			t.Fatalf("%s refused by %s", s.Name, over.Name)
		}
		pet.syncEffectMaxHP()
	}
	on(&strong, 9122, 300, time.Minute)
	on(&weak, 9121, 100, 10*time.Minute)
	if len(pet.Effects) != 2 || pet.MaxHP != 1300 || pet.effectMods().MaxHP != 300 {
		t.Fatalf("%d effects, max %d", len(pet.Effects), pet.MaxHP)
	}
	pet.Effects = pet.Effects[1:]
	pet.syncEffectMaxHP()
	if pet.MaxHP != 1100 {
		t.Errorf("the stronger gone: max %d, want 1100", pet.MaxHP)
	}
}

// A paladin's Sacred Shield comes back after Towering Wall or Vanguard (the
// owner, 2026-12-25): it waits under either, and its own slow waits with it
// (Vanguard does not slow; Towering Wall slows as much).
func TestASlowingBuffWaitsAndItsSlowWaits(t *testing.T) {
	spell := func(id, level int, name, effects string) CastSpell {
		s := buffOf(id, level, 0, name, "Self, Increase AC by 1, 1min")
		d, err := ParseSpellJSON(name, "", effects)
		if err != nil {
			t.Fatal(err)
		}
		s.Def = d
		return s
	}
	shield := spell(9121, 1, "Sacred Shield", `{"v":1,"scope":"self","duration_s":315360000,"stack":2,"level":1,"effects":[{"kind":"stat","stat":"ac","amount":40},{"kind":"speed","amount":-30}]}`)
	wall := spell(9122, 13, "Towering Wall", `{"v":1,"scope":"self","duration_s":45,"stack":2,"level":13,"effects":[{"kind":"stat","stat":"ac","amount":91},{"kind":"speed","amount":-30}]}`)
	vanguard := buffOf(9123, 12, 0, "Vanguard", "Self, Increase AC by 80, Decrease DEX by 15, 60sec")

	// one with less AC than the Shield leaves it working, and slowing
	ward := buffOf(9124, 20, 0, "Small Ward", "Self, Increase AC by 10, Increase STA by 5, 1min")
	c := newCaster(t)
	base := c.p.SpeedNow()
	c.castOn(t, shield, 0)
	c.castOn(t, ward, 5*time.Second)
	if c.p.Mods.AC != 40 || c.p.SpeedNow() != base*0.7 {
		t.Fatalf("under a smaller ward: AC +%d speed %v of %v; want the Shield's +40, slowed", c.p.Mods.AC, c.p.SpeedNow(), base)
	}
	for _, over := range []CastSpell{wall, vanguard} {
		overAC, overSpeed := 91, float32(0.7)
		if over.Name == "Vanguard" {
			overAC, overSpeed = 80, 1
		}
		for _, first := range []bool{true, false} { // the Shield cast first, or under
			c := newCaster(t)
			base := c.p.SpeedNow()
			casts := []CastSpell{shield, over}
			if !first {
				casts = []CastSpell{over, shield}
			}
			c.castOn(t, casts[0], 0)
			c.castOn(t, casts[1], 5*time.Second)
			if got := c.effectNames(); len(got) != 2 || c.p.Mods.AC != overAC || c.p.SpeedNow() != base*overSpeed {
				t.Fatalf("%s, shield first %v: %v AC +%d speed %v of %v; want both, +%d, %v of it", over.Name, first, got, c.p.Mods.AC, c.p.SpeedNow(), base, overAC, overSpeed)
			}
			c.tick(2 * time.Minute)
			if got := c.effectNames(); len(got) != 1 || got[0] != "Sacred Shield" || c.p.Mods.AC != 40 || c.p.SpeedNow() != base*0.7 {
				t.Fatalf("%s over, shield first %v: %v AC +%d speed %v; want the Shield back, +40, slowed", over.Name, first, got, c.p.Mods.AC, c.p.SpeedNow())
			}
		}
	}
}
