package entity

import (
	"fmt"
	"testing"
	"time"
)

// A merc's buffs reach its whole group (merccall.go; a GM's request of
// 2026-11-28: "Mercs should buff the group (NOT raid group) on defensive and
// aggressive. Other players in the normal group should receive these buffs and
// other mercs"): on assist or aggressive, the other players and their mercs as
// its owner's own; in a raid and on passive as before.

// mercGroupRig is the rig's owner with a merc of the class and spells given,
// and Bea, a wizard of its group, with a warrior merc of her own.
type mercGroupRig struct {
	*mercRig
	ms, theirs *mercState
	bea        *Player
	g          *Group
}

func newMercGroupRig(t *testing.T, stance MercStance, class int, spells ...CastSpell) *mercGroupRig {
	t.Helper()
	r := &mercGroupRig{mercRig: newMercRig(t)}
	r.ms = r.hire(r.kit(class, 0, 0, spells...), stance)
	sess, bea := r.player("Bea", 13, 0)
	r.bea = bea
	r.g = r.group(bea)
	k := r.kit(0, 0, 0)
	k.Name = "Theirs"
	if _, why := r.w.HireMerc(sess, k, MercPassive, r.at(0)); why != "" {
		t.Fatalf("Bea's hire: %s", why)
	}
	r.theirs = r.w.merc1(bea.ServerID)
	if r.theirs == nil || !groupHas(r.g, r.theirs.npc.ServerID) || !groupHas(r.g, r.ms.npc.ServerID) || len(r.g.Members) != 4 {
		t.Fatalf("the group %v", r.g.Members)
	}
	return r
}

// casts ticks from a to b, each tick after during (nil for none), and counts
// the mercs' casts begun, by the spell and its target (the caster, for a
// group's).
func (r *mercGroupRig) casts(a, b time.Duration, during func()) map[string]int {
	out := map[string]int{}
	seen := map[*mercCast]bool{}
	for d := a; d <= b; d += 100 * time.Millisecond {
		if during != nil {
			r.w.mu.Lock()
			during()
			r.w.mu.Unlock()
		}
		r.tick(d)
		r.w.mu.Lock()
		for _, c := range r.w.mercCasts {
			if !seen[c] {
				seen[c] = true
				out[fmt.Sprintf("%s on %d", c.spell.Name, c.target)]++
			}
		}
		r.w.mu.Unlock()
	}
	return out
}

func without(effects []*ActiveEffect, id int) []*ActiveEffect {
	var out []*ActiveEffect
	for _, e := range effects {
		if e.SpellID != id {
			out = append(out, e)
		}
	}
	return out
}

func mercTargetBuff() CastSpell {
	s := bookSpell(700901, "Tribal Brawn", 1, 3*time.Second, 0, 20, "Target, Increase STR by 20, 30min")
	s.Level = mercOwnerLevel
	return s
}

// The report's case: a shaman merc in a group of two players with a merc
// each. Its single-target buff and its group buff go on the other player and
// that player's merc on assist and on aggressive, and go up again when the
// other player alone has lost one; on passive they are its owner's own.
func TestAMercBuffsItsWholeGroup(t *testing.T) {
	for _, tc := range []struct {
		stance MercStance
		mates  bool
	}{{MercAssist, true}, {MercAggressive, true}, {MercPassive, false}} {
		t.Run(MercStanceNames[tc.stance], func(t *testing.T) {
			single, group := mercTargetBuff(), mercGroupBuffSpell()
			r := newMercGroupRig(t, tc.stance, 8, single, group)
			r.run(0, 60*time.Second)
			for _, s := range []*CastSpell{&single, &group} {
				if !hasEffect(r.p.Effects, s.SpellID) || !hasEffect(r.ms.npc.Effects, s.SpellID) {
					t.Errorf("%s: its owner %v, itself %v", s.Name, hasEffect(r.p.Effects, s.SpellID), hasEffect(r.ms.npc.Effects, s.SpellID))
				}
				if got := hasEffect(r.bea.Effects, s.SpellID); got != tc.mates {
					t.Errorf("%s on the other player: %v, want %v", s.Name, got, tc.mates)
				}
				if got := hasEffect(r.theirs.npc.Effects, s.SpellID); got != tc.mates {
					t.Errorf("%s on the other player's merc: %v, want %v", s.Name, got, tc.mates)
				}
			}
			// she alone loses both: they go up again for her
			r.w.mu.Lock()
			r.bea.Effects = without(without(r.bea.Effects, single.SpellID), group.SpellID)
			r.w.mu.Unlock()
			r.run(60*time.Second, 3*time.Minute)
			for _, s := range []*CastSpell{&single, &group} {
				if got := hasEffect(r.bea.Effects, s.SpellID); got != tc.mates {
					t.Errorf("%s on the other player again: %v, want %v", s.Name, got, tc.mates)
				}
			}
		})
	}
}

