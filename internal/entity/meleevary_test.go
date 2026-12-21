package entity

import (
	"math"
	"math/rand"
	"testing"

	"github.com/eqoa/server/internal/database"
)

// withVariance runs the test at the variance and puts none back after.
func withVariance(t *testing.T, pct int) {
	t.Helper()
	if err := SetNPCMeleeVariancePct(pct); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { npcMeleeVary.Store(0) })
}

// With none, a hit is the old formula's and takes one draw, the roll's own,
// so nothing else that draws after it moves.
func TestVarianceNoneIsTheOldHit(t *testing.T) {
	boost := &ClassTemplate{ClassTemplate: database.ClassTemplate{MeleePct: 400}}
	for lvl := 1; lvl <= 70; lvl += 3 {
		for _, ac := range []int{0, 10 * lvl, 40 * lvl} {
			p := &Player{Level: lvl, AC: ac, Agi: 3 * lvl}
			for _, npc := range []*NPC{{Level: lvl + 2}, {Level: lvl + 4, tmpl: boost}} {
				r := npcMeleeRollOn(npc, p)
				for _, d := range []int{0, r.Width / 2, r.Width} {
					draws := 0
					got := npcMeleeOn(npc, p, func(int) int { draws++; return d })
					roll := r.topOn(p) - r.Width + d
					want := max(roll, r.Floor, 1)
					if npc.tmpl != nil {
						x := float64(roll)
						if roll < r.Floor {
							f, w := float64(r.Floor), float64(max(r.Width, 1))
							x = f*softFloorLeast + (f-f*softFloorLeast)*w/(w+f-x)
						}
						want = max(1, int(math.Round(x*4)))
					}
					if got != want || draws != 1 {
						t.Fatalf("L%d AC %d boosted %v: %d in %d draws, want %d in 1", lvl, ac, npc.tmpl != nil, got, draws, want)
					}
				}
			}
		}
	}
}

// At 5 a roll well over the floor goes 95% to 105% and keeps its average.
func TestVarianceOverTheFloor(t *testing.T) {
	withVariance(t, 5)
	p := &Player{Level: 60}
	r := meleeRoll{Floor: 30, Top: 1000, VaryPct: 5}
	base := float64(r.topOn(p))
	lo, hi := r.hitOn(p, lowDraw), r.hitOn(p, highDraw)
	if lo != int(math.Round(base*0.95)) || hi != int(math.Round(base*1.05)) {
		t.Errorf("%d to %d of %v", lo, hi, base)
	}
	rng := rand.New(rand.NewSource(1))
	const n = 200000
	sum, seen := 0, map[int]bool{}
	for range n {
		h := r.hitOn(p, rng.Intn)
		if h < lo || h > hi {
			t.Fatalf("%d is outside %d to %d", h, lo, hi)
		}
		sum += h
		seen[h] = true
	}
	if avg := float64(sum) / n; math.Abs(avg/base-1) > 0.001 {
		t.Errorf("the average %v, was %v", avg, base)
	}
	if len(seen) < 90 {
		t.Errorf("%d different hits", len(seen))
	}
}

// The floor holds: a roll the armour put far under it is the floor on every
// draw, none is ever less, and one right at it averages at most a quarter of
// the percent more.
func TestVarianceKeepsTheFloor(t *testing.T) {
	withVariance(t, 5)
	rng := rand.New(rand.NewSource(2))
	tank := &Player{Level: 60, AC: 20000, Agi: 400}
	npc := &NPC{Level: 60}
	floor := npcMeleeRollOn(npc, tank).Floor
	for range 5000 {
		if h := npcMeleeOn(npc, tank, rng.Intn); h != floor {
			t.Fatalf("an armoured player was hit for %d, the floor is %d", h, floor)
		}
	}
	p := &Player{Level: 60}
	at := meleeRoll{Top: 1000, VaryPct: 5}
	at.Floor = at.topOn(p)
	sum, floored := 0, 0
	const n = 200000
	for range n {
		h := at.hitOn(p, rng.Intn)
		if h < at.Floor {
			t.Fatalf("%d is under the floor %d", h, at.Floor)
		}
		if h == at.Floor {
			floored++
		}
		sum += h
	}
	if up := float64(sum)/n/float64(at.Floor) - 1; up > 0.0135 {
		t.Errorf("right at the floor the average rose %.2f%%", up*100)
	}
	if floored < n*45/100 {
		t.Errorf("the floor landed %d of %d times", floored, n)
	}
}

// An ordinary and a boosted creature's hits vary; a training dummy's, and the
// roll a merc or a pet takes, do not. The stats window's range is the hits'.
func TestVarianceWhoseHits(t *testing.T) {
	boost := &ClassTemplate{ClassTemplate: database.ClassTemplate{MeleePct: 400}}
	p := &Player{Level: 60, AC: 200, Agi: 50}
	plain, boss, dummy := &NPC{Level: 60}, &NPC{Level: 62, tmpl: boost}, &NPC{Level: 45, Dummy: TrainingDummy}
	type span struct{ lo, hi int }
	of := func(n *NPC) span { return span{npcMeleeOn(n, p, lowDraw), npcMeleeOn(n, p, highDraw)} }
	pw, bw, dw := of(plain), of(boss), of(dummy)
	withVariance(t, 5)
	for _, c := range []struct {
		name string
		was  span
		now  span
	}{{"plain", pw, of(plain)}, {"boosted", bw, of(boss)}} {
		if math.Abs(float64(c.now.lo)-0.95*float64(c.was.lo)) > 3 || math.Abs(float64(c.now.hi)-1.05*float64(c.was.hi)) > 3 {
			t.Errorf("%s: %+v, was %+v", c.name, c.now, c.was)
		}
	}
	if of(dummy) != dw {
		t.Errorf("the dummy: %+v, was %+v", of(dummy), dw)
	}
	if npcMeleeRollFor(plain, p).VaryPct != 0 || npcMeleeRoll(plain).VaryPct != 0 {
		t.Error("a merc's or a pet's roll varies")
	}
	if lo, hi := hitRangeOn(npcMeleeRollOn(plain, p), p); (span{lo, hi}) != of(plain) {
		t.Errorf("the stats say %d-%d, the hits are %+v", lo, hi, of(plain))
	}
}

func TestVarianceBounds(t *testing.T) {
	withVariance(t, 5)
	for _, bad := range []int{-1, NPCMeleeVariancePctMax + 1} {
		if SetNPCMeleeVariancePct(bad) == nil {
			t.Errorf("%d was taken", bad)
		}
	}
	if NPCMeleeVariancePct() != 5 {
		t.Errorf("after the refusals: %d", NPCMeleeVariancePct())
	}
}
