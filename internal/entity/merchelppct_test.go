package entity

import (
	"testing"
	"time"
)

// The owner, 2026-12-09: "the minstrel and bard in general merc is way
// overtuned, nerf its healing and mana regen spells output by 10% overall".
// A bard merc's heals and power, now and over time (a HoT or PoT stat too),
// its CHA share included, land at 90% of a player's figure of its body, on
// its owner and on itself; a cleric merc's land whole, and the book's spell
// is left as it was.
func TestABardMercsHealsAndPowerLandAtNinetyPercent(t *testing.T) {
	hot := bookSpell(181, "Celebration of Life", 2, 3*time.Second, time.Second, 50,
		"Group, Increase HP per tic by 58 ; Increase 86% based on CHA, Radius 20, 2min")
	pot := bookSpell(192, "Power Jig", 2, 3*time.Second, 48*time.Second, 50,
		"Group, Increase Power per tic by 101 ; Increase 20% based on CHA, Radius 30, 24sec")
	heal := bookSpell(900001, "Test Heal", 1, 3*time.Second, 0, 50, "Target, Increase Hitpoints by 400")
	gift := bookSpell(900002, "Test Gift", 1, 3*time.Second, 0, 50, "Target, Increase Power by 300")
	regen := bookSpell(900003, "Test Regen", 2, 3*time.Second, 0, 50, "Group, Increase STR by 1, Radius 30, 2min")
	regen.Def.Effects = []SpellEffect{{Kind: EffectStat, Stat: StatHoT, Amount: 61}, {Kind: EffectStat, Stat: StatPoT, Amount: 47}}

	for _, tc := range []struct {
		name  string
		class int
		pct   int
	}{
		{"bard", classBard, 90},
		{"cleric", 9, 100},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := newMercRig(t)
			ms := r.hire(r.kit(tc.class, 0, 0), MercPassive)
			m := ms.npc
			want := func(e SpellEffect) int { return spellAmount(e, ms.body) * tc.pct / 100 }

			r.w.mu.Lock()
			defer r.w.mu.Unlock()
			now := r.at(time.Second)
			for _, s := range []*CastSpell{&hot, &pot, &regen} {
				r.w.mercHelpLocked(ms, s, r.p.ServerID, now)
			}
			on := func(s *CastSpell) *ActiveEffect {
				for _, e := range r.p.Effects {
					if e.SpellID == s.SpellID {
						return e
					}
				}
				t.Fatalf("%q is not on the owner", s.Name)
				return nil
			}
			if got, w := on(&hot).HPTick, want(hot.Def.Effects[0]); got != w || w <= 0 {
				t.Errorf("%s's HoT tick %d, want %d", hot.Name, got, w)
			}
			if got, w := on(&pot).PowerTick, want(pot.Def.Effects[0]); got != w || w <= 0 {
				t.Errorf("%s's PoT tick %d, want %d", pot.Name, got, w)
			}
			ae := on(&regen)
			if got, w := ae.Mods.get(StatHoT), want(regen.Def.Effects[0]); got != w {
				t.Errorf("the HoT stat %d, want %d", got, w)
			}
			if got, w := ae.Mods.get(StatPoT), want(regen.Def.Effects[1]); got != w {
				t.Errorf("the PoT stat %d, want %d", got, w)
			}

			// on itself: a heal and a gift now
			if m.MaxHP < 600 || m.MaxPower < 500 {
				t.Fatalf("the merc's maxima %d/%d", m.MaxHP, m.MaxPower)
			}
			m.HP, m.Power = 100, 100
			syncMercBody(ms)
			r.w.mercHelpLocked(ms, &heal, m.ServerID, now)
			r.w.mercHelpLocked(ms, &gift, m.ServerID, now)
			if got, w := m.HP-100, want(heal.Def.Effects[0]); got != w {
				t.Errorf("its heal on itself gave %d, want %d", got, w)
			}
			if got, w := m.Power-100, want(gift.Def.Effects[0]); got != w {
				t.Errorf("its gift on itself gave %d, want %d", got, w)
			}

			// the book's spells keep their figures whole
			for _, s := range []*CastSpell{&hot, &pot, &heal, &gift, &regen} {
				for _, e := range s.Def.Effects {
					if e.SharePct != 0 {
						t.Errorf("%q's book effect took a share of %d", s.Name, e.SharePct)
					}
				}
			}
		})
	}
}

// A price (a figure below 0) is paid whole, and a share leaves at least 1 of a
// heal that gave any.
func TestSharedAmountLeavesPricesAndOnePoint(t *testing.T) {
	for _, tc := range []struct{ n, pct, want int }{
		{1000, 90, 900},
		{1000, 0, 1000},
		{-5000, 90, -5000},
		{1, 90, 1},
		{0, 90, 0},
	} {
		if got := sharedAmount(tc.n, tc.pct); got != tc.want {
			t.Errorf("sharedAmount(%d, %d) = %d, want %d", tc.n, tc.pct, got, tc.want)
		}
	}
	price := SpellEffect{Kind: EffectPower, Amount: -5000, AmountMax: -5000, SharePct: 90}
	if got := spellAmount(price, &Player{Level: 60}); got != -5000 {
		t.Errorf("a price at a share: %d, want -5000", got)
	}
}
