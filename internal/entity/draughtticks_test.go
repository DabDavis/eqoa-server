package entity

import (
	"fmt"
	"slices"
	"testing"
	"time"
)

// Heirloom petition 2729 (the owner, 2026-11-23: the Infused Draught gets a
// 4th tick at 18 s, 3,200 power for 800 health): its line with "4 ticks"
// gives 800 power at the drink and at 6, 12 and 18 s. The control: the line
// without a count ticks three times, 2,400.
func TestTheInfusedDraughtTicksFourTimes(t *testing.T) {
	for _, tc := range []struct {
		line string
		want int
	}{
		{"Self, Decrease Hitpoints by 800, Increase Power per tic by 800, 4 ticks, 18sec", 3200},
		{"Self, Decrease Hitpoints by 800, Increase Power per tic by 800, 18sec", 2400},
	} {
		c := newCaster(t)
		c.p.MaxPower, c.p.MaxHP, c.p.HP = 9000, 5000, 5000
		sp := buffOf(950028, 54, 0, "Toxic Infusion", tc.line)
		c.castOn(t, sp, 0)
		c.p.Power = 800 // castOn lands it (its first tick) with power full: that tick's 800
		for d := sp.CastTime + castLand + 100*time.Millisecond; d <= sp.CastTime+castLand+20*time.Second; d += 100 * time.Millisecond {
			c.tick(d)
		}
		if c.p.Power != tc.want {
			t.Errorf("%q: %d power, want %d", tc.line, c.p.Power, tc.want)
		}
	}
}

func (c *caster) stepDraughtClock(elapsed time.Duration) {
	c.w.TickCount++
	c.potionTick(elapsed)
	if c.w.regenTickDue() {
		c.w.regenAt = c.at(elapsed)
	}
}

func newDraughtAlchemist(t *testing.T) *caster {
	c := newCaster(t)
	c.p.Class, c.p.Level = 14, 60
	c.p.HP, c.p.MaxHP, c.p.Power, c.p.MaxPower = 5000, 5000, 0, 10000
	return c
}

// A draught gives two ticks as it is drunk and the rest on the regen pulse.
func TestDraughtRanksOnTheRegularRegenTick(t *testing.T) {
	for _, tc := range []struct {
		id, hp, power, powerAt400, powerAt500 int
		name                                  string
	}{
		{50023, 90, 75, 135, 150, "Watery Draught"},
		{50024, 150, 150, 250, 275, "Weak Draught"},
		{50025, 400, 300, 500, 550, "Draught"},
		{50026, 800, 450, 790, 875, "Bitter Draught"},
		{50027, 1000, 600, 1040, 1150, "Stout Draught"},
		{50028, 800, 800, 1400, 1550, "Infused Draught"},
	} {
		line := fmt.Sprintf("Self, Decrease Hitpoints by %d, Increase Power per tic by %d", tc.hp, tc.power)
		want := []time.Duration{time.Second} // after the two at once
		if tc.id == 50028 {
			line += ", 4 ticks"
			want = append(want, 7*time.Second)
		}
		drink := NewPotionEffect(tc.id, tc.name, line+", 18sec", "", 0, "", 0, 0)
		for _, stats := range []struct {
			rawINT, capBonus, effectiveINT, mana int
		}{
			{0, 0, 0, tc.power},
			{500, 0, 400, tc.powerAt400},
			{500, 100, 500, tc.powerAt500},
		} {
			t.Run(fmt.Sprintf("%s at %d effective INT", tc.name, stats.effectiveINT), func(t *testing.T) {
				c := newDraughtAlchemist(t)
				c.p.Int = stats.rawINT
				c.p.CMEffects[cmSlotCap+int(StatInt-StatStr)] = stats.capBonus
				if got := c.p.StatNow(StatInt); got != stats.effectiveINT {
					t.Fatalf("effective INT = %d, want %d", got, stats.effectiveINT)
				}
				c.p.FireR, c.p.ColdR, c.p.LightningR, c.p.ArcaneR, c.p.DiseaseR = 315, 315, 315, 315, 315
				c.w.TickCount, c.w.regenAt = 50, c.at(-5*time.Second) // next regen in one second
				if refusal := c.use(t, drink, 0, 0); refusal != "" {
					t.Fatalf("drink refused: %s", refusal)
				}
				if c.p.Power != 2*stats.mana || c.p.HP != 5000-tc.hp {
					t.Fatalf("on use: %d mana, %d HP; want %d mana, %d HP", c.p.Power, c.p.HP, 2*stats.mana, 5000-tc.hp)
				}
				c.p.Int = 100 // the draught keeps the INT it had when drunk
				var ticks []time.Duration
				for elapsed := 100 * time.Millisecond; elapsed <= 25*time.Second; elapsed += 100 * time.Millisecond {
					before := c.p.Power
					c.stepDraughtClock(elapsed)
					if delta := c.p.Power - before; delta != 0 {
						ticks = append(ticks, elapsed)
						if delta != stats.mana {
							t.Errorf("at %s: gained %d mana, want %d", elapsed, delta, stats.mana)
						}
					}
				}
				if !slices.Equal(ticks, want) || c.p.HP != 5000-tc.hp || len(c.p.Effects) != 0 {
					t.Fatalf("ticks %v, HP %d, %d effects; want %v, %d HP, no effects", ticks, c.p.HP, len(c.p.Effects), want, 5000-tc.hp)
				}
			})
		}
	}
}

