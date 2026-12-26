package entity

import (
	"fmt"
	"sort"
	"testing"
	"time"
)

// A creature keeps its melee round when its enemy changes (jibrish, 2026-12-25: "mobs are also
// 'resetting' quads and abilities on target change"; turnRoundLocked).

// roundsAlone is a rig's brute (Attack4: a round every 6 s, hits at 0, 1, 2 and 3 s) with no crit
// inside the test's time.
func roundsAlone(t *testing.T) *critRig {
	t.Helper()
	return newCritRigWith(t, 40, `'Critical Hit', 7.4, 0, 0, 3000, 0, 0`)
}

// bothHits is the times of the two players' normal hits, in order.
func bothHits(a, b *fightLog) []time.Duration {
	all := append(append([]time.Duration{}, a.hits...), b.hits...)
	sort.Slice(all, func(i, j int) bool { return all[i] < all[j] })
	return all
}

// Two players trading its hate every 0.7 s take between them the hits one would have alone.
func TestTradingACreaturesHateGivesItNoMoreHits(t *testing.T) {
	r := roundsAlone(t)
	p, _ := r.player("Hero", 2001.5, 100)
	q, _ := r.player("Other", 2001.5, 101)
	r.fight(r.brute, p.ServerID)
	lp, lq := &fightLog{}, &fightLog{}
	on, other := p, q
	r.run(0, 18*time.Second, map[*Player]*fightLog{p: lp, q: lq}, func(d time.Duration) {
		if d > 0 && d%(700*time.Millisecond) == 0 {
			on, other = other, on
			r.fight(r.brute, on.ServerID)
		}
	})
	if got, want := fmt.Sprint(bothHits(lp, lq)), ds(0, 1000, 2000, 3000, 6000, 7000, 8000, 9000, 12000, 13000, 14000, 15000); got != want {
		t.Errorf("hits at %s, want %s", got, want)
	}
	if len(lp.hits) == 0 || len(lq.hits) == 0 {
		t.Errorf("hits on one alone: %v and %v", lp.hits, lq.hits)
	}
	if got, want := fmt.Sprint(lp.swings), ds(0, 6000, 12000); got != want {
		t.Errorf("round swings at %s, want %s", got, want)
	}
}

// A new enemy it reaches only after its next round came due (6 s) is met with that round as it is
// reached (8.5 s), its hits a second apart: none owed from the way there.
func TestARoundDueOnTheWayToANewEnemyBeginsAsItIsReached(t *testing.T) {
	r := roundsAlone(t)
	p, _ := r.player("Hero", 2001.5, 100)
	q, _ := r.player("Other", 2001.5, 101)
	r.fight(r.brute, p.ServerID)
	lp, lq := &fightLog{}, &fightLog{}
	r.run(0, 13*time.Second, map[*Player]*fightLog{p: lp, q: lq}, func(d time.Duration) {
		if d == 3500*time.Millisecond {
			r.fight(r.brute, q.ServerID)
		}
		switch {
		case d >= 3500*time.Millisecond && d < 8500*time.Millisecond:
			q.X, q.Z = r.brute.X+12, r.brute.Z // it runs, and does not reach
		case d == 8500*time.Millisecond:
			q.X, q.Z = r.brute.X+1.5, r.brute.Z
		}
	})
	if got, want := fmt.Sprint(lq.hits), ds(8500, 9500, 10500, 11500); got != want {
		t.Errorf("the new enemy hit at %s, want %s", got, want)
	}
	if got, want := fmt.Sprint(lp.hits), ds(0, 1000, 2000, 3000); got != want {
		t.Errorf("the first enemy hit at %s, want %s", got, want)
	}
}

// A kick by chance is rolled once a round, however often its enemy changes in it.
func TestAKickByChanceIsRolledOnceARoundThroughTargetChanges(t *testing.T) {
	r := newCritRigWith(t, 40, `'Kick', 7.4, 0, 100, 0, 0, 0`)
	p, _ := r.player("Hero", 2001.5, 100)
	q, _ := r.player("Other", 2001.5, 101)
	r.fight(r.brute, p.ServerID)
	lp, lq := &fightLog{}, &fightLog{}
	on, other := p, q
	r.run(0, 18*time.Second, map[*Player]*fightLog{p: lp, q: lq}, func(d time.Duration) {
		if d > 0 && d%(700*time.Millisecond) == 0 {
			on, other = other, on
			r.fight(r.brute, on.ServerID)
		}
	})
	if n := len(lp.critHits) + len(lq.critHits); n != 3 {
		t.Errorf("%d kicks in three rounds (%v, %v), want 3", n, lp.critHits, lq.critHits)
	}
}
