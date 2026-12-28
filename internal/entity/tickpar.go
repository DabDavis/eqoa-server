package entity

import (
	"fmt"
	"os"
	"runtime"
	"runtime/debug"
	"strconv"
	"sync"
	"sync/atomic"

	"github.com/eqoa/server/internal/session"
)

// tickpar.go — the tick's per-player work on more than one core (the owner
// 2026-11-29: Heirloom at 85 players and 67k NPCs on a 2-core box, the CPU a
// third idle, the tick one thread under the world lock: 65 ms on average,
// 15-18% of ticks past the 100 ms budget).
//
// The creatures' wander is split too, each creature's own work apart from
// what has an order (roam.go's roamSplitLocked).
//
// Two passes keep each session's channels, every tick: the view's
// (viewTablesLocked: whose is each slot) and the channels'
// (entityChannelSyncSystem: what each says). Each is split into phases while the
// world lock is held:
//
//   - serial: the sessions taken, and whatever the pass writes that is not one
//     session's own decided there;
//   - parallel: each session's own work (its candidates, its table, its
//     channels' bytes) on a pool of tickWorkers goroutines, one session to a
//     worker at a time, each worker with its own buffers. Nothing in it
//     writes anything but that session's own table and channels (each
//     channel takes its own lock: session.StateUpdateData) or an entity's
//     kept part, which only the worker that claimed it makes.
//
// The passes whose work is one session's alone go through sessionsSplitLocked.
//
// So what each client is sent does not hang on how many workers there are:
// TestTickParallelIsSerial holds one and four equal over this package's scenes,
// the tick rig (tickrig_real_test.go) digests everything sent and the NPCs'
// states over a real database's ticks, and chanViewCheck checks every record.
// Where an order could show (a log line a session, a callback into the server),
// the pass runs on one thread.
//
// tick_workers in the config (Server.TickWorkers) or EQOA_TICK_WORKERS sets
// the pool: 1 the one-thread passes, 0 or unset GOMAXPROCS (at least 2).

// tickWorkersSet is the configured pool (0: GOMAXPROCS, at least 2).
var tickWorkersSet atomic.Int32

func init() {
	if v, err := strconv.Atoi(os.Getenv("EQOA_TICK_WORKERS")); err == nil && v >= 0 {
		tickWorkersSet.Store(int32(v))
		tickWorkersEnv = true
	}
}

// tickWorkersEnv: EQOA_TICK_WORKERS named the pool, over the config's.
var tickWorkersEnv bool

// SetTickWorkers sets the tick's pool (config's tick_workers): 1 runs its
// passes on one thread, 0 on GOMAXPROCS workers (at least 2). The variable
// EQOA_TICK_WORKERS, when set, wins. It takes effect at the next pass.
func SetTickWorkers(n int) {
	if tickWorkersEnv || n < 0 {
		return
	}
	tickWorkersSet.Store(int32(n))
}

// TickWorkers is the pool the tick's passes run on now (1: one thread).
func TickWorkers() int {
	if n := int(tickWorkersSet.Load()); n > 0 {
		return n
	}
	return max(2, runtime.GOMAXPROCS(0))
}

// tickParMin is the fewest sessions a pass splits across workers for: fewer
// are not worth a goroutine (this package's tests set 1, so that their
// scenes run the split passes).
var tickParMin = 4

// tickPool is the tick's workers' buffers, kept from pass to pass.
type tickPool struct {
	scratch []chanScratch                // a worker's channel buffers
	nearby  [][]EntityID                 // a worker's spatial query
	seen    []idTable                    // its view's entities (viewAssignLocked)
	entry   []chanEntry                  // the part it makes
	fresh   [][]*chanKept                // the parts it claimed
	lost    [][]slotLost                 // the slots it found no part for
	objects [][]*session.StateUpdateData // its session's object channels
	laid    []int                        // the channels it laid this pass
}

// grow gives the pool n workers' buffers.
func (p *tickPool) grow(n int) {
	for len(p.scratch) < n {
		p.scratch = append(p.scratch, chanScratch{})
	}
	for len(p.nearby) < n {
		p.nearby, p.seen = append(p.nearby, nil), append(p.seen, idTable{})
	}
	for len(p.entry) < n {
		p.entry = append(p.entry, chanEntry{})
		p.fresh, p.lost, p.objects = append(p.fresh, nil), append(p.lost, nil), append(p.objects, nil)
		p.laid = append(p.laid, 0)
	}
}

