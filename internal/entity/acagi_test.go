package entity

import (
	"math"
	"testing"

	"github.com/eqoa/server/internal/database"
)

// withACAgi runs the test at the two settings and puts 100/100 back after.
func withACAgi(t *testing.T, shelf, agi int) {
	t.Helper()
	if err := SetNPCACShelfPct(shelf); err != nil {
		t.Fatal(err)
	}
	if err := SetNPCAgiEffPct(agi); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { npcACShelf.Store(0); npcAgiEff.Store(0) })
}

var (
	lowDraw  = func(int) int { return 0 }
	highDraw = func(n int) int { return n - 1 }
)

// At 100/100 (unset, or set back) every roll, hit, range and stats line on a
// player is what it was before the settings, to the bit: an ordinary
// creature's, a boosted one's and a dummy's, every archetype, levels 1-70,
// with DEF mods.
func TestACAgi100IsTheOldRoll(t *testing.T) {
	boost := &ClassTemplate{ClassTemplate: database.ClassTemplate{MeleePct: 400}}
	check := func(when string) {
		for lvl := 1; lvl <= 70; lvl += 3 {
			for _, class := range []int{0, 4, 8, 12} {
				for _, def := range []int{0, 3} {
					p := &Player{Class: class, Level: lvl, AC: 37 * lvl, Agi: 5 * lvl}
					p.Mods.DefMod = def
					for _, npc := range []*NPC{{Level: lvl + 2}, {Level: lvl + 4, tmpl: boost}, {Level: 45, Dummy: TrainingDummy}} {
						if got, want := npcMeleeRollOn(npc, p), npcMeleeRollFor(npc, p); got != want {
							t.Fatalf("%s: L%d class %d def %d: %+v, want %+v", when, lvl, class, def, got, want)
						}
						r := npcMeleeRollFor(npc, p)
						a := archetypeOf(class)
						old := int(math.Round(r.Top - r.ACSlope*float64(p.StatNow(StatAC)) -
							agiSlope[a]*float64(p.StatNow(StatAgi)) + archOffset[a]*r.offsetShare(p.Level)))
						if got := r.topOn(p); got != old {
							t.Fatalf("%s: topOn %d, the old formula %d", when, got, old)
						}
					}
				}
			}
		}
	}
	check("unset")
	withACAgi(t, 140, 60)
	if err := SetNPCACShelfPct(100); err != nil {
		t.Fatal(err)
	}
	if err := SetNPCAgiEffPct(100); err != nil {
		t.Fatal(err)
	}
	check("set back to 100/100")
}

// At 140/60 an ordinary creature's roll on a player has its AC slope
// divided by 1.4 and AGI at 60% of its archetype's slope, and nothing else
// moved; its top on the player is the formula's with those, for levels,
// classes, AC and AGI across the range.
func TestACAgi14060Ordinary(t *testing.T) {
	withACAgi(t, 140, 60)
	for _, c := range []struct{ pl, cl, class, ac, agi int }{
		{20, 22, 0, 300, 40}, {38, 42, 0, 900, 60}, {50, 50, 0, 1500, 200}, {50, 50, 4, 1000, 250},
		{55, 58, 8, 800, 120}, {60, 62, 12, 600, 90}, {60, 60, 0, 2400, 400}, {10, 8, 13, 50, 20},
	} {
		p := &Player{Class: c.class, Level: c.pl, AC: c.ac, Agi: c.agi}
		npc := &NPC{Level: c.cl}
		base := npcMeleeRollFor(npc, p)
		got := npcMeleeRollOn(npc, p)
		if got.Floor != base.Floor || got.Top != base.Top || got.Width != base.Width || got.Level != base.Level {
			t.Fatalf("%+v: %+v, the base %+v: more than the slopes moved", c, got, base)
		}
		if want := base.ACSlope / 1.4; math.Abs(got.ACSlope-want) > 1e-12 {
			t.Errorf("%+v: AC slope %v, want %v", c, got.ACSlope, want)
		}
		a := archetypeOf(c.class)
		if want := agiSlope[a] * 0.6; math.Abs(got.agiSlopeOf(a)-want) > 1e-12 {
			t.Errorf("%+v: AGI slope %v, want %v", c, got.agiSlopeOf(a), want)
		}
		want := int(math.Round(base.Top - base.ACSlope/1.4*float64(c.ac) - agiSlope[a]*0.6*float64(c.agi) +
			archOffset[a]*base.offsetShare(c.pl)))
		if top := got.topOn(p); top != want {
			t.Errorf("%+v: top %d, want %d", c, top, want)
		}
		// the hits npcMeleeOn lands are the roll's, the same as the stats show
		lo, hi := npcMeleeOn(npc, p, lowDraw), npcMeleeOn(npc, p, highDraw)
		if wl, wh := got.hitOn(p, lowDraw), got.hitOn(p, highDraw); lo != wl || hi != wh {
			t.Errorf("%+v: npcMeleeOn %d-%d, the roll %d-%d", c, lo, hi, wl, wh)
		}
		if blo, bhi := base.hitOn(p, lowDraw), base.hitOn(p, highDraw); hi < bhi || lo < blo {
			t.Errorf("%+v: %d-%d at 140/60, %d-%d at 100/100: a hit fell", c, lo, hi, blo, bhi)
		}
	}
}

