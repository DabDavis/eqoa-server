package entity

import (
	"testing"
	"time"
)

// A bard's PB AE song (Chant of Battle as the database holds it: a self spell
// whose effects are the group's) is one effect on its caster and one on each
// group mate in reach, with its figures (Live petition 5724: "Chant of Battle
// is on me twice?"). Its parts all land as the caster's and its group's share
// (landOnCasterLocked), and the cast left for its targets, nothing but its 45
// s, made a second, empty effect of the spell's name on each ("a duration
// over nothing", lastingParts).
func TestAPBAESongIsOneEffect(t *testing.T) {
	line := "Self, Increase STR by 5, Increase DEX by 5, PB AE, 45sec"
	js := `{"v":1,"scope":"self","target_type":"Self","harmful":false,"duration_s":45,"stack":2,"level":3,"min_level":1,"radius":30,"req_equipment":"Any","sheet_type":"Statistic Change","arch_type":"Buff STR,DEX","effects":[{"id":"0097","type":"Statistic Change","kind":"stat","stat":"str","amount":5,"scope":"group","target_type":"Friendly"},{"id":"0097","type":"Statistic Change","kind":"stat","stat":"dex","amount":5,"scope":"group","target_type":"Friendly"}]}`
	def := SpellDefFrom("Chant of Battle", line, "", js)
	chant := CastSpell{SpellID: 143, DisplayIndex: 143, Name: "Chant of Battle", Scope: 2, Level: 3, Range: 30,
		CastTime: time.Second, Def: def, Area: ReadSpellArea("Chant of Battle", line, def)}
	c := newCaster(t)
	c.p.Class, c.p.Level = classBard, 16
	mate := &Player{ServerID: 1002, Name: "Mate", Class: 0, Level: 16, HP: 300, MaxHP: 300, X: 105, Y: 10, Z: 100}
	c.w.Players[mate.ServerID] = mate
	group(c.w, 77, c.p, mate)
	if !c.w.StartCast(c.sess, chant, c.me, c.at(0)) {
		t.Fatal("the chant did not begin")
	}
	for d := time.Duration(0); d <= 3*time.Second; d += 100 * time.Millisecond {
		c.tick(d)
	}
	for _, p := range []*Player{c.p, mate} {
		var named, buffs int
		for _, e := range p.Effects {
			if e.Name == chant.Name {
				named++
			}
		}
		for _, b := range p.Buffs {
			if b.Name == chant.Name {
				buffs++
			}
		}
		if named != 1 || buffs != 1 {
			t.Errorf("%s holds %d effects and %d buff slots of Chant of Battle, want one of each", p.Name, named, buffs)
		}
		if p.Mods.Str != 5 || p.Mods.Dex != 5 {
			t.Errorf("%s's chant gives STR %d DEX %d, want 5 and 5", p.Name, p.Mods.Str, p.Mods.Dex)
		}
	}
}
