package entity

import (
	"bytes"
	"fmt"
	"testing"
	"time"

	"github.com/eqoa/server/internal/session"
)

// tickpar_test.go — the split passes (tickpar.go, tickpar_passes.go) put
// the one-thread passes' bytes: each step of a changing scene runs the
// channels' pass and the view's both ways from the same tables and the same
// channels, and holds every session's tables and every channel equal. The
// scene has what one session's turn reads of another's: players targeting
// what their own tables number, walking out of their targets' views, groups
// whose main assist is another session's player in views past their slots;
// and what makes the pass run on one thread (a client asking for fewer
// slots, two assists waiting on each other's views).

// splitSnap is a session's tables.
type splitSnap struct {
	ent  []EntityID
	obj  []uint32
	next uint32
}

// splitBoth runs the passes (the view's with the channels' cache when
// cached, else alone) on one thread and then on four workers from the same
// state, and fails on a byte apart. It returns the channels compared.
func splitBoth(t *testing.T, w *World, sessions []*session.Session, cached bool, when string) int {
	t.Helper()
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.TickCount%VisibilityTickInterval != 0 {
		w.TickCount = VisibilityTickInterval * (w.TickCount/VisibilityTickInterval + 1)
	}
	snaps := make([]splitSnap, len(sessions))
	for i, s := range sessions {
		vis := GetOrCreateVisibility(s)
		snaps[i] = splitSnap{append([]EntityID(nil), vis.ChannelEntity...), append([]uint32(nil), vis.ChannelObjectID...), vis.nextObjectID}
	}
	run := func(workers int32) (out [][]byte) {
		for i, s := range sessions {
			vis := GetOrCreateVisibility(s)
			vis.ChannelEntity = append(vis.ChannelEntity[:0:0], snaps[i].ent...)
			vis.ChannelObjectID = append(vis.ChannelObjectID[:0:0], snaps[i].obj...)
			vis.nextObjectID = snaps[i].next
			for k, ch := range s.Connection().GetServerObjects() {
				// every channel the same marked bytes before each run: one a
				// run leaves alone shows
				ch.PutData(bytes.Repeat([]byte{byte(0xE0 + k%16)}, ch.Len()))
			}
		}
		old := tickWorkersSet.Load()
		tickWorkersSet.Store(workers)
		if cached {
			w.entityChannelSyncSystem()
			w.visibilityPassLocked(&w.chanCache)
		} else {
			w.visibilityPassLocked(nil)
		}
		tickWorkersSet.Store(old)
		for _, s := range sessions {
			vis := GetOrCreateVisibility(s)
			out = append(out, []byte(fmt.Sprintf("%v %v %d", vis.ChannelEntity, vis.ChannelObjectID, vis.nextObjectID)))
			for _, ch := range s.Connection().GetServerObjects() {
				out = append(out, ch.GetData())
			}
		}
		return out
	}
	one := run(1)
	split := run(4)
	if len(one) != len(split) {
		t.Fatalf("%s: %d records one thread, %d split", when, len(one), len(split))
	}
	for i := range one {
		if !bytes.Equal(one[i], split[i]) {
			t.Fatalf("%s: record %d apart\none thread %x\nsplit      %x", when, i, one[i], split[i])
		}
	}
	return len(one)
}