// A power over time on the drinker (a buff, another draught, the same one)
// takes nothing off a draught's ticks at once (live notes, August 1, 2006).
func TestDraughtLandsAtOnceOverAPowerBuff(t *testing.T) {
	infused := NewPotionEffect(50028, "Infused Draught", "Self, Decrease Hitpoints by 800, Increase Power per tic by 800, 4 ticks, 18sec", "", 0, "", 0, 0)
	for _, tc := range []struct {
		name       string
		prior      PotionEffect
		otherTicks []int
	}{
		{name: "Clarity", otherTicks: []int{40, 40, 40, 40}},
		{name: "another draught", prior: draught(), otherTicks: []int{50}},
		{name: "refresh the same draught", prior: infused},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c := newDraughtAlchemist(t)
			c.p.Int = 0
			if tc.prior.PatternID == 0 {
				c.w.addEffectLocked(c.p, &ActiveEffect{SpellID: 100, Name: "Clarity", PowerTick: 40,
					Until: c.at(30 * time.Second), NextTick: c.at(6 * time.Second)}, c.at(-time.Second))
			} else if refusal := c.use(t, tc.prior, 0, -time.Second); refusal != "" {
				t.Fatalf("first drink refused: %s", refusal)
			}
			c.w.regenAt = c.at(0) // next regen in six seconds
			before := c.p.Power
			c.p.Int = 500
			c.p.CMEffects[cmSlotCap+int(StatInt-StatStr)] = 100
			if refusal := c.use(t, infused, 0, 0); refusal != "" {
				t.Fatalf("Infused Draught refused: %s", refusal)
			}
			if len(c.p.Effects) == 0 {
				t.Fatal("draught did not apply")
			}
			ae := c.p.Effects[len(c.p.Effects)-1]
			if ae.SpellID != PotionEffectID(50028) || c.p.Power != before+2*1550 || ae.Ticks != 2 {
				t.Fatalf("on refresh: %d mana gained, %d ticks left for %q", c.p.Power-before, ae.Ticks, ae.Name)
			}
			c.p.Int = 0
			for elapsed := 100 * time.Millisecond; elapsed <= 25*time.Second; elapsed += 100 * time.Millisecond {
				before := c.p.Power
				c.stepDraughtClock(elapsed)
				pulses := int(elapsed / RegenInterval)
				if want := max(0, 2-pulses); ae.Ticks != want {
					t.Fatalf("at %s: %d ticks left, want %d", elapsed, ae.Ticks, want)
				}
				wantPower := 0
				if elapsed%RegenInterval == 0 {
					if pulses <= 2 {
						wantPower = 1550
					}
					if pulses <= len(tc.otherTicks) {
						wantPower += tc.otherTicks[pulses-1]
					}
				}
				if got := c.p.Power - before; got != wantPower {
					t.Fatalf("at %s: %d mana gained, want %d", elapsed, got, wantPower)
				}
				if elapsed == 7*time.Second {
					rows := effectRows([]*ActiveEffect{ae}, c.at(elapsed), nil)
					if len(rows) != 1 || effectFromRow(rows[0], c.at(elapsed)).Ticks != 1 {
						t.Fatal("the last tick was lost on save")
					}
				}
			}
			if c.p.hasEffect(ae.SpellID) {
				t.Fatal("draught remains after its last tick")
			}
		})
	}
}

