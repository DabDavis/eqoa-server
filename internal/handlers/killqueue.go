package handlers

import (
	"log"
	"sync"
	"time"

	"github.com/eqoa/server/internal/entity"
)

// killqueue.go — the kills the World has told of, waiting for a worker: the
// quests' (quests.go), the GM triggers' (gmtriggers.go) and the seasons'
// (seasonrewards.go).
//
// The World tells of a kill with its lock held, so putting one in never waits,
// and none is ever thrown away. Until 2026-12-27 each of the three was a channel
// of a fixed size whose kill was dropped when it was full: that night 4,080
// quest kills went uncounted on Slagbreath in 80 minutes, with 650 players in
// and the quest worker waiting for the World's lock. A kill is a few hundred
// bytes, so an hour of a stopped worker is a few megabytes; what a stopped
// worker needs is to be heard of, which is what late is for.

const (
	// killsLate is how long a kill waits before the log says so.
	killsLate = 30 * time.Second
	// killsLateEvery is how often it is said again while they go on waiting.
	killsLateEvery = time.Minute
)

// killQueue holds the kills waiting for one worker, the oldest first.
type killQueue struct {
	name  string        // whose, for the log ("Quests")
	ready chan struct{} // holds a token while a kill may be waiting

	mu   sync.Mutex
	list []waitingKill
	head int       // the oldest's place in list
	said time.Time // when the log last said they wait long
}

// waitingKill is a kill and when it was put in.
type waitingKill struct {
	k  entity.KillCredit
	at time.Time
}

func newKillQueue(name string) *killQueue {
	return &killQueue{name: name, ready: make(chan struct{}, 1)}
}

// put puts a kill in. It never waits and never refuses one, and it is safe
// under the World's lock: it takes no lock but its own, which nothing holds
// while it works a kill.
func (q *killQueue) put(k entity.KillCredit) {
	now := time.Now()
	q.mu.Lock()
	q.list = append(q.list, waitingKill{k, now})
	oldest, n := q.list[q.head].at, len(q.list)-q.head
	late := now.Sub(oldest) >= killsLate && now.Sub(q.said) >= killsLateEvery
	if late {
		q.said = now
	}
	q.mu.Unlock()
	q.signal()
	if late {
		// said here, not by the worker: a worker that is stuck says nothing.
		// The box's watcher reads this line.
		log.Printf("%s: kills wait %v for their worker (%d waiting)", q.name, now.Sub(oldest).Round(time.Second), n)
	}
}

// take takes the oldest kill, false when none waits. The caller works it with
// no lock of the queue's held.
func (q *killQueue) take() (entity.KillCredit, bool) {
	q.mu.Lock()
	defer q.mu.Unlock()
	if q.head == len(q.list) {
		return entity.KillCredit{}, false
	}
	k := q.list[q.head].k
	q.list[q.head] = waitingKill{} // its players let go
	q.head++
	switch {
	case q.head == len(q.list):
		q.list, q.head = q.list[:0], 0
	case q.head >= 1024 && q.head*2 >= len(q.list):
		// a long queue's worked front given back, now and then
		n := copy(q.list, q.list[q.head:])
		clear(q.list[n:])
		q.list, q.head = q.list[:n], 0
	}
	if q.head < len(q.list) {
		q.signal() // more wait: the worker's select comes back for them, its other work between
	}
	return k, true
}

// drain works every kill waiting now, not those put in meanwhile: the worker's
// other work goes on after it.
func (q *killQueue) drain(work func(entity.KillCredit)) {
	for n := q.waiting(); n > 0; n-- {
		k, ok := q.take()
		if !ok {
			return
		}
		work(k)
	}
}

// signal leaves a token for the worker.
func (q *killQueue) signal() {
	select {
	case q.ready <- struct{}{}:
	default:
	}
}

// waiting is how many kills wait.
func (q *killQueue) waiting() int {
	q.mu.Lock()
	defer q.mu.Unlock()
	return len(q.list) - q.head
}