func TestTickParallelIsSerial(t *testing.T) {
	if tickParMin > 1 {
		t.Fatal("tickParMin is past 1: TestMain sets it")
	}
	c := newChanScene(t)
	w := c.r.w
	// the walkers and their watchers of chanview_test.go's scene, beside the
	// crowd: each walker's target leaves its own view in a pass
	pairs := 6
	var walkers []*Player
	for i := 0; i < pairs; i++ {
		ws, wp := c.r.player(fmt.Sprintf("Watcher%02d", i), i%15, i%10)
		bs, bp := c.r.player(fmt.Sprintf("Walker%02d", i), i%15, i%10)
		w.mu.Lock()
		for _, p := range []*Player{wp, bp} {
			w.SpatialIndex.Remove(p.ServerID, p.X, p.Z)
		}
		wp.X, wp.Z = c.r.p.X, c.r.p.Z+float32(i)
		bp.X, bp.Z = c.r.p.X+50, c.r.p.Z+float32(i)
		for _, p := range []*Player{wp, bp} {
			w.SpatialIndex.Insert(p.ServerID, p.X, p.Z)
		}
		w.mu.Unlock()
		walkers = append(walkers, bp)
		c.viewers = append(c.viewers, ws, bs)
	}
	far := c.r.creature("a far creature", 20, -200)
	players := func() (ps []*Player) {
		w.mu.Lock()
		defer w.mu.Unlock()
		for _, s := range c.viewers {
			ps = append(ps, w.sessionPlayerLocked(s))
		}
		return ps
	}()
	// groups whose main assist is another member (fightOfLocked): viewers
	// 1-4 assisting 2, 5-8 assisting a walker; the views are past their
	// slots (24 creatures, the players, a pet, a merc, two plates)
	w.mu.Lock()
	group := func(id uint32, assist *Player, members ...*Player) {
		g := &Group{ID: id, rules: raidRules{assist: assist.ServerID}, lastRoster: map[EntityID]string{}}
		for _, p := range members {
			g.Members = append(g.Members, p.ServerID)
			p.GroupID = id
		}
		w.groups[id] = g
	}
	group(71, players[2], players[1], players[2], players[3], players[4])
	group(72, walkers[0], players[5], players[6], players[7], players[8], walkers[0])
	for _, s := range c.viewers[9:12] {
		s.Connection().SetEntitySlots(12) // fewer slots, before their first split pass
	}
	w.mu.Unlock()

	total := 0
	for step := 0; step < 24; step++ {
		c.change(step)
		w.mu.Lock()
		switch step {
		case 4:
			for _, p := range walkers {
				if s := w.sessionOfLocked(p); s != nil {
					if id := w.objectIDSeenByLocked(s, far.ServerID); id != 0 {
						p.TargetObjectID = id // a creature its watcher sees too
					}
				}
			}
		case 8:
			for _, p := range walkers { // out of the creature's view, the watchers keeping it
				w.SpatialIndex.Remove(p.ServerID, p.X, p.Z)
				p.X += 100
				w.SpatialIndex.Insert(p.ServerID, p.X, p.Z)
			}
		case 12:
			c.viewers[10].Connection().SetEntitySlots(8) // a client asking for fewer: one thread
		case 16:
			// two assists waiting on each other's views: one thread
			group(73, players[1], players[9], players[10])
			w.groups[71].rules.assist = players[9].ServerID
		case 20:
			delete(w.groups, 73)
			w.groups[71].rules.assist = players[2].ServerID
		}
		w.mu.Unlock()
		total += splitBoth(t, w, c.viewers, true, fmt.Sprintf("step %d (cached)", step))
		total += splitBoth(t, w, c.viewers, false, fmt.Sprintf("step %d (alone)", step))
		c.tick() // the world on, the split passes' own (chanViewCheck)
	}
	w.mu.Lock()
	targets := 0
	for _, p := range players {
		if w.targetOfLocked(p) != nil {
			targets++
		}
	}
	w.mu.Unlock()
	if targets == 0 {
		t.Fatal("no player targets anything: the scene tests little")
	}
	t.Logf("%d records compared over 24 steps; %d players with a target", total, targets)
}

// The pool runs every item once, and a worker's panic is the caller's.
func TestParallelForRunsEachOnce(t *testing.T) {
	for _, n := range []int{0, 1, 5, 64, 1001} {
		seen := make([]int32, n)
		parallelFor(4, n, 7, func(_, i int) { seen[i]++ })
		for i, k := range seen {
			if k != 1 {
				t.Fatalf("n %d: item %d run %d times", n, i, k)
			}
		}
	}
	defer func() {
		if r := recover(); r == nil {
			t.Fatal("a worker's panic was lost")
		}
	}()
	parallelFor(4, 100, 1, func(_, i int) {
		if i == 57 {
			panic("item 57")
		}
	})
}

