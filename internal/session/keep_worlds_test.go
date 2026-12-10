package session_test

import (
	"net"
	"slices"
	"testing"

	"github.com/eqoa/server/internal/session"
)

// servedAs makes the server's own worlds these slots and CRCs for the test (handlers.SetServerWorlds sets the
// hooks in the server).
func servedAs(t *testing.T, crcs map[uint8]uint32) {
	t.Helper()
	oldSlots, oldCRC := session.ServerWorldSlots, session.ServerWorldCRC
	t.Cleanup(func() { session.ServerWorldSlots, session.ServerWorldCRC = oldSlots, oldCRC })
	session.ServerWorldSlots = func() []uint8 {
		var out []uint8
		for w := range crcs {
			out = append(out, w)
		}
		slices.Sort(out)
		return out
	}
	session.ServerWorldCRC = func(slot uint8) (uint32, bool) {
		c, ok := crcs[slot]
		return c, ok
	}
}

// keptHolding is a session in the world whose client took the server's worlds and holds these.
func keptHolding(taken bool, held ...uint8) *session.Session {
	m := session.NewManager()
	s := m.CreateSession(&net.UDPAddr{IP: net.IPv4(198, 51, 100, 9), Port: 40125}, 0x2EC7D063, 0x2EC7D063, 0x1236, 0xB993, false)
	m.PromoteSessionToMaster(s, 500000044)
	s.SetState(session.StateInGame)
	if taken {
		s.TakeServerWorlds()
	}
	s.SetServerWorlds(held)
	return s
}

// A kept client that took the server's worlds is offered them again after a restart that added one or rebuilt one
// (Icetomb's arena, world 20, came in a restart its GM was kept through: refused at its door until a new login),
// and only then: not after a restart with the same worlds, not a client that could not build one of them (it
// would be sent them at every restart), not a PS2 that never took them, and once.
func TestAKeptClientIsSentTheServersWorldsAgainWhenTheyChanged(t *testing.T) {
	before := map[uint8]uint32{10: 0xB6D94C34, 19: 0x80A99EAD}
	cases := []struct {
		name  string
		taken bool
		held  []uint8
		after map[uint8]uint32
		again bool
		holds []uint8
	}{
		{"a world added", true, []uint8{10, 19}, map[uint8]uint32{10: 0xB6D94C34, 19: 0x80A99EAD, 20: 0xEFA6F333}, true, []uint8{10, 19}},
		{"a world rebuilt", true, []uint8{10, 19}, map[uint8]uint32{10: 0xB6D94C34, 19: 0x12345678}, true, []uint8{10}},
		{"a world gone", true, []uint8{10, 19}, map[uint8]uint32{10: 0xB6D94C34}, true, []uint8{10, 19}},
		{"the same worlds", true, []uint8{10, 19}, before, false, []uint8{10, 19}},
		{"one it could not build, the same worlds", true, []uint8{10}, before, false, []uint8{10}},
		{"a client that never took them", false, nil, map[uint8]uint32{10: 0xB6D94C34, 19: 0x80A99EAD, 20: 0xEFA6F333}, false, nil},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			servedAs(t, before)
			k := keptHolding(c.taken, c.held...).Keep()
			if c.taken && !slices.Equal(k.ServedWorlds, []uint8{10, 19}) {
				t.Fatalf("kept as served %v, want [10 19]", k.ServedWorlds)
			}
			servedAs(t, c.after)
			r, err := session.NewManager().Resume(k)
			if err != nil {
				t.Fatal(err)
			}
			if got := r.TakeServerWorldsResend(); got != c.again {
				t.Fatalf("sent again %v, want %v", got, c.again)
			}
			if r.TakeServerWorldsResend() {
				t.Fatal("sent again twice")
			}
			if got := r.ServerWorlds(); !slices.Equal(got, c.holds) {
				t.Fatalf("holds %v, want %v", got, c.holds)
			}
		})
	}
}

// A snapshot from a server before the served worlds were kept is sent them again when a world served now is not one
// its client holds (the restart that brings this in with a new world), and not when it holds every one.
func TestAnOlderSnapshotIsSentTheWorldsItLacks(t *testing.T) {
	for _, c := range []struct {
		held  []uint8
		again bool
	}{{[]uint8{10, 19}, true}, {[]uint8{10, 19, 20}, false}} {
		servedAs(t, map[uint8]uint32{10: 0xB6D94C34, 19: 0x80A99EAD, 20: 0xEFA6F333})
		k := keptHolding(true, c.held...).Keep()
		k.ServedWorlds, k.ServedWorldCRCs = nil, nil // an older build's file
		r, err := session.NewManager().Resume(k)
		if err != nil {
			t.Fatal(err)
		}
		if got := r.TakeServerWorldsResend(); got != c.again {
			t.Fatalf("held %v: sent again %v, want %v", c.held, got, c.again)
		}
	}
}
