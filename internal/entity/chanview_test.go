package entity

import (
	"fmt"
	"testing"
	"time"

	"github.com/eqoa/server/internal/session"
)

// chanview_test.go — the view's pass made with the tick's channel cache
// (visibilityPassLocked, chancache.go's "The view's pass") changes no byte.
// chanViewCheck (on in this package's tests) checks each record it makes
// against one made afresh; this scene is the one case the pass itself
// changes a cached part: a player whose target leaves its own view in the
// pass, seen by players whose turn comes before and after its own.

// viewTargetScene is pairs of players: each walker targets a creature it and
// its watcher both see, the watcher standing between the two.
func viewTargetScene(t *testing.T, pairs int) (*mercRig, []*Player, []*session.Session, *NPC) {
	t.Helper()
	r := newMercRig(t)
	far := r.creature("a far creature", 20, -200) // 200 west of the rig's owner
	var walkers []*Player
	var watchers []*session.Session
	for i := 0; i < pairs; i++ {
		ws, wp := r.player(fmt.Sprintf("Watcher%02d", i), i%15, i%10)
		_, bp := r.player(fmt.Sprintf("Walker%02d", i), i%15, i%10)
		r.w.mu.Lock()
		for _, p := range []*Player{wp, bp} {
			r.w.SpatialIndex.Remove(p.ServerID, p.X, p.Z)
		}
		wp.X, wp.Z = r.p.X, r.p.Z+float32(i)
		bp.X, bp.Z = r.p.X+50, r.p.Z+float32(i) // 250 from the creature: in its view
		for _, p := range []*Player{wp, bp} {
			r.w.SpatialIndex.Insert(p.ServerID, p.X, p.Z)
		}
		r.w.mu.Unlock()
		walkers = append(walkers, bp)
		watchers = append(watchers, ws)
	}
	return r, walkers, watchers, far
}

func TestViewPassTargetLeavingItsView(t *testing.T) {
	if !chanViewCheck {
		t.Fatal("chanViewCheck is off: TestMain turns it on")
	}
	r, walkers, watchers, far := viewTargetScene(t, 10)
	w := r.w
	d := 100 * time.Millisecond
	tick := func() {
		w.mu.Lock()
		w.TickCount = VisibilityTickInterval*(w.TickCount/VisibilityTickInterval+1) - 1
		w.mu.Unlock()
		d += 100 * time.Millisecond
		w.Tick(r.at(d))
	}
	tick() // every view's first pass
	w.mu.Lock()
	for _, p := range walkers {
		s := w.sessionOfLocked(p)
		id := w.objectIDSeenByLocked(s, far.ServerID)
		if id == 0 {
			w.mu.Unlock()
			t.Fatalf("%s does not see the creature", p.Name)
		}
		p.TargetObjectID = id
	}
	w.mu.Unlock()
	tick() // the channels say each walker's target, as each watcher numbers it
	seen := func() (n int) {
		w.mu.Lock()
		defer w.mu.Unlock()
		for i, s := range watchers {
			vis := GetOrCreateVisibility(s)
			for k, id := range vis.ChannelEntity {
				if id != walkers[i].ServerID {
					continue
				}
				rec := s.Connection().GetServerObject(k + 1).GetData()
				if got := uint32(rec[59]) | uint32(rec[60])<<8 | uint32(rec[61])<<16 | uint32(rec[62])<<24; got == w.objectIDSeenByLocked(s, far.ServerID) {
					n++
				}
			}
		}
		return n
	}
	if n := seen(); n != len(walkers) {
		t.Fatalf("%d of %d watchers see their walker's target", n, len(walkers))
	}
	// the walkers step east: the creature (350 off) leaves their views in the
	// next view's pass, while their watchers (200 off) keep it and them
	w.mu.Lock()
	for _, p := range walkers {
		w.SpatialIndex.Remove(p.ServerID, p.X, p.Z)
		p.X += 100
		w.SpatialIndex.Insert(p.ServerID, p.X, p.Z)
	}
	w.mu.Unlock()
	tick() // chanViewCheck: every record the pass makes as one made afresh
	w.mu.Lock()
	for _, p := range walkers {
		if w.targetOfLocked(p) != nil {
			w.mu.Unlock()
			t.Fatalf("%s still has a target: the creature did not leave its view", p.Name)
		}
	}
	w.mu.Unlock()
	tick()
	if n := seen(); n != 0 {
		t.Fatalf("%d watchers still see a target the walkers lost", n)
	}
}
