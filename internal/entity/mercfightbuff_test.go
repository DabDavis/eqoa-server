package entity

import (
	"testing"
	"time"
)

// Heirloom petition 4987 (mercfightbuff.go): a Savage merc's Enrage (a minute)
// and Battle Regeneration (two minutes), short self buffs its Master Class
// adds, are kept in its book as fight buffs: cast on itself at a creature it
// fights, each once while it is on it; never out of a fight. The controls: the
// same spells in a merc's book with no Master Class (a class's own short self
// buffs) are left out as before.
func TestMercPutsUpItsMasterClasssShortSelfBuffsInAFight(t *testing.T) {
	enrage := bookSpell(4090, "Enrage", 0, 0, 2*time.Minute, 10, "Self, Increase STR by 250, Increase DEX by 250, 1min")
	regen := bookSpell(901833, "Battle Regeneration", 0, 0, 3*time.Minute, 10, "Self, Increase HP per tic by 400, 2min")
	if enrage.Def.Duration != time.Minute || regen.Def.Duration != 2*time.Minute {
		t.Fatalf("durations %v %v", enrage.Def.Duration, regen.Def.Duration)
	}
	for _, master := range []bool{true, false} {
		r := newMercRig(t)
		k := r.kit(0, 9, 0, enrage, regen)
		if master {
			k.Master = "Savage"
			k.MasterRanks = []*CMRank{{ID: 1, Name: "Savage", Category: CMCategoryMaster},
				{ID: 2, Parent: 1, Category: CMCategoryMaster, Adds: []CMAbility{{SpellID: 4090}, {SpellID: 901833}}}}
		}
		if _, why, _ := r.w.HireMercAt(r.sess, 1, k, MercAssist, r.at(0)); why != "" {
			t.Fatal(why)
		}
		crab := r.creature("Crab", 28, 3)
		crab.HP, crab.MaxHP = 900000, 900000
		r.w.mu.Lock()
		ms := r.w.mercsOfLocked(r.p)[0]
		m := ms.npc
		m.Power, m.MaxPower = 1000, 1000
		fights := 0
		for _, sp := range ms.mercBook() {
			if sp.fight {
				fights++
			}
		}
		if want := map[bool]int{true: 2, false: 0}[master]; fights != want {
			t.Errorf("master %v: %d fight buffs in its book, want %d", master, fights, want)
		}
		// out of a fight: none of them
		now := r.at(time.Minute)
		ms.ready, ms.reactTo = map[int]time.Time{}, 0
		if r.w.mercCastTurnLocked(ms, nil, now) {
			t.Errorf("master %v: a cast out of a fight", master)
		}
		if master {
			ms.target = crab.ServerID
			if !r.w.mercFightBuffTurnLocked(ms, now) {
				t.Error("no fight buff at the crab")
			}
			// on it already (its effects): the other one, then none
			for _, sp := range ms.mercBook() {
				if sp.fight {
					m.Effects = append(m.Effects, &ActiveEffect{SpellID: sp.s.SpellID, Until: now.Add(time.Minute)})
				}
			}
			r.w.mercCasts = nil
			ms.ready = map[int]time.Time{}
			if r.w.mercFightBuffTurnLocked(ms, now.Add(time.Second)) {
				t.Error("a fight buff cast again while both are on it")
			}
		} else if r.w.mercFightBuffTurnLocked(ms, now) {
			t.Error("no Master Class: a fight buff cast")
		}
		r.w.mu.Unlock()
	}
}
