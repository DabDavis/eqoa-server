package entity

import (
	"testing"

	"github.com/eqoa/server/internal/session"
)

// chanpass_test.go — which channels entityChannelSyncSystem lays: those whose
// record changed and no other (chancache.go's versions), and whose view is made
// on which tick (viewSpread). That what each channel then holds is right is
// chanViewCheck's, on at every pass of every scene of this package, and
// chancache_test.go's.

// quietTick is a tick on which no slot's turn to be laid again comes round
// (layAgainEvery) for the slots a scene uses.
const quietTick = 128*3 + 1

// passes runs the channels' pass with the lock held and returns the channels
// it laid.
func passes(w *World) int {
	w.entityChannelSyncSystem()
	return w.chanCache.laid
}

func TestChannelLaidOnlyWhenItsRecordChanges(t *testing.T) {
	c := newChanScene(t)
	w := c.r.w
	w.mu.Lock()
	defer w.mu.Unlock()
	w.TickCount = quietTick
	all := passes(w)
	still := passes(w) // the records under no version, alone: each is laid at every pass
	plain, never := 0, 0
	for _, s := range c.viewers {
		vis := GetOrCreateVisibility(s)
		for i, id := range vis.ChannelEntity {
			if id == 0 {
				continue
			}
			ch := s.Connection().GetServerObject(i + 1)
			if k := vis.kept[i]; k.e.plain {
				plain++
				if ch.Laid() != k.ver || k.ver == 0 {
					t.Fatalf("entity %d: version %d, its channel's %d", id, k.ver, ch.Laid())
				}
			} else {
				never++
				if ch.Laid() != 0 {
					t.Fatalf("entity %d, whose record is each viewer's own, on a channel under version %d", id, ch.Laid())
				}
			}
		}
	}
	if plain == 0 || never == 0 || still != never {
		t.Fatalf("%d laid at first, %d with nothing changed; %d of a version, %d of none", all, still, plain, never)
	}

	// one creature is hurt: the channels it is on, and no other
	var hurt *NPC
	var on []*session.StateUpdateData
	for _, n := range c.crowd {
		on = on[:0]
		for _, s := range c.viewers {
			vis := GetOrCreateVisibility(s)
			for i, id := range vis.ChannelEntity {
				if id == n.ServerID && vis.kept[i].e.plain {
					on = append(on, s.Connection().GetServerObject(i+1))
				}
			}
		}
		if hurt = n; len(on) > 1 && !n.Dead {
			break
		}
	}
	if len(on) < 2 {
		t.Fatal("no creature of the scene is on two viewers' channels")
	}
	hurt.HP -= hurt.MaxHP / 4
	if got := passes(w); got != still+len(on) {
		t.Fatalf("one creature hurt: %d channels laid, want the %d under no version and its %d", got, still, len(on))
	}

	// something else writes one of them: it alone is laid again, as it was
	was := on[0].GetData()
	on[0].PutData(make([]byte, len(was)))
	if on[0].Laid() != 0 {
		t.Fatal("a channel written by another kept its version")
	}
	if got := passes(w); got != still+1 {
		t.Fatalf("one channel written over: %d laid, want %d", got, still+1)
	}
	if string(on[0].GetData()) != string(was) {
		t.Fatal("the channel written over is not its record again")
	}
	on[0].MarkRemoved()
	if got := passes(w); got != still+1 || string(on[0].GetData()) != string(was) {
		t.Fatalf("a channel marked removed: %d laid, want %d", got, still+1)
	}

	// a viewer's client asks for another look: every channel of its own
	s := c.viewers[0]
	mine, own := 0, 0
	for i, id := range GetOrCreateVisibility(s).ChannelEntity {
		if id != 0 {
			mine++
			if !GetOrCreateVisibility(s).kept[i].e.plain {
				own++
			}
		}
	}
	s.SetDecorLights(s.DecorLightsLayout() + 1)
	if got := passes(w); got != still-own+mine {
		t.Fatalf("one viewer's look changed: %d laid, want %d (%d of its own)", got, still-own+mine, mine)
	}
	if got := passes(w); got != still {
		t.Fatalf("nothing more changed: %d laid, want %d", got, still)
	}

	// a slot's turn to be laid again, whatever it holds
	w.TickCount = 128 * 4 // slot index 0's
	want := still
	for _, s := range c.viewers {
		if vis := GetOrCreateVisibility(s); vis.ChannelEntity[0] != 0 && vis.kept[0].e.plain {
			want++
		}
	}
	if got := passes(w); got != want || want == still {
		t.Fatalf("the turn of every view's first slot: %d laid, want %d (more than %d)", got, want, still)
	}
}

