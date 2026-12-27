package entity

import (
	"fmt"

	"github.com/eqoa/server/internal/debuglog"
	"github.com/eqoa/server/internal/session"
)

// tickpar_passes.go — entityChannelSyncSystem and the view's pass split
// across the tick's workers (tickpar.go's doc). What each phase may touch is
// the point of the file; it is written at each.

// tickPar is the split passes' state, kept from pass to pass for its room.
type tickPar struct {
	pool tickPool
	// the channels' pass: its sessions in ForEach's order, and each
	// session's channels' entries in the pass's cache (an index into
	// chanCache.entries, -1 for an empty slot) from at[k] on
	chans []parChanView
	at    []int32
	fresh []int32 // entries the pass made, filled in parallel
	// the view's pass
	views     []parView
	viewCache chanCache                // the pass's own cache when the tick hands it none
	turn      map[*Player]int          // a player's tables' session's turn in the pass (parView index)
	pre, post map[*Player]Entity       // that player's target before and after the pass changed its tables
	deferred  []int                    // views whose order waits for the serial phase
	sessIdx   map[*session.Session]int // a view's index by its session
	// sessionsSplitLocked's sessions, for its pass alone
	each     []*session.Session
	eachSeen map[*session.Session]struct{}
}

// parChanView is one session of the channels' pass.
type parChanView struct {
	sess  *session.Session
	conn  *session.ConnectionData
	vis   *VisibilityState
	first int // its first channel's place in tickPar.at
}

// parView is one session of the view's pass.
type parView struct {
	sess     *session.Session
	player   *Player
	conn     *session.ConnectionData
	vis      *VisibilityState
	slots    int
	cands    []entityDist // its candidates, then its view; kept for their room
	plates   []entityDist
	assist   *Player // its group's main assist when not its own player (fightOfLocked)
	deferred bool    // its order waits for the serial phase (the assist's target)
	first    int     // its first channel's place in tickPar.at
}

// tickSplitWorkers is the pool a pass of n sessions splits across, 1 when it
// runs on one thread.
func tickSplitWorkers(n int) int {
	if n < tickParMin {
		return 1
	}
	return TickWorkers()
}

// entityChannelsSplitLocked is entityChannelSyncSystem's pass over every
// session on the tick's workers, cache reset for it; false (nothing done)
// when it runs on one thread. Must be called with the lock held.
//
//   - serial: the sessions in ForEach's order, each in-world one with a
//     connection (the one-thread pass's), and an entry in the cache for each
//     entity on a channel, made empty; the cache's index of the sessions by
//     player made (the entries of players read it);
//   - parallel: each new entry filled (fillChanEntryLocked: it reads the
//     world, writes its own entry and, of its own NPC, the kept class key and
//     a merc's kept dyes, which no other entry's fill reads);
//   - parallel: each session's channels laid over their entries and put
//     (layChannelLocked into the worker's buffers; SetEntityState on the
//     session's own channels, each under its own lock).
//
// Nothing in the pass changes a session's tables or an entity, so each
// record is the one-thread pass's whenever it is made.
func (w *World) entityChannelsSplitLocked(cache *chanCache) bool {
	if TickWorkers() <= 1 {
		return false
	}
	p := &w.par
	p.chans, p.at, p.fresh = p.chans[:0], p.at[:0], p.fresh[:0]
	w.SessionManager.ForEach(func(sess *session.Session) bool {
		if !sess.CharacterInWorld() {
			return true
		}
		conn := sess.Connection()
		if conn == nil {
			return true
		}
		p.chans = append(p.chans, parChanView{sess: sess, conn: conn, vis: GetOrCreateVisibility(sess)})
		return true
	})
	workers := tickSplitWorkers(len(p.chans))
	if workers <= 1 {
		// the same sessions, one thread: as entityChannelSyncSystem's own loop
		for _, v := range p.chans {
			for i, id := range v.vis.ChannelEntity {
				if id == 0 {
					continue
				}
				if data := w.serializeEntityChannelCached(cache, &w.chanScratch, v.sess, id, v.vis.ChannelObjectID[i]); data != nil {
					SetEntityState(v.conn.GetServerObject(i+1), data)
				}
			}
		}
		return true
	}
	p.pool.grow(workers)
	for k := range p.chans {
		v := &p.chans[k]
		v.first = len(p.at)
		for _, id := range v.vis.ChannelEntity {
			p.at = append(p.at, p.entryIndex(cache, id))
		}
	}
	w.fillFreshLocked(cache, workers)
	parallelFor(workers, len(p.chans), 1, func(k, i int) {
		v := &p.chans[i]
		s := &p.pool.scratch[k]
		for c, id := range v.vis.ChannelEntity {
			if id == 0 {
				continue
			}
			e := &cache.entries[p.at[v.first+c]]
			if data := w.layChannelLocked(e, s, v.sess, v.vis.ChannelObjectID[c]); data != nil {
				SetEntityState(v.conn.GetServerObject(c+1), data)
			}
		}
	})
	return true
}

