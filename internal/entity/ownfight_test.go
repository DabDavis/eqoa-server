package entity

import (
	"testing"
	"time"
)

// Petition 1491 (the shard's GM a GM): "Correct it so mercenarys and healbot
// did not assist you in duels, pvp, or for mr moogies challenge". Each fight
// that is a player's own (ownFightLocked) by turns: in it Healbot heals
// nothing, a healer merc begins no heal, a heal of its begun before lands
// nothing, and its heal over time already on its owner ticks nothing; the
// control after each, the fight over: Healbot's 600 and the merc's heal.

// ownFights are the three fights: how each begins and ends on the rig's owner.
func ownFights(r *mercRig) []struct {
	name       string
	begin, end func()
} {
	_, foe := r.player("Foe", 0, 0)
	return []struct {
		name       string
		begin, end func()
	}{
		{"a duel", func() {
			r.w.duels.add(&Duel{ID: 1, A: r.p.ServerID, B: foe.ServerID, who: [2]*Player{r.p, foe}, Phase: duelOn})
		}, func() { r.w.duels.remove(r.w.duels.of[r.p.ServerID]) }},
		// petition 1901: a duel is its two's own from its accept, its countdown too
		{"a duel's countdown", func() {
			r.w.duels.add(&Duel{ID: 2, A: r.p.ServerID, B: foe.ServerID, who: [2]*Player{r.p, foe}, Phase: duelCountdown,
				Starts: r.at(time.Hour)})
		}, func() { r.w.duels.remove(r.w.duels.of[r.p.ServerID]) }},
		{"the PvP flag", func() { r.p.pvp.on = true }, func() { r.p.pvp.on = false }},
		{"Mr. Moogie's challenge", func() {
			r.w.metal = &metalDuel{npc: 999999, name: MetalMoogieName, c: &npcChallenge{player: r.p.ServerID, who: r.p, name: r.p.Name},
				began: r.at(0)}
		}, func() { r.w.metal = nil }},
	}
}

func TestHealbotStaysOutOfItsOwnersOwnFights(t *testing.T) {
	for i, f := range ownFights(newMercRig(t)) {
		r := newMercRig(t)
		f = ownFights(r)[i]
		r.callFamiliar(0)
		top := r.p.MaxHPNow()
		r.p.HP = top / 2
		f.begin()
		r.run(5*time.Second, 20*time.Second)
		if r.p.HP != top/2 {
			t.Errorf("%s: Healbot healed its owner %d", f.name, r.p.HP-top/2)
		}
		f.end()
		r.tick(20*time.Second + 100*time.Millisecond)
		if r.p.HP != min(top/2+600, top) {
			t.Errorf("%s over: Healbot did not heal (HP %d of %d)", f.name, r.p.HP, top)
		}
	}
}

func TestAMercStaysOutOfItsOwnersOwnFights(t *testing.T) {
	heal := bookSpell(700187, "Field Dress", 1, 3*time.Second, 19*time.Second, 180, "Target, Increase Hitpoints by 125 ; Increase 25% based on CHA")
	for i, f := range ownFights(newMercRig(t)) {
		r := newMercRig(t)
		f = ownFights(r)[i]
		ms := r.hire(r.kit(9, 0, 0, heal), MercAssist)
		top := r.p.MaxHPNow()
		r.p.HP = top / 2
		f.begin()
		r.run(0, 15*time.Second)
		if r.p.HP != top/2 || len(ms.ready) != 0 {
			t.Errorf("%s: the merc healed its owner %d (%d spells cast)", f.name, r.p.HP-top/2, len(ms.ready))
		}
		f.end()
		r.run(15*time.Second+100*time.Millisecond, 25*time.Second)
		if r.p.HP <= top/2 {
			t.Errorf("%s over: the merc did not heal its owner", f.name)
		}
	}
}

// A heal the merc began before the fight lands nothing in it.
func TestAMercsHealOnItsWayLandsNothingInAnOwnFight(t *testing.T) {
	heal := bookSpell(700187, "Field Dress", 1, 3*time.Second, 19*time.Second, 180, "Target, Increase Hitpoints by 125 ; Increase 25% based on CHA")
	for i, f := range ownFights(newMercRig(t)) {
		r := newMercRig(t)
		f = ownFights(r)[i]
		ms := r.hire(r.kit(9, 0, 0, heal), MercAssist)
		top := r.p.MaxHPNow()
		r.p.HP = top / 2
		d := time.Duration(0)
		for ; d < 5*time.Second && len(r.w.mercCasts) == 0; d += 100 * time.Millisecond {
			r.tick(d)
		}
		if len(r.w.mercCasts) != 1 || r.p.HP != top/2 {
			t.Fatalf("%s: no heal on its way before the fight (%d casts, %d spells cast)", f.name, len(r.w.mercCasts), len(ms.ready))
		}
		f.begin()
		r.run(d, d+8*time.Second)
		if len(r.w.mercCasts) != 0 || r.p.HP != top/2 {
			t.Errorf("%s: the heal on its way landed %d (%d casts left)", f.name, r.p.HP-top/2, len(r.w.mercCasts))
		}
	}
}

