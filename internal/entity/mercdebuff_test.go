package entity

import (
	"slices"
	"testing"
	"time"
)

// Mercs cast debuffs (Heirloom petition 3704, Tims: "sha mystic mercs dont
// get mca debuff"; the owner, 2026-11-30: "yes to tim"). Until then a harmful
// spell that hit nothing was never cast, so a Mystic shaman merc never put its
// Master Class's Umbral Curse on anything. The spells here are made up in the
// shape of the database's (no real figures): a stat curse of the Mystic's
// kind, an armour curse of a second line, and a root, which a merc still never
// casts.

// debuffRig is a level 60 owner, a defensive level 60 shaman merc with the
// spells and a creature fighting the owner beside it.
func debuffRig(t *testing.T, spells ...CastSpell) (*mercRig, *mercState, *NPC) {
	t.Helper()
	r := newMercRig(t)
	r.p.Level = 60
	r.p.RecalcStats(true)
	r.p.MaxHP, r.p.HP = 1_000_000, 1_000_000
	ms := r.hire(r.kit(8, 0, 0, spells...), MercAssist)
	ms.npc.Power = ms.npc.MaxPower
	crab := r.creature("Crab", 50, 3)
	crab.MaxHP, crab.HP = 10_000_000, 10_000_000
	crab.CurrentEnemy = r.p.ServerID
	crab.Threats = map[EntityID]int64{r.p.ServerID: 10}
	r.p.AttackTarget, r.p.AutoAttack = crab.ServerID, true
	return r, ms, crab
}

func testCurse() CastSpell {
	s := bookSpell(990001, "Test Curse", 1, time.Second, 30*time.Second, 50, "Target, Decrease STR by 125, Decrease DEX by 125, Decrease INT by 125, 2min")
	s.Level = 60
	return s
}

func testArmourCurse() CastSpell {
	s := bookSpell(990002, "Test Brittle", 1, time.Second, 10*time.Second, 50, "Target, Decrease AC by 200, 1min")
	s.Level = 40
	return s
}

func testRoot() CastSpell {
	s := bookSpell(990003, "Test Hold", 1, time.Second, 10*time.Second, 20, "Target, Root, 30sec")
	s.Level = 30
	return s
}

// onIt is whether the spell is on the creature.
func onIt(n *NPC, id int) bool {
	return slices.ContainsFunc(n.Effects, func(e *ActiveEffect) bool { return e.SpellID == id })
}

// A Mystic's curse is read as a debuff, a root is not, and the merc's window
// offers the curse for its slots.
func TestMercDebuffIsADebuff(t *testing.T) {
	curse, armour, root := testCurse(), testArmourCurse(), testRoot()
	for _, c := range []struct {
		s    CastSpell
		want mercUse
	}{{curse, useDebuff}, {armour, useDebuff}, {root, useNone}} {
		if !c.s.Def.Harmful {
			t.Fatalf("%s: not harmful as the rig reads it", c.s.Name)
		}
		if u := mercUseOf(&c.s); u != c.want {
			t.Errorf("%s read as %q, want %q", c.s.Name, u.name(), c.want.name())
		}
	}
	r := newMercRig(t)
	r.p.Level = 60
	kit := r.kit(8, 0, 0, curse, root)
	var offered []string
	for _, b := range MercWindowBook(kit) {
		offered = append(offered, b.Spell.Name+":"+b.Use)
	}
	if !slices.Contains(offered, "Test Curse:debuff") || slices.ContainsFunc(offered, func(s string) bool { return s[:9] == "Test Hold" }) {
		t.Errorf("the window offers %q, want the curse as a debuff and no root", offered)
	}
	if !slices.Contains(MercDefaultLoadout(kit), curse.SpellID) {
		t.Errorf("the default ten %v leave out the curse", MercDefaultLoadout(kit))
	}
}

// A defensive shaman merc keeps its curse on its owner's foe: it casts it in
// the fight, never again while it is on, and again once it has worn off. Its
// root it never casts.
func TestMercKeepsItsDebuffUp(t *testing.T) {
	curse, root := testCurse(), testRoot()
	r, ms, crab := debuffRig(t, curse, root)
	casts, on, n := 0, 0, 0
	var last time.Time
	for d := time.Duration(0); d <= 5*time.Minute; d += 100 * time.Millisecond {
		r.tick(d)
		if at := ms.ready[curse.SpellID]; !at.Equal(last) {
			if onIt(crab, curse.SpellID) && !last.IsZero() {
				for _, e := range crab.Effects {
					if e.SpellID == curse.SpellID && e.Until.Sub(r.at(d)) > curse.CastTime+castLand+time.Second {
						t.Fatalf("cast again at %v with %v of the curse left", d, e.Until.Sub(r.at(d)))
					}
				}
			}
			last = at
			casts++
		}
		if onIt(crab, root.SpellID) {
			t.Fatalf("the root went on the crab at %v", d)
		}
		if d >= 5*time.Second {
			n++
			if onIt(crab, curse.SpellID) {
				on++
			}
		}
	}
	if casts < 2 {
		t.Fatalf("the curse cast %d times in five minutes, want it kept up (2 min each)", casts)
	}
	if on*100 < n*90 {
		t.Errorf("the curse on the crab %d of %d ticks after the first 5 s, want 90%% or more", on, n)
	}
	if _, ok := ms.ready[root.SpellID]; ok {
		t.Error("the root was cast")
	}
}

// A curse already on the creature from another (a player's, as any one's)
// keeps the merc's off it; a second debuff of another line still goes on.
func TestMercDebuffNotOnACarrier(t *testing.T) {
	curse, armour := testCurse(), testArmourCurse()
	r, ms, crab := debuffRig(t, curse, armour)
	crab.Effects = append(crab.Effects, &ActiveEffect{SpellID: curse.SpellID, Name: curse.Name, Caster: r.p.ServerID,
		Until: r.at(10 * time.Minute)})
	r.run(0, 20*time.Second)
	if _, cast := ms.ready[curse.SpellID]; cast {
		t.Error("the merc cast its curse on a crab already carrying it")
	}
	if !onIt(crab, armour.SpellID) {
		t.Error("the armour curse, of another line, did not go on")
	}
}

// A debuff off the merc's ten slots, or turned off in its menu, is never cast.
func TestMercDebuffOffItsSlots(t *testing.T) {
	curse, armour := testCurse(), testArmourCurse()
	for _, how := range []string{"slots", "menu"} {
		t.Run(how, func(t *testing.T) {
			r := newMercRig(t)
			r.p.Level = 60
			k := r.kit(8, 0, 0, curse, armour)
			if how == "slots" {
				k.Loadout = []int{armour.SpellID, 0, 0, 0, 0, 0, 0, 0, 0, 0}
			} else {
				k.SpellsOff = []int{curse.SpellID}
			}
			ms := r.hire(k, MercAssist)
			ms.npc.Power = ms.npc.MaxPower
			crab := r.creature("Crab", 50, 3)
			crab.MaxHP, crab.HP = 10_000_000, 10_000_000
			crab.CurrentEnemy = r.p.ServerID
			crab.Threats = map[EntityID]int64{r.p.ServerID: 10}
			r.p.AttackTarget, r.p.AutoAttack = crab.ServerID, true
			r.run(0, 30*time.Second)
			if onIt(crab, curse.SpellID) {
				t.Error("the curse went on")
			}
			if !onIt(crab, armour.SpellID) {
				t.Error("the slotted armour curse did not (the control)")
			}
		})
	}
}