func TestDraughtUsesStandardPoisonResistance(t *testing.T) {
	model, err := ParseResistModel(ResistModelElemental, "resistance_scaled", 0, true)
	if err != nil {
		t.Fatal(err)
	}
	oldModel := CurrentResistModel()
	t.Cleanup(func() { SetResistModel(oldModel) })
	SetResistModel(model)
	oldRand := resistRand
	t.Cleanup(func() { resistRand = oldRand })

	infused := NewPotionEffect(50028, "Infused Draught", "Self, Decrease Hitpoints by 800, Increase Power per tic by 800, 4 ticks, 18sec", "", 0, "", 0, 0)
	for _, tc := range []struct {
		name    string
		pr, hit int
		rolls   []float64
	}{
		{"held at 315", 315, 80, []float64{0.5}},
		{"partial at 315", 315, 440, []float64{0.02, 0.5, 0.5}},
		{"failed at 315", 315, 800, []float64{0.02, 0.95}},
		{"lowered PR", -35, 880, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rolls := tc.rolls
			resistRand = func() float64 {
				if len(rolls) == 0 {
					t.Fatal("extra resistance roll")
				}
				n := rolls[0]
				rolls = rolls[1:]
				return n
			}
			c := newDraughtAlchemist(t)
			c.p.Int = 500
			c.p.CMEffects[cmSlotCap+int(StatInt-StatStr)] = 100
			c.p.PoisonR = tc.pr
			if refusal := c.use(t, infused, 0, 0); refusal != "" {
				t.Fatalf("drink refused: %s", refusal)
			}
			if hp, power := c.p.HP, c.p.Power; hp != 5000-tc.hit || power != 2*1550 || len(rolls) != 0 {
				t.Fatalf("HP %d, mana %d, %d rolls left; want HP %d, mana %d and no rolls left", hp, power, len(rolls), 5000-tc.hit, 2*1550)
			}
			if tc.pr < 0 {
				c.p.HP = tc.hit // listed cost is survivable, the lowered-resist hit is not
				if refusal := c.use(t, infused, 0, time.Second); refusal != PotionTooWeak || c.p.HP != tc.hit {
					t.Fatalf("lethal draught: %q, HP %d; want %q, HP %d", refusal, c.p.HP, PotionTooWeak, tc.hit)
				}
			}
		})
	}
}

func TestDraughtKeepsExplicitManaModifier(t *testing.T) {
	c := newCaster(t)
	c.p.Int = 200
	c.p.Power = 0
	drink := NewPotionEffect(50023, "Watery Draught", "Self, Decrease Hitpoints by 90, Increase Power per tic by 75 ; Increase 20% based on INT, 18sec", "", 0, "", 0, 0)
	if refusal := c.use(t, drink, 0, 0); refusal != "" {
		t.Fatalf("drink refused: %s", refusal)
	}
	if c.p.Power != 2*115 || c.p.HP != 410 {
		t.Fatalf("on use: %d mana and %d HP, want 230 mana and 410 HP", c.p.Power, c.p.HP)
	}
}

// Drinking again before the last tick starts the draught over: two more ticks
// at once, and one last tick, not two.
func TestDraughtDrunkAgainKeepsOneLastTick(t *testing.T) {
	bitter := NewPotionEffect(50026, "Bitter Draught", "Self, Decrease Hitpoints by 800, Increase Power per tic by 450, 18sec", "", 0, "", 0, 0)
	c := newDraughtAlchemist(t)
	c.p.Int = 0
	c.w.regenAt = c.at(0)
	for i, at := range []time.Duration{0, time.Second} {
		if refusal := c.use(t, bitter, 0, at); refusal != "" {
			t.Fatalf("drink %d refused: %s", i+1, refusal)
		}
		if want := (i + 1) * 900; c.p.Power != want {
			t.Fatalf("drink %d: %d mana, want %d", i+1, c.p.Power, want)
		}
	}
	for elapsed := 1100 * time.Millisecond; elapsed <= 25*time.Second; elapsed += 100 * time.Millisecond {
		c.stepDraughtClock(elapsed)
	}
	if c.p.Power != 5*450 || c.p.HP != 5000-2*800 || len(c.p.Effects) != 0 {
		t.Fatalf("%d mana, %d HP, %d effects; want %d mana, %d HP, no effects", c.p.Power, c.p.HP, len(c.p.Effects), 5*450, 5000-2*800)
	}
}