// A merc's heal over time put on before the fight ticks nothing in it, and
// goes on after; the control, the owner's own heal over time, ticks through.
func TestAMercsHealOverTimeWaitsOutAnOwnFight(t *testing.T) {
	hot := bookSpell(464, "Healing", 1, 3*time.Second, time.Second, 200, "Target, Increase HP per tic by 125 ; Increase 25% based on CHA, 60sec")
	for i, f := range ownFights(newMercRig(t)) {
		for _, own := range []bool{false, true} {
			r := newMercRig(t)
			f = ownFights(r)[i]
			ms := r.hire(r.kit(9, 0, 0), MercPassive)
			top := r.p.MaxHPNow()
			r.p.HP = top / 4
			r.w.mu.Lock()
			if own {
				cs := &castState{spell: hot, caster: r.p.ServerID, targets: []EntityID{r.p.ServerID}}
				r.w.landOnPlayerLocked(cs, r.p, r.sess, r.p, r.at(0))
			} else {
				r.w.mercHelpLocked(ms, &hot, r.p.ServerID, r.at(0))
			}
			r.w.mu.Unlock()
			if len(r.p.Effects) != 1 {
				t.Fatalf("%s: the heal over time is not on the owner (%d effects)", f.name, len(r.p.Effects))
			}
			f.begin()
			hp := r.p.HP
			r.run(100*time.Millisecond, 20*time.Second)
			if healed := r.p.HP > hp; healed != own {
				t.Errorf("%s, the owner's own cast %v: healed %d in the fight", f.name, own, r.p.HP-hp)
			}
			f.end()
			hp = r.p.HP
			r.run(20*time.Second+100*time.Millisecond, 40*time.Second)
			if r.p.HP <= hp {
				t.Errorf("%s over, the owner's own cast %v: the heal over time ticked nothing", f.name, own)
			}
		}
	}
}

func TestMercFloweringHealthWaitsOutADuel(t *testing.T) {
	const personalRegen = 40
	flowering := CastSpell{SpellID: 700602, Name: "Flowering Health", Level: 49, Range: 30,
		Def: SpellDef{Target: TargetGroup, Duration: 12 * time.Second, Effects: []SpellEffect{
			{Kind: EffectHP, Amount: 333, AmountMax: 333, Scale: StatCha, ScalePct: 25},
			{Kind: EffectStat, Stat: StatHoT, Amount: 333, Scale: StatCha, ScalePct: 25},
		}},
	}
	for _, tc := range []struct {
		name    string
		phase   duelPhase
		dismiss bool
	}{
		{"countdown", duelCountdown, false},
		{"fight", duelOn, false},
		{"fight after dismissal", duelOn, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := newMercRig(t)
			ms := r.hire(r.kit(classDruid, 0, 0), MercPassive)
			_, foe := r.player("Foe", 0, 0)
			r.p.Effects = []*ActiveEffect{{SpellID: 9401, Name: "Test Regrowth", Caster: r.p.ServerID,
				Until: r.at(time.Minute), Mods: StatMods{HoT: personalRegen}}}
			r.p.Mods = sumEffectMods(r.p.Effects)
			r.p.HP = 1
			r.w.mercHelpToLocked(ms, &flowering, r.p.ServerID, true, r.at(0))
			mercRegen := r.p.Mods.HoT - personalRegen
			if mercRegen < 333 || r.p.HP <= 1 {
				t.Fatalf("Flowering Health did not heal and add regeneration before the duel: HP %d, regen %d", r.p.HP, mercRegen)
			}

			d := &Duel{ID: 1, A: r.p.ServerID, B: foe.ServerID, who: [2]*Player{r.p, foe}, Phase: tc.phase}
			r.w.duels.add(d)
			if tc.dismiss {
				if _, ok := r.w.DismissMerc(r.sess, ms.slot, r.at(time.Second)); !ok {
					t.Fatal("unable to dismiss the caster")
				}
			} else {
				hp := r.p.HP
				r.w.mercHelpToLocked(ms, &flowering, r.p.ServerID, true, r.at(time.Second))
				if r.p.HP != hp {
					t.Fatalf("a cast landed during the duel: HP went from %d to %d", hp, r.p.HP)
				}
			}

			figTags(t, r.sess) // clear the heal that landed before the duel
			r.p.HP = 1
			r.w.regenSystem(r.at(RegenInterval))
			want := r.p.HoTBase() + personalRegen
			if got := r.p.HP - 1; got != want {
				t.Errorf("regeneration during the duel = %d, want %d", got, want)
			}
			if got := figTags(t, r.sess); len(got) != 1 || got[0].amount != personalRegen {
				t.Errorf("healing figures during the duel = %v, want only the personal %d", got, personalRegen)
			}

			r.w.duels.remove(d)
			r.p.HP = 1
			r.w.regenSystem(r.at(RegenInterval + time.Second))
			if got := r.p.HP - 1; got != want+mercRegen {
				t.Errorf("regeneration after the duel = %d, want %d", got, want+mercRegen)
			}
		})
	}
}