// Not a raid (a raised flag makes one of any size): its single-target buff
// stays its owner's own on any stance, and its group buff as before, on
// aggressive on its owner's group number alone.
func TestAMercsBuffsDoNotReachARaid(t *testing.T) {
	for _, stance := range []MercStance{MercAssist, MercAggressive} {
		t.Run(MercStanceNames[stance], func(t *testing.T) {
			single, group := mercTargetBuff(), mercGroupBuffSpell()
			r := newMercGroupRig(t, stance, 8, single, group)
			r.w.mu.Lock()
			r.g.flagged = true
			r.w.mu.Unlock()
			// four more players: Bea, C and D are of its owner's group
			// number, E and F of the next
			var ps []*Player
			for _, n := range []string{"C", "D", "E", "F"} {
				_, p := r.player(n, 13, 0)
				ps = append(ps, p)
			}
			r.group(ps...)
			r.w.mu.Lock()
			for _, p := range ps { // all in reach of its spells: the raid's bounds alone keep them off
				p.X = r.p.X + 1
			}
			subs := r.w.subgroupsLocked(r.g)
			r.w.mu.Unlock()
			if subs[r.p.ServerID] != 1 || subs[r.bea.ServerID] != 1 || subs[ps[1].ServerID] != 1 || subs[ps[2].ServerID] != 2 {
				t.Fatalf("the raid's numbers %v", subs)
			}
			r.run(0, 2*time.Minute)
			if !hasEffect(r.p.Effects, single.SpellID) || !hasEffect(r.p.Effects, group.SpellID) {
				t.Fatalf("its owner: single %v, group %v", hasEffect(r.p.Effects, single.SpellID), hasEffect(r.p.Effects, group.SpellID))
			}
			for _, p := range append([]*Player{r.bea}, ps...) {
				if hasEffect(p.Effects, single.SpellID) {
					t.Errorf("its single-target buff is on %s of the raid", p.Name)
				}
				want := stance == MercAggressive && subs[p.ServerID] == 1
				if got := hasEffect(p.Effects, group.SpellID); got != want {
					t.Errorf("its group buff on %s (group %d of the raid): %v, want %v", p.Name, subs[p.ServerID], got, want)
				}
			}
			if hasEffect(r.theirs.npc.Effects, single.SpellID) {
				t.Error("its single-target buff is on another's merc in the raid")
			}
			if got := hasEffect(r.theirs.npc.Effects, group.SpellID); got != (stance == MercAggressive) {
				t.Errorf("its group buff on Bea's merc: %v", got)
			}
		})
	}
}

// Its heals are not its buffs: on assist a healer heals its owner's own alone,
// whatever its buffs reach; on aggressive its mates too (GM ticket 2025).
func TestAnAssistMercStillHealsItsOwnAlone(t *testing.T) {
	for _, stance := range []MercStance{MercAssist, MercAggressive} {
		t.Run(MercStanceNames[stance], func(t *testing.T) {
			r := newMercGroupRig(t, stance, 9, mercHealSpell(), mercGroupHealSpell())
			hurtTo(r.bea, 20)
			hurtNPCTo(r.theirs.npc, 20)
			c := r.firstMercCast(0, 3*time.Second)
			if healed := c != nil; healed != (stance == MercAggressive) {
				t.Errorf("a heal with only the other player and merc hurt: %v", healed)
			}
		})
	}
}

