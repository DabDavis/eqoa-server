package handlers

import (
	"net"
	"testing"

	"github.com/eqoa/server/internal/session"
)

// An account's characters are counted whatever their clients; the fifth waits,
// one taken back from the account's own window does not, and no limit is none.
func TestAccountLimit(t *testing.T) {
	m := session.NewManager()
	SetAccountLimit(4)
	t.Cleanup(func() { SetAccountLimit(0) })
	in := func(n, account int, char uint32, playing bool) *session.Session {
		// every other one through the web relay's own address
		ip := net.IPv4(127, 0, 0, 1)
		if n%2 == 0 {
			ip = net.IPv4(192, 0, 2, byte(n))
		}
		s := m.CreateSession(&net.UDPAddr{IP: ip, Port: 9000 + n}, uint32(n), uint32(n), uint16(n), 2, true)
		s.SetAccountID(account)
		if playing {
			s.SetCharacterServerID(char)
			s.SetState(session.StateInGame)
			s.SetInGame(true)
		}
		return s
	}
	for i := 1; i <= 3; i++ {
		in(i, 7, uint32(100+i), true)
	}
	in(20, 8, 200, true) // another account's
	next := in(5, 7, 0, false)
	if accountFull(m, next, 105) {
		t.Fatal("the fourth was refused")
	}
	in(4, 7, 104, true)
	if !accountFull(m, next, 105) {
		t.Fatal("a fifth got in")
	}
	if accountFull(m, next, 102) {
		t.Fatal("its own character was not given back")
	}
	if accountFull(m, in(21, 8, 0, false), 201) {
		t.Fatal("another account was refused")
	}
	SetAccountLimit(0)
	if accountFull(m, next, 105) {
		t.Fatal("no limit refused one")
	}
}
