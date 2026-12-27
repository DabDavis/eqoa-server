package entity

import (
	"fmt"
	"math/rand"
	"net"
	"slices"
	"sort"
	"testing"

	"github.com/eqoa/server/internal/session"
)

// randomView is n candidates at few distances (ties everywhere), a pin and a
// kept one now and then; every third in runs already in order, or reversed.
func randomView(rnd *rand.Rand, n int) []entityDist {
	in := make([]entityDist, n)
	for i, id := range rnd.Perm(3*n + 1)[:n] {
		in[i] = entityDist{ID: EntityID(id + 1), DistSq: float32(rnd.Intn(1 + n/8)), pin: rnd.Intn(40) == 0, keep: rnd.Intn(30) == 0}
	}
	switch rnd.Intn(6) {
	case 0:
		sort.Slice(in, func(i, j int) bool { return in[i].DistSq < in[j].DistSq })
	case 1:
		sort.Slice(in, func(i, j int) bool { return in[i].DistSq > in[j].DistSq })
	}
	return in
}

// A crowd's view cut to its slots holds what the first of the whole crowd in
// order are (takeNearest against a sort of all of it), whatever the crowd and
// the cut.
func TestTakeNearestIsTheSortsFront(t *testing.T) {
	rnd := rand.New(rand.NewSource(7))
	for round := range 4000 {
		n := rnd.Intn(700)
		in := randomView(rnd, n)
		if round%50 == 0 { // all alike but their ids
			for i := range in {
				in[i].DistSq, in[i].pin, in[i].keep = 3, false, false
			}
		}
		k := rnd.Intn(n + 1)
		want := slices.Clone(in)
		sort.Slice(want, func(i, j int) bool { return viewLess(&want[i], &want[j]) })
		got := slices.Clone(in)
		takeNearest(got, k)
		front, back := got[:k], got[k:]
		sortView(front)
		sortView(back)
		if !slices.Equal(got, want) {
			t.Fatalf("round %d: %d of %d: not the sort's", round, k, n)
		}
	}
}

// refAssign is viewAssignLocked as it was until 2026-12-27: a map of the view, a
// map of the slots in use, and the candidates in order.
func refAssign(vis *VisibilityState, candidates []entityDist, slots int) (gone []int, entered int) {
	visible, used := map[EntityID]bool{}, map[EntityID]int{}
	for _, c := range candidates {
		visible[c.ID] = true
	}
	for i := range slots {
		if id := vis.ChannelEntity[i]; id != 0 && visible[id] {
			used[id] = i
		}
	}
	for i := range slots {
		if id := vis.ChannelEntity[i]; id != 0 {
			if _, kept := used[id]; !kept {
				gone = append(gone, i)
				vis.ChannelEntity[i], vis.ChannelObjectID[i] = 0, 0
			}
		}
	}
	for _, c := range candidates {
		if _, already := used[c.ID]; already {
			continue
		}
		free := slices.Index(vis.ChannelEntity[:slots], 0)
		if free < 0 {
			break
		}
		vis.nextObjectID++
		vis.ChannelEntity[free], vis.ChannelObjectID[free] = c.ID, vis.nextObjectID
		used[c.ID] = free
		entered++
	}
	return gone, entered
}

