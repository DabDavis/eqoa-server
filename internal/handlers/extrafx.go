package handlers

import (
	"log"

	"github.com/eqoa/pkg/pkg/buffer"
	"github.com/eqoa/server/internal/protocol"
	"github.com/eqoa/server/internal/session"
)

// The spell visuals a client plays at once (protocol.OpcodeSpellFXOffer,
// entity/extrafx.go; the user, 2026-12-06: "design fights with more particle
// effects ... where ps2 doesn't load it, and its not a lag fest", "default PC
// is 64 but they can turn it down to 24 and maybe increase it to 96").
//
// CLIENT plays 24 spell visuals at once from one pool of 2,000 particles, a
// 25th refused. The vanilla client's Spell Effects setting plays 24 to 96 (its
// particles in step, 64 by default). Once the player is in the world the
// server offers it (a u8, the layout); a client that has the setting answers
// OpcodeSpellFXAnswer, a u8, the visuals it plays, at once and whenever the
// setting changes. A session past the game's 24 is then sent the extra visuals
// a GM marked for such a client (a trigger's visual step with pc_only), at
// most as many a second as it has room for past 24. A PS2 ignores the offer,
// as it ignores OpcodeNumberTagsOffer's, and is sent none of them.

// spellFXLayout is the offer's layout.
const spellFXLayout = 1

// buildSpellFXOffer is OpcodeSpellFXOffer from the server: a u8, the layout.
func buildSpellFXOffer() []byte {
	return build(protocol.OpcodeSpellFXOffer, 3, func(w *buffer.Writer) {
		w.WriteByte(spellFXLayout)
	})
}

// SendSpellFXOffer offers the session's client the extra visuals.
func SendSpellFXOffer(sess *session.Session) {
	if !QoLOnFor(sess) { // world.vanilla_ui, an [OG] character (vanillaui.go, ogaccount.go)
		return
	}
	queueReliable(sess, protocol.OpcodeSpellFXOffer, buildSpellFXOffer())
}

// SpellFXHandler takes a client's OpcodeSpellFXAnswer.
type SpellFXHandler struct{}

// NewSpellFXHandler creates the spell visuals' answer's handler.
func NewSpellFXHandler() *SpellFXHandler { return &SpellFXHandler{} }

// RegisterHandlers registers the spell visuals' answer.
func (h *SpellFXHandler) RegisterHandlers(r *Registry) {
	r.Register(protocol.OpcodeSpellFXAnswer, h.HandleSpellFX)
}

// HandleSpellFX makes the client's answer its session's: a u8, the visuals it
// plays at once (24 or fewer: no extra visual; past 96: 96). Nothing is
// answered; an empty answer changes nothing.
func (h *SpellFXHandler) HandleSpellFX(sess *session.Session, msg *protocol.Message) error {
	data := msg.Data()
	if len(data) < 1 {
		log.Printf("SpellFX: short (%d bytes) from %s", len(data), sess.RemoteAddr())
		return nil
	}
	n := int(data[0])
	if !QoLOnFor(sess) { // world.vanilla_ui, an [OG] character (vanillaui.go, ogaccount.go)
		n = 0
	}
	sess.SetSpellFX(n)
	if got := sess.SpellFX(); got == 0 {
		log.Printf("SpellFX: %s plays the game's %d (no extra visuals)", sess.RemoteAddr(), session.RetailSpellFX)
	} else {
		log.Printf("SpellFX: %s plays %d at once (extra visuals on)", sess.RemoteAddr(), got)
	}
	return nil
}
