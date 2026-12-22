package entity

import (
	"fmt"
	"os"
	"runtime"
	"runtime/debug"
	"strconv"
	"sync"
	"sync/atomic"
)

// tickpar.go — the tick's per-player work on more than one core (the owner
// 2026-11-29: Heirloom at 85 players and 67k NPCs on a 2-core box, the CPU a
// third idle, the tick one thread under the world lock: 65 ms on average,
// 15-18% of ticks past the 100 ms budget).
//
// The creatures' wander is split too, each creature's own work apart from
// what has an order (roam.go's roamSplitLocked).
//
// Two passes build each session's channels: entityChannelSyncSystem every
// tick and the view's pass (visibilityPassLocked) every fifth. Each is split
// into phases while the world lock is held:
//
//   - serial: the sessions taken in the order session.Manager.ForEach gives
//     them (the order the one-thread pass visits them in), and whatever the
//     pass writes that is not one session's own decided there;
//   - parallel: each session's own work (its candidates, its tables, its
//     channels' bytes) on a pool of tickWorkers goroutines, one session to a
//     worker at a time, each worker with its own buffers. Nothing in it
//     writes anything but that session's own tables and channels (each
//     channel takes its own lock: session.StateUpdateData) or an entity's
//     entry of the pass's cache that only that worker fills;
//   - serial again for what must be in the old order.
//
// The bytes are the one-thread pass's, byte for byte: the tick rig
// (tickrig_real_test.go) digests everything sent and the NPCs' states over
// 1000 ticks of a real database at several places, both ways;
// TestTickParallelIsSerial holds both ways equal over this package's scenes,
// and chanViewCheck checks every record. Where an order could show (a log
// line a session, a callback into the server, a client asking for fewer
// slots, which marks another session's view of it), the pass runs on one
// thread as before.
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
	scratch []chanScratch // a worker's channel buffers
	nearby  [][]EntityID  // a worker's spatial query
}

// grow gives the pool n workers' buffers.
func (p *tickPool) grow(n int) {
	for len(p.scratch) < n {
		p.scratch = append(p.scratch, chanScratch{})
	}
	for len(p.nearby) < n {
		p.nearby = append(p.nearby, nil)
	}
}

// parallelFor runs fn(worker, i) for every i in [0, n) on up to workers
// goroutines (the caller's among them, as worker 0), chunk items a take, and
// returns when all are done. A panic in a worker is the caller's, after
// every worker stops.
func parallelFor(workers, n, chunk int, fn func(worker, i int)) {
	if n <= 0 {
		return
	}
	chunk = max(chunk, 1)
	workers = min(workers, (n+chunk-1)/chunk)
	if workers <= 1 {
		for i := 0; i < n; i++ {
			fn(0, i)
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
			for i := lo; i < min(lo+chunk, n); i++ {
				fn(k, i)
			}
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
