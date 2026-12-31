package entity

import (
	"time"

	"github.com/eqoa/server/internal/session"
)

// What an NPC says and does of its own accord for a handler outside the
// World (handlers/dice.go).

// NPCStands reports whether the NPC is there to deal with: alive, and in the
// world (not gone, nor hidden: a season's that is off).
func (w *World) NPCStands(id EntityID) bool {
	w.mu.RLock()
	defer w.mu.RUnlock()
	npc := w.NPCs[id]
	return npc != nil && !npc.Dead && !npc.hiddenAt(time.Now())
}

// NPCSays is a say from the NPC to every player within a say's reach of it,
// and how many heard it; none from one gone, hidden or dead.
func (w *World) NPCSays(id EntityID, text string) int {
	w.mu.Lock()
	defer w.mu.Unlock()
	npc := w.NPCs[id]
	if npc == nil || npc.Dead || npc.hiddenAt(time.Now()) || text == "" || w.SessionManager == nil {
		return 0
	}
	return w.sayNearLocked(npc.Name, npc.World, npc.X, npc.Z, text)
}

// NPCGesture plays one of the NPC's body's own movements (a VICSprite action,
// emote.go) on every client that shows it, and says how many. A body without
// the movement stands as it was.
func (w *World) NPCGesture(id EntityID, action byte) int {
	w.mu.RLock()
	defer w.mu.RUnlock()
	npc := w.NPCs[id]
	if npc == nil || npc.Dead || w.SessionManager == nil {
		return 0
	}
	shown := 0
	w.SessionManager.ForEach(func(viewer *session.Session) bool {
		if !viewer.CharacterInWorld() {
			return true
		}
		if oid := w.objectIDForEntityLocked(viewer, id); oid != 0 {
			w.sendEntityAction(viewer, oid, action)
			shown++
		}
		return true
	})
	return shown
}

// SetAmbientWords gives the World what fills in an ambient line's words that
// only a game of an NPC's knows (ambient.go; the dice game's pot): the speaker's
// name and the line in, the line out, "" to leave it unsaid. It is called with
// the World's lock held and must not take it.
func (w *World) SetAmbientWords(f func(speaker, line string) string) {
	w.mu.Lock()
	w.ambient.words = f
	w.mu.Unlock()
}

// SessionsNear are the sessions of the players in world within r of (x, z).
func (w *World) SessionsNear(world uint8, x, z, r float32) []*session.Session {
	w.mu.RLock()
	defer w.mu.RUnlock()
	var out []*session.Session
	for _, p := range w.Players {
		if p.World != world || distXZ(p.X, p.Z, x, z) > r {
			continue
		}
		if s := w.findSessionByEntityIDLocked(p.ServerID); s != nil && s.CharacterInWorld() {
			out = append(out, s)
		}
	}
	return out
}
