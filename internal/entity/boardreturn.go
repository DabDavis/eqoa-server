package entity

import (
	"time"

	"github.com/eqoa/server/internal/session"
)

// boardreturn.go — the wait between a town sign's ways back to where a
// character died (TakeDeathPlace; world.board_return_every; the server owner,
// 2026-12-22, of Vanilla: "boon signs should only give a 0% xp rez once an
// hour"). It is one of the character's lockouts, so it is kept over a logout
// and a restart as an ability's is (lockoutsave.go, keep.go), and Mr. Moogie's
// reset leaves it (resetAbilityCooldowns). A cleric's rez is not held by it.

// BoardReturnID identifies the wait among a player's lockouts. It is no spell
// and shows no badge.
const BoardReturnID = -1218

// SetBoardReturnEvery sets the wait; 0, none.
func (w *World) SetBoardReturnEvery(every time.Duration) {
	w.mu.Lock()
	w.boardReturnEvery = max(0, every)
	w.mu.Unlock()
}

// BoardReturnWait is how long the session's player must still wait for a
// sign's way back; 0, none.
func (w *World) BoardReturnWait(sess *session.Session, now time.Time) time.Duration {
	w.mu.RLock()
	defer w.mu.RUnlock()
	return w.boardReturnWaitLocked(w.sessionPlayerLocked(sess), now)
}

func (w *World) boardReturnWaitLocked(p *Player, now time.Time) time.Duration {
	if p == nil || w.boardReturnEvery <= 0 {
		return 0
	}
	for _, l := range p.Lockouts {
		if l.spellID == BoardReturnID && now.Before(l.until) {
			return l.until.Sub(now)
		}
	}
	return 0
}

// boardReturnTakenLocked starts the wait. Must be called with the lock held.
func (w *World) boardReturnTakenLocked(p *Player, now time.Time) {
	if w.boardReturnEvery > 0 {
		p.Lockouts = append(p.Lockouts, castLockout{spellID: BoardReturnID, displayIndex: -1, until: now.Add(w.boardReturnEvery)})
	}
}
