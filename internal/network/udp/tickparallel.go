package udp

// The full ticks of the sessions in the world, side by side on the machine's
// cores: one after another they took 37 ms of the 100 ms turn at 380 players
// (2026-12-22). A session's tick is its own: its queue, state channels and
// connection each have their lock, and what sessions share (the socket, the
// message pool, the world) is made for use from several goroutines, as the
// reader already answers packets beside the turn.

import (
	"runtime"
	"sync"
	"sync/atomic"

	"github.com/eqoa/server/internal/session"
)

// tickBatch is how many sessions a goroutine is worth starting for.
const tickBatch = 32

// tickSessions gives each of ss its tick (RDPHandler.TickSession) and returns
// when all have had it. ss holds no session twice.
func tickSessions(rdp *RDPHandler, ss []*session.Session) {
	var next atomic.Int64
	run := func() {
		for i := next.Add(1) - 1; i < int64(len(ss)); i = next.Add(1) - 1 {
			rdp.TickSession(ss[i])
		}
	}
	var wg sync.WaitGroup
	for range min(runtime.GOMAXPROCS(0), len(ss)/tickBatch) - 1 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			run()
		}()
	}
	run() // this one is one of them
	wg.Wait()
}
