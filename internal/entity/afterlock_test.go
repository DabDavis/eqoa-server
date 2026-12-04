package entity

import (
	"testing"
	"time"
)

// The tick takes its queues before it lets the lock go (afterlock.go): the work
// after the lock hands every one on while a handler holds the lock, where it used
// to wait for it once a queue, six times a turn.
func TestTheWorkAfterTheTicksLockNeverWaitsForIt(t *testing.T) {
	w := NewWorld()
	var travels, calls, notes, left int
	w.OnTravel(func(GateTravel) { travels++ })
	w.OnHeroCall(func(HeroCall) { calls++ })
	w.OnMercNote(func(MercNote) { notes++ })
	w.OnCorpseLeft(func(l []CorpseLeft) { left += len(l) })
	w.mu.Lock()
	w.gates.due = []GateTravel{{}}
	w.calls.due = []HeroCall{{}}
	w.mercNotes = []MercNote{{}}
	w.corpsesLeft = []CorpseLeft{{}}
	w.mu.Unlock()

	now := time.Now()
	var after afterLock
	w.tickLocked(now, &after)

	w.mu.Lock() // a handler's turn at the lock
	done := make(chan struct{})
	go func() {
		w.runAfterLock(now, &after)
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		w.mu.Unlock()
		<-done
		t.Fatal("the work after the tick's lock waited for the lock a handler held")
	}
	w.mu.Unlock()

	if travels != 1 || calls != 1 || notes != 1 || left != 1 {
		t.Errorf("handed on: %d travels, %d calls, %d merc notes, %d corpses left; want 1 each", travels, calls, notes, left)
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	if len(w.gates.due)+len(w.calls.due)+len(w.mercNotes)+len(w.corpsesLeft) != 0 {
		t.Error("a queue the tick took is not empty")
	}
}

// What a handler queues after the tick let the lock go waits for the next turn,
// and the queue-at-a-time runs (a handler's RunMercNotes, the tests') still hand
// it on.
func TestAQueueFilledAfterTheTickWaitsForTheNextTurn(t *testing.T) {
	w := NewWorld()
	var travels int
	w.OnTravel(func(GateTravel) { travels++ })
	now := time.Now()
	var after afterLock
	w.tickLocked(now, &after)
	w.mu.Lock()
	w.gates.due = append(w.gates.due, GateTravel{})
	w.mu.Unlock()
	w.runAfterLock(now, &after)
	if travels != 0 {
		t.Fatalf("a travel queued after the tick's lock went out that turn (%d)", travels)
	}
	w.Tick(now.Add(100 * time.Millisecond))
	if travels != 1 {
		t.Errorf("the next turn handed on %d travels, want 1", travels)
	}
	w.mu.Lock()
	w.gates.due = append(w.gates.due, GateTravel{})
	w.mu.Unlock()
	w.runTravels()
	if travels != 2 {
		t.Errorf("runTravels handed on %d travels in all, want 2", travels)
	}
}
