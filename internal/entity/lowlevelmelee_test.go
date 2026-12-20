package entity

import (
	"testing"

	"github.com/eqoa/server/internal/database"
)

func TestLowLevelMeleeShardAndCombat(t *testing.T) {
	// Run a real melee impact, including the handoff to mitigation.
	was := meleeIntn
	defer func() { meleeIntn = was }()
	meleeIntn = func(n int) int { return n - 1 }
	r := newCaster(t)
	n, p, w := r.npc, r.p, r.w
	n.Level, n.tmpl, n.Owner = 11, nil, 0
	p.Class, p.Level, p.AC, p.Agi = 12, 11, 23, 62
	w.SetBalance(NewBalance([]database.BalanceLevel{{Level: 11, DamagePct: 200, HPPct: 100}}, nil))
	raw := npcMeleeOn(n, p, meleeIntn)
	normal := w.npcHitPlayerLocked(n, p, raw)
	early := lowLevelHit(11, 11, raw, 200)
	if early >= normal {
		t.Fatalf("fixture needs distinct hits: %d and %d", early, normal)
	}
	for _, tc := range []struct {
		id   string
		want int
	}{{"", normal}, {"live", early}, {"heirloom", normal}, {" Live ", early}, {"other", normal}} {
		w.ConfigureLowLevelMelee(tc.id)
		for _, hp := range []int{200, 2000} {
			p.HP, p.MaxHP = hp, hp
			w.mu.Lock()
			w.npcMeleeOnPlayerLocked(n, p, 100, false, r.at(0))
			w.mu.Unlock()
			if got := hp - p.HP; got != tc.want {
				t.Fatalf("shard %q, HP %d: landed %d, want %d", tc.id, hp, got, tc.want)
			}
		}
	}
}

func TestLowLevelMeleeSharedProgression(t *testing.T) {
	w := NewWorld()
	w.ConfigureLowLevelMelee("live")
	w.balance = NewBalance([]database.BalanceLevel{{Level: 1, DamagePct: 200, ConPct: 100}},
		[]database.BalanceCon{{Diff: 5, DamagePct: 230}}).
		WithClassLevels([]database.BalanceClassLevel{
			{Class: 12, Level: 10, MeleeTakenPct: 15},
			{Class: 12, Level: 11, MeleeTakenPct: 100},
			{Class: 12, Level: 20, MeleeTakenPct: 115},
			{Class: 0, Level: 20, MeleeTakenPct: 85},
		})
	for level := 1; level <= 60; level++ {
		n := &NPC{Level: level}
		want := lowLevelHit(level, level, 40, 200)
		for class := 0; class <= 14; class++ {
			p := &Player{Class: class, Level: level}
			if got := w.creatureHitPlayerLocked(n, p, 40, false); got != want {
				t.Fatalf("class %d level %d: %d, want %d for identical roll", class, level, got, want)
			}
		}
	}
	// At 35 the level factor is fully applied. Neither the old class
	// spread nor the old +5 multiplier should turn back on there.
	for _, tc := range []struct{ level, want int }{{34, 81}, {35, 88}, {36, 88}, {60, 88}} {
		n := &NPC{Level: tc.level}
		for class := 0; class <= 14; class++ {
			p := &Player{Class: class, Level: tc.level - 5}
			if got := w.creatureHitPlayerLocked(n, p, 40, false); got != tc.want {
				t.Errorf("level %d class %d: got %d want %d", tc.level, class, got, tc.want)
			}
		}
	}
	// At a fixed creature, leveling up must never make a given swing worse.
	n := &NPC{Level: 11}
	for class := 0; class <= 14; class++ {
		prev := 10000
		for level := 1; level <= 60; level++ {
			p := &Player{Class: class, Level: level, AC: 20, Agi: 60}
			raw := npcMeleeOn(n, p, func(limit int) int { return limit - 1 })
			got := w.creatureHitPlayerLocked(n, p, raw, false)
			if got > prev {
				t.Fatalf("class %d level %d: hit rose from %d to %d", class, level, prev, got)
			}
			prev = got
		}
	}
	high := func(ac, agi int) int {
		p := &Player{Class: 12, Level: 11, AC: ac, Agi: agi}
		return w.creatureHitPlayerLocked(n, p, npcMeleeOn(n, p, func(limit int) int { return limit - 1 }), false)
	}
	if high(0, 60) <= high(100, 60) || high(0, 40) <= high(0, 90) {
		t.Fatal("lost AC or agility scaling")
	}
}

