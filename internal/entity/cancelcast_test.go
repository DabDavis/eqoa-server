package entity

import (
	"net"
	"testing"
	"time"

	"github.com/eqoa/server/internal/protocol"
	"github.com/eqoa/server/internal/session"
)

// castOver is the caster's id in the only OpcodeCancelCast among msgs, 0 with none.
func castOver(t *testing.T, msgs [][]byte) uint32 {
	t.Helper()
	var id uint32
	for _, m := range msgs {
		if opOfMsg(m) != protocol.OpcodeCancelCast {
			continue
		}
		if id != 0 || len(m) != 7 || m[2] != protocol.CancelCastAsk {
			t.Fatalf("a cast's end is %x", m)
		}
		id = uint32(m[3]) | uint32(m[4])<<8 | uint32(m[5])<<16 | uint32(m[6])<<24
	}
	return id
}

// Heirloom petition 4188: a cast called off never lands, and what it cost
// stays spent: the power, and the ability's lockout to its end. The control: the
// same cast let run lands.
func TestACastCalledOffNeverLands(t *testing.T) {
	for _, off := range []bool{true, false} {
		c := newCaster(t)
		c.npc.HP, c.npc.MaxHP = 300, 300 // outlives the strike
		c.sess.SetCancelCast(true)
		if !c.w.StartCast(c.sess, strike(), c.npcO, c.at(0)) {
			t.Fatal("the strike did not begin")
		}
		c.sent()
		if off {
			if name, came := c.w.CancelCast(c.sess, c.at(1900*time.Millisecond)); came != CastCancelled || name != "Burst" {
				t.Fatalf("called off: %q, %v", name, came)
			}
			if id := castOver(t, c.sent()); id != c.me {
				t.Fatalf("its own client told of %#x, want %#x", id, c.me)
			}
			if c.p.Casting != nil || len(c.w.casts) != 0 {
				t.Fatal("the cast is still on its way")
			}
		}
		c.tick(2600 * time.Millisecond)
		if hurt := c.npc.HP < c.npc.MaxHP; hurt == off {
			t.Fatalf("called off %v: the creature has %d of %d", off, c.npc.HP, c.npc.MaxHP)
		}
		if c.p.Power != 900-21 {
			t.Fatalf("called off %v: power %d, want the cost spent", off, c.p.Power)
		}
		// its lockout, cast time and recast, runs to 5 s from its start
		if c.w.StartCast(c.sess, strike(), c.npcO, c.at(4900*time.Millisecond)) {
			t.Fatalf("called off %v: ready again before its recast", off)
		}
		if !c.w.StartCast(c.sess, strike(), c.npcO, c.at(5100*time.Millisecond)) {
			t.Fatalf("called off %v: not ready after its recast", off)
		}
	}
}

// What a healer wants it for: another spell begins at once, 0.4 s after the
// start of the one called off as after any cast; without calling off, not while
// the first is on.
func TestAnotherCastBeginsOnceOneIsCalledOff(t *testing.T) {
	c := newCaster(t)
	c.w.StartCast(c.sess, strike(), c.npcO, c.at(0))
	if c.w.StartCast(c.sess, minorHeal(), c.me, c.at(500*time.Millisecond)) {
		t.Fatal("a second cast began during the first")
	}
	c.w.CancelCast(c.sess, c.at(600*time.Millisecond))
	if !c.w.StartCast(c.sess, minorHeal(), c.me, c.at(610*time.Millisecond)) {
		t.Fatal("no other cast after the first was called off")
	}

	c = newCaster(t)
	c.w.StartCast(c.sess, strike(), c.npcO, c.at(0))
	c.w.CancelCast(c.sess, c.at(100*time.Millisecond))
	if c.w.StartCast(c.sess, minorHeal(), c.me, c.at(300*time.Millisecond)) {
		t.Fatal("another cast began within 0.4 s of the first's start")
	}
	if !c.w.StartCast(c.sess, minorHeal(), c.me, c.at(410*time.Millisecond)) {
		t.Fatal("no other cast 0.4 s after the first's start")
	}
}

