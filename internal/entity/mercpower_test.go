package entity

import (
	"testing"
	"time"
)

// These cast through the merc's whole turn (mercCastTurnLocked), so what is
// tried is the order of its spells, not one function (mercpower.go).

// powerTap is a Power path tap (a "Drain Group" of power) of the test's own.
func powerTap() CastSpell {
	s := wbSpell(9801, 30, 1, "Test Power Tap", `{"v":1,"scope":"target","target_type":"Enemy","harmful":true,"stack":0,"level":30,
		"min_level":1,"req_equipment":"Any","sheet_type":"Drain Group","effects":[{"type":"Drain Group","kind":"drain_group","stat":"power","amount":-200}]}`)
	s.PowerCost, s.Recast = 60, time.Minute
	return s
}

// powerRig is an owner, its merc of the class with the spells and an
// enchanter merc beside it with none, and a creature the merc is turned on.
type powerRig struct {
	*mercRig
	ms, mate *mercState
	crab     *NPC
}

func newPowerRig(t *testing.T, class int, spells ...CastSpell) *powerRig {
	t.Helper()
	r := newMercRig(t)
	k2 := r.kit(classEnchanter, 0, 0)
	k2.Name = "Ormon"
	pr := &powerRig{mercRig: r, ms: r.hireSlot(1, r.kit(class, 0, 0, spells...)), mate: r.hireSlot(2, k2)}
	pr.crab = r.creature("Crab", 30, 5)
	pr.crab.HP, pr.crab.MaxHP = 900000, 900000
	if pr.ms.npc.MaxPower < 300 || pr.mate.npc.MaxPower < 300 || r.p.MaxPowerNow() < 100 {
		t.Fatalf("the rig's power: the merc %d, its mate %d, the owner %d", pr.ms.npc.MaxPower, pr.mate.npc.MaxPower, r.p.MaxPowerNow())
	}
	return pr
}

// set puts the owner's and the mate's power at a share, the merc's at power
// (all of it below 0), every spell of the merc's ready and none on its way.
// The lock is held.
func (r *powerRig) set(owner, mate, power int) {
	r.p.Power = r.p.MaxPowerNow() * owner / 100
	r.mate.npc.Power = r.mate.npc.MaxPower * mate / 100
	r.ms.npc.Power = power
	if power < 0 {
		r.ms.npc.Power = r.ms.npc.MaxPower
	}
	clear(r.ms.ready)
	r.w.mercCasts = nil
}

// turn is the spell the merc's turn begins and whom at, 0 and 0 for none: in
// a fight with the creature, or out of one. The lock is held.
func (r *powerRig) turn(fight bool) (int, EntityID) {
	var t *NPC
	r.ms.target = 0
	r.p.AttackTarget, r.p.AutoAttack = 0, false
	if fight {
		t, r.ms.target = r.crab, r.crab.ServerID
		r.p.AttackTarget, r.p.AutoAttack = r.crab.ServerID, true
	}
	if !r.w.mercCastTurnLocked(r.ms, t, r.at(5*time.Second)) {
		return 0, 0
	}
	c := r.w.mercCasts[len(r.w.mercCasts)-1]
	return c.spell.SpellID, c.target
}

