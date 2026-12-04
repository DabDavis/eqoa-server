package entity

import (
	"testing"
	"time"
)

// the owner, 2026-12-03, Heirloom petition 3890: a reliving 60 casts its own level 60 spell at Relive 20, its
// figures and its power a third (20/60): a heal of 300 heals 100 for 100 power. The control: the
// same spell at 60, not reliving, heals 300 for 300.
func TestARelivesSpellAboveItsLevelIsScaled(t *testing.T) {
	heal := CastSpell{SpellID: 9601, DisplayIndex: 3, Level: 60, Scope: 0, Name: "Greater Mending", Icon: 0x7966F926,
		CastTime: time.Second, Recast: 3 * time.Second, PowerCost: 300, Range: 30, Def: ParseSpellText("Increase Hitpoints by 300")}
	for _, tt := range []struct {
		name          string
		relive        bool
		healed, spent int
	}{{"reliving at 20", true, 100, 100}, {"a 60", false, 300, 300}} {
		c := newCaster(t)
		c.p.MaxHP, c.p.HP, c.p.MaxPower, c.p.Power = 2000, 1000, 2000, 1000
		c.p.Level = 60
		if tt.relive {
			c.p.Level, c.p.Relive = 20, &ReliveState{Level: 60}
		}
		hp, pw := c.p.HP, c.p.Power
		c.landSeen(t, heal, c.me)
		if c.p.HP-hp != tt.healed || pw-c.p.Power != tt.spent {
			t.Errorf("%s: healed %d for %d power, want %d for %d", tt.name, c.p.HP-hp, pw-c.p.Power, tt.healed, tt.spent)
		}
	}
	if len(heal.Def.Effects) != 1 || heal.Def.Effects[0].Amount != 300 || heal.PowerCost != 300 || heal.Level != 60 {
		t.Errorf("the book's spell changed: %+v", heal)
	}
}

// What a Relive scales: figures of strength, each at least 1 (of its sign); never a percentage, a
// set figure or another kind's amount.
func TestReliveScaledEffects(t *testing.T) {
	es := []SpellEffect{
		{Kind: EffectHP, Amount: -600, AmountMax: -660, Cap: 900},
		{Kind: EffectStat, Stat: StatAR, Amount: 2},
		{Kind: EffectResurrect, Amount: 90},
		{Kind: EffectSnare, Amount: 50},
		{Kind: EffectPower, Amount: 0, Set: true},
	}
	got := reliveScaledEffects(es, 20.0/60)
	if got[0].Amount != -200 || got[0].AmountMax != -220 || got[0].Cap != 300 || got[1].Amount != 1 ||
		got[2].Amount != 90 || got[3].Amount != 50 || got[4].Amount != 0 {
		t.Errorf("scaled %+v", got)
	}
	if es[0].Amount != -600 {
		t.Error("the spell's own list changed")
	}
}
