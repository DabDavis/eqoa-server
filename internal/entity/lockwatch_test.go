package entity

import (
	"bytes"
	"log"
	"strings"
	"sync"
	"testing"
	"time"
)

// holdsTheWorld has the world's lock until let is closed: the name the line must
// say.
func holdsTheWorld(w *World, has chan<- bool, let <-chan bool) {
	w.mu.Lock()
	defer w.mu.Unlock()
	has <- true
	<-let
}

// waitsForMore is a holder that waits for another lock in its turn, and the
// one that has that lock.
func waitsForMore(w *World, other *sync.Mutex, has chan<- bool) {
	w.mu.RLock()
	defer w.mu.RUnlock()
	has <- true
	other.Lock()
	other.Unlock()
}

// logOf is what f logs.
func logOf(t *testing.T, f func()) string {
	t.Helper()
	var mu sync.Mutex
	var b bytes.Buffer
	old := log.Writer()
	log.SetOutput(writerFunc(func(p []byte) (int, error) {
		mu.Lock()
		defer mu.Unlock()
		return b.Write(p)
	}))
	defer log.SetOutput(old)
	f()
	mu.Lock()
	defer mu.Unlock()
	return b.String()
}

type writerFunc func([]byte) (int, error)

func (f writerFunc) Write(p []byte) (int, error) { return f(p) }

// TestLockWatch: a turn that waits long for the world's lock says in the log who
// has it, a holder that itself waits for another lock among them, and says it
// once in lockWatchEvery. The control: a turn that waits less says nothing.
func TestLockWatch(t *testing.T) {
	oldAfter := lockWatchAfter
	lockWatchAfter = 30 * time.Millisecond
	defer func() { lockWatchAfter = oldAfter }()

	held := func(w *World, long time.Duration) func() {
		return func() {
			has, let := make(chan bool), make(chan bool)
			go holdsTheWorld(w, has, let)
			<-has
			time.AfterFunc(long, func() { close(let) })
			w.Tick(time.Now())
		}
	}
	w := NewWorld()
	if got := logOf(t, held(w, 2*time.Millisecond)); strings.Contains(got, "has waited") {
		t.Fatalf("a short wait was written down: %s", got)
	}
	got := logOf(t, held(w, 400*time.Millisecond))
	if !strings.Contains(got, "for the world's lock. At work: [") || !strings.Contains(got, "entity.holdsTheWorld:") {
		t.Fatalf("a long wait does not say who had the lock: %q", got)
	}
	_, waiting, _ := strings.Cut(got, "Waiting for a lock: ")
	if !strings.Contains(waiting, "entity.(*World).tickLocked:") || strings.Contains(waiting, "holdsTheWorld") {
		t.Errorf("the turn is not among those that wait, or its holder is: %q", waiting)
	}
	if strings.Contains(got, "(*lockWatch)") {
		t.Errorf("the watch names itself: %q", got)
	}
	if again := logOf(t, held(w, 100*time.Millisecond)); strings.Contains(again, "has waited") {
		t.Errorf("a second line within %s: %s", lockWatchEvery, again)
	}

	w = NewWorld()
	var other sync.Mutex
	got = logOf(t, func() {
		has := make(chan bool)
		other.Lock()
		go waitsForMore(w, &other, has)
		<-has
		time.AfterFunc(400*time.Millisecond, other.Unlock)
		w.Tick(time.Now())
	})
	if _, waiting, _ = strings.Cut(got, "Waiting for a lock: "); !strings.Contains(waiting, "entity.waitsForMore:") {
		t.Errorf("a holder that waits for another lock is not named: %q", got)
	}
}
