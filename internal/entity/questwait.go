package entity

import "time"

// questwait.go — the moment a quest's attackers stand before they attack.
//
// Live petition 6368 (2026-12-22): "multiple times now ive been jumped and
// murdered, while invised, by talking to quest npcs and having multiple mobs
// spawn on top of me mid conversation with the npc". A step's hostile spawn,
// or the man who turns on the player (an attack event), was set on the player
// the moment the conversation did it: CLIENT still had the NPC's boxes open,
// where a player neither walks nor fights until he has closed each one.
//
// Now the caller says how long it waits (handlers/questevents.go: a spawn that
// comes of a conversation, or that is made again as its player comes back or a
// restart ends). It stands where it was put, facing the player, and attacks no
// one on sight meanwhile (drawNearLocked); then it is set on its player as
// ever, seen or not. Whoever strikes it first has his fight at once, and the
// wait is over.

// questWait is a creature that stands before it attacks its quest's player.
type questWait struct {
	npc *NPC
	p   *Player
}

// questAttacksLocked sets c on its quest's player: now, or once it has stood
// for wait. Nothing for a player gone, dead or in another world. Must be
// called with the lock held.
func (w *World) questAttacksLocked(c *NPC, p *Player, wait time.Duration) {
	if cur, ok := w.Players[p.ServerID]; !ok || cur != p || p.World != c.World || p.IsDead() {
		return
	}
	if wait <= 0 || c.CurrentEnemy != 0 { // one in a fight already has no wait to keep
		w.addThreatLocked(c, p.ServerID, 1)
		return
	}
	c.questHeld = time.Now().Add(wait)
	w.questWaits = append(w.questWaits, questWait{c, p})
}

// questWaitSystem sets the creatures whose wait is over on their players, and
// forgets those gone, dead or in a fight already. Must be called with the lock
// held.
func (w *World) questWaitSystem(now time.Time) {
	if len(w.questWaits) == 0 {
		return
	}
	kept := w.questWaits[:0]
	var due []questWait
	for _, q := range w.questWaits {
		switch n := q.npc; {
		case w.NPCs[n.ServerID] != n || n.Dead || n.CurrentEnemy != 0:
			n.questHeld = time.Time{}
		case now.Before(n.questHeld):
			kept = append(kept, q)
		default:
			n.questHeld = time.Time{}
			due = append(due, q)
		}
	}
	clear(w.questWaits[len(kept):])
	w.questWaits = kept
	for _, q := range due {
		w.questAttacksLocked(q.npc, q.p, 0)
	}
}
