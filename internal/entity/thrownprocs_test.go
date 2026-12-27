package entity

import (
	"testing"
	"time"
)

// potion.go: jibrish, 2026-12-27, "alc thrown procs should work with spell procs, like the
// enchanter proc line". A thrown potion's round set off none before.

// throwFight is attack_test.go's fight with a worn flask of 200 thrown at the crab, the
// thrower under the Anarchic Rune's 280, a weapon proc of 140 in its hand, 5 flasks left.
func throwFight(t *testing.T, line string, area float64) *fight {
	t.Helper()
	f := newFight(t)
	f.p.Power, f.p.MaxPower = 1000, 1000
	main, _ := WeaponProcOf(9001, "Selo's Jeweled Rapier", "")
	f.p.Gear.MainProc = &main
	f.w.NotePotionEffect(NewPotionEffect(9301, "Volatile Flask", line, "Volatile Flask", 0, "", 16, area))
	f.p.Effects = []*ActiveEffect{anarchicRune(f.t0.Add(time.Hour))}
	f.w.EngageAttack(f.sess, f.npcID, Swing{Kind: swingRange1, Delay: 3500 * time.Millisecond, Reach: 30, Potion: 9301, PotionLeft: 5}, f.t0)
	f.p.AutoAttack = true
	return f
}

const flask200 = "Target, Decrease Hitpoints by 200"

// amounts counts a figure among those told.
func amounts(f *fight, t *testing.T, n int64) int {
	k := 0
	for _, x := range f.damage(t) {
		if x[1] == -n {
			k++
		}
	}
	return k
}

// One throw rolls the enchanter's proc once, as the round begins; the flask then lands. The
// hand's weapon proc stays out of it. The control: no proc buff, the flask alone.
func TestAThrownPotionSetsOffSpellProcs(t *testing.T) {
	procCounter(t, 0)
	f := throwFight(t, flask200, 0)
	f.tick(250 * time.Millisecond)
	if lost := f.npc.MaxHP - f.npc.HP; lost != 280 || amounts(f, t, 280) != 1 || f.p.Swing.PotionLeft != 5 {
		t.Fatalf("as the round begins: lost %d (%v), %d left; want the rune's 280 alone", lost, f.damage(t), f.p.Swing.PotionLeft)
	}
	f.tick(600 * time.Millisecond)
	if lost := f.npc.MaxHP - f.npc.HP; lost != 480 || amounts(f, t, 280) != 1 || f.p.Swing.PotionLeft != 4 {
		t.Errorf("the flask landed: lost %d (%v), %d left; want 280 and 200, 4 left", lost, f.damage(t), f.p.Swing.PotionLeft)
	}
	f.tick(4 * time.Second)
	if n := amounts(f, t, 280); n != 2 {
		t.Errorf("the second throw: %d procs in all, want 2", n)
	}

	c := throwFight(t, flask200, 0)
	c.p.Effects = nil
	c.tick(250 * time.Millisecond)
	c.tick(600 * time.Millisecond)
	if lost := c.npc.MaxHP - c.npc.HP; lost != 200 {
		t.Errorf("no proc buff on: lost %d, want the flask's 200", lost)
	}
}

// A throw rolls the buff's own chance: a roll over it procs nothing.
func TestAThrownPotionsProcHasItsChance(t *testing.T) {
	procCounter(t, 99)
	f := throwFight(t, flask200, 0)
	f.tick(250 * time.Millisecond)
	f.tick(600 * time.Millisecond)
	if lost := f.npc.MaxHP - f.npc.HP; lost != 200 {
		t.Errorf("a missed roll: lost %d, want 200", lost)
	}
}

// Of two proc buffs only the first by rank works at a throw, as at a melee hit.
func TestAThrownPotionSetsOffOneProcBuff(t *testing.T) {
	old := procIntn
	defer func() { procIntn = old }()
	procIntn = dice(0, 99)
	f := throwFight(t, flask200, 0)
	f.p.Int = 60
	f.p.Effects = append(f.p.Effects, runeOfAnimation(f.t0.Add(time.Hour)))
	f.tick(250 * time.Millisecond)
	if lost := f.npc.MaxHP - f.npc.HP; lost != 645 {
		t.Errorf("both runes on: lost %d, want Rune of Animation's 645 alone", lost)
	}
}

// A throw that cannot be paid for, or is out of reach, sets off nothing.
func TestNoProcWithoutAThrow(t *testing.T) {
	procCounter(t, 0)
	f := throwFight(t, flask200, 0)
	f.p.Power = 99 // 10% of 1000 is 100
	f.tick(250 * time.Millisecond)
	f.tick(600 * time.Millisecond)
	if f.npc.HP != f.npc.MaxHP {
		t.Errorf("without the power: lost %d, want none", f.npc.MaxHP-f.npc.HP)
	}
	f = throwFight(t, flask200, 0)
	f.npc.X = 180
	f.tick(250 * time.Millisecond)
	if f.npc.HP != f.npc.MaxHP {
		t.Errorf("out of reach: lost %d, want none", f.npc.MaxHP-f.npc.HP)
	}
}

// A cocktail's splash takes the potion alone; the proc is its target's.
func TestASplashSetsOffNoProc(t *testing.T) {
	procCounter(t, 0)
	f := throwFight(t, flask200, 10)
	beside := &NPC{ServerID: 2003, Name: "Crab", Level: 15, HP: 100000, MaxHP: 100000, X: 104, Y: 10, Z: 100}
	f.w.NPCs[beside.ServerID] = beside
	f.w.SpatialIndex.Insert(beside.ServerID, beside.X, beside.Z)
	f.tick(250 * time.Millisecond)
	f.tick(600 * time.Millisecond)
	if a, b := f.npc.MaxHP-f.npc.HP, beside.MaxHP-beside.HP; a != 480 || b != 200 {
		t.Errorf("the target lost %d, the one beside it %d; want 480 and 200", a, b)
	}
}

// At a PvP foe the proc lands at the fight's share beside the flask's, the last flask's too.
func TestAThrowAtAFoeSetsOffSpellProcs(t *testing.T) {
	procCounter(t, 0)
	d := newPvP(t)
	d.flag(t, d.sa, 0)
	d.flag(t, d.sb, 0)
	d.w.NotePotionEffect(NewPotionEffect(9301, "Volatile Flask", flask200, "Volatile Flask", 0, "", 16, 0))
	main, _ := WeaponProcOf(9001, "Selo's Jeweled Rapier", "")
	d.b.Gear.MainProc = &main
	d.b.Power, d.b.MaxPower = 1000, 1000
	d.b.Swing.Potion, d.b.Swing.PotionLeft = 9301, 1
	throw := func() int {
		before := d.a.HP
		d.w.mu.Lock()
		defer d.w.mu.Unlock()
		d.w.thrownPotionAtFoeLocked(d.b, d.a, d.at(time.Minute))
		return before - d.a.HP
	}
	d.b.Effects = []*ActiveEffect{anarchicRune(d.at(time.Hour))}
	if took := throw(); took != 100+140 {
		t.Errorf("a throw at a foe took %d, want the flask's 100 and the rune's 140", took)
	}
}
