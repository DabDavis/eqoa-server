package entity

import (
	"github.com/eqoa/server/internal/database"
)

// StartingTunar is the purse a login takes from the character's row: what it
// stores, always. A new character's purse is stored when it is made
// (world.start_tunar, database/newchar.go); a login used to give 5000 to a row
// at 0 tunar and 0 banked, which refilled anyone who spent and banked down to
// exactly 0 (and, with the account bank, anyone who deposited it all).
func StartingTunar(record *database.CharacterRecord) int {
	return record.Tunar
}

// ChangePurse adds n (negative: takes) to p's purse under the World's lock. It
// returns the purse after it, and false (nothing changed) when the purse is
// short or p's character is in the world as another Player.
func (w *World) ChangePurse(p *Player, n int) (int, bool) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if p.Tunar+n < 0 || w.playerReplacedLocked(p) {
		return p.Tunar, false
	}
	p.Tunar += n
	return p.Tunar, true
}

// PurseHeld is p's purse, read under the World's lock.
func (w *World) PurseHeld(p *Player) int {
	w.mu.RLock()
	defer w.mu.RUnlock()
	return p.Tunar
}

// ReadPurse sets p's purse to the one its row holds, once it is in the world:
// from then on the purse of its last session's Player is let go.
func (w *World) ReadPurse(p *Player, tunar int) {
	w.mu.Lock()
	defer w.mu.Unlock()
	p.Tunar, p.purseRead = tunar, true
}

// PurseHolder is the Player whose purse is the one of p's character: the one in
// the world, once its purse has been read, or nil: then its row's is.
func (w *World) PurseHolder(p *Player) *Player {
	w.mu.RLock()
	defer w.mu.RUnlock()
	if w.Players[p.ServerID] == p {
		return p
	}
	if cur := w.playerByCharacterLocked(p.CharServerID); cur != nil && (cur == p || cur.purseRead) {
		return cur
	}
	return nil
}

// PlayerReplaced is whether p's character is in the world as another Player
// (it logged in again) whose purse has been read.
func (w *World) PlayerReplaced(p *Player) bool {
	w.mu.RLock()
	defer w.mu.RUnlock()
	return w.playerReplacedLocked(p)
}

func (w *World) playerReplacedLocked(p *Player) bool {
	if w.Players[p.ServerID] == p {
		return false
	}
	cur := w.playerByCharacterLocked(p.CharServerID)
	return cur != nil && cur != p && cur.purseRead
}

// CharacterPurse is the player of a character in the world whose purse the game holds,
// or nil: then the purse is the character's row's (it is out of the world, or its login
// has yet to read it). The answer stands while the character's purse lock is held.
func (w *World) CharacterPurse(char uint32) *Player {
	w.mu.RLock()
	defer w.mu.RUnlock()
	if p := w.playerByCharacterLocked(char); p != nil && p.purseRead {
		return p
	}
	return nil
}

// StandsNear is whether p is in the world, within reach of (x, z) in world.
func (w *World) StandsNear(p *Player, world uint8, x, z, reach float32) bool {
	w.mu.RLock()
	defer w.mu.RUnlock()
	dx, dz := p.X-x, p.Z-z
	return w.Players[p.ServerID] == p && p.World == world && dx*dx+dz*dz <= reach*reach
}