// entryIndex is id's entry in cache (-1 for no entity), made empty and put
// on p.fresh when the pass has none yet. Serial.
func (p *tickPar) entryIndex(cache *chanCache, id EntityID) int32 {
	if id == 0 {
		return -1
	}
	if i, ok := cache.at[id]; ok {
		return i
	}
	i := int32(len(cache.entries))
	cache.entries = append(cache.entries, chanEntry{})
	cache.ids = append(cache.ids, id)
	cache.at[id] = i
	p.fresh = append(p.fresh, i)
	return i
}

// fillFreshLocked fills the entries p.fresh names, on the workers; the
// cache's session index is made first (fillChanEntryLocked's players read
// it).
func (w *World) fillFreshLocked(cache *chanCache, workers int) {
	p := &w.par
	if len(p.fresh) == 0 {
		return
	}
	cache.makeSessIndex(w)
	parallelFor(workers, len(p.fresh), 16, func(_, i int) {
		j := p.fresh[i]
		w.fillChanEntryLocked(&cache.entries[j], cache.ids[j], cache)
	})
}

// visibilitySplitLocked is the view's pass (visibilityPassLocked) over every
// session on the tick's workers; false (nothing done) when it runs on one
// thread: one worker, too few sessions, the packet log on (its lines a
// session in order), an OnEntityEnter (a callback into the server at each
// new entity), or a client that asked for fewer slots than its tables have
// (vis.fit marks another session's view of it as it goes). Must be called
// with the lock held.
//
// What one session's turn of the one-thread pass reads of another's: a
// player's target, read through its own session's tables (targetOfLocked),
// in the channel's record of that player (byte 59) and, for a view of more
// than its slots, in the fight its group's main assist keeps in it
// (fightOfLocked). Those tables are as they were before the pass until that
// session's turn and as the pass leaves them after it. So:
//
//   - serial: the sessions in ForEach's order with the one-thread pass's
//     filters, every view's tables fitted to its slots (only grown: nothing
//     another reads of them changes), each player's turn (its tables'
//     session's index) and target before the pass;
//   - parallel: each session's candidates, their order and its tables laid
//     (viewCandidatesLocked, viewOrderLocked, viewAssignLocked: each reads
//     the world and its own tables, and writes its own tables and channels),
//     except the order of a view past its slots with a main assist of
//     another session's, which waits;
//   - serial: those views' orders in turn, the assist's target as its
//     tables stood at that turn (before it or after), and their tables;
//   - serial: each player's target after the pass; the cache's entries for
//     every entity on a channel (parallel: those it lacks filled);
//   - parallel: every session's channels laid and put, a player's target as
//     its tables stood at the viewer's turn;
//   - serial, under chanViewCheck: every channel against one made afresh.
func (w *World) visibilitySplitLocked(cache *chanCache) bool {
	if TickWorkers() <= 1 || w.OnEntityEnter != nil || debuglog.Packets() {
		return false
	}
	p := &w.par
	p.views = p.views[:0]
	w.SessionManager.ForEach(func(sess *session.Session) bool {
		if !sess.CharacterInWorld() {
			return true
		}
		player := w.sessionPlayerLocked(sess)
		if player == nil {
			return true
		}
		conn := sess.Connection()
		if conn == nil {
			return true
		}
		if len(p.views) < cap(p.views) {
			p.views = p.views[:len(p.views)+1] // its buffers kept
		} else {
			p.views = append(p.views, parView{})
		}
		v := &p.views[len(p.views)-1]
		v.sess, v.player, v.conn, v.vis = sess, player, conn, GetOrCreateVisibility(sess)
		v.assist, v.deferred = nil, false
		return true
	})
	workers := tickSplitWorkers(len(p.views))
	if workers <= 1 {
		return false
	}
	for i := range p.views {
		v := &p.views[i]
		if v.conn.EntitySlots()-1 < len(v.vis.ChannelEntity) {
			return false // a view to shrink: the one-thread pass (the doc)
		}
	}
	p.pool.grow(workers)
	if cache == nil {
		cache = &p.viewCache
		cache.reset()
	}
	cache.makeSessIndex(w)

	// serial: the tables fitted, the turns, the targets before
	if p.turn == nil {
		p.turn, p.pre, p.post = map[*Player]int{}, map[*Player]Entity{}, map[*Player]Entity{}
		p.sessIdx = map[*session.Session]int{}
	}
	clear(p.turn)
	clear(p.pre)
	clear(p.post)
	clear(p.sessIdx)
	for i := range p.views {
		p.sessIdx[p.views[i].sess] = i
	}
	for i := range p.views {
		v := &p.views[i]
		v.vis.fit(v.conn)
		v.slots = len(v.vis.ChannelEntity)
		if s := cache.sessOf[v.player]; s == v.sess {
			p.turn[v.player] = i
			p.pre[v.player] = w.playerTargetLocked(v.player, s)
		}
	}
	for i := range p.views {
		v := &p.views[i]
		v.assist = w.viewAssistLocked(v.player)
		if v.assist == nil {
			continue
		}
		if s := cache.sessOf[v.assist]; s != nil {
			if j, ok := p.sessIdx[s]; ok && w.viewAssistLocked(p.views[j].player) != nil {
				return false // an assist's own view waiting on another's: the one-thread pass
			}
		}
	}

	// parallel: candidates, order, tables
	parallelFor(workers, len(p.views), 1, func(k, i int) {
		v := &p.views[i]
		p.pool.nearby[k], v.cands, v.plates = w.viewCandidatesLocked(v.player, v.conn, p.pool.nearby[k], v.cands, v.plates)
		if v.assist != nil && len(v.cands) > v.slots {
			v.deferred = true // its fight's assist's target, read at its turn (below)
			return
		}
		v.cands = w.viewOrderLocked(v.sess, v.player, v.cands, v.slots, nil)
		w.viewAssignLocked(v.sess, v.conn, v.vis, v.cands, v.slots, false)
	})

	// serial: the views that waited, in turn
	for i := range p.views {
		v := &p.views[i]
		if !v.deferred {
			continue
		}
		at := func(ma *Player) Entity { return p.targetAtLocked(w, cache, ma, i) }
		v.cands = w.viewOrderLocked(v.sess, v.player, v.cands, v.slots, at)
		w.viewAssignLocked(v.sess, v.conn, v.vis, v.cands, v.slots, false)
	}

	// serial: the targets after; the entries
	for pl := range p.turn {
		p.post[pl] = w.playerTargetLocked(pl, cache.sessOf[pl])
	}
	p.at, p.fresh = p.at[:0], p.fresh[:0]
	for i := range p.views {
		v := &p.views[i]
		v.first = len(p.at)
		for _, id := range v.vis.ChannelEntity {
			p.at = append(p.at, p.entryIndex(cache, id))
		}
	}
	w.fillFreshLocked(cache, workers)

	// parallel: the channels
	parallelFor(workers, len(p.views), 1, func(k, i int) {
		v := &p.views[i]
		s := &p.pool.scratch[k]
		for c, id := range v.vis.ChannelEntity {
			if id == 0 {
				continue
			}
			e := &cache.entries[p.at[v.first+c]]
			if data := w.layChannelTargetLocked(e, p.targetOf(e, i), s, v.sess, v.vis.ChannelObjectID[c]); data != nil {
				SetEntityState(v.conn.GetServerObject(c+1), data)
			}
		}
	})

	// as the one-thread pass leaves the cache: the players whose tables it
	// laid made again at their next viewer
	for pl := range p.turn {
		cache.forget(pl.ServerID)
	}
	if chanViewCheck {
		w.checkSplitViewLocked()
	}
	return true
}

