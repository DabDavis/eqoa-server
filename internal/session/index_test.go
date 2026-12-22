package session

import (
	"net"
	"slices"
	"sync"
	"testing"
)

type keyed struct{ entity, char uint32 }

func (k *keyed) SessionKeys() (uint32, uint32, bool) {
	if k == nil {
		return 0, 0, false
	}
	return k.entity, k.char, true
}

// A lookup answers as a walk of the sessions would: after an entity is set or
// taken off, a session filed or removed, and one filed under two keys.
func TestTheIndexFollowsTheSessions(t *testing.T) {
	m := NewManager()
	at := &net.UDPAddr{IP: net.IPv4(10, 0, 0, 1), Port: 1000}
	a := m.CreateSession(at, 1, 1, 10, 11, false)
	b := m.CreateSession(&net.UDPAddr{IP: net.IPv4(10, 0, 0, 2), Port: 1000}, 2, 2, 20, 21, false)
	want := func(step string, got []*Session, sessions ...*Session) {
		t.Helper()
		ok := len(got) == len(sessions)
		for _, s := range sessions {
			ok = ok && slices.Contains(got, s)
		}
		if !ok {
			t.Fatalf("%s: %d sessions, want %d", step, len(got), len(sessions))
		}
	}
	want("before any player", m.OfCharacter(7))
	a.SetECSEntity(&keyed{100, 7})
	want("a player set", m.OfCharacter(7), a)
	want("by entity", m.OfEntity(100), a)
	want("another's", m.OfCharacter(8))
	b.SetECSEntity(&keyed{100, 7}) // a login taking the character over
	want("on both", m.OfCharacter(7), a, b)
	a.SetECSEntity(nil)
	want("let go of", m.OfCharacter(7), b)
	b.SetECSEntity((*keyed)(nil))
	want("a nil player", m.OfCharacter(7))
	want("a nil player under no id", m.OfEntity(0))
	b.SetECSEntity(&keyed{0, 0})
	want("an id of 0 is an id", m.OfEntity(0), b)
	b.SetECSEntity(nil)
	a.SetECSEntity(&keyed{101, 9})
	m.sessions.Store(SessionKey{Addr: at.String(), InstanceID: 99}, a) // routed to under its client's instance
	want("filed twice, listed once", m.OfCharacter(9), a)
	if got := m.atAddr(at.String()); len(got) == 0 || got[0] != a {
		t.Fatalf("at its address: %v", got)
	}
	m.RemoveSessionByKey(SessionKey{Addr: at.String(), InstanceID: 99})
	m.RemoveSession(a)
	want("removed", m.OfCharacter(9))
	if got := m.atAddr(at.String()); len(got) != 0 {
		t.Fatalf("%d sessions left at its address", len(got))
	}
}

// Lookups while sessions come, go and change (run with -race), and the last
// change is seen.
func TestTheIndexUnderChange(t *testing.T) {
	m := NewManager()
	var wg sync.WaitGroup
	const each = 40
	for i := range uint32(8) {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for n := range uint32(each) {
				id := i*each + n + 1
				s := m.CreateSession(&net.UDPAddr{IP: net.IPv4(10, 1, byte(i), byte(n)), Port: 1}, id, id, 1, 2, false)
				s.SetECSEntity(&keyed{id, id})
				for _, got := range [][]*Session{m.OfCharacter(id), m.OfEntity(id)} {
					if len(got) != 1 || got[0] != s {
						t.Errorf("session %d: found %d just after it was set", id, len(got))
						return
					}
				}
				if n%2 == 0 {
					m.RemoveSession(s)
				}
			}
		}()
	}
	wg.Wait()
	for id := range uint32(8 * each) {
		n := id % each
		if got := len(m.OfCharacter(id + 1)); got != int(n%2) {
			t.Fatalf("character %d: %d sessions", id+1, got)
		}
	}
}
