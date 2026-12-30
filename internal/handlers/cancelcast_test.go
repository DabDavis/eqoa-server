package handlers

import (
	"bytes"
	"testing"
	"time"

	"github.com/eqoa/server/internal/entity"
	"github.com/eqoa/server/internal/protocol"
	"github.com/eqoa/server/internal/session"
)

// cancelCastSwitch turns world.cancel_cast on for one test, off again after it.
func cancelCastSwitch(t *testing.T) {
	t.Helper()
	SetCancelCast(true)
	t.Cleanup(func() { SetCancelCast(false) })
}

// beginsLongCast has s's player begin a cast of ten seconds on itself.
func beginsLongCast(t *testing.T, c *chatWorld, s *session.Session, at time.Time) {
	t.Helper()
	spell := entity.CastSpell{SpellID: 9001, Name: "Long Mending", CastTime: 10 * time.Second,
		Def: entity.ParseSpellText("Self, Increase HP by 20")}
	if !c.gw.StartCast(s, spell, 0xFFFFFFFF, at) {
		t.Fatal("the cast did not begin")
	}
	s.Queue().GetPending()
}

// Heirloom petition 4188: /cancel in each spelling, a PS2's "/t cancel" among them, calls the
// player's cast off and says so to it alone; with none on it says that, and once the
// cast time is over that it is too late. More after it is no /cancel, and
// "/t cancel hello" is a tell.
func TestCancelStopsTheCast(t *testing.T) {
	cancelCastSwitch(t)
	c := newChatWorld(t)
	s, p := c.join(5, "Healer", 100, 100, 0)
	os, _ := c.join(6, "Bystander", 101, 100, 0)
	p.HP, p.MaxHP = 100, 100

	c.say(s, "/cancel")
	if got := texts(heard(t, s)); len(got) != 1 || got[0] != cancelCastNone {
		t.Fatalf("no cast on: told %q", got)
	}
	s.Queue().GetPending()
	at := time.Now()
	for _, typed := range []string{"/cancel", "#cancel", "/CANCEL", "/cancel cast", "/t cancel", "/tell cancel"} {
		p.Lockouts = nil
		beginsLongCast(t, c, s, at)
		c.say(s, typed)
		if got := heard(t, s); len(got) != 1 || got[0].text != "You stop casting Long Mending." || got[0].rgb != [3]byte{255, 255, 0} {
			t.Fatalf("%s: told %+v", typed, got)
		}
		if c.gw.Casting(s) {
			t.Fatalf("%s: still casting", typed)
		}
		if other := heard(t, os); len(other) != 0 {
			t.Fatalf("%s reached another player: %q", typed, texts(other))
		}
		s.Queue().GetPending()
		at = at.Add(time.Second)
	}

	p.Lockouts = nil
	beginsLongCast(t, c, s, at)
	for typed, want := range map[string]string{"/cancel everything": "", "/t cancel hello": "cancel is not connected."} {
		c.say(s, typed)
		got := texts(heard(t, s))
		if !c.gw.Casting(s) || want != "" && (len(got) != 1 || got[0] != want) {
			t.Fatalf("%s: told %q, casting %v", typed, got, c.gw.Casting(s))
		}
		s.Queue().GetPending()
	}

	cancelCastCommand(c.gw, s, at.Add(10*time.Second))
	if got := texts(heard(t, s)); len(got) != 1 || got[0] != "Too late: Long Mending is already on its way." {
		t.Fatalf("its cast time over: told %q", got)
	}
}

// The control: with the switch off, or for an [OG] character, /cancel is an unknown
// command, nothing is offered, and a client's key does nothing.
func TestCancelIsNothingWithTheSwitchOff(t *testing.T) {
	c := newChatWorld(t)
	s, p := c.join(5, "Healer", 100, 100, 0)
	p.HP, p.MaxHP = 100, 100
	beginsLongCast(t, c, s, time.Now())
	try := func(why string) {
		t.Helper()
		c.say(s, "/cancel")
		if got := texts(heard(t, s)); len(got) != 1 || got[0] != `Unrecognized command "/cancel".` {
			t.Fatalf("%s: told %q", why, got)
		}
		s.Queue().GetPending()
		SendCancelCastOffer(s)
		NewCancelCastHandler(c.gw).HandleCancelCast(s, incoming(protocol.OpcodeCancelCast, []byte{protocol.CancelCastOffer}))
		NewCancelCastHandler(c.gw).HandleCancelCast(s, incoming(protocol.OpcodeCancelCast, []byte{protocol.CancelCastAsk}))
		if n := len(s.Queue().GetPending()); n != 0 || s.CancelCast() || !c.gw.Casting(s) {
			t.Fatalf("%s: %d messages, answered %v, casting %v", why, n, s.CancelCast(), c.gw.Casting(s))
		}
	}
	try("off")
	cancelCastSwitch(t)
	s.SetOG(true)
	try("an [OG] character")
}

// The offer's bytes, the client's answer and its key: the cast called off, a
// line to its player and the cast's end to its client. Pressed again, nothing.
func TestCancelCastOfferAndKey(t *testing.T) {
	cancelCastSwitch(t)
	c := newChatWorld(t)
	s, p := c.join(5, "Healer", 100, 100, 0)
	p.HP, p.MaxHP = 100, 100
	s.SetCharacterInWorld(true)
	s.SetPlayerObjectID(0x505)
	SendCancelCastOffer(s)
	if got := s.Queue().GetPending(); len(got) != 1 || !bytes.Equal(got[0].Data(), []byte{0x78, 0x7E, 0, 1}) {
		t.Fatalf("the offer: %v", got)
	}
	h := NewCancelCastHandler(c.gw)
	h.HandleCancelCast(s, incoming(protocol.OpcodeCancelCast, nil))
	if s.CancelCast() {
		t.Fatal("an empty message is no answer")
	}
	h.HandleCancelCast(s, incoming(protocol.OpcodeCancelCast, []byte{protocol.CancelCastOffer}))
	if !s.CancelCast() {
		t.Fatal("the answer was not kept")
	}
	beginsLongCast(t, c, s, time.Now())
	ask := incoming(protocol.OpcodeCancelCast, []byte{protocol.CancelCastAsk})
	h.HandleCancelCast(s, ask)
	var ended int
	var said []string
	for _, m := range s.Queue().GetPending() {
		switch d := m.Data(); protocol.GameOpcode(uint16(d[0]) | uint16(d[1])<<8) {
		case protocol.OpcodeCancelCast:
			ended++
		default:
			said = append(said, "x")
		}
	}
	if ended != 1 || len(said) != 1 || c.gw.Casting(s) {
		t.Fatalf("the key: %d ends, %d lines, casting %v", ended, len(said), c.gw.Casting(s))
	}
	h.HandleCancelCast(s, incoming(protocol.OpcodeCancelCast, []byte{protocol.CancelCastAsk}))
	if n := len(s.Queue().GetPending()); n != 0 {
		t.Fatalf("pressed with no cast on: %d messages", n)
	}
}
