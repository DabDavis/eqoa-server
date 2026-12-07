package handlers

import (
	"bytes"
	"encoding/binary"
	"net"
	"testing"
	"time"

	"github.com/eqoa/server/internal/protocol"
	"github.com/eqoa/server/internal/session"
)

// spellFXOffers is every OpcodeSpellFXOffer queued for the session's client.
func spellFXOffers(sess *session.Session) [][]byte {
	var out [][]byte
	for _, m := range sess.Queue().PeekPending() {
		if d := m.Data(); len(d) >= 2 && protocol.GameOpcode(binary.LittleEndian.Uint16(d)) == protocol.OpcodeSpellFXOffer {
			out = append(out, d)
		}
	}
	return out
}

// The first 0x0014 offers the extra visuals, a u8 1 (the layout) after the
// opcode, once; the second offers nothing more, and nothing is sent extras
// before it answers.
func TestSpellFXOfferedAtWorldEntry(t *testing.T) {
	h := &CharacterHandler{}
	in := protocol.NewMessage(protocol.MessageTypeReliable, protocol.OpcodeCharacterInWorld)
	sess := entitySlotsSession()
	for range 2 {
		if err := h.HandleCharacterInWorld(sess, in); err != nil {
			t.Fatal(err)
		}
	}
	if got, want := spellFXOffers(sess), []byte{0xE8, 0x7E, 1}; len(got) != 1 || !bytes.Equal(got[0], want) {
		t.Fatalf("world entry offered %x, want one %x", got, want)
	}
	if sess.SpellFX() != 0 {
		t.Fatal("extra visuals on before any answer")
	}
}

// The client's answer is its session's: 64 and 96 as said, 24 none past the
// game's, past 96 the most; an empty answer changes nothing; where the
// quality-of-life additions are off (world.vanilla_ui) an answer is none.
func TestHandleSpellFX(t *testing.T) {
	sess := session.NewManager().CreateSession(&net.UDPAddr{IP: net.IPv4(198, 51, 100, 64), Port: 6064}, 64, 64, 1, 2, true)
	h := NewSpellFXHandler()
	answer := func(data []byte) {
		m := protocol.NewMessage(protocol.MessageTypeReliable, protocol.OpcodeSpellFXAnswer)
		m.SetData(data)
		if err := h.HandleSpellFX(sess, m); err != nil {
			t.Fatal(err)
		}
	}
	answer([]byte{64})
	if sess.SpellFX() != 64 || !sess.TakeExtraFX(time.Now()) {
		t.Fatalf("answered 64: %d", sess.SpellFX())
	}
	answer([]byte{24})
	if sess.SpellFX() != 0 {
		t.Fatalf("answered 24: %d, want none past the game's", sess.SpellFX())
	}
	answer([]byte{200})
	if sess.SpellFX() != 96 {
		t.Fatalf("answered 200: %d, want the most, 96", sess.SpellFX())
	}
	answer(nil)
	if sess.SpellFX() != 96 {
		t.Fatalf("an empty answer changed it: %d", sess.SpellFX())
	}
	vanillaUISwitch(t)
	answer([]byte{64})
	if sess.SpellFX() != 0 {
		t.Fatalf("world.vanilla_ui: %d, want none", sess.SpellFX())
	}
}