// A player's slots go from view to view as they always have: each entity on the
// slot it had, the gone ones' freed and marked, the new ones on the first free
// slots nearest first under ids in that order (viewOrderLocked and
// viewAssignLocked against the two maps and the whole sort they replace), for
// crowds under and past the slots, and an entity named twice.
func TestViewSlotsGoAsTheyDid(t *testing.T) {
	w := NewWorld()
	sess := session.NewManager().CreateSession(&net.UDPAddr{IP: net.IPv4(10, 0, 0, 9), Port: 7000}, 1, 1, 1, 2, true)
	p := &Player{ServerID: 9, HP: 1, MaxHP: 1}
	conn := sess.Connection()
	rnd := rand.New(rand.NewSource(11))
	for _, slots := range []int{23, 200} {
		conn.SetEntitySlots(slots + 1)
		vis := &VisibilityState{nextObjectID: 100000}
		vis.fit(conn)
		if len(vis.ChannelEntity) != slots {
			t.Fatalf("%d slots, want %d", len(vis.ChannelEntity), slots)
		}
		ref := &VisibilityState{ChannelEntity: make([]EntityID, slots), ChannelObjectID: make([]uint32, slots), nextObjectID: 100000}
		var seen idTable
		crowd := randomView(rnd, 3*slots)
		most, entries := 0, 0
		for round := range 600 {
			// some walk off, some come, all move a little; from none to three
			// times the slots
			n := rnd.Intn(3*slots + 1)
			if rnd.Intn(3) == 0 {
				n = rnd.Intn(slots + 1)
			}
			rnd.Shuffle(len(crowd), func(i, j int) {
				if rnd.Intn(4) == 0 {
					crowd[i], crowd[j] = crowd[j], crowd[i]
				}
			})
			in := slices.Clone(crowd[:n])
			for i := range in {
				in[i].DistSq = float32(rnd.Intn(60))
				in[i].pin, in[i].keep = false, false
			}
			if n > 0 && rnd.Intn(4) == 0 {
				in = append(in, in[rnd.Intn(n)]) // named twice
			}
			want := slices.Clone(in)
			sortView(want)
			if len(want) > slots {
				want = want[:slots]
			}
			gone, entered := refAssign(ref, want, slots)
			got := w.viewOrderLocked(sess, p, in, slots, nil)
			there := make([]byte, EntityStateSize)
			there[0] = 1
			for i := range slots {
				conn.GetServerObject(i + 1).SetSizedData(there)
			}
			if e := w.viewAssignLocked(sess, conn, vis, got, slots, false, &seen); e != entered {
				t.Fatalf("%d slots, round %d: %d entered, want %d", slots, round, e, entered)
			}
			for i := range slots {
				if marked, want := conn.GetServerObject(i+1).DescribesNoEntity(), slices.Contains(gone, i); marked != want {
					t.Fatalf("%d slots, round %d: slot %d's channel marked removed %v, want %v", slots, round, i, marked, want)
				}
			}
			if !slices.Equal(vis.ChannelEntity, ref.ChannelEntity) || !slices.Equal(vis.ChannelObjectID, ref.ChannelObjectID) {
				t.Fatalf("%d slots, round %d (%d in view): the slots are not what they were:\n%v\n%v", slots, round, n, vis.ChannelEntity, ref.ChannelEntity)
			}
			most, entries = max(most, n), entries+entered
		}
		if most <= slots || entries < 100 {
			t.Errorf("%d slots: at most %d in view, %d entered: the test proves too little", slots, most, entries)
		}
	}
}

// The table finds what it was given last, and nothing of the turn before, its
// turns gone round too.
func TestIDTable(t *testing.T) {
	var tab idTable
	rnd := rand.New(rand.NewSource(3))
	for round := range 3000 {
		if round == 1500 {
			tab.turn = ^uint32(0) - 5
			clear(tab.slots)
		}
		n := rnd.Intn(300)
		tab.empty(n)
		want := map[EntityID]int{}
		for i := range n {
			id := EntityID(rnd.Intn(400) + 1)
			if round%2 == 0 {
				id <<= 20 // ids far apart
			}
			_, there := want[id]
			if tab.put(id, i) == there {
				t.Fatalf("round %d: put %d again: %v", round, id, there)
			}
			if !there {
				want[id] = i
			}
		}
		for i := range 400 {
			id := EntityID(i + 1)
			if round%2 == 0 {
				id <<= 20
			}
			at, ok := tab.find(id)
			if w, there := want[id]; ok != there || at != w {
				t.Fatalf("round %d: %s", round, fmt.Sprint(id, " is ", at, ok, ", want ", w, there))
			}
		}
	}
}
