package entity

import (
	"fmt"
	"log"

	"github.com/eqoa/server/internal/debuglog"
	"github.com/eqoa/server/internal/session"
)

// tickpar_passes.go — the two passes that keep each session's channels, split
// across the tick's workers (tickpar.go's doc): which entity is on which slot
// (viewTablesLocked), and what each slot's channel says of it
// (entityChannelSyncSystem). What each phase may touch is the point of the file;
// it is written at each.
//
// Until 2026-12-27 the tables of every session were made on every fifth tick,
// and all their channels laid over again after them, though the channels' pass
// had just laid them: 60 ms of one tick in five at 650 players. Now the tables
// are made first, a fifth of the sessions' each tick (viewTurnLocked), and the
// channels laid once, those that changed (chancache.go).

// tickPar is the split passes' state, kept from pass to pass for its room.
type tickPar struct {
	pool tickPool
	// the channels' pass: its sessions, and the parts it has to make anew
	chans []parChanView
	fresh []*chanKept
	// the view's
	views []parView
	// the sessions, each once (eachSessionLocked): the tick's own while listed
	each     []*session.Session
	eachSeen map[*session.Session]struct{}
	listed   bool
}

// parChanView is one session of the channels' pass.
type parChanView struct {
	sess *session.Session
	conn *session.ConnectionData
	vis  *VisibilityState
	look session.ChannelLook
	anew bool // every record again: its client's look changed
	went bool // its table did: every record that names a target again
}

// parView is one session of the view's pass.
type parView struct {
	sess   *session.Session
	player *Player
	conn   *session.ConnectionData
	vis    *VisibilityState
	cands  []entityDist // its candidates, then its view; kept for their room
	plates []entityDist
	aim    Entity // whom its group's main assist targets (fightOfLocked)
}

// slotLost is a slot of a view of the channels' pass with no kept part yet.
type slotLost struct{ view, slot int }

// tickSplitWorkers is the pool a pass of n sessions splits across, 1 when it
// runs on one thread.
func tickSplitWorkers(n int) int {
	if n < tickParMin {
		return 1
	}
	return TickWorkers()
}

// viewSpread has each session's view made on a tick of its own in every
// VisibilityTickInterval, a fifth of them a tick, and with it whatever is worked
// out from the view (viewTurnLocked). Off (this package's tests: main_test.go),
// all are on every fifth tick, as they were until 2026-12-27.
var viewSpread = true

// viewTurnLocked reports p's turn at what goes round every every ticks (a
// multiple of VisibilityTickInterval, so that it falls on a tick p's view is
// made on: what names creatures by their slots then names this tick's). Must be
// called with the lock held.
func (w *World) viewTurnLocked(p *Player, every uint64) bool {
	if !viewSpread {
		return w.TickCount%every == 0
	}
	return (w.TickCount+uint64(p.ServerID))%every == 0
}

