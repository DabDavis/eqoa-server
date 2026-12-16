package entity

import (
	"testing"
	"time"
)

// testReverseShield is a reverse damage shield of n in the shape Thunderous Mark
// (701231) is written: a harmful spell at an enemy, a lightning resist debuff
// and a defensive hp proc on the creature.
func testReverseShield(id, n int) CastSpell {
	return wbSpell(id, 60, 1, "Thunderous Testing", `{"v":1,"scope":"target","target_type":"Enemy","harmful":true,"duration_s":120,
		"effects":[{"id":"0001","type":"Debuff","kind":"stat","stat":"lr","amount":-100},
		{"id":"0002","type":"Defensive Proc","kind":"def_proc","procs":[{"id":"0003","type":"Dmg/Heal","kind":"hp",
		"amount":-`+itoa(n)+`,"resist":"lr","on":"defense"}]}]}`)
}

// A reverse damage shield cast at a creature lands on it and answers each of
// the creature's own melee hits, as its caster's hit: the creature loses the
// figure and the caster is told it. The controls: the creature's hit with no
// curse takes nothing off it; a curse whose time is over answers nothing; a
// curse whose caster left the world answers nothing; a damage shield on a pet
// (an owned creature) never hurts the pet when the pet is hit.
func TestAReverseDamageShieldAnswersItsCreaturesHits(t *testing.T) {
	noResist(t)
	c, crab := casterAndCrab(t)
	crab.HP, crab.MaxHP = 20000, 20000
	curse := testReverseShield(9701, 400)
	if !c.w.StartCast(c.sess, curse, c.npcO, c.at(0)) {
		t.Fatalf("the curse at the crab did not begin: %x", c.sent())
	}
	c.tick(curse.CastTime + castLand)
	if cs := crab.curseShieldsAt(time.Now()); len(cs) != 1 || cs[0].Shield.Max < 400 {
		t.Fatalf("the crab's curses: %+v (effects %d)", cs, len(crab.Effects))
	}
	c.sent()
	crabHits := func() int {
		c.w.mu.Lock()
		defer c.w.mu.Unlock()
		before := crab.HP
		c.w.playerShieldsLocked(c.sess, c.p, crab, time.Now())
		return before - crab.HP
	}
	got := crabHits()
	if got < 400 {
		t.Errorf("the crab's hit under the curse took %d off it, want at least the curse's 400", got)
	}
	if figs := figures(c.sess); len(figs) != 1 || figs[0] != -got {
		t.Errorf("the caster was told %v, want the curse's -%d", figs, got)
	}
	// a second hit answers again: it is no once-only proc
	if again := crabHits(); again != got {
		t.Errorf("the crab's second hit took %d, want %d again", again, got)
	}

	// the control: the caster gone from the world, nothing answers
	c.w.mu.Lock()
	p := c.w.Players[c.p.ServerID]
	delete(c.w.Players, c.p.ServerID)
	c.w.mu.Unlock()
	if n := crabHits(); n != 0 {
		t.Errorf("a curse whose caster is gone took %d", n)
	}
	c.w.mu.Lock()
	c.w.Players[c.p.ServerID] = p
	c.w.mu.Unlock()

	// the control: the curse over, nothing
	for _, e := range crab.Effects {
		e.Until = time.Now().Add(-time.Second)
	}
	if n := crabHits(); n != 0 {
		t.Errorf("a crab whose curse ended took %d off it", n)
	}
}

// A creature's hit on a pet sets the curse off too, and a friend's damage
// shield on a pet (no harmful spell, an owned creature) is never taken for a
// curse on the pet.
func TestAReverseDamageShieldAnswersAHitOnAPet(t *testing.T) {
	noResist(t)
	r := newTagRig(t)
	r.npc.HP, r.npc.MaxHP = 5000, 5000
	r.npc.Effects = append(r.npc.Effects, &ActiveEffect{SpellID: 9702, Name: "Thunderous Testing", Caster: r.p.ServerID,
		Until: r.t0.Add(time.Minute), Rules: EffectRules{Harm: true}, Shield: &Shield{Min: 300, Max: 300}})
	before := r.npc.HP
	r.w.mu.Lock()
	r.w.petShieldsLocked(r.pet, r.npc, r.t0)
	r.w.mu.Unlock()
	if took := before - r.npc.HP; took != 300 {
		t.Errorf("the creature's hit on the pet took %d off it, want the curse's 300", took)
	}

	// the pet's own damage shield (a friend's buff) answers its attacker, never the pet
	r.pet.Effects = append(r.pet.Effects, &ActiveEffect{SpellID: 9703, Name: "Thorns", Caster: r.p.ServerID,
		Until: r.t0.Add(time.Minute), Shield: &Shield{Min: 20, Max: 20}})
	if cs := r.pet.curseShieldsAt(r.t0); len(cs) != 0 {
		t.Errorf("a pet's own shield read as a curse on it: %+v", cs)
	}
}
