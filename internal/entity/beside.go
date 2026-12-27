package entity

import (
	"fmt"
	"sync"
	"sync/atomic"
	"time"

	"github.com/eqoa/server/internal/session"
)

// beside.go — the work after the tick's lock that the tick does not wait for.
//
// The queues the tick leaves behind (afterlock.go) were all worked off on the tick's
// own goroutine, and every one that writes or reads the database waits there for the
// game's one connection (database/reader.go) behind the handlers of hundreds of
// players: the world stood still meanwhile. Measured on the Live Server over 225
// minutes of 2026-12-27 at 560-660 players: in 185 of them the longest such piece of
// work was a respawn (its MemoryDump is built from the character's items, spells and
// lots), 400 ms on average and 22 s once; in 25 a progress save (140 ms), in 2 the
// bestiary (720 ms). Its own work in a respawn is next to nothing: it is all waiting.
//
// With SetWorkBesideTick on (the game server's start; the tests' worlds do it all in
// Tick, so that what a tick did is done when it returns) four lanes take that work,
// each a goroutine that lives while there is something in its queue:
//
//   - the saves (duels' purses, the combat records, the bestiary, the progress saves).
//     Each empties a queue of its own with its own lock, in its order, and handlers
//     and SaveAll already call them from their goroutines.
//   - the respawns, one after another as they came due: the hook that moves the player
//     and builds its MemoryDump, as a packet handler does for a rez's Yes.
//   - the logouts, one after another: the character's saves (nine questions and writes,
//     a turn at the connection each: over 100 ms of the longest turn's sessions in 28 of
//     259 minutes of that day, over 500 in 4), then its leaving the world. The character
//     stands in the world until it is saved, as one does whose client is silent.
//   - the corpses: those left to lie as copies, then those gone. Their hooks take the
//     loot's lock, which a corpse's opening keeps while it reads and writes the items and
//     the tunar: 183 ms of the turn at 11:41:23 of that day, a login having the
//     connection. A left corpse opens once its loot is its own (CorpseMoved), and a
//     creature that lies again by then keeps its new corpse's (handlers' CorpsesGone).
//
// The rest (gates, travels, hero calls, the mercs' notes) stays the tick's: the hooks
// that move a player change it without the lock, and they are quick.
//
// A player whose respawn waits in its lane is still dead: it rises in the same hold of
// the lock that puts it at its new place (PlaceRisen), never alive for a moment among
// what killed it. A rez's Yes in that time takes it instead (endDeathLocked ends the
// wait), and the lane then leaves it be.

const (
	besideSaves = iota
	besideRespawns
	besideLogouts
	besideCorpses
	besideLanes
)

var besideNames = [besideLanes]string{"saves", "respawns", "logouts", "corpses"}

// besideWork is the lanes and their figures.
type besideWork struct {
	on    atomic.Bool // SetWorkBesideTick
	mu    sync.Mutex
	lanes [besideLanes]besideLane
}

// besideLane is one lane: its jobs in order, run one at a time.
type besideLane struct {
	jobs    []besideJob
	busy    bool   // a goroutine works the lane
	in, out uint64 // jobs handed to it, and done, since the start
	// since the last report: the jobs done, their work, and the longest a job took
	// from being handed over to its end
	n         int
	took      durStat
	fromStart durStat
}

type besideJob struct {
	at  time.Time
	run func()
}

// SetWorkBesideTick says whether the saves, the respawns, the logouts and the corpses'
// loot run beside the tick.
func (w *World) SetWorkBesideTick(on bool) { w.beside.on.Store(on) }

// LogoutBeside runs a session's end in the logouts' lane; here, with the work beside the
// tick off.
func (w *World) LogoutBeside(end func()) {
	if !w.beside.on.Load() {
		end()
		return
	}
	w.beside.hand(besideLogouts, false, end)
}

