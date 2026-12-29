package entity

import (
	"time"

	"github.com/eqoa/server/internal/session"
)

// playvisual.go — a spell visual played by hand: a GM's /fx and the GM
// panel's play_visual, to see what a visual (0x00B1's spell effect DictID,
// a 0xC200 record of SPELLFX.CSF) looks like before a spell is given it.

// MaxVisualCast is the longest cast time a visual is played with by hand.
const MaxVisualCast = 30 * time.Second

// PlayVisual plays a spell visual now, from sess's player onto its target
// (itself when it has none, or one it no longer sees), as a cast's 0x00B1
// begins one: to the player and to everyone who sees it, castTime the cast
// the visual's casting part waits for (0 to MaxVisualCast). Nothing else of
// a cast happens: no power, no lockout, nothing lands. It reports whom it was
// played on ("" and false when sess has no player in the world).
func (w *World) PlayVisual(sess *session.Session, fx uint32, castTime time.Duration) (string, bool) {
	castTime = max(0, min(castTime, MaxVisualCast))
	w.mu.Lock()
	defer w.mu.Unlock()
	p := w.sessionPlayerLocked(sess)
	if p == nil || !sess.CharacterInWorld() {
		return "", false
	}
	target, name := p.ServerID, p.Name
	if id := p.TargetObjectID; id != 0 && id != 0xFFFFFFFF && id != sess.PlayerObjectID() {
		if e, ok := w.findEntityByObjectIDLocked(sess, id); ok {
			target = e.GetEntityID()
			switch t := e.(type) {
			case *Player:
				name = t.Name
			case *NPC:
				name = t.Name
			}
		}
	}
	w.broadcastCastLocked(p, target, castTime, fx)
	return name, true
}

// NPCVisual is an NPC's cast of a visual onto a target, as a spiritmaster's
// bind is (the reference server's Zole: 0x00B1 from him onto the player, 3000 ms, visual
// 0x08F3B955): the 0x00B1 to everyone who sees the NPC, the target as each
// knows it, and nothing else of a cast. The NPC stays facing as it stands, as
// Buffer does: nothing would turn it back, and 69 of 83 spiritmasters stood
// turned from their rows, one at the wall behind them (Live petition 8014). It
// reports whether the NPC is there.
func (w *World) NPCVisual(npc, target EntityID, castTime time.Duration, fx uint32) bool {
	castTime = max(0, min(castTime, MaxVisualCast))
	w.mu.Lock()
	defer w.mu.Unlock()
	n := w.NPCs[npc]
	if n == nil {
		return false
	}
	w.broadcastNPCCastLocked(n, target, uint32(castTime/time.Millisecond), fx)
	return true
}

// VisualFor plays a visual from an NPC or a player onto itself, no cast time,
// to the sessions that see it and keep takes alone: what is shown to a client
// that draws no New Year's show of its own (a PS2: handlers/newyear.go). It
// reports how many were sent it. keep must not call back into the World.
func (w *World) VisualFor(from EntityID, fx uint32, keep func(*session.Session) bool) int {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.SessionManager == nil {
		return 0
	}
	sent := 0
	w.SessionManager.ForEach(func(s *session.Session) bool {
		if s.CharacterInWorld() && keep(s) {
			if id := w.objectIDSeenByLocked(s, from); id != 0 {
				w.sendCastingCombat(s, id, id, 0, fx)
				sent++
			}
		}
		return true
	})
	return sent
}

// VisualAt plays a visual from a player onto another, no cast time, to everyone
// who sees the first. It returns where the two stand, false with either gone.
func (w *World) VisualAt(from, to EntityID, fx uint32) (a, b [3]float32, ok bool) {
	w.mu.Lock()
	defer w.mu.Unlock()
	p, t := w.Players[from], w.Players[to]
	if p == nil || t == nil {
		return a, b, false
	}
	w.broadcastCastLocked(p, to, 0, fx)
	return [3]float32{p.X, p.Y, p.Z}, [3]float32{t.X, t.Y, t.Z}, true
}

// PlayerTargeted is the other player the session names by its object id, alive,
// in its world and within reach, and that player's session, nil for anything
// else; fighting is whether a creature is on either of them.
func (w *World) PlayerTargeted(sess *session.Session, objectID uint32, reach float32) (other *Player, ts *session.Session, fighting bool) {
	w.mu.RLock()
	defer w.mu.RUnlock()
	p := w.sessionPlayerLocked(sess)
	t, ok := w.entitySeenByLocked(sess, objectID).(*Player)
	if !ok || t == nil || p == nil || t == p || t.IsDead() || t.respawnPending() || !playersShare(p, t) ||
		dist3(p.X, p.Y, p.Z, t.X, t.Y, t.Z) > reach {
		return nil, nil, false
	}
	return t, w.findSessionByEntityIDLocked(t.ServerID), w.fightingLocked(p) > 0 || w.fightingLocked(t) > 0
}

// NamedNPCs is the ids of the NPCs of that name standing in world (the New
// Year's firework launchers: handlers/newyear.go).
func (w *World) NamedNPCs(name string, world uint8) []EntityID {
	w.mu.RLock()
	defer w.mu.RUnlock()
	var out []EntityID
	w.eachNamedLocked(name, false, func(n *NPC) {
		if n.World == world && n.Name == name && !n.Dead {
			out = append(out, n.GetEntityID())
		}
	})
	return out
}
