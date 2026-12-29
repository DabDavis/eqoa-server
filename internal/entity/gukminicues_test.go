package entity

import (
	"slices"
	"testing"
)

func TestGukMiniCueVisibility(t *testing.T) {
	r := fightMini(t, ambassadorRow, 4)
	a, b := r.offer(t, 7500)
	r.at(2, gukSpot{1000, 60, 1000})
	r.put(3, 6, 0)
	r.w.SetGround(sightGround{wallAt(1004)})
	for i, p := range r.ps {
		sess := r.ss[i]
		_, all, _ := r.w.viewCandidatesLocked(sess, p, sess.Connection(), nil, nil, nil)
		for _, id := range []EntityID{a, b} {
			visible := func(e entityDist) bool { return e.ID == id }
			if slices.ContainsFunc(all, visible) != (i < 2) {
				t.Fatalf("seal visibility for %s", p.Name)
			}
			if i < 2 {
				// Compete with the packed fixture's thirty other actors.
				ordered := r.w.viewOrderLocked(sess, p, all, 4, nil)
				if !slices.ContainsFunc(ordered, visible) {
					t.Fatal("crowded room hid seal")
				}
			}
		}
	}
}