// sessionsSplitLocked runs fn once for every session, on the tick's workers
// when there are enough of them: a pass whose work for a session reads the
// world and writes nothing but that session's own (its player's, its view's,
// its channels', its queue's), so that whichever goes first each client is
// sent the same. What a pass writes that is not one session's own it does
// itself, before or after. Must be called with the lock held.
//
// Until 2026-12-27 these passes ran on one thread one after another, 15 ms of
// a 75 ms turn at 550 players with half the machine idle.
func (w *World) sessionsSplitLocked(fn func(s *session.Session)) {
	w.sessionsSplitWorkersLocked(func(_ int, s *session.Session) { fn(s) })
}

// sessionsSplitWorkersLocked is sessionsSplitLocked for a pass that uses a
// worker's own buffers (tickPool): fn is told which worker runs it. Must be
// called with the lock held.
func (w *World) sessionsSplitWorkersLocked(fn func(k int, s *session.Session)) {
	if w.SessionManager == nil {
		return
	}
	each := w.eachSessionLocked()
	workers := tickSplitWorkers(len(each))
	w.par.pool.grow(workers)
	parallelFor(workers, len(each), 4, func(k, i int) { fn(k, each[i]) })
}

// turnsSplitLocked is sessionsSplitLocked for what each player is told every
// every ticks: called every tick, it runs fn for the players whose turn it is
// (viewTurnLocked), on the tick their view is made and after it, so that what
// names creatures by their slots names this tick's. Must be called with the lock
// held.
func (w *World) turnsSplitLocked(every uint64, fn func(s *session.Session, p *Player)) {
	if !viewSpread && w.TickCount%every != 0 {
		return
	}
	w.sessionsSplitLocked(func(s *session.Session) {
		if p := w.sessionPlayerLocked(s); p != nil && w.viewTurnLocked(p, every) {
			fn(s, p)
		}
	})
}

// eachSessionLocked is every session, each once: one may be filed under two
// keys, and must not be on two workers at once. The tick lists them once for all
// its passes (listSessionsLocked); a pass run apart from it, for itself. Must be
// called with the lock held.
func (w *World) eachSessionLocked() []*session.Session {
	p := &w.par
	if p.listed {
		return p.each
	}
	w.unlistSessionsLocked()
	if p.eachSeen == nil {
		p.eachSeen = map[*session.Session]struct{}{}
	}
	w.SessionManager.ForEach(func(s *session.Session) bool {
		if _, seen := p.eachSeen[s]; !seen {
			p.eachSeen[s] = struct{}{}
			p.each = append(p.each, s)
		}
		return true
	})
	clear(p.eachSeen)
	return p.each
}

// listSessionsLocked lists the sessions for the passes from here to
// unlistSessionsLocked, which lets go of them.
func (w *World) listSessionsLocked() {
	if w.SessionManager != nil {
		w.par.listed = false
		w.eachSessionLocked()
		w.par.listed = true
	}
}

func (w *World) unlistSessionsLocked() {
	p := &w.par
	clear(p.each)
	p.each, p.listed = p.each[:0], false
}

// parallelFor runs fn(worker, i) for every i in [0, n) on up to workers
// goroutines (the caller's among them, as worker 0), chunk items a take, and
// returns when all are done. A panic in a worker is the caller's, after
// every worker stops.
func parallelFor(workers, n, chunk int, fn func(worker, i int)) {
	parallelRuns(workers, n, chunk, func(k, lo, hi int) {
		for i := lo; i < hi; i++ {
			fn(k, i)
		}
	})
}

// parallelRuns is parallelFor a take at a time, fn(worker, lo, hi) for the run
// [lo, hi) of chunk items (the last may be shorter): for a pass that reads a run's
// NPCs ahead of its work on them (npctouch.go).
func parallelRuns(workers, n, chunk int, fn func(worker, lo, hi int)) {
	if n <= 0 {
		return
	}
	chunk = max(chunk, 1)
	workers = min(workers, (n+chunk-1)/chunk)
	if workers <= 1 {
		for lo := 0; lo < n; lo += chunk {
			fn(0, lo, min(lo+chunk, n))
		}
		return
	}
	var next atomic.Int64
	var wg sync.WaitGroup
	var failed atomic.Pointer[string]
	run := func(k int) {
		defer func() {
			if r := recover(); r != nil {
				msg := fmt.Sprintf("%v\n%s", r, debug.Stack())
				failed.CompareAndSwap(nil, &msg)
			}
		}()
		for failed.Load() == nil {
			lo := int(next.Add(int64(chunk))) - chunk
			if lo >= n {
				return
			}
			fn(k, lo, min(lo+chunk, n))
		}
	}
	wg.Add(workers - 1)
	for k := 1; k < workers; k++ {
		go func(k int) {
			defer wg.Done()
			run(k)
		}(k)
	}
	run(0)
	wg.Wait()
	if msg := failed.Load(); msg != nil {
		panic("tick worker: " + *msg)
	}
}