// hand gives a lane a job. once leaves it out when one waits there already (the saves:
// a run empties the queues whole).
func (b *besideWork) hand(lane int, once bool, run func()) {
	b.mu.Lock()
	defer b.mu.Unlock()
	l := &b.lanes[lane]
	if once && len(l.jobs) > 0 {
		return
	}
	l.jobs = append(l.jobs, besideJob{at: time.Now(), run: run})
	l.in++
	if !l.busy {
		l.busy = true
		go b.work(l)
	}
}

// work runs a lane's jobs until there are none.
func (b *besideWork) work(l *besideLane) {
	b.mu.Lock()
	defer b.mu.Unlock()
	for len(l.jobs) > 0 {
		j := l.jobs[0]
		l.jobs[0] = besideJob{}
		l.jobs = l.jobs[1:]
		b.mu.Unlock()
		began := time.Now()
		j.run()
		end := time.Now()
		b.mu.Lock()
		l.out++
		l.n++
		l.took.add(end.Sub(began))
		l.fromStart.add(end.Sub(j.at))
	}
	l.jobs, l.busy = nil, false
}

// WaitBesideTick waits until the work handed to the lanes so far is done, d at the
// longest: a restart's Pause and SaveAll. It reports whether it is.
func (w *World) WaitBesideTick(d time.Duration) bool {
	b := &w.beside
	var upTo [besideLanes]uint64
	b.mu.Lock()
	for i := range b.lanes {
		upTo[i] = b.lanes[i].in
	}
	b.mu.Unlock()
	for deadline := time.Now().Add(d); ; time.Sleep(time.Millisecond) {
		done := true
		b.mu.Lock()
		for i := range b.lanes {
			done = done && b.lanes[i].out >= upTo[i]
		}
		b.mu.Unlock()
		if done {
			return true
		}
		if !time.Now().Before(deadline) {
			return false
		}
	}
}

// report is the lanes' part of the tick's minute line ("" for no work done), its
// figures begun anew.
func (b *besideWork) report() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	out := ""
	for i := range b.lanes {
		l := &b.lanes[i]
		if l.n > 0 {
			sep := "beside the tick (ms, average/most; from due to done, most): "
			if out != "" {
				sep = ", "
			}
			out += fmt.Sprintf("%s%d %s %.2f/%.2f; %.2f", sep, l.n, besideNames[i], float64(l.took.sum)/float64(l.n)/1e6,
				float64(l.took.max)/1e6, float64(l.fromStart.max)/1e6)
		}
		l.n, l.took, l.fromStart = 0, durStat{}, durStat{}
	}
	return out
}

// runSaves writes what the last ticks left to write, in its order. Must be called
// WITHOUT the lock.
func (w *World) runSaves(now time.Time) {
	w.runDuelPurse()        // a duel's wager held or paid (duelpurse.go)
	w.runCombatRecords()    // a PvP death or a duel's end counted (combatrecord.go)
	w.runBestiary()         // the creatures met and killed, written (bestiary.go)
	w.runProgressSaves(now) // a level gained, and experience every few minutes, written (progresssave.go)
}

// respawnBeside is a due respawn in its lane: the hook, unless something else ended the
// death while it waited (a rez's Yes) or the player left the world. One the hook did not
// place rises where it lies, as one with no client does.
func (w *World) respawnBeside(sess *session.Session, p *Player, fn RespawnFunc) {
	w.mu.RLock()
	waits := w.risingLocked(p)
	w.mu.RUnlock()
	if !waits {
		return
	}
	if fn != nil && sess != nil {
		fn(sess, p)
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.risingLocked(p) {
		w.riseDueLocked(p, p.rising)
	}
}

// risingLocked reports a player of the world's whose respawn is due and waits in its
// lane. Must be called with the lock held.
func (w *World) risingLocked(p *Player) bool {
	return p != nil && !p.rising.IsZero() && w.Players[p.ServerID] == p
}
