package entity

import (
	"math"
	"testing"
	"time"
)

// A creature's dice (wanderdice.go): even, whichever creature's; its own, so
// that another's throws never change them; the same again from one seed.
func TestWanderDice(t *testing.T) {
	const creatures, throws = 400, 500
	var bins [20]int
	var sum float64
	first := map[uint64]int{}
	w := NewWorld()
	w.wanderSeed = 7
	for c := range creatures {
		d := *w.diceLocked(&NPC{ServerID: EntityID(1 + c)})
		first[uint64(d)]++
		for range throws {
			u := d.Float64()
			if u < 0 || u >= 1 {
				t.Fatalf("a throw of %v", u)
			}
			bins[int(u*20)]++
			sum += u
		}
	}
	if len(first) != creatures {
		t.Errorf("%d creatures of %d with dice of their own", len(first), creatures)
	}
	if mean := sum / (creatures * throws); math.Abs(mean-0.5) > 0.005 {
		t.Errorf("the throws' mean is %.4f", mean)
	}
	for i, n := range bins {
		if want := creatures * throws / 20; math.Abs(float64(n-want)) > 0.04*float64(want) {
			t.Errorf("%d throws in the %d. twentieth, want about %d", n, i+1, want)
		}
	}

	// the first throws of creatures numbered one after another are as even
	low := 0
	for c := range 10000 {
		if w.diceLocked(&NPC{ServerID: EntityID(1 + c)}).Float64() < 0.5 {
			low++
		}
	}
	if low < 4800 || low > 5200 {
		t.Errorf("%d of 10000 creatures' first throws under a half", low)
	}

	a, b := &NPC{ServerID: 5}, &NPC{ServerID: 5}
	for range 10 {
		w.diceLocked(&NPC{ServerID: 6}).next() // another's
		if x, y := w.diceLocked(a).next(), w.diceLocked(b).next(); x != y {
			t.Fatalf("the same creature from the same seed threw %d and %d", x, y)
		}
	}
	lo, hi := 3*time.Second, 3*time.Second+4
	seen := map[time.Duration]bool{}
	for range 200 {
		d := w.diceLocked(a).duration(lo, hi)
		if d < lo || d > hi {
			t.Fatalf("a rest of %v, between %v and %v", d, lo, hi)
		}
		seen[d] = true
	}
	if len(seen) != 5 {
		t.Errorf("%d of the 5 rests between %v and %v", len(seen), lo, hi)
	}
}