// The turns themselves: chanview_test.go's walkers, whose target leaves
// their own views in a pass, seen by watchers whose turn comes before and
// after theirs; each watcher in a group whose main assist is its walker,
// in a view past its slots, so that the fight it keeps is the
// assist's target as the walker's tables stood at the watcher's turn.
func TestTickParallelTargetsAtTheirTurn(t *testing.T) {
	r, walkers, watchers, far := viewTargetScene(t, 14) // 28 players and the creature: past a PS2's 23 slots
	w := r.w
	var all []*session.Session
	w.mu.Lock()
	if w.groups == nil {
		w.groups = map[uint32]*Group{}
	}
	all = append(all, r.sess)
	for i, s := range watchers {
		all = append(all, s, w.sessionOfLocked(walkers[i]))
		wp := w.sessionPlayerLocked(s)
		g := &Group{ID: uint32(80 + i), Members: []EntityID{wp.ServerID, walkers[i].ServerID},
			rules: raidRules{assist: walkers[i].ServerID}, lastRoster: map[EntityID]string{}}
		wp.GroupID, walkers[i].GroupID = g.ID, g.ID
		w.groups[g.ID] = g
		w.sessionOfLocked(walkers[i]).Connection().SetEntitySlots(64) // a vanilla client's: the creature in its view
	}
	w.mu.Unlock()
	d := 100 * time.Millisecond
	tick := func() {
		w.mu.Lock()
		w.TickCount = VisibilityTickInterval*(w.TickCount/VisibilityTickInterval+1) - 1
		w.mu.Unlock()
		d += 100 * time.Millisecond
		w.Tick(r.at(d))
	}
	tick()
	n := splitBoth(t, w, all, true, "the first views")
	tick()
	w.mu.Lock()
	for _, p := range walkers {
		if id := w.objectIDSeenByLocked(w.sessionOfLocked(p), far.ServerID); id != 0 {
			p.TargetObjectID = id
		} else {
			w.mu.Unlock()
			t.Fatalf("%s does not see the creature", p.Name)
		}
	}
	w.mu.Unlock()
	n += splitBoth(t, w, all, true, "the walkers' targets")
	n += splitBoth(t, w, all, false, "the walkers' targets (alone)")
	tick()
	w.mu.Lock()
	for _, p := range walkers {
		w.SpatialIndex.Remove(p.ServerID, p.X, p.Z)
		p.X += 100
		w.SpatialIndex.Insert(p.ServerID, p.X, p.Z)
	}
	w.mu.Unlock()
	n += splitBoth(t, w, all, true, "the target leaving the walkers' views")
	n += splitBoth(t, w, all, false, "the target leaving the walkers' views (alone)")
	tick()
	tick()
	t.Logf("%d records compared", n)
}

// TestTickRigSplitIsSerial is splitBoth on the tick rig's world (a real
// database, tickrig_real_test.go) at every view's tick: the split passes
// against the one-thread ones from the same state, at a server's scale.
func TestTickRigSplitIsSerial(t *testing.T) {
	r := newTickRig(t, rigEnv("EQOA_RIG_PLAYERS", 36), int64(rigEnv("EQOA_RIG_SEED", 1)))
	var sessions []*session.Session
	for _, rp := range r.players {
		sessions = append(sessions, rp.sess)
	}
	ticks, n := rigEnv("EQOA_RIG_TICKS", 600), 0
	for i := 0; i < ticks; i++ {
		r.step()
		if r.w.TickCount%VisibilityTickInterval == 0 {
			n += splitBoth(t, r.w, sessions, true, fmt.Sprintf("tick %d", r.tick))
		}
	}
	t.Logf("%d records compared", n)
}
