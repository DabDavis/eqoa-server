package entity

import (
	"log"
	"time"

	"github.com/eqoa/pkg/pkg/buffer"
	"github.com/eqoa/server/internal/protocol"
	"github.com/eqoa/server/internal/session"
)

// cancelcast.go — a player calls off the spell it is casting (world.cancel_cast,
// handlers/cancelcast.go; Heirloom petition 4188: "as a healer you are casting a
// really long heal when a faster heal is needed and you're locked into these
// casts"; the owner, 2026-12-30: "yes build cancel cast").
//
// The original game had no way out of a cast but its caster's death or a logout
// (castsLeavingLocked). A cast called off never lands, and its caster may begin
// another at once, castBusy after the start of the one called off as after any.
// All its start did stands: the power, the reagents or the item's charge it cost,
// the ability's lockout and its recast group's, an invisibility or a meal it
// ended. So nothing is gained by it but the time left of the cast.
//
// Only while its cast time runs: after that the spell is on its way to its target
// (castLand) and lands. An ability of no cast time is on its way as it begins.

// CastCancel is what a CancelCast came to.
type CastCancel int

const (
	CastNone      CastCancel = iota // no cast on
	CastOnItsWay                    // its cast time over: it lands
	CastCancelled                   // called off
)

// CancelCast calls off the cast sess's player is casting, and tells every
// session that sees it and takes it (session.CancelCast), its own among them.
// It returns the spell's name ("" with no cast on) and what came of it.
func (w *World) CancelCast(sess *session.Session, now time.Time) (string, CastCancel) {
	w.mu.Lock()
	defer w.mu.Unlock()
	p := w.sessionPlayerLocked(sess)
	if p == nil || p.IsDead() || p.Casting == nil {
		return "", CastNone
	}
	cs := p.Casting
	if !now.Before(cs.castEnds) {
		return cs.spell.Name, CastOnItsWay
	}
	keep := w.casts[:0]
	for _, c := range w.casts {
		if c != cs {
			keep = append(keep, c)
		}
	}
	for i := len(keep); i < len(w.casts); i++ {
		w.casts[i] = nil
	}
	w.casts = keep
	p.Casting = nil
	if until := cs.minimumEnd(); now.Before(until) {
		p.castHoldUntil = until
	}
	log.Printf("Cast: %s calls off %q with %v of its %v cast left", p.Name, cs.spell.Name,
		cs.castEnds.Sub(now).Round(time.Millisecond), cs.spell.CastTime)
	w.broadcastCastOverLocked(p)
	return cs.spell.Name, CastCancelled
}

// broadcastCastOverLocked tells the caster and everyone who sees it that the
// cast it last began is called off, each with the id it knows the caster by. A
// client that never answered the offer (a PS2) is told nothing. Must be called
// with the lock held.
func (w *World) broadcastCastOverLocked(caster *Player) {
	if w.SessionManager == nil {
		return
	}
	w.SessionManager.ForEach(func(s *session.Session) bool {
		if !s.CharacterInWorld() || !s.CancelCast() {
			return true
		}
		if c := w.objectIDSeenByLocked(s, caster.ServerID); c != 0 {
			sendCastOver(s, c)
		}
		return true
	})
}

// sendCastOver is OpcodeCancelCast's CancelCastAsk to a client: the caster's
// object id. It goes the way 0x00B1 does (sendCastingCombat), so it never
// overtakes the cast it ends.
func sendCastOver(sess *session.Session, casterObjectID uint32) {
	msg := protocol.NewMessage(protocol.MessageTypeReliable, protocol.OpcodeCancelCast)
	w := buffer.NewWriter(msg.Span())
	w.WriteUint16(uint16(protocol.OpcodeCancelCast))
	w.WriteByte(protocol.CancelCastAsk)
	w.WriteUint32(casterObjectID)
	msg.SetSize(w.Position())
	sess.Queue().AddWithSequence(msg)
}