// Nothing to call off: no cast on, a spell whose cast time is over (it is on
// its way, and lands), an ability of no cast time, a caster who died.
func TestOnlyACastTimeIsCalledOff(t *testing.T) {
	c := newCaster(t)
	c.npc.HP, c.npc.MaxHP = 300, 300 // outlives the strike
	c.sess.SetCancelCast(true)
	if name, came := c.w.CancelCast(c.sess, c.at(0)); came != CastNone || name != "" {
		t.Fatalf("no cast on: %q, %v", name, came)
	}
	c.w.StartCast(c.sess, strike(), c.npcO, c.at(0))
	if _, came := c.w.CancelCast(c.sess, c.at(2000*time.Millisecond)); came != CastOnItsWay {
		t.Fatalf("its cast time over: %v", came)
	}
	c.tick(2600 * time.Millisecond)
	if c.npc.HP == c.npc.MaxHP {
		t.Fatal("the spell on its way did not land")
	}
	if castOver(t, c.sent()) != 0 {
		t.Fatal("a client told of a cast that was not called off")
	}

	now := strike()
	now.CastTime, now.SpellID = 0, 651
	c.w.StartCast(c.sess, now, c.npcO, c.at(10*time.Second))
	if _, came := c.w.CancelCast(c.sess, c.at(10*time.Second)); came != CastOnItsWay {
		t.Fatalf("no cast time: %v", came)
	}

	c = newCaster(t)
	c.w.StartCast(c.sess, strike(), c.npcO, c.at(0))
	c.p.HP = 0
	if _, came := c.w.CancelCast(c.sess, c.at(time.Second)); came != CastNone {
		t.Fatalf("the caster dead: %v", came)
	}
}

// Only the cast on is called off: another player's stays, and one of the
// caster's own already past its cast time and landing.
func TestCallingOffLeavesOtherCasts(t *testing.T) {
	c := newCaster(t)
	c.w.StartCast(c.sess, minorHeal(), c.me, c.at(0))
	mine := c.w.casts[0]
	other := &castState{spell: minorHeal(), caster: 4444, castEnds: c.at(9 * time.Second), lands: c.at(9 * time.Second), ends: c.at(9 * time.Second)}
	landing := &castState{spell: strike(), caster: c.p.ServerID, castEnds: c.at(0), lands: c.at(9 * time.Second), ends: c.at(0)}
	c.w.casts = append(c.w.casts, other, landing)
	c.w.CancelCast(c.sess, c.at(time.Second))
	if len(c.w.casts) != 2 || c.w.casts[0] != other || c.w.casts[1] != landing {
		t.Fatalf("left %v (its own was %p)", c.w.casts, mine)
	}
}

// Everyone who sees the caster is told, by the id each knows it by, if its
// client takes it: not one that never answered (a PS2), nor one that does not see it.
func TestTheViewersOfACastCalledOffAreTold(t *testing.T) {
	c := newCaster(t)
	join := func(id EntityID, port int, answered bool, sees uint32) *session.Session {
		s := c.w.SessionManager.CreateSession(&net.UDPAddr{IP: net.IPv4(10, 0, 0, 9), Port: port}, 1, 1, 1, 2, true)
		p := &Player{ServerID: id, Name: "Viewer", HP: 100, MaxHP: 100, X: 101, Y: 10, Z: 100}
		c.w.Players[id] = p
		s.SetECSEntity(p)
		s.SetCharacterInWorld(true)
		s.SetPlayerObjectID(0x500 + uint32(id))
		s.SetCancelCast(answered)
		if sees != 0 {
			vs := GetOrCreateVisibility(s)
			vs.ChannelEntity[0], vs.ChannelObjectID[0] = c.p.ServerID, sees
		}
		return s
	}
	vanilla, ps2, far := join(1002, 7001, true, 0x77), join(1003, 7002, false, 0x78), join(1004, 7003, true, 0)
	c.w.StartCast(c.sess, strike(), c.npcO, c.at(0))
	c.w.CancelCast(c.sess, c.at(time.Second))
	for _, v := range []struct {
		who  string
		s    *session.Session
		want uint32
	}{{"the caster, never answered", c.sess, 0}, {"vanilla", vanilla, 0x77}, {"a PS2", ps2, 0}, {"one out of sight", far, 0}} {
		var got [][]byte
		for _, m := range v.s.Queue().GetPending() {
			got = append(got, append([]byte(nil), m.Data()...))
		}
		if id := castOver(t, got); id != v.want {
			t.Fatalf("%s: told of %#x, want %#x", v.who, id, v.want)
		}
	}
}