// A merc of another of the group leaves a dueling member out of its heals too.
func TestAGroupMatesMercLeavesTheDuelistOut(t *testing.T) {
	heal := bookSpell(700187, "Field Dress", 1, 3*time.Second, 19*time.Second, 180, "Target, Increase Hitpoints by 125 ; Increase 25% based on CHA")
	r := newMercRig(t)
	_, mate := r.player("Mate", 0, 0)
	r.group(mate)
	ms := r.hire(r.kit(9, 0, 0, heal), MercAssist)
	_, foe := r.player("Foe", 0, 0)
	r.w.duels.add(&Duel{ID: 1, A: mate.ServerID, B: foe.ServerID, who: [2]*Player{mate, foe}, Phase: duelOn})
	top := mate.MaxHPNow()
	mate.HP = top / 2
	r.run(0, 15*time.Second)
	if mate.HP != top/2 || len(ms.ready) != 0 {
		t.Errorf("the owner's merc healed its dueling group mate %d", mate.HP-top/2)
	}
}

// a GM's petition 1901: "Mercenaries should not assist you in duels, or attack your target while in a
// duel." From the duel's accept (its countdown) and through its fight, the owner's mercs stand down: a creature
// fighting the owner is not taken on, the owner's own target (a creature it swings at) is not, what the merc fought
// it lets go of, and /merc attack is refused with its line. An invitation is no duel yet: the merc takes on the
// creature then (the control), and again once the duel is over.
func TestAMercStandsDownForItsOwnersDuel(t *testing.T) {
	r := newMercRig(t)
	ms := r.hire(r.kit(0, 0, 0), MercAssist)
	_, foe := r.player("Foe", 0, 0)
	crab := r.creature("Desert Crab", 28, 3)
	d := &Duel{ID: 7, A: r.p.ServerID, B: foe.ServerID, who: [2]*Player{r.p, foe}, Phase: duelAsked, Expires: r.at(time.Hour)}
	r.w.duels.add(d)
	r.w.mu.Lock()
	r.w.updateAggro(crab, r.p.ServerID, 50) // the owner's hit calls it (merccall.go)
	r.w.mu.Unlock()
	r.run(0, time.Second)
	if ms.target != crab.ServerID {
		t.Fatalf("an invitation alone: the merc left the crab fighting its owner (target %d)", ms.target)
	}
	for _, phase := range []duelPhase{duelCountdown, duelOn} {
		d.Phase = phase
		r.p.AttackTarget, r.p.AutoAttack = crab.ServerID, true
		r.run(2*time.Second, 3*time.Second)
		if ms.target != 0 || !ms.npc.RoundStart.IsZero() {
			t.Fatalf("phase %d: the merc fights %d in its owner's duel", phase, ms.target)
		}
		r.p.TargetObjectID = r.w.objectIDForEntityLocked(r.sess, crab.ServerID)
		if _, refusal := r.w.MercAttack(r.sess, 0); refusal != MercLineDueling {
			t.Errorf("phase %d: /merc attack: %q, want %q", phase, refusal, MercLineDueling)
		}
		if ms.target != 0 || ms.ordered != 0 {
			t.Errorf("phase %d: /merc attack set it on %d", phase, ms.target)
		}
	}
	r.w.duels.remove(d)
	r.run(4*time.Second, 5*time.Second)
	if ms.target != crab.ServerID {
		t.Errorf("the duel over: the merc did not take the crab on again (target %d)", ms.target)
	}
}