func TestLowLevelHitSteps(t *testing.T) {
	for _, tc := range []struct{ level, player, roll, pct, want int }{
		{1, 1, 1, 100, 1}, {10, 10, 5, 100, 5}, {10, 10, 25, 100, 9},
		{10, 11, 25, 100, 8}, {10, 20, 25, 100, 5}, {11, 11, 41, 200, 13},
	} {
		if got := lowLevelHit(tc.level, tc.player, tc.roll, float64(tc.pct)); got != tc.want {
			t.Errorf("%+v: %d", tc, got)
		}
	}
	if lowLevelHit(32, 7, 150, 100) != lowLevelHit(32, 1, 150, 100) ||
		lowLevelHit(32, 8, 150, 100) >= lowLevelHit(32, 7, 150, 100) ||
		lowLevelHit(32, 7, 500, 100) <= lowLevelHit(32, 7, 150, 100) {
		t.Error("only the gap bonus should stop increasing at +25")
	}
}

func TestLowLevelMeleeExceptions(t *testing.T) {
	w := NewWorld()
	w.ConfigureLowLevelMelee("live")
	w.SetRaidBossNames([]string{"fixture boss"})
	p := &Player{Level: 10, Class: 11}
	plain := &NPC{Level: 10}
	for _, n := range []*NPC{
		{Level: 10, Owner: 1}, {Level: 10, petOf: 1},
		{Level: 10, add: &addTie{pct: 50}}, {Level: 10, siege: &npcSiege{}},
		{Level: 10, lavaWave: true}, {Level: 10, mythic: &mythicFight{}},
		{Level: 10, Dummy: TrainingDummy}, {Level: 10, Name: "fixture boss"}, {Level: 10, listedRaidBoss: true},
		{Level: 10, tmpl: &ClassTemplate{ClassTemplate: database.ClassTemplate{MeleePct: 100, HPPct: RaidBossHPPct}}},
		{Level: 10, tmpl: &ClassTemplate{ClassTemplate: database.ClassTemplate{MeleePct: 150}}},
		{Level: 10, tmpl: &ClassTemplate{ClassTemplate: database.ClassTemplate{MeleePct: 100, MeleeFixed: 75}}},
		{Level: 10, tmpl: &ClassTemplate{ClassTemplate: database.ClassTemplate{MeleePct: 100, MeleeMin: 35}}},
	} {
		if got, want := w.creatureHitPlayerLocked(n, p, 40, false), w.npcHitPlayerLocked(n, p, 40); got != want {
			t.Fatalf("level %d, template %s: got %d want %d", n.Level, n.TemplateName(), got, want)
		}
	}
	if w.creatureHitPlayerLocked(plain, p, 40, true) != 40 {
		t.Error("rampage changed")
	}
	p.mercBody = true
	if w.creatureHitPlayerLocked(plain, p, 40, false) != 40 {
		t.Error("merc changed")
	}
}

func TestLowLevelMeleeUnguardedWhiteHits(t *testing.T) {
	w := NewWorld()
	w.ConfigureLowLevelMelee("live")
	w.balance = NewBalance([]database.BalanceLevel{{Level: 1, DamagePct: 300}}, nil)
	// With no equipment, training or buffs, walk even the highest draw.
	// HP is only a check on the result. It must never choose the damage.
	for class := 0; class <= 14; class++ {
		for race := range raceBonus {
			base := LookupBaseStats(race, class)
			for level := 1; level <= 20; level++ {
				p := &Player{Class: class, Level: level, Agi: base.Agi}
				n := &NPC{Level: level}
				raw := npcMeleeOn(n, p, func(limit int) int { return limit - 1 })
				got := w.creatureHitPlayerLocked(n, p, raw, false)
				hp := CalculateMaxHP(level, class, base.Sta)
				if got <= 0 || got >= hp {
					t.Fatalf("class %d race %d level %d: %d damage against %d HP", class, race, level, got, hp)
				}
			}
		}
	}
}
