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

// A buff scaled on a stat it raises scales on that stat without itself, cast
// again while still on (Live petition 5729: "is the Anthem buffing Stamina as
// well, creating a buff feedback loop?"; the owner, 2026-11-30: fix it).
// Anthem of Hope as the database holds it: +35 STR, STA and CHA, each and 20%
// of the bard's STA, 2 min. Cast on a bard of STA 103, each is 35 + 20 = 55;
// cast again while on, it counted its own +55 STA: 35 + 31 = 66, and more at
// each recast. Now every cast gives 55.
func TestABuffScaledOnItsOwnStatDoesNotFeedItself(t *testing.T) {
	line := "Group, Increase STR by 35 ; Increase 20% based on STA, Increase STA by 35 ; Increase 20% based on STA, Increase CHA by 35 ; Increase 20% based on STA, Radius 30, 2min"
	js := `{"v":1,"scope":"group","target_type":"Friendly","harmful":false,"duration_s":120,"stack":159,"level":20,"min_level":12,"radius":30,"req_equipment":"Any","sheet_type":"Statistic Change","arch_type":"Buff STR,STA,CHA","effects":[{"id":"00A7","type":"Statistic Change","kind":"stat","stat":"str","amount":35,"scale":"sta","scale_pct":20},{"id":"00A7","type":"Statistic Change","kind":"stat","stat":"sta","amount":35,"scale":"sta","scale_pct":20},{"id":"00A7","type":"Statistic Change","kind":"stat","stat":"cha","amount":35,"scale":"sta","scale_pct":20}]}`
	def := SpellDefFrom("Anthem of Hope", line, "", js)
	anthem := CastSpell{SpellID: 900158, DisplayIndex: 900158, Name: "Anthem of Hope", Scope: 2, Level: 20, Range: 30,
		CastTime: 2 * time.Second, Recast: 5 * time.Second, Def: def, Area: ReadSpellArea("Anthem of Hope", line, def)}
	c := newCaster(t)
	c.p.Class, c.p.Level = classBard, 20
	base := c.p.StatNow(StatSta) // 103
	want := 35 + base*20/100
	at := time.Duration(0)
	for cast := 1; cast <= 3; cast++ {
		c.p.Power = c.p.MaxPower
		if !c.w.StartCast(c.sess, anthem, c.me, c.at(at)) {
			t.Fatalf("cast %d did not begin", cast)
		}
		for end := at + 4*time.Second; at <= end; at += 100 * time.Millisecond {
			c.tick(at)
		}
		if c.p.Mods.Sta != want || c.p.Mods.Str != want || c.p.Mods.Cha != want {
			t.Fatalf("cast %d: the Anthem gives STR %d STA %d CHA %d, want %d each (35 and 20%% of STA %d)",
				cast, c.p.Mods.Str, c.p.Mods.Sta, c.p.Mods.Cha, want, base)
		}
		at += 3 * time.Second // past its recast, the Anthem still on
	}
}
