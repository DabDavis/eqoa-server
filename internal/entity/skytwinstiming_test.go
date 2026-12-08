package entity

import (
	"testing"
	"time"

	"github.com/eqoa/server/internal/database"
)

func prepareSkyTwinsAreaAttack(h *skyTwinsHalvesRig, n *NPC, attack string) func() time.Time {
	target := h.ps[0].ServerID
	if attack == "rampage" {
		n.fight().rampNext = h.now
		return func() time.Time {
			h.w.areaRampageTurnLocked(n, target, h.now)
			return h.f.rampageLands
		}
	}
	n.tmpl.abilities = []templateAbility{{
		TemplateAbility: database.TemplateAbility{Kind: database.AbilityAoE},
		every:           32 * time.Second,
		pinned:          skyTwinsTestBreath(990044, "Breath", StatFR),
	}}
	return func() time.Time {
		h.w.templateTurnLocked(n, target, h.now)
		if h.f.areaCast == nil {
			return time.Time{}
		}
		return h.f.areaCast.lands
	}
}

func skyTwinsPerchTiming(t *testing.T) (*skyTwinsHalvesRig, time.Time) {
	t.Helper()
	h := newSkyTwinsHalves(t)
	h.home(0)
	pulse := h.f.phase.pulseLands[0]
	if pulse.IsZero() {
		t.Fatal("Talon did not start the perch pulse")
	}
	talon := h.tw[0]
	h.move(1, talon.X+4, talon.Z)
	skyTwinsStep(h.w, h.ps[0], talon.X+4, talon.Y, talon.Z+3)
	return h, pulse
}

func TestSkyTwinsPerchPulseDelaysTheOtherTwinsAttack(t *testing.T) {
	for _, attack := range []string{"rampage", "breath"} {
		t.Run(attack, func(t *testing.T) {
			h, pulse := skyTwinsPerchTiming(t)
			tryAttack := prepareSkyTwinsAreaAttack(h, h.tw[1], attack)
			if impact := tryAttack(); !impact.IsZero() {
				t.Fatalf("Bulwark queued %s %v from the perch pulse", attack, impact.Sub(pulse))
			}
			h.run(pulse.Sub(h.now))
			if !h.f.phase.pulseLands[0].IsZero() || !h.f.phase.pulseNext[0].After(pulse) {
				t.Fatal("the reserved perch pulse did not land")
			}
			if impact := tryAttack(); impact.IsZero() || impact.Sub(pulse) < skyTwinsPulseClear {
				t.Errorf("Bulwark's deferred %s should still be due after the pulse, got %v", attack, impact)
			}
		})
	}
}

func TestSkyTwinsPerchPulseRewarnsAfterALateTick(t *testing.T) {
	h, pulse := skyTwinsPerchTiming(t)
	start := pulse.Add(skyTwinsPulseClear - skyTwinsRampageWarn)
	h.run(start.Sub(h.now))
	tryAttack := prepareSkyTwinsAreaAttack(h, h.tw[1], "rampage")
	impact := tryAttack()
	if impact.Sub(pulse) != skyTwinsPulseClear {
		t.Fatalf("Rampage should queue exactly %v after the pulse, got %v", skyTwinsPulseClear, impact.Sub(pulse))
	}
	h.now = impact
	h.w.encounterSystem(h.now) // the tick was late enough for both attacks to be due
	if !h.f.phase.pulseLands[0].IsZero() || h.f.phase.pulseNext[0].After(impact) || len(h.f.phase.pulse[0].marks) != 0 {
		t.Fatal("a late pulse should clear its old warning without landing")
	}
	h.run(100 * time.Millisecond)
	if lands := h.f.phase.pulseLands[0]; !lands.Equal(h.now.Add(skyTwinsRampageWarn)) {
		t.Fatalf("the deferred pulse should give a new warning, got impact %v", lands)
	}
}

func TestSkyTwinsCancelsAttacksAt75Percent(t *testing.T) {
	for _, attack := range []string{"rampage", "breath"} {
		t.Run(attack, func(t *testing.T) {
			h := newSkyTwinsHalves(t)
			talon, player := h.tw[0], h.ps[0]
			skyTwinsStep(h.w, player, talon.X, talon.Y, talon.Z+3)
			tryAttack := prepareSkyTwinsAreaAttack(h, talon, attack)
			impact := tryAttack()
			if impact.IsZero() {
				t.Fatalf("Talon failed to start %s before its gate", attack)
			}
			h.now = impact.Add(-time.Millisecond)
			if took := h.hit(0, 100000, hitSpell); took != 2500 || talon.HP != 7500 {
				t.Fatalf("gate hit was %d, Talon HP %d", took, talon.HP)
			}
			before := player.HP
			h.w.templateSystem(impact)
			h.w.encounterSystem(impact)
			if damage := before - player.HP; damage != 0 {
				t.Errorf("Talon's pending %s hit for %d after its HP reached the immunity gate", attack, damage)
			}
			if h.f.areaCast != nil || h.f.rampage != 0 || len(h.f.warn.marks)+len(h.f.rampageWarn.marks) != 0 {
				t.Errorf("Talon's cancelled %s left its warning active", attack)
			}
		})
	}
}