// viewAssistLocked is p's group's main assist when it is another player in
// the world (fightOfLocked's), nil otherwise. Must be called with the lock
// held.
func (w *World) viewAssistLocked(p *Player) *Player {
	if g := w.groups[p.GroupID]; p.GroupID != 0 && g != nil && g.rules.assist != 0 && g.rules.assist != p.ServerID {
		return w.Players[g.rules.assist]
	}
	return nil
}

// targetAtLocked is whom player pl targets as viewer turn's view of the
// one-thread pass would find it: through its tables' session as they stood
// at that turn, before the pass changed them or after (a player whose
// tables no view of the pass lays: as they are).
func (p *tickPar) targetAtLocked(w *World, cache *chanCache, pl *Player, turn int) Entity {
	j, ok := p.turn[pl]
	if !ok {
		return w.playerTargetLocked(pl, cache.sessOf[pl])
	}
	if j <= turn {
		return w.playerTargetLocked(pl, cache.sessOf[pl]) // its tables laid (its view does not wait: the pass's check)
	}
	return p.pre[pl]
}

// targetOf is whom e's entity targets on viewer turn's channels (the split
// pass's): a player's as its tables stood at that turn, any other's e's.
func (p *tickPar) targetOf(e *chanEntry, turn int) Entity {
	if e.kind != chanPlayer {
		return e.target
	}
	j, ok := p.turn[e.p]
	if !ok {
		return e.target
	}
	if j <= turn {
		return p.post[e.p]
	}
	return p.pre[e.p]
}

// checkSplitViewLocked is chanViewCheck's check of the split view's pass:
// every channel it put as one made afresh, a player's target as its tables
// stood at the viewer's turn (targetOf). Serial.
func (w *World) checkSplitViewLocked() {
	p := &w.par
	for i := range p.views {
		v := &p.views[i]
		for c, id := range v.vis.ChannelEntity {
			if id == 0 {
				continue
			}
			var e chanEntry
			w.fillChanEntryLocked(&e, id, nil)
			want := w.layChannelTargetLocked(&e, p.targetOf(&e, i), nil, v.sess, v.vis.ChannelObjectID[c])
			if want == nil {
				continue
			}
			if got := v.conn.GetServerObject(c + 1).GetData(); string(got) != string(want) {
				panic(fmt.Sprintf("the split view's pass: %s's slot %d (entity %d) holds %x, made afresh %x", v.player.Name, c+1, id, got, want))
			}
		}
	}
}
