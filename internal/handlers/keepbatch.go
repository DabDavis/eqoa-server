package handlers

import (
	"sync"
	"sync/atomic"

	"github.com/eqoa/server/internal/session"
)

// keepbatch.go — what the characters a restart puts back share.
//
// ResumeKept builds them one after another, their clients waiting on a silent
// server meanwhile. On Slagbreath, 2026-12-27, 556 characters took 70 seconds
// (and an earlier try with 651 was given up on at 71), of which their own work
// was a small part (a profile and a goroutine dump of that restart):
//
//   - two thirds went on waiting for the quests' lock: the quest engine's
//     worker went on with its passes over every character already back, the
//     more of them the longer, and each character asks the quests several
//     times as it is built;
//   - two thirds of the rest went on the race looks' and the labels' lists,
//     read whole from the database for each character and sent to every client
//     that was last sent another.
//
// Between BeginResume and the func it returns, the worker's passes wait and
// the lists wait to be read, once, for everyone.

// resumeBatch is the restart's characters being put back (nil: none).
var resumeBatch atomic.Pointer[resumeShared]

type resumeShared struct {
	mu          sync.Mutex
	raceLabels  bool // a client of these keeps the race labels' list
	classLabels bool // and one the class labels'
	looks       []*session.Session
}

// BeginResume starts putting a restart's characters back (ResumeCharacter);
// the func it returns ends it, reading what they share and letting the quests'
// passes go on. Call it once, however many come back.
func BeginResume() func() {
	b := &resumeShared{}
	resumeBatch.Store(b)
	release := func() {}
	if q := Quests(); q != nil {
		release = q.HoldPasses()
	}
	return sync.OnceFunc(func() {
		resumeBatch.CompareAndSwap(b, nil)
		b.refresh()
		release()
	})
}

// refresh sends what waited for everyone to be back: the labels' and the
// looks' lists, each read once, to each client that was last sent another (a
// data step in the restart may have changed them).
func (b *resumeShared) refresh() {
	b.mu.Lock()
	defer b.mu.Unlock()
	h := keepChars.Load()
	if h == nil || h.gameWorld == nil || h.store == nil {
		return
	}
	db := h.store.DB()
	if b.raceLabels {
		h.gameWorld.RefreshRaceLabels(db)
	}
	if b.classLabels {
		h.gameWorld.RefreshClassLabels(db)
	}
	if len(b.looks) > 0 {
		h.gameWorld.RefreshRaceLooks(db, b.looks...)
	}
}

// resumeLists has sess's client told of the lists it keeps when they have
// changed: with everyone else at the end of a restart's resume, at once
// outside one.
func (h *CharacterHandler) resumeLists(sess *session.Session, raceLabels, classLabels bool) {
	if b := resumeBatch.Load(); b != nil {
		b.mu.Lock()
		b.raceLabels = b.raceLabels || raceLabels
		b.classLabels = b.classLabels || classLabels
		b.looks = append(b.looks, sess)
		b.mu.Unlock()
		return
	}
	if raceLabels {
		h.gameWorld.RefreshRaceLabels(h.store.DB())
	}
	if classLabels {
		h.gameWorld.RefreshClassLabels(h.store.DB())
	}
	h.gameWorld.RefreshRaceLooks(h.store.DB(), sess)
}

// HoldPasses has the worker leave its passes until the func it returns is
// called; one under way ends where it is. Kills are worked meanwhile as ever.
func (q *QuestEngine) HoldPasses() func() {
	q.passHolds.Add(1)
	return sync.OnceFunc(func() {
		if q.passHolds.Add(-1) == 0 {
			q.nudge() // the marks and the trackers of everyone back, now
		}
	})
}