// An enchanter merc's power over time goes on each of its group, its procs on
// the players alone; its power burst in a fight on the lowest in power it
// reaches, not held back by one lower out of its reach.
func TestAnEnchanterMercGivesItsWholeGroup(t *testing.T) {
	rune := bookSpell(900, "Chaotic Rune", 1, time.Second, time.Second, 65, "Target, proc 280 , 5min")
	rune.Def.Effects = []SpellEffect{{Kind: EffectProc, Amount: 280}}
	clarity := bookSpell(901, "Clarity", 1, 2*time.Second, 3*time.Second, 20, "Target, Increase Power per tic by 10 ; Increase 5% based on INT, 15min")
	flow := bookSpell(902, "Power Flow", 1, 3*time.Second, 36*time.Second, 150, "Target, Increase Power per tic by 70 ; Increase 20% based on CHA, 24sec")
	r := newMercGroupRig(t, MercAssist, classEnchanter, rune, clarity, flow)
	r.run(0, 60*time.Second)
	if !buffOn(r.bea.Effects, &rune) || !buffOn(r.bea.Effects, &clarity) {
		t.Errorf("the other player: rune %v, clarity %v", buffOn(r.bea.Effects, &rune), buffOn(r.bea.Effects, &clarity))
	}
	if !buffOn(r.theirs.npc.Effects, &clarity) || hasEffect(r.theirs.npc.Effects, rune.SpellID) {
		t.Errorf("her merc: clarity %v (want it), rune %v (want none)", buffOn(r.theirs.npc.Effects, &clarity),
			hasEffect(r.theirs.npc.Effects, rune.SpellID))
	}
	// a fight, the other player the lowest in power but 400 off
	crab := r.creature("Crab", 28, 8)
	crab.HP, crab.MaxHP = 900000, 900000
	r.w.mu.Lock()
	r.p.AttackTarget, r.p.AutoAttack = crab.ServerID, true
	r.bea.X += 400
	r.bea.Power = 0
	r.p.Power = r.p.MaxPowerNow() / 5
	r.w.mu.Unlock()
	r.run(60*time.Second+100*time.Millisecond, 70*time.Second)
	if !buffOn(r.p.Effects, &flow) {
		t.Error("its owner, low on power in its reach, got no Power Flow")
	}
	if buffOn(r.bea.Effects, &flow) {
		t.Error("the other player, 400 off, got its Power Flow")
	}
}

// Any other class's proc buff goes on the players of its group, its mercs left
// out.
func TestAMercsProcBuffGoesOnThePlayersOfItsGroup(t *testing.T) {
	rune := bookSpell(900, "Weapon Rune", 1, time.Second, time.Second, 65, "Target, proc 280 , 30min")
	rune.Def.Effects = []SpellEffect{{Kind: EffectProc, Amount: 280}}
	rune.Level = mercOwnerLevel
	r := newMercGroupRig(t, MercAssist, 8, rune)
	r.run(0, 30*time.Second)
	if !hasEffect(r.p.Effects, rune.SpellID) || !hasEffect(r.bea.Effects, rune.SpellID) {
		t.Errorf("the players: its owner %v, the other %v", hasEffect(r.p.Effects, rune.SpellID), hasEffect(r.bea.Effects, rune.SpellID))
	}
	if hasEffect(r.ms.npc.Effects, rune.SpellID) || hasEffect(r.theirs.npc.Effects, rune.SpellID) {
		t.Error("a proc on a merc")
	}
}

// Two players' mercs with the same buffs put each on each of the group once
// between them: the first cast on its way stands for the other owner's merc
// too.
func TestTwoOwnersMercsBuffTheirGroupOnce(t *testing.T) {
	single, group := mercTargetBuff(), mercGroupBuffSpell()
	r := &mercGroupRig{mercRig: newMercRig(t)}
	r.ms = r.hire(r.kit(8, 0, 0, single, group), MercAssist)
	sess, bea := r.player("Bea", 13, 0)
	r.bea, r.g = bea, r.group(bea)
	k := r.kit(8, 0, 0, single, group)
	k.Name = "Theirs"
	if _, why := r.w.HireMerc(sess, k, MercAssist, r.at(0)); why != "" {
		t.Fatalf("Bea's hire: %s", why)
	}
	r.theirs = r.w.merc1(bea.ServerID)
	got := r.casts(0, 60*time.Second, nil)
	groups := 0
	for _, ms := range []*mercState{r.ms, r.theirs} {
		groups += got[fmt.Sprintf("%s on %d", group.Name, ms.npc.ServerID)]
	}
	if groups != 1 {
		t.Errorf("the group's buff was cast %d times, want once (%v)", groups, got)
	}
	for name, id := range map[string]EntityID{"the owner": r.p.ServerID, "Bea": bea.ServerID, "the owner's merc": r.ms.npc.ServerID,
		"Bea's merc": r.theirs.npc.ServerID} {
		if n := got[fmt.Sprintf("%s on %d", single.Name, id)]; n != 1 {
			t.Errorf("%s was cast on %s %d times, want once (%v)", single.Name, name, n, got)
		}
	}
}