// At 140 alone the AC a player needs before an ordinary creature's every
// hit is its floor is 1.4 times what it was (to the rounding), AGI held.
func TestACAgiShelfAlone(t *testing.T) {
	floorAC := func(npc *NPC, p *Player) int {
		for ac := 0; ac < 20000; ac++ {
			p.AC = ac
			r := npcMeleeRollOn(npc, p)
			if _, hi := rollRange(r, p); hi <= r.Floor {
				return ac
			}
		}
		return -1
	}
	for _, c := range []struct{ pl, cl, agi int }{{38, 42, 60}, {38, 42, 400}, {50, 50, 100}, {60, 64, 60}} {
		p := &Player{Class: 0, Level: c.pl, Agi: c.agi}
		npc := &NPC{Level: c.cl}
		a := floorAC(npc, p)
		withACAgi(t, 140, 100)
		b := floorAC(npc, p)
		npcACShelf.Store(0)
		if want := float64(a) * 1.4; a <= 0 || float64(b) < want-2 || float64(b) > want+2 {
			t.Errorf("L%d on L%d, AGI %d: floor AC %d at 100, %d at 140; want 1.4 times", c.pl, c.cl, c.agi, a, b)
		}
	}
}

// A training dummy's roll is untouched at 140/60; a boosted creature's keeps
// its AC slope (its soft floor) but takes the AGI effectiveness, in its hits
// and its stats range alike; a merc's (npcMeleeRollFor) and a pet's
// (npcMeleeRoll) roll are as they were.
func TestACAgiDummiesBossesMercsPets(t *testing.T) {
	p := &Player{Class: 0, Level: 50, AC: 1200, Agi: 300}
	dummy := &NPC{Level: 45, Dummy: TrainingDummy}
	boss := &NPC{Level: 55, tmpl: &ClassTemplate{ClassTemplate: database.ClassTemplate{MeleePct: 400}}}
	plain := &NPC{Level: 55}
	dBefore, bBefore := npcMeleeRollOn(dummy, p), npcMeleeRollOn(boss, p)
	dHit := npcMeleeOn(dummy, p, highDraw)
	bLo, bHi := bBefore.softRangeOn(p)
	merc, pet := npcMeleeRollFor(plain, p), npcMeleeRoll(plain)
	withACAgi(t, 140, 60)
	if got := npcMeleeRollOn(dummy, p); got != dBefore || npcMeleeOn(dummy, p, highDraw) != dHit {
		t.Errorf("the dummy's: %+v, was %+v", got, dBefore)
	}
	got := npcMeleeRollOn(boss, p)
	if got.ACSlope != bBefore.ACSlope || got.AgiPct != 60 {
		t.Errorf("the boss's: %+v (AC slope kept, AGI at 60 wanted), was %+v", got, bBefore)
	}
	if lo, hi := got.softRangeOn(p); lo < bLo || hi <= bHi {
		t.Errorf("the boss's range %d-%d at 140/60, %d-%d before: AGI took as much", lo, hi, bLo, bHi)
	}
	if npcMeleeRollFor(plain, p) != merc || npcMeleeRoll(plain) != pet {
		t.Error("a merc's or a pet's roll moved")
	}
}

// The stats windows show the roll the hits land by: a creature's line on
// its viewer and the player's own creature range at 140/60.
func TestACAgiStatsInStep(t *testing.T) {
	p := &Player{Class: 0, Level: 50, AC: 1500, Agi: 200}
	foe := &NPC{Level: 50}
	_, _, _, _, dlo0, dhi0 := playerFigures(p)
	withACAgi(t, 140, 60)
	_, _, _, _, dlo, dhi := playerFigures(p)
	r := npcMeleeRollOn(foe, p)
	if wlo, whi := hitRangeOn(r, p); dlo != wlo || dhi != whi {
		t.Errorf("playerFigures %d-%d, the roll %d-%d", dlo, dhi, wlo, whi)
	}
	if dhi <= dhi0 {
		t.Errorf("the range %d-%d at 140/60, %d-%d before: nothing moved", dlo, dhi, dlo0, dhi0)
	}
	if lo, hi := npcMeleeOn(foe, p, lowDraw), npcMeleeOn(foe, p, highDraw); lo != dlo || hi != dhi {
		t.Errorf("the hits %d-%d, the stats %d-%d", lo, hi, dlo, dhi)
	}
}

// The settings' bounds: out of range is refused and changes nothing.
func TestACAgiBounds(t *testing.T) {
	withACAgi(t, 140, 60)
	for _, bad := range []int{0, 99, 401} {
		if SetNPCACShelfPct(bad) == nil {
			t.Errorf("shelf %d taken", bad)
		}
	}
	for _, bad := range []int{0, 9, 201} {
		if SetNPCAgiEffPct(bad) == nil {
			t.Errorf("AGI %d taken", bad)
		}
	}
	if NPCACShelfPct() != 140 || NPCAgiEffPct() != 60 {
		t.Errorf("after the refusals: %d/%d", NPCACShelfPct(), NPCAgiEffPct())
	}
}
