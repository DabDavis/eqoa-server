package entity

import (
	"testing"
	"time"
)

func TestSharedPierceDebuff(t *testing.T) {
	const record = `{"v":1,"scope":"target","harmful":true,"duration_s":60,"effects":[
		{"kind":"hp","amount":-10,"resist":"fr"},
		{"kind":"hp","amount":-10,"resist":"cr"},
		{"kind":"stat","stat":"pierce","amount":-35},
		{"kind":"stat","stat":"blunt","amount":-35},
		{"kind":"stat","stat":"slash","amount":-35},
		{"kind":"stat","stat":"ranged","amount":-35}]}`
	d := SpellDefFrom("Test Expose", "", "", record)
	if len(d.Effects) != 5 || d.Effects[0].Kind != EffectHP || d.Effects[1].Kind != EffectHP {
		t.Errorf("want both strikes and three distinct resist changes, got %d effects", len(d.Effects))
	}
	now := time.Now()
	p := &Player{Level: 60}
	ae := lasting(&castState{spell: CastSpell{Def: d}}, p, now)
	if ae == nil || ae.Until.Sub(now) != time.Minute {
		t.Fatal("expected a one-minute debuff")
	}
	npc := &NPC{Effects: []*ActiveEffect{ae}}
	for _, typ := range []byte{7, 5, 1, 3} {
		p.PrimaryType = typ
		if got := meleeDebuffed(p, 1, npc, 1000, now); got != 1350 {
			t.Errorf("weapon type %d: got %d, want 1350", typ, got)
		}
	}
}

func TestSharedPierceDebuffArea(t *testing.T) {
	pierce := SpellEffect{Kind: EffectStat, Stat: StatPierce, Amount: -20}
	ranged := pierce
	ranged.Stat = StatRanged
	short := ranged
	short.EndsOnContact = true
	d := SpellDef{Harmful: true, Effects: []SpellEffect{pierce, short},
		Area: &SpellArea{Effects: []SpellEffect{ranged, pierce}}}
	d.lineDefaults()
	if len(d.Effects) != 2 {
		t.Error("debuffs with different expiry rules must stay separate")
	}
	if len(d.Area.Effects) != 1 || d.Area.Effects[0] != pierce {
		t.Error("expected one shared resistance reduction on secondary targets")
	}
}

func TestSharedPierceDebuffVariants(t *testing.T) {
	for _, tc := range []struct {
		name, effects string
		want          int
	}{
		{"ranged first", `{"stat":"ranged","kind":"stat","amount":-20},{"stat":"pierce","kind":"stat","amount":-20}`, -20},
		{"ranged only", `{"stat":"ranged","kind":"stat","amount":-20}`, -20},
		{"pierce only", `{"stat":"pierce","kind":"stat","amount":-20}`, -20},
		{"distinct reductions", `{"stat":"pierce","kind":"stat","amount":-10},{"stat":"ranged","kind":"stat","amount":-20}`, -30},
	} {
		t.Run(tc.name, func(t *testing.T) {
			d := SpellDefFrom("Test Expose", "", "", `{"v":1,"scope":"target","harmful":true,"duration_s":30,"effects":[`+tc.effects+`]}`)
			ae := lasting(&castState{spell: CastSpell{Def: d}}, &Player{}, time.Now())
			if ae == nil {
				t.Fatal("missing debuff")
			}
			if ae.Mods.Pierce != tc.want {
				t.Errorf("got %d, want %d", ae.Mods.Pierce, tc.want)
			}
		})
	}
}
