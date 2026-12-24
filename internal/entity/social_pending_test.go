package entity

import (
	"bytes"
	"net"
	"testing"

	"github.com/eqoa/server/internal/database"
	"github.com/eqoa/server/internal/session"
)

// socialJoin is one more player in the world, with a session the manager knows.
func socialJoin(w *World, port int, id uint32, name string) *session.Session {
	s := w.SessionManager.CreateSession(&net.UDPAddr{IP: net.IPv4(127, 0, 0, 1), Port: port}, uint32(port), uint32(port), 1, 1, true)
	w.CreatePlayer(s, &database.CharacterRecord{ServerID: id, CharName: name, Level: 3, TClass: 6, Race: 2, X: 100, Y: 54, Z: 100})
	return s
}

// Two asked before either answers: both accepts count, in either order. One
// request kept per asker lost every accept but the last asked's, unsaid
// (Slagbreath, 2026-12-24: "added at least 4 folks that accepted, why is list
// empty").
func TestBuddyRequestsToSeveralAtOnce(t *testing.T) {
	w, a, b := socialPair(t)
	c := socialJoin(w, 20003, 41, "Third")
	w.BuddyAdd(a, "Friend")
	w.BuddyAdd(a, "Third")
	w.BuddyAnswer(b, 7, true, 0)
	w.BuddyAnswer(c, 7, true, 0)
	if n := w.SendBuddyList(a); n != 2 {
		t.Errorf("the asker has %d buddies, want 2", n)
	}
	if n, m := w.SendBuddyList(b), w.SendBuddyList(c); n != 1 || m != 1 {
		t.Errorf("those asked have %d and %d, want 1 each", n, m)
	}
	// each answered once: a second accept does nothing
	sent(a)
	w.BuddyAnswer(b, 7, true, 0)
	if got := sent(a); len(got) != 0 {
		t.Errorf("a second accept sent %x", got)
	}
}

// A buddy coming into the world or leaving it is told to those who list it,
// and to nobody else.
func TestBuddyComesAndGoes(t *testing.T) {
	w, a, b := socialPair(t)
	other := socialJoin(w, 20003, 41, "Third")
	w.BuddyAdd(a, "Friend")
	w.BuddyAnswer(b, 7, true, 0)
	sent(a)
	sent(other)
	rec := func(online byte) []byte {
		return []byte{0xD5, 0x03, 80, 6, 0, 0, 0, 'F', 'r', 'i', 'e', 'n', 'd', 12, 4, 6, online, 0, 0, 0, 0}
	}
	w.RemovePlayerBySession(b)
	if got := sent(a); len(got) != 1 || !bytes.Equal(got[0], rec(0)) {
		t.Errorf("as it left: %x, want %x", got, rec(0))
	}
	b = socialJoin(w, 20004, 40, "Friend")
	w.SendBuddyList(b)
	if got := sent(a); len(got) != 1 || !bytes.Equal(got[0], rec(1)) {
		t.Errorf("as it came: %x, want %x", got, rec(1))
	}
	if got := sent(other); len(got) != 0 {
		t.Errorf("one who does not list it was told %x", got)
	}
	// taken off the asker's list: told no more, though the other list keeps it
	w.BuddyRemove(a, 40)
	sent(a)
	w.RemovePlayerBySession(b)
	if got := sent(a); len(got) != 0 {
		t.Errorf("told of one it removed: %x", got)
	}
}
