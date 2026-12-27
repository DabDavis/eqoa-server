package handlers

import (
	"bytes"
	"log"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/eqoa/server/internal/entity"
)

// Slagbreath 2026-12-27: with 650 players in and the quest worker waiting for
// the World's lock, the 256 kills its queue held filled it and 4,080 were thrown
// away. However many are put in while no worker takes any, every one comes out,
// once, in the order it went in.
func TestKillQueueThrowsNoneAway(t *testing.T) {
	q := newKillQueue("Quests")
	const n = 20000
	for i := 1; i <= n; i++ {
		q.put(entity.KillCredit{NPCID: entity.EntityID(i)})
	}
	if q.waiting() != n {
		t.Fatalf("%d put in, %d waiting", n, q.waiting())
	}
	next := entity.EntityID(1)
	// some taken, more put in, the rest drained
	for ; next <= n/2; next++ {
		if k, ok := q.take(); !ok || k.NPCID != next {
			t.Fatalf("take %d: %d, %v", next, k.NPCID, ok)
		}
	}
	for i := n + 1; i <= n+500; i++ {
		q.put(entity.KillCredit{NPCID: entity.EntityID(i)})
	}
	q.drain(func(k entity.KillCredit) {
		if k.NPCID != next {
			t.Fatalf("drained %d, want %d", k.NPCID, next)
		}
		next++
	})
	if next != n+501 || q.waiting() != 0 {
		t.Fatalf("drained up to %d, %d still waiting; want all %d", next-1, q.waiting(), n+500)
	}
	if _, ok := q.take(); ok {
		t.Fatal("a kill out of an empty queue")
	}
}

// The World's many goroutines put kills in while the worker takes them by the
// queue's own signal alone: none is lost or left behind.
func TestKillQueueSignalsItsWorker(t *testing.T) {
	q := newKillQueue("Quests")
	const putters, each = 8, 2000
	var wg sync.WaitGroup
	for p := 0; p < putters; p++ {
		wg.Add(1)
		go func(p int) {
			defer wg.Done()
			for i := 0; i < each; i++ {
				q.put(entity.KillCredit{NPCID: entity.EntityID(p*each + i + 1)})
			}
		}(p)
	}
	seen := map[entity.EntityID]bool{}
	deadline := time.After(20 * time.Second)
	for len(seen) < putters*each {
		select {
		case <-q.ready:
			if k, ok := q.take(); ok {
				if seen[k.NPCID] {
					t.Fatalf("kill %d taken twice", k.NPCID)
				}
				seen[k.NPCID] = true
			}
		case <-deadline:
			t.Fatalf("the worker was left waiting: %d of %d taken, %d in the queue", len(seen), putters*each, q.waiting())
		}
	}
	wg.Wait()
}

// drain works what waited when it began, so kills that keep coming never hold
// the worker's other work.
func TestKillQueueDrainEnds(t *testing.T) {
	q := newKillQueue("Quests")
	q.put(entity.KillCredit{NPCID: 1})
	q.put(entity.KillCredit{NPCID: 2})
	worked := 0
	q.drain(func(k entity.KillCredit) {
		worked++
		q.put(k) // another each time
	})
	if worked != 2 || q.waiting() != 2 {
		t.Fatalf("worked %d, %d waiting; want 2 and 2", worked, q.waiting())
	}
	select {
	case <-q.ready:
	default:
		t.Fatal("kills wait and their worker was not told")
	}
}

// Kills that wait long are said in the log, from the side that puts them in (a
// stuck worker says nothing), once a minute; the box's watcher reads the line.
func TestKillQueueSaysKillsWait(t *testing.T) {
	var out bytes.Buffer
	log.SetOutput(&out)
	defer log.SetOutput(os.Stderr)
	q := newKillQueue("Quests")
	q.put(entity.KillCredit{NPCID: 1})
	q.put(entity.KillCredit{NPCID: 2})
	if out.Len() != 0 {
		t.Fatalf("said at once: %s", out.String())
	}
	q.list[0].at = q.list[0].at.Add(-killsLate) // the oldest has waited that long
	q.put(entity.KillCredit{NPCID: 3})
	q.put(entity.KillCredit{NPCID: 4})
	if n := strings.Count(out.String(), "Quests: kills wait "); n != 1 || !strings.Contains(out.String(), "(3 waiting)") {
		t.Fatalf("said %d times: %q; want once, 3 waiting", n, out.String())
	}
	q.said = q.said.Add(-killsLateEvery)
	q.put(entity.KillCredit{NPCID: 5})
	if n := strings.Count(out.String(), "Quests: kills wait "); n != 2 {
		t.Fatalf("a minute on, said %d times in all; want 2", n)
	}
}
