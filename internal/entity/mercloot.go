package entity

import (
	"sort"
	"time"

	"github.com/eqoa/server/internal/session"
)

// mercloot.go — a merc walks to a corpse its owner's group may loot and loots
// it for its owner (handlers/mercloot.go has the rule and the looting: the
// owner, 2026-12-19: "lets add the ability to toggle mercs to loot for players
// if the group has the kill"). The World's part is the walk: the handlers name
// a corpse (SendMercToLoot), one idle merc of the owner's goes to it, and once
// it stands there the handlers loot it (MercLootArrived, MercLootDone). A merc
// never leaves a fight for a corpse: the walk is its home turn's, out of one
// (mercHomeLocked), and it gives up past mercLootGiveUp or when its owner is
// farther than mercLootLeash from the corpse.

const (
	// MercLootReach is how far from its owner a corpse a merc loots may lie
	MercLootReach float32 = 40
	// mercLootLeash is how far its owner may be from the corpse while its merc
	// walks to it: farther, it comes back
	mercLootLeash float32 = 60
	// mercLootStand is how near the corpse a merc stands to loot it
	mercLootStand float32 = 3
	// mercLootGiveUp is how long a merc tries to reach a corpse
	mercLootGiveUp = 20 * time.Second
	// mercLootWait is how long a merc stands at its corpse for the handlers
	mercLootWait = 10 * time.Second
)

// MercLootCorpse is a corpse a merc may loot: its creature and its death.
type MercLootCorpse struct {
	ID   EntityID
	Died time.Time
}

// mercLoot is a merc's walk to a corpse (mercState.loot).
type mercLoot struct {
	id      EntityID
	died    time.Time
	by      time.Time // it gives up then
	arrived bool
}

// MercLootCandidates is the corpses lying within reach of the session's
// player, nearest first, at most most of them: a creature's (no pet's, no
// merc's, none no one may open), in its world and copy. None when it has no
// merc out.
func (w *World) MercLootCandidates(sess *session.Session, reach float32, most int, now time.Time) []MercLootCorpse {
	w.mu.RLock()
	defer w.mu.RUnlock()
	p := w.sessionPlayerLocked(sess)
	if p == nil || len(w.mercsOfLocked(p)) == 0 {
		return nil
	}
	type near struct {
		c MercLootCorpse
		d float32
	}
	var found []near
	for id := range w.sets.corpse.m {
		npc := w.NPCs[id]
		if npc == nil || npc.World != p.World || npc.Instance != 0 && npc.Instance != p.Instance ||
			npc.Owner != 0 || npc.isMerc() || npc.CorpseBlocked() || !npc.corpseLies(now, w.corpseDecay) {
			continue
		}
		d := distXZ(p.X, p.Z, npc.X, npc.Z)
		if d > reach {
			continue
		}
		found = append(found, near{MercLootCorpse{id, npc.DeathTime}, d})
	}
	sort.Slice(found, func(i, j int) bool { return found[i].d < found[j].d })
	if len(found) > most {
		found = found[:most]
	}
	out := make([]MercLootCorpse, len(found))
	for i, f := range found {
		out[i] = f.c
	}
	return out
}

// MercLooting reports a merc of the session's player on its way to a corpse,
// or standing at one.
func (w *World) MercLooting(sess *session.Session) bool {
	w.mu.RLock()
	defer w.mu.RUnlock()
	for _, ms := range w.mercsOfLocked(w.sessionPlayerLocked(sess)) {
		if ms.loot != nil {
			return true
		}
	}
	return false
}

// SendMercToLoot sends one of the session's player's mercs to the corpse: one
// out of a fight, neither held in place (/merc stay) nor on its way to
// another. One holding a camp fetches only what lies within reach of the camp's
// spot, and walks back to its place after (merccamp.go). It returns its name,
// false for none.
func (w *World) SendMercToLoot(sess *session.Session, c MercLootCorpse, now time.Time) (string, bool) {
	w.mu.Lock()
	defer w.mu.Unlock()
	p := w.sessionPlayerLocked(sess)
	npc := w.NPCs[c.ID]
	if p == nil || npc == nil || !npc.Dead || !npc.DeathTime.Equal(c.Died) {
		return "", false
	}
	var pick *mercState
	for _, ms := range w.mercsOfLocked(p) {
		if ms.loot != nil {
			return "", false // one corpse at a time
		}
		inCamp := ms.camp == nil || distXZ(ms.camp.X, ms.camp.Z, npc.X, npc.Z) <= MercLootReach
		if pick == nil && ms.target == 0 && !ms.stay && inCamp && !now.Before(ms.busy) {
			pick = ms
		}
	}
	if pick == nil {
		return "", false
	}
	pick.loot = &mercLoot{id: c.ID, died: c.Died, by: now.Add(mercLootGiveUp)}
	return pick.npc.Name, true
}

// MercLootArrived is a corpse one of the session's player's mercs stands at,
// and that merc's name.
func (w *World) MercLootArrived(sess *session.Session) (MercLootCorpse, string, int, bool) {
	w.mu.RLock()
	defer w.mu.RUnlock()
	for _, ms := range w.mercsOfLocked(w.sessionPlayerLocked(sess)) {
		if ms.loot != nil && ms.loot.arrived {
			return MercLootCorpse{ms.loot.id, ms.loot.died}, ms.npc.Name, ms.slot, true
		}
	}
	return MercLootCorpse{}, "", 0, false
}

// MercOut is one of a player's mercs out: its hire's slot and its name.
type MercOut struct {
	Slot int
	Name string
}

// MercsOut is the session's player's mercs out, by slot.
func (w *World) MercsOut(sess *session.Session) []MercOut {
	w.mu.RLock()
	defer w.mu.RUnlock()
	var out []MercOut
	for _, ms := range w.mercsOfLocked(w.sessionPlayerLocked(sess)) {
		out = append(out, MercOut{ms.slot, ms.npc.Name})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Slot < out[j].Slot })
	return out
}

// MercLootDone sends the session's player's mercs at or on their way to the
// corpse home.
func (w *World) MercLootDone(sess *session.Session, id EntityID) {
	w.mu.Lock()
	defer w.mu.Unlock()
	for _, ms := range w.mercsOfLocked(w.sessionPlayerLocked(sess)) {
		if ms.loot != nil && ms.loot.id == id {
			ms.loot = nil
		}
	}
}

// mercLootWalkLocked is the merc's walk to its corpse in its home turn: true
// while it walks or stands there (its turn taken), false when it has none or
// gave it up. Must be called with the lock held.
func (w *World) mercLootWalkLocked(ms *mercState, dt float32, now time.Time) bool {
	l := ms.loot
	if l == nil {
		return false
	}
	n, owner := ms.npc, ms.owner
	c := w.NPCs[l.id]
	if c == nil || !c.Dead || !c.DeathTime.Equal(l.died) || owner == nil || c.World != owner.World ||
		distXZ(owner.X, owner.Z, c.X, c.Z) > mercLootLeash || now.After(l.by) {
		ms.loot = nil
		return false
	}
	if l.arrived || distXZ(n.X, n.Z, c.X, c.Z) <= mercLootStand {
		if !l.arrived {
			l.arrived, l.by = true, now.Add(mercLootWait) // the handlers loot it within a few of their turns
		}
		n.stopMoving()
		return true
	}
	w.petStepLocked(n, c.X, c.Z, c.Y, max(owner.SpeedNow(), 3), dt)
	return true
}
