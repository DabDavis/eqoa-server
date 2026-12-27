package entity

import (
	"bytes"
	"fmt"
	"log"
	"runtime/pprof"
	"strings"
	"sync/atomic"
	"time"
)

// lockwatch.go — who has the world's lock while a turn waits long for it.
//
// A turn's first lap is its wait for the lock (tsLockWait), and the tick timer
// says how long that was, not whose work it waited on: on the Live Server,
// 2026-12-27, one turn of 122.92 ms had waited 103.26 for it, and nothing in the
// log of that second said for what. So a turn that has waited lockWatchAfter has
// the goroutines written down while it still waits: those in the server's own
// code, by what they are at, and apart from them those that wait for a lock
// themselves (the turn, whoever queued with it, and a holder that waits for
// another lock in its turn). At most one such line in lockWatchEvery: the profile
// is some milliseconds of one CPU.

var (
	lockWatchAfter = 40 * time.Millisecond
	lockWatchEvery = 2 * time.Minute
)

const (
	lockWatchStacks = 12 // the stacks of each kind written
	lockWatchDeep   = 9  // the server's functions of each, the innermost first
)

// lockWatch is the turn's watch: arm and disarm are the tick goroutine's, look
// the timer's own.
type lockWatch struct {
	timer *time.Timer
	asked atomic.Int64 // when the turn that waits asked for the lock (UnixNano), 0 while none does
	wrote atomic.Int64 // when the last line was written (UnixNano)
}

// arm starts the watch as the turn asks for the lock at at.
func (l *lockWatch) arm(at time.Time) {
	l.asked.Store(at.UnixNano())
	if l.timer == nil {
		l.timer = time.AfterFunc(lockWatchAfter, l.look)
		return
	}
	l.timer.Reset(lockWatchAfter)
}

// disarm ends it: the turn has the lock.
func (l *lockWatch) disarm() {
	l.timer.Stop()
	l.asked.Store(0)
}

// look writes down who is at what, if the turn still waits.
func (l *lockWatch) look() {
	asked := l.asked.Load()
	now := time.Now().UnixNano()
	if asked == 0 || l.wrote.Load() != 0 && now-l.wrote.Load() < int64(lockWatchEvery) {
		return
	}
	var b bytes.Buffer
	if p := pprof.Lookup("goroutine"); p == nil || p.WriteTo(&b, 1) != nil {
		return
	}
	if l.asked.Load() != asked {
		return // it got the lock while the profile was made: not the one it waited for
	}
	l.wrote.Store(now)
	at, waiting := lockStacks(b.String())
	log.Printf("Tick: a turn has waited %s for the world's lock. At work: %s. Waiting for a lock: %s",
		msText(time.Duration(now-asked)), stacksText(at), stacksText(waiting))
}

// lockStacks reads a goroutine profile's text (pprof's debug=1: a block a stack,
// "N @ addresses", then "#\taddress\tfunction+offset\tfile:line" innermost first)
// for the stacks in the server's own code: those at work, and those whose
// innermost function is a lock's.
func lockStacks(profile string) (at, waiting []string) {
	for _, block := range strings.Split(profile, "\n\n") {
		lines := strings.Split(strings.TrimSpace(block), "\n")
		if strings.HasPrefix(lines[0], "goroutine profile:") {
			lines = lines[1:]
		}
		if len(lines) == 0 {
			continue
		}
		count, _, ok := strings.Cut(lines[0], " @ ")
		if !ok {
			continue
		}
		var chain []string
		top, world := "", false
		for _, line := range lines[1:] {
			f := strings.Split(line, "\t")
			if len(f) < 4 || f[0] != "#" {
				continue
			}
			fn, _, _ := strings.Cut(strings.TrimSpace(f[2]), "+0x")
			if top == "" {
				top = fn
			}
			short, ok := strings.CutPrefix(fn, "github.com/eqoa/server/")
			if !ok || strings.Contains(fn, "(*lockWatch)") {
				continue
			}
			world = world || strings.HasPrefix(short, "internal/entity.")
			if len(chain) < lockWatchDeep {
				place := f[len(f)-1] // the columns are padded with more tabs
				chain = append(chain, short[strings.LastIndex(short, "/")+1:]+place[max(strings.LastIndex(place, ":"), 0):])
			}
		}
		if !world {
			continue
		}
		text := strings.Join(chain, " < ")
		if count != "1" {
			text = count + " x " + text
		}
		if strings.HasPrefix(top, "sync.") || strings.HasPrefix(top, "internal/sync.") {
			waiting = append(waiting, text)
		} else {
			at = append(at, text)
		}
	}
	return at, waiting
}

func stacksText(stacks []string) string {
	if len(stacks) == 0 {
		return "none"
	}
	more := ""
	if n := len(stacks) - lockWatchStacks; n > 0 {
		stacks, more = stacks[:lockWatchStacks], fmt.Sprintf(" (and %d more)", n)
	}
	return "[" + strings.Join(stacks, "] [") + "]" + more
}
