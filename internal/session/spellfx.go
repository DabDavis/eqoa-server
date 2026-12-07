package session

import "time"

// The spell visuals a client plays at once, as its answer to the server's
// offer says (protocol.OpcodeSpellFXAnswer, handlers/extrafx.go), and its
// room for the extra visuals a GM marked for such a client (entity/extrafx.go).

// RetailSpellFX is CLIENT's VISpellEffectSystem: 24 visuals at once, from one
// pool of 2,000 particles. A client at it is sent no extra visual.
const RetailSpellFX = 24

// MaxSpellFX is the most a client may say it plays (the vanilla client's
// Spell Effects slider: 24 to 96 in eights, 64 by default).
const MaxSpellFX = 96

// SetSpellFX records the client's answer: the visuals it plays at once,
// RetailSpellFX to MaxSpellFX (a smaller one, 0 among them, is none past the
// game's: no extra visual; a larger one is MaxSpellFX). A new answer fills its
// room again.
func (s *Session) SetSpellFX(n int) {
	n = min(n, MaxSpellFX)
	if n <= RetailSpellFX {
		n = 0
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.spellFX = uint8(n)
	s.spellFXRoom, s.spellFXAt = 0, time.Time{}
}

// SpellFX is the visuals the client said it plays at once, 0 for a client
// that never answered, answered the game's 24 or fewer (a PS2, an older
// build, Spell Effects at 24).
func (s *Session) SpellFX() int {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return int(s.spellFX)
}

// TakeExtraFX is whether the client may be sent one more extra visual at now,
// and takes it from its room if so: a client playing n at once has room for
// n - RetailSpellFX of them a second past the game's, refilled as the second
// passes (a fresh answer's room full). A client with no room past the game's
// (SpellFX 0) never may.
func (s *Session) TakeExtraFX(now time.Time) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.spellFX == 0 {
		return false
	}
	most := float64(int(s.spellFX) - RetailSpellFX)
	if s.spellFXAt.IsZero() {
		s.spellFXRoom = most
	} else if d := now.Sub(s.spellFXAt); d > 0 {
		s.spellFXRoom = min(most, s.spellFXRoom+most*d.Seconds())
	}
	if now.After(s.spellFXAt) || s.spellFXAt.IsZero() {
		s.spellFXAt = now
	}
	if s.spellFXRoom < 1 {
		return false
	}
	s.spellFXRoom--
	return true
}