// A necromancer merc's power tap goes before its debuff, its damage over time
// and its hit once its owner or another merc is low, and is never cast with
// none of them low, or only one out of its reach.
func TestMercTapsPowerOnlyForALowTeam(t *testing.T) {
	tap := powerTap()
	hit := bookSpell(9802, "Test Hit", 1, time.Second, time.Second, 20, "Target, Decrease Hitpoints by 500")
	dot := bookSpell(9803, "Test Rot", 1, time.Second, time.Second, 20, "Target, Decrease Hitpoints per tic by 50, 24sec")
	debuff := wbSpell(9804, 30, 1, "Test Weakness", `{"v":1,"scope":"target","target_type":"Enemy","harmful":true,"duration_s":60,"stack":0,"level":30,
		"min_level":1,"req_equipment":"Any","sheet_type":"Statistic Change","effects":[{"type":"Statistic Change","kind":"stat","stat":"str","amount":-20}]}`)
	if a, b, c := mercUseOf(&hit), mercUseOf(&dot), mercUseOf(&debuff); a != useNuke || b != useDoT || c != useDebuff {
		t.Fatalf("the test's spells read as %q, %q and %q", a.name(), b.name(), c.name())
	}
	r := newPowerRig(t, classNecromancer, tap, hit, dot, debuff)
	r.w.mu.Lock()
	defer r.w.mu.Unlock()

	for _, c := range []struct {
		name        string
		owner, mate int
		tap         bool
	}{
		{"all full", 100, 100, false},
		{"both just above low", mercPowerGiftPct + 2, mercPowerGiftPct + 2, false},
		{"the owner low", mercPowerGiftPct - 5, 100, true},
		{"the other merc low", 100, mercPowerGiftPct - 5, true},
	} {
		r.set(c.owner, c.mate, -1)
		id, at := r.turn(true)
		if (id == tap.SpellID) != c.tap {
			t.Errorf("%s: cast spell %d, want the tap: %v", c.name, id, c.tap)
		}
		if at != r.crab.ServerID {
			t.Errorf("%s: cast at %d, want the creature %d", c.name, at, r.crab.ServerID)
		}
	}

	// the merc itself low, no one else: its attacks
	r.set(100, 100, r.ms.npc.MaxPower*30/100)
	if id, _ := r.turn(true); id == tap.SpellID || id == 0 {
		t.Errorf("itself low alone: cast spell %d, want an attack", id)
	}
	// the owner low, out of the tap's reach
	r.set(10, 100, -1)
	x := r.p.X
	r.p.X += tap.Range + 20
	if id, _ := r.turn(true); id == tap.SpellID || id == 0 {
		t.Errorf("the owner out of reach: cast spell %d, want an attack", id)
	}
	r.p.X = x
	// on its recast: its other spells, and with the tap on its way no second
	r.set(10, 100, -1)
	if id, _ := r.turn(true); id != tap.SpellID {
		t.Fatalf("the owner low: cast spell %d", id)
	}
	if id, _ := r.turn(true); id == tap.SpellID || id == 0 {
		t.Errorf("the tap on its recast: cast spell %d, want another", id)
	}
	clear(r.ms.ready)
	if id, _ := r.turn(true); id == tap.SpellID {
		t.Error("a second tap while the first is on its way")
	}
}

// A merc with no power for its power spell while its team is low saves for
// it: no attack that costs power, but a free one. With no one low, with the
// spell on its recast, or with no one low it reaches, it attacks as ever.
func TestMercSavesForItsPowerSpell(t *testing.T) {
	hit := bookSpell(9802, "Test Hit", 1, time.Second, time.Second, 20, "Target, Decrease Hitpoints by 500")
	free := bookSpell(9805, "Test Free Hit", 1, time.Second, time.Second, 0, "Target, Decrease Hitpoints by 5")
	boon := powerBoon()
	boon.PowerCost, boon.Recast = 60, 24*time.Second
	for _, c := range []struct {
		name  string
		class int
		give  CastSpell
	}{
		{"a power tap", classNecromancer, powerTap()},
		{"a power gift", classEnchanter, boon},
		{"a power burst", classEnchanter, powerBurst(9806, 60)},
	} {
		t.Run(c.name, func(t *testing.T) {
			r := newPowerRig(t, c.class, c.give, hit)
			r.w.mu.Lock()
			defer r.w.mu.Unlock()
			short := c.give.PowerCost - 1

			r.set(10, 100, short)
			if id, _ := r.turn(true); id != 0 {
				t.Errorf("the owner low, its power short: cast spell %d, want none", id)
			}
			r.ms.npc.Power = c.give.PowerCost
			if id, _ := r.turn(true); id != c.give.SpellID {
				t.Errorf("its power enough: cast spell %d, want %d", id, c.give.SpellID)
			}
			// itself low alone: not for itself
			r.set(100, 100, short)
			if id, _ := r.turn(true); id != hit.SpellID {
				t.Errorf("itself low alone: cast spell %d, want the hit", id)
			}
			// on its recast
			r.set(10, 100, short)
			r.ms.ready[c.give.SpellID] = r.at(time.Minute)
			if id, _ := r.turn(true); id != hit.SpellID {
				t.Errorf("on its recast: cast spell %d, want the hit", id)
			}
			// one it can never pay for
			r.set(10, 100, short)
			for i := range r.ms.kit.Spells {
				if s := &r.ms.kit.Spells[i]; s.SpellID == c.give.SpellID {
					s.PowerCost = r.ms.npc.MaxPower + 1
				}
			}
			if id, _ := r.turn(true); id != hit.SpellID {
				t.Errorf("a cost past its most power: cast spell %d, want the hit", id)
			}
		})
	}

	t.Run("no one low, out of reach, or a free hit", func(t *testing.T) {
		r := newPowerRig(t, classEnchanter, boon, hit)
		r.w.mu.Lock()
		defer r.w.mu.Unlock()
		r.set(100, 100, boon.PowerCost-1)
		if id, _ := r.turn(true); id != hit.SpellID {
			t.Errorf("no one low: cast spell %d, want the hit", id)
		}
		r.set(10, 100, boon.PowerCost-1)
		r.p.X += boon.Range + 20
		if id, _ := r.turn(true); id != hit.SpellID {
			t.Errorf("the owner out of reach: cast spell %d, want the hit", id)
		}
	})
	t.Run("a free hit", func(t *testing.T) {
		r := newPowerRig(t, classEnchanter, boon, hit, free)
		r.w.mu.Lock()
		defer r.w.mu.Unlock()
		r.set(10, 100, boon.PowerCost-1)
		if id, _ := r.turn(true); id != free.SpellID {
			t.Errorf("saving: cast spell %d, want the free hit", id)
		}
	})
}

