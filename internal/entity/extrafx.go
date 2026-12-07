package entity

import (
	"time"

	"github.com/eqoa/server/internal/session"
)

// extrafx.go — the extra spell visuals: a visual a GM marked for a client
// that plays more than the game's 24 at once (a trigger's PC-only visual
// step; protocol.OpcodeSpellFXAnswer, handlers/extrafx.go; the user,
// 2026-12-06: "design fights with more particle effects ... where ps2 doesn't
// load it, and its not a lag fest").
//
// It goes as a cast's 0x00B1 goes (broadcastCastLocked), to each session that
// sees its player, but only to one whose client said it plays more than
// session.RetailSpellFX and has room left this second
// (session.TakeExtraFX). A PS2, an older build and a client at 24 are sent
// nothing, so their visuals are exactly as before.

// PlayExtraVisualOn plays an extra spell visual from sess's player onto
// itself at now, as PlayVisualOn does, to the sessions that take extra
// visuals: castTime the casting part the visual waits for (0 to
// MaxVisualCast). It reports how many sessions were sent it, and false when
// sess has no player in the world.
func (w *World) PlayExtraVisualOn(sess *session.Session, fx uint32, castTime time.Duration, now time.Time) (int, bool) {
	castTime = max(0, min(castTime, MaxVisualCast))
	w.mu.Lock()
	defer w.mu.Unlock()
	p := w.sessionPlayerLocked(sess)
	if p == nil || !sess.CharacterInWorld() || w.SessionManager == nil {
		return 0, false
	}
	ms := uint32(castTime / time.Millisecond)
	n := 0
	w.SessionManager.ForEach(func(s *session.Session) bool {
		if !s.CharacterInWorld() || s.SpellFX() == 0 {
			return true
		}
		o := w.objectIDSeenByLocked(s, p.ServerID)
		if o == 0 || !s.TakeExtraFX(now) {
			return true
		}
		w.sendCastingCombat(s, o, o, ms, fx)
		n++
		return true
	})
	return n, true
}