// A part on nobody's channels is let go, and a view that still points at it
// (its session was not in the world meanwhile) finds the new one.
func TestChannelPartsSwept(t *testing.T) {
	c := newChanScene(t)
	w := c.r.w
	w.mu.Lock()
	defer w.mu.Unlock()
	w.TickCount = quietTick
	passes(w)
	s := c.viewers[0]
	vis := GetOrCreateVisibility(s)
	slot := -1
	for i, id := range vis.ChannelEntity {
		if n := w.NPCs[id]; n != nil && vis.kept[i].e.plain {
			slot = i
			break
		}
	}
	if slot < 0 {
		t.Fatal("the first viewer sees no creature")
	}
	id, old := vis.ChannelEntity[slot], vis.kept[slot]
	w.chanCache.keptOf(999999) // of nobody's
	w.chanCache.pass += chanSweepEvery
	w.chanCache.sweep()
	if len(w.chanCache.at) != 0 || !old.gone {
		t.Fatalf("%d parts kept past their time (gone %v)", len(w.chanCache.at), old.gone)
	}
	passes(w)
	if now := vis.kept[slot]; now == old || now != w.chanCache.at[id] || now.ver <= old.ver {
		t.Fatalf("the slot's part is the one let go, or none of the cache's (version %d, was %d)", now.ver, old.ver)
	}
	if len(w.chanCache.at) == 0 || w.chanCache.at[999999] != nil {
		t.Fatal("the cache holds a part no slot has")
	}
}

// With viewSpread each view is made on its player's own tick in five, about a
// fifth of them a tick, a new one's at once; what each is told by its slots
// comes with it.
func TestViewSpreadGivesEachViewItsTurn(t *testing.T) {
	c := newChanScene(t)
	w := c.r.w
	viewSpread = true
	defer func() { viewSpread = false }()
	made := func() (on []*Player) { // the players whose view the tick makes
		w.mu.Lock()
		for _, s := range c.viewers {
			GetOrCreateVisibility(s).nextObjectID = 100000 // no slot is named under it
			for i := range GetOrCreateVisibility(s).ChannelEntity {
				GetOrCreateVisibility(s).ChannelEntity[i] = 0 // every slot free, to be given again
			}
		}
		w.mu.Unlock()
		c.d += 100e6
		w.Tick(c.r.at(c.d))
		w.mu.Lock()
		defer w.mu.Unlock()
		for _, s := range c.viewers {
			if GetOrCreateVisibility(s).nextObjectID != 100000 {
				on = append(on, w.sessionPlayerLocked(s))
			}
		}
		return on
	}
	turns := map[*Player][]int{}
	for tick := 0; tick < 10; tick++ {
		on := made()
		if len(on) == len(c.viewers) {
			t.Fatalf("tick %d: every view at once", tick)
		}
		for _, p := range on {
			turns[p] = append(turns[p], tick)
		}
	}
	for _, s := range c.viewers {
		p := w.sessionPlayerLocked(s)
		if at := turns[p]; len(at) != 2 || at[1]-at[0] != int(VisibilityTickInterval) {
			t.Fatalf("%s's view was made on ticks %v of ten; want two, five apart", p.Name, at)
		}
	}
	// one new in the world has its view at the next tick, whatever its turn
	for i := 0; i < int(VisibilityTickInterval); i++ {
		s, p := c.r.player("Newcomer", 1, 1)
		w.mu.Lock()
		w.SpatialIndex.Remove(p.ServerID, p.X, p.Z)
		p.X, p.Z = c.r.p.X, c.r.p.Z
		w.SpatialIndex.Insert(p.ServerID, p.X, p.Z)
		w.mu.Unlock()
		c.d += 100e6
		w.Tick(c.r.at(c.d))
		w.mu.Lock()
		n := 0
		for k, id := range GetOrCreateVisibility(s).ChannelEntity {
			if id != 0 && s.Connection().GetServerObject(k+1).IsActive() {
				n++
			}
		}
		w.mu.Unlock()
		if n == 0 {
			t.Fatalf("a player new in the world waits for its view (tick %d)", w.TickCount)
		}
	}
}