// With two low an enchanter merc's group gift goes before its bigger gift to
// one; with one low, or the second out of its reach, the bigger.
func TestMercGivesTheGroupPowerFirst(t *testing.T) {
	one := powerBoon()
	group := wbSpell(9807, 30, 2, "Test Group Gift", `{"v":1,"scope":"group","target_type":"Friendly","harmful":false,"stack":0,"level":30,"radius":30,
		"min_level":1,"req_equipment":"Any","sheet_type":"Statistic Change","effects":[{"type":"Statistic Change","kind":"power","amount":500}]}`)
	if u := mercUseOf(&group); u != usePower {
		t.Fatalf("the group gift reads as %q", u.name())
	}
	r := newPowerRig(t, classEnchanter, one, group)
	r.w.mu.Lock()
	defer r.w.mu.Unlock()
	r.set(30, 40, -1)
	if id, at := r.turn(true); id != group.SpellID || at != r.ms.npc.ServerID {
		t.Errorf("two low: spell %d at %d, want the group's", id, at)
	}
	r.set(30, 100, -1)
	if id, at := r.turn(true); id != one.SpellID || at != r.p.ServerID {
		t.Errorf("the owner low alone: spell %d at %d, want the bigger at the owner", id, at)
	}
	r.set(30, 40, -1)
	x := r.mate.npc.X
	r.mate.npc.X += 100
	if id, at := r.turn(true); id != one.SpellID || at != r.p.ServerID {
		t.Errorf("the second out of reach: spell %d at %d, want the bigger at the owner", id, at)
	}
	r.mate.npc.X = x
}

// powerBurst is an enchanter's power burst of the test's own.
func powerBurst(id, cost int) CastSpell {
	return bookSpell(id, "Test Power Burst", 1, time.Second, 36*time.Second, cost,
		"Target, Increase Power per tic by 70 ; Increase 20% based on CHA, 24sec")
}

// An enchanter merc's power burst goes to the lowest under the gifts' share,
// in a fight or out of one, itself only with no one else low, and to the next
// lowest while the lowest has one.
func TestMercBurstsForTheLowestWithout(t *testing.T) {
	burst := powerBurst(9806, 60)
	r := newPowerRig(t, classEnchanter, burst)
	r.w.mu.Lock()
	defer r.w.mu.Unlock()
	for _, fight := range []bool{false, true} {
		r.set(mercPowerGiftPct+2, 100, -1)
		if id, _ := r.turn(fight); id != 0 {
			t.Errorf("fight %v, no one low: cast spell %d", fight, id)
		}
		r.set(mercPowerGiftPct-5, 100, -1)
		if id, at := r.turn(fight); id != burst.SpellID || at != r.p.ServerID {
			t.Errorf("fight %v, the owner low: spell %d at %d, want the burst at the owner", fight, id, at)
		}
	}
	// itself the lowest: the owner all the same; itself low alone: itself
	r.set(50, 100, r.ms.npc.MaxPower*40/100)
	if id, at := r.turn(true); id != burst.SpellID || at != r.p.ServerID {
		t.Errorf("itself the lowest: spell %d at %d, want the burst at the owner", id, at)
	}
	r.set(100, 100, r.ms.npc.MaxPower*40/100)
	if id, at := r.turn(true); id != burst.SpellID || at != r.ms.npc.ServerID {
		t.Errorf("itself low alone: spell %d at %d, want the burst at itself", id, at)
	}
	// the lowest has one: the next
	r.set(10, 30, -1)
	r.w.mercHelpLocked(r.ms, &burst, r.p.ServerID, r.at(5*time.Second))
	if !buffOn(r.p.Effects, &burst) {
		t.Fatal("the burst is not on the owner")
	}
	if id, at := r.turn(true); id != burst.SpellID || at != r.mate.npc.ServerID {
		t.Errorf("the owner has one: spell %d at %d, want the burst at the other merc %d", id, at, r.mate.npc.ServerID)
	}
}

// Its heals still come first: a hurt owner low on power is healed.
func TestMercHealsBeforeItGivesPower(t *testing.T) {
	heal := mercHealSpell()
	r := newPowerRig(t, 9, powerBoon(), heal) // a cleric
	r.w.mu.Lock()
	defer r.w.mu.Unlock()
	r.set(10, 10, -1)
	hurtTo(r.p, 20)
	if id, _ := r.turn(true); id != heal.SpellID {
		t.Errorf("cast spell %d, want the heal %d", id, heal.SpellID)
	}
}
