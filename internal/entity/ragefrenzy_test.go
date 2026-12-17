package entity

import (
	"testing"
	"time"
)

// Rage of Drinal as its row gives it (petition Live 6184, the owner's yes of
// 2026-12-17): STR +75 and the caster's INT, STA +75 and its WIS for 2
// minutes, half its own WIS and INT lost for 2 and a half.
func TestRageOfDrinalsHalvesEndApart(t *testing.T) {
	const js = `{"v":1,"scope":"self","target_type":"Self","harmful":false,"duration_s":150,"stack":901201,"level":40,"min_level":1,"req_equipment":"Any","sheet_type":"Statistic Change","effects":[{"id":"05CE","type":"Statistic Change","kind":"stat","stat":"str","amount":75,"scale":"int","scale_pct":100,"duration_s":120},{"id":"05CE","type":"Statistic Change","kind":"stat","stat":"sta","amount":75,"scale":"wis","scale_pct":100,"duration_s":120},{"id":"05CF","type":"Statistic Change","kind":"stat","stat":"wis","amount":0,"scale":"wis","scale_pct":-50,"resist":"ar","duration_s":150},{"id":"05CF","type":"Statistic Change","kind":"stat","stat":"int","amount":0,"scale":"int","scale_pct":-50,"resist":"ar","duration_s":150}]}`
	noResist(t)
	c := newCaster(t)
	c.p.Level = 51
	c.p.BaseWis, c.p.BaseInt = 55, 56
	c.p.BaseStr, c.p.BaseSta = 100, 100
	c.p.RecalcStats(false)
	str, sta, wis, in := c.p.StatNow(StatStr), c.p.StatNow(StatSta), c.p.StatNow(StatWis), c.p.StatNow(StatInt)
	c.landSeen(t, wbSpell(901201, 51, 0, "Rage of Drinal", js), c.me)
	check := func(when string, ds, da, dw, di int) {
		t.Helper()
		if a, b, g, h := c.p.StatNow(StatStr), c.p.StatNow(StatSta), c.p.StatNow(StatWis), c.p.StatNow(StatInt); a != str+ds || b != sta+da || g != wis+dw || h != in+di {
			t.Errorf("%s: STR %d STA %d WIS %d INT %d, from %d %d %d %d", when, a, b, g, h, str, sta, wis, in)
		}
	}
	check("landed", 75+in, 75+wis, -wis/2, -in/2)
	landed := c.p.Effects[0].Until.Add(-150 * time.Second)
	at := func(s int) time.Duration { return landed.Add(time.Duration(s) * time.Second).Sub(c.t0) }
	c.tick(at(119))
	check("at 119 s", 75+in, 75+wis, -wis/2, -in/2)
	c.tick(at(121))
	check("at 121 s", 0, 0, -wis/2, -in/2)
	c.tick(at(151))
	check("at 151 s", 0, 0, 0, 0)
	if len(c.p.Effects) != 0 {
		t.Errorf("at 151 s: %d effects", len(c.p.Effects))
	}
}

// No stat goes below 0, whatever lowers it.
func TestAStatIsNeverBelowNothing(t *testing.T) {
	c := newCaster(t)
	c.p.BaseWis = 55
	c.p.RecalcStats(false)
	c.p.Mods.Wis = -91
	if got := c.p.StatNow(StatWis); got != 0 {
		t.Errorf("WIS 55 lowered by 91: %d", got)
	}
	c.p.Mods.Wis = -50
	if got := c.p.StatNow(StatWis); got != 5 {
		t.Errorf("WIS 55 lowered by 50: %d", got)
	}
}

// Frenzy's row: 500 more on every melee hit, none once it wears off.
func TestFrenzysRowAddsToEveryMeleeHit(t *testing.T) {
	const js = `{"v":1,"scope":"self","target_type":"Self","harmful":false,"stack":0,"level":60,"min_level":1,"req_equipment":"Any","sheet_type":"Statistic Absolute","duration_s":60,"effects":[{"id":"0969","type":"Statistic Absolute","kind":"stat_set","stat":"maxpower","amount":1,"duration_s":60,"consume":{"count":5,"name":"Unit of Blood","patternid":709302}},{"id":"096A","type":"Statistic Change","kind":"stat","stat":"ac","amount":-963,"duration_s":60},{"id":"096A","type":"Statistic Change","kind":"hp_factor","amount":-17,"duration_s":60},{"id":"096A","type":"Statistic Change","kind":"melee_damage","amount":500,"duration_s":60}]}`
	was := meleeIntn
	meleeIntn = func(n int) int { return 0 }
	defer func() { meleeIntn = was }()
	c := newCaster(t)
	c.p.Level = 60
	c.npc.Level, c.npc.HP, c.npc.MaxHP = 60, 100000, 100000
	hit := func() int {
		c.w.mu.Lock()
		defer c.w.mu.Unlock()
		before := c.npc.HP
		c.w.playerHitLocked(c.sess, c.p, c.npc, c.npcO)
		return before - c.npc.HP
	}
	s := wbSpell(760005, 60, 0, "Frenzy", js)
	if len(s.Def.Unsupported) > 0 {
		t.Errorf("not read: %v", s.Def.Unsupported)
	}
	plain := hit()
	c.landSeen(t, s, c.me)
	if got := hit(); got != plain+500 {
		t.Errorf("a hit under Frenzy: %d, want %d", got, plain+500)
	}
	c.tick(c.p.Effects[0].Until.Add(time.Second).Sub(c.t0))
	if got := hit(); got != plain {
		t.Errorf("after it: %d, want %d", got, plain)
	}
}