// viewTablesLocked makes the tables of the sessions whose turn it is: the
// nearest entities each may see on its slots. Must be called with the lock held.
//
//   - serial: those sessions, each table fitted to its client's slots, and whom
//     each one's group's main assist targets, which is read through another
//     session's table, as those tables were before the pass;
//   - parallel: each session's candidates, their order and its table
//     (viewCandidatesLocked, viewOrderLocked, viewAssignLocked: each reads the
//     world and its own table, and writes its own table and channels).
//
// So nothing one session does here shows in another's, whatever their order.
func (w *World) viewTablesLocked(turn func(*Player, *VisibilityState) bool) {
	if w.SessionManager == nil {
		return
	}
	p := &w.par
	p.views = p.views[:0]
	for _, sess := range w.eachSessionLocked() {
		if !sess.CharacterInWorld() {
			continue
		}
		player := w.sessionPlayerLocked(sess)
		if player == nil {
			continue
		}
		conn := sess.Connection()
		if conn == nil {
			continue
		}
		vis := GetOrCreateVisibility(sess)
		if !turn(player, vis) {
			continue
		}
		if len(p.views) < cap(p.views) {
			p.views = p.views[:len(p.views)+1] // its buffers kept
		} else {
			p.views = append(p.views, parView{})
		}
		v := &p.views[len(p.views)-1]
		v.sess, v.player, v.conn, v.vis, v.aim = sess, player, conn, vis, nil
		if ma := w.viewAssistLocked(player); ma != nil {
			v.aim = w.targetOfLocked(ma)
		}
		vis.fit(conn)
		vis.made = true
	}
	workers := tickSplitWorkers(len(p.views))
	logs := debuglog.Packets()
	if w.OnEntityEnter != nil || logs {
		workers = 1 // a callback into the server at each new entity; its lines in order
	}
	p.pool.grow(workers)
	parallelFor(workers, len(p.views), 1, func(k, i int) {
		v := &p.views[i]
		slots := len(v.vis.ChannelEntity)
		p.pool.nearby[k], v.cands, v.plates = w.viewCandidatesLocked(v.sess, v.player, v.conn, p.pool.nearby[k], v.cands, v.plates)
		v.cands = w.viewOrderLocked(v.sess, v.player, v.cands, slots, func(*Player) Entity { return v.aim })
		seen := len(v.cands)
		entered := w.viewAssignLocked(v.sess, v.conn, v.vis, v.cands, slots, logs, &p.pool.seen[k])
		if logs {
			var on []int
			for c, id := range v.vis.ChannelEntity {
				if id != 0 {
					on = append(on, int(session.EntityChannel(c+1)))
				}
			}
			log.Printf("CHANNEL_MAP: SUMMARY candidates=%d occupied=%d/%d new=%d channels=%v", seen, len(on), slots, entered, on)
		}
	})
	for i := range p.views {
		v := &p.views[i]
		v.sess, v.player, v.conn, v.vis, v.aim = nil, nil, nil, nil, nil // none held past the pass
	}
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

// entityChannelSyncSystem keeps every occupied channel of every session at what
// its entity is now: stateSyncSystem's for the NPCs and the other players (channel
// 0 is the player's own). Without it a channel would say what the entity was when
// it came into view, its place, health and animation never again. Must be called
// with the lock held.
//
//   - parallel, by session: each slot's entity's kept part, found by the slot's
//     own pointer, and each part claimed by the first session to use it; a slot
//     new to its entity waits for the next phase;
//   - serial: those slots' parts, found by the map or made;
//   - parallel, by entity: each claimed part made anew, under a new version when
//     it is not what it was (renewLocked: it reads the world, and writes the part
//     and, of its own NPC, the kept class key and a merc's kept dyes, which no
//     other part's making reads);
//   - parallel, by session: each channel that does not hold its entity's version
//     laid (layKeptLocked in the worker's buffers; the session's own channels,
//     each under its own lock).
//
// Nothing in the pass changes a session's table or an entity, so each record is
// the one a pass on one thread makes, whenever it is made.
func (w *World) entityChannelSyncSystem() {
	if w.SessionManager == nil {
		return
	}
	p, c := &w.par, &w.chanCache
	p.chans, p.fresh = p.chans[:0], p.fresh[:0]
	for _, sess := range w.eachSessionLocked() {
		if !sess.CharacterInWorld() {
			continue
		}
		if conn := sess.Connection(); conn != nil {
			p.chans = append(p.chans, parChanView{sess: sess, conn: conn, vis: GetOrCreateVisibility(sess)})
		}
	}
	c.pass++
	c.tables.look(w)
	workers := tickSplitWorkers(len(p.chans))
	p.pool.grow(workers)

	parallelFor(workers, len(p.chans), 1, func(k, i int) { p.chans[i].slots(c, &p.pool, k, i) })
	for k := range p.pool.lost {
		for _, l := range p.pool.lost[k] {
			vis := p.chans[l.view].vis
			kept := c.keptOf(vis.ChannelEntity[l.slot])
			vis.kept[l.slot] = kept
			if kept.claim(c.pass) {
				p.fresh = append(p.fresh, kept)
			}
		}
		p.fresh = append(p.fresh, p.pool.fresh[k]...)
		p.pool.lost[k], p.pool.fresh[k] = p.pool.lost[k][:0], p.pool.fresh[k][:0]
	}
	parallelRuns(workers, len(p.fresh), renewRun, func(k, lo, hi int) { w.renewRunLocked(p.fresh[lo:hi], &p.pool.entry[k]) })
	parallelFor(workers, len(p.chans), 1, func(k, i int) { w.laySlotsLocked(&p.chans[i], &p.pool, k) })
	c.laid = 0
	for k, n := range p.pool.laid {
		c.laid, p.pool.laid[k] = c.laid+n, 0
	}

	if chanViewCheck {
		w.checkChannelsLocked()
	}
	if c.pass%chanSweepEvery == 0 {
		c.sweep()
	}
	clear(p.chans) // no session held past the pass
}

// slots is the channels' pass's first phase for v, view i of the pass, on worker
// k: what of its table and its client's look is new since the last pass, and the
// kept part of each slot's entity.
func (v *parChanView) slots(c *chanCache, pool *tickPool, k, i int) {
	vis := v.vis
	vis.roomForKept()
	v.look = v.sess.ChannelLook()
	v.anew = v.look != vis.laidLook
	vis.laidLook = v.look
	sum := uint64(0) // each slot's part's first line, asked for ahead (npctouch.go)
	for _, kept := range vis.kept {
		if kept != nil {
			sum += uint64(kept.id)
		}
	}
	touched(sum)
	for s, id := range vis.ChannelEntity {
		if vis.laidEntity[s] != id || vis.laidObject[s] != vis.ChannelObjectID[s] {
			vis.laidEntity[s], vis.laidObject[s] = id, vis.ChannelObjectID[s]
			vis.due[s], v.went = true, true
		}
		if id == 0 {
			vis.kept[s] = nil
			continue
		}
		kept := vis.kept[s]
		if kept == nil || kept.id != id || kept.gone {
			pool.lost[k] = append(pool.lost[k], slotLost{i, s})
			continue
		}
		if kept.claim(c.pass) {
			pool.fresh[k] = append(pool.fresh[k], kept)
		}
	}
}

// layAgainEvery is how seldom a record is laid whatever its channel holds.
const layAgainEvery = 128

// laySlotsLocked is the channels' pass's last phase for v, on worker k: every
// channel that does not hold what its entity is now, to this viewer.
func (w *World) laySlotsLocked(v *parChanView, pool *tickPool, k int) {
	vis, scratch, laid := v.vis, &pool.scratch[k], 0
	pool.objects[k] = v.conn.ObjectChannels(pool.objects[k][:0])
	objects := pool.objects[k]
	sum := uint64(0) // what each slot is judged by, asked for ahead (npctouch.go)
	for _, kept := range vis.kept {
		if kept != nil {
			sum += kept.ver
		}
	}
	for _, ch := range objects {
		if ch != nil {
			sum += ch.Laid()
		}
	}
	touched(sum)
	for s, id := range vis.ChannelEntity {
		if id == 0 || s+1 >= len(objects) || objects[s+1] == nil {
			continue
		}
		kept, ch := vis.kept[s], objects[s+1]
		if kept.plain && !v.anew && !vis.due[s] && !(v.went && kept.aims) && ch.Laid() == kept.ver &&
			(w.TickCount+uint64(s))%layAgainEvery != 0 {
			continue
		}
		data := w.layKeptLocked(kept, scratch, v.sess, v.look, vis.ChannelObjectID[s])
		if data == nil {
			continue
		}
		vis.due[s] = false
		laid++
		if kept.plain {
			ch.PutLaid(data, kept.ver)
		} else {
			ch.PutData(data) // under no version: the next pass lays it whatever it holds
		}
	}
	pool.laid[k] += laid
}

// checkChannelsLocked is chanViewCheck's: every channel as the pass left it
// against its record made afresh.
func (w *World) checkChannelsLocked() {
	for i := range w.par.chans {
		v := &w.par.chans[i]
		for s, id := range v.vis.ChannelEntity {
			if id == 0 {
				continue
			}
			want := w.serializeEntityForChannelIn(nil, v.sess, id, v.vis.ChannelObjectID[s])
			ch := v.conn.GetServerObject(s + 1)
			if want == nil || ch == nil {
				continue
			}
			if got := ch.GetData(); string(got) != string(want) {
				panic(fmt.Sprintf("the channels' pass: slot %d (entity %d, version %d, plain %v) holds %x, made afresh %x",
					s+1, id, v.vis.kept[s].ver, v.vis.kept[s].e.plain, got, want))
			}
		}
	}
}