// A buff the other player does not keep (refused there, or taken off) is cast
// for her again only every mercMateBuffAgain, the single-target and the
// group's alike, so the merc's power is not spent on it.
func TestAMercDoesNotKeepRecastingABuffAMateDoesNotKeep(t *testing.T) {
	single, group := mercTargetBuff(), mercGroupBuffSpell()
	r := newMercGroupRig(t, MercAssist, 8, single, group)
	const minutes = 4
	got := r.casts(0, minutes*time.Minute-time.Second, func() {
		r.bea.Effects = without(without(r.bea.Effects, single.SpellID), group.SpellID)
	})
	if n := got[fmt.Sprintf("%s on %d", single.Name, r.bea.ServerID)]; n < 2 || n > minutes {
		t.Errorf("%s was cast at her %d times in %d minutes, want 2 to %d", single.Name, n, minutes, minutes)
	}
	// one more of the group's: its first, for its owner's own
	if n := got[fmt.Sprintf("%s on %d", group.Name, r.ms.npc.ServerID)]; n < 2 || n > minutes+1 {
		t.Errorf("%s was cast %d times in %d minutes, want 2 to %d", group.Name, n, minutes, minutes+1)
	}
	r.w.mu.Lock()
	defer r.w.mu.Unlock()
	if n := len(r.ms.mateBuffs); n > 4 {
		t.Errorf("%d notes of its buffs kept", n)
	}
}

// Who of its group its buffs leave out: one flagged for PvP (ownfight.go), one
// out of its reach, one below a buff's lowest level (a buff of level 50 and
// under has none for a player), and one in another instance of its world (two
// homes) though at the same place.
func TestWhoAMercsGroupBuffsLeaveOut(t *testing.T) {
	single := mercTargetBuff()
	for _, tc := range []struct {
		name string
		set  func(r *mercGroupRig)
		want bool
	}{
		{"the control", func(r *mercGroupRig) {}, true},
		{"flagged for PvP", func(r *mercGroupRig) { r.bea.pvp.on = true }, false},
		{"400 off", func(r *mercGroupRig) { r.bea.X += 400 }, false},
		{"another world", func(r *mercGroupRig) { r.bea.World = 2 }, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := newMercGroupRig(t, MercAssist, 8, single)
			r.w.mu.Lock()
			tc.set(r)
			r.w.mu.Unlock()
			r.run(0, 20*time.Second)
			if got := hasEffect(r.bea.Effects, single.SpellID); got != tc.want {
				t.Errorf("its buff on her: %v, want %v", got, tc.want)
			}
		})
	}

	for _, tc := range []struct {
		level, lowest int
		want          bool
	}{{60, 50, false}, {49, 40, true}} {
		t.Run(fmt.Sprintf("level 20, a level %d buff", tc.level), func(t *testing.T) {
			s := mercTargetBuff()
			s.Level, s.Def.MinLevel = tc.level, tc.lowest
			r := newMercGroupRig(t, MercAssist, 8, s)
			r.w.mu.Lock()
			r.bea.Level = 20
			r.w.mu.Unlock()
			got := r.casts(0, 20*time.Second, nil)
			if cast := got[fmt.Sprintf("%s on %d", s.Name, r.bea.ServerID)] > 0; cast != tc.want || hasEffect(r.bea.Effects, s.SpellID) != tc.want {
				t.Errorf("cast at her %v, on her %v, want %v", cast, hasEffect(r.bea.Effects, s.SpellID), tc.want)
			}
		})
	}

	t.Run("another instance of its world", func(t *testing.T) {
		r := newMercGroupRig(t, MercAggressive, 8, single)
		const homes = 13
		SetInstancedWorld(homes, true)
		t.Cleanup(func() { SetInstancedWorld(homes, false) })
		r.w.mu.Lock()
		defer r.w.mu.Unlock()
		r.p.World, r.bea.World, r.ms.npc.World, r.theirs.npc.World = homes, homes, homes, homes
		r.p.Instance, r.bea.Instance = 1, 2
		has := func() [4]bool {
			buffs, heals := r.w.mercBuffTeamLocked(r.ms), r.w.mercHealTeamLocked(r.ms)
			return [4]bool{mercTeamHas(buffs, r.bea.ServerID), mercTeamHas(buffs, r.theirs.npc.ServerID),
				mercTeamHas(heals, r.bea.ServerID), mercTeamHas(heals, r.theirs.npc.ServerID)}
		}
		if got := has(); got != [4]bool{} {
			t.Errorf("in another home: her and her merc in its buffs' and its heals' team %v", got)
		}
		r.bea.Instance = 1
		if got := has(); got != [4]bool{true, true, true, true} {
			t.Errorf("in one home: her and her merc in its buffs' and its heals' team %v", got)
		}
	})
}
