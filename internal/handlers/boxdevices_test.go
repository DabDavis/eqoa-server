package handlers

import (
	"bytes"
	"fmt"
	"net"
	"path/filepath"
	"testing"
	"time"

	"github.com/eqoa/server/internal/database"
	"github.com/eqoa/server/internal/entity"
	"github.com/eqoa/server/internal/protocol"
	"github.com/eqoa/server/internal/session"
)

func deviceAnswer(version byte, id []byte) []byte { return append([]byte{version, 0, 0, 0}, id...) }

// The id is kept as a hash, the same for the same id; what does not read, and
// no id at all, is none.
func TestDeviceOf(t *testing.T) {
	a, b := []byte("0123456789abcdef"), []byte("0123456789abcdeg")
	d := deviceOf(deviceAnswer(1, a))
	if len(d) != 16 || d != deviceOf(deviceAnswer(1, a)) || d == deviceOf(deviceAnswer(1, b)) {
		t.Errorf("device %q", d)
	}
	if d != deviceOf(append(deviceAnswer(1, a), deviceTag[:]...)) {
		t.Error("the tag changes the device")
	}
	for _, bad := range [][]byte{nil, {1, 0, 0, 0}, deviceAnswer(1, a[:15]), deviceAnswer(2, a), deviceAnswer(1, make([]byte, 16)), deviceAnswer(1, bytes.Repeat([]byte{0xFF}, 16))} {
		if got := deviceOf(bad); got != "" {
			t.Errorf("% x is %q", bad, got)
		}
	}
}

func onDevice(id uint32, account int, device string) BoxedCharacter {
	c := boxed(id, account, "home", 0)
	c.Device = device
	return c
}

// A house of two on two devices is two players, one player's accounts on one
// device one; no device joins no one, and an exempt account only itself. The
// control: by the address they are all one.
func TestBoxDevicePlayers(t *testing.T) {
	all := []BoxedCharacter{
		onDevice(1, 10, "pc"), onDevice(2, 11, "pc"), onDevice(3, 12, "laptop"), onDevice(4, 12, "laptop"),
		onDevice(5, 13, ""), onDevice(6, 14, ""),
	}
	if got := boxGroups(boxDevicePlayers(all, nil)); got != "C1, C2 | C3, C4 | C5 | C6" {
		t.Errorf("by device: %s", got)
	}
	if got := boxGroups(boxDevicePlayers(all, map[int]string{11: "a sister"})); got != "C3, C4 | C1 | C2 | C5 | C6" {
		t.Errorf("one exempt: %s", got)
	}
	if got := boxGroups(boxPlayers(all, nil)); got != "C1, C2, C3, C4, C5, C6" {
		t.Errorf("by address: %s", got)
	}
}

// Two devices on one address are a party when they stand together
// and fight the same or came together, after ten minutes; not when they are
// apart, fight their own, are on two addresses or one is exempt.
func TestBoxParties(t *testing.T) {
	type state struct {
		x           float64
		fightA      string
		fightB      string
		addrB       string
		lateSeconds int
		exempt      map[int]string
		restarted   bool
	}
	run := func(s state, passes int) int {
		var w boxWatch
		start := time.Unix(1798800000, 0)
		if s.restarted {
			w.look(start, nil) // a restart just before both came
		} else {
			w.look(start.Add(-boxSettle), nil)
		}
		var all []BoxedCharacter
		for i := 1; i <= passes; i++ {
			a, b := onDevice(1, 10, "pc"), onDevice(2, 11, "laptop")
			a.Fighting, b.Fighting, b.X, b.addr = s.fightA, s.fightB, s.x, s.addrB
			all = []BoxedCharacter{a}
			if i*5 > s.lateSeconds {
				all = append(all, b)
			}
			w.look(start.Add(time.Duration(i)*boxingEvery), all)
		}
		return len(w.parties(boxDevicePlayers(all, s.exempt), s.exempt))
	}
	late := 300 // came five minutes after
	for _, c := range []struct {
		name string
		s    state
		n    int
		want int
	}{
		{"came together, beside each other", state{x: 20, addrB: "home"}, 130, 1},
		{"came back together after a restart", state{x: 20, addrB: "home", restarted: true}, 200, 0},
		{"before ten minutes", state{x: 20, addrB: "home"}, 100, 0},
		{"came apart, the same fights", state{x: 20, fightA: "a bear", fightB: "a bear", addrB: "home", lateSeconds: late}, 200, 1},
		{"came apart, their own fights", state{x: 20, fightA: "a bear", fightB: "a wolf", addrB: "home", lateSeconds: late}, 200, 0},
		{"came apart, no fights", state{x: 20, addrB: "home", lateSeconds: late}, 200, 0},
		{"far apart", state{x: 500, fightA: "a bear", fightB: "a bear", addrB: "home"}, 200, 0},
		{"two addresses", state{x: 20, addrB: "elsewhere"}, 200, 0},
		{"an address not told", state{x: 20}, 200, 0},
		{"one exempt", state{x: 20, addrB: "home", exempt: map[int]string{11: "a son"}}, 200, 0},
	} {
		if got := run(c.s, c.n); got != c.want {
			t.Errorf("%s: %d parties, want %d", c.name, got, c.want)
		}
	}
	// those there as the watch began (a restart) did not come together
	var w boxWatch
	all := []BoxedCharacter{onDevice(1, 10, "pc"), onDevice(2, 11, "laptop")}
	for i := range 200 {
		w.look(time.Unix(int64(1798800000+5*i), 0), all)
	}
	if got := w.parties(boxDevicePlayers(all, nil), nil); len(got) != 0 {
		t.Errorf("after a restart: %+v", got)
	}
	w.look(time.Unix(1798900000, 0), all[:1])
	if len(w.pairs) != 0 || len(w.came) != 1 {
		t.Errorf("one left, still kept: %v %v", w.pairs, w.came)
	}
}

// The whole of it: the offer, the answer, and a house told apart, while a rule
// still goes by the connection.
func TestBoxingByDevice(t *testing.T) {
	db, err := database.NewSQLite(filepath.Join(t.TempDir(), "box.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	w, mgr := entity.NewWorld(), session.NewManager()
	w.SessionManager = mgr
	h := NewSupportHandler(w, nil)
	put := func(n uint32, account int, id string) {
		s := mgr.CreateSession(&net.UDPAddr{IP: net.IPv4(192, 0, 2, 7), Port: 7000 + int(n)}, n, n, uint16(n), 2, true)
		s.SetAccountID(account)
		p := &entity.Player{ServerID: entity.EntityID(1000 + n), CharServerID: n, AccountID: account, Name: fmt.Sprint("C", n), X: 100, Z: 100, HP: 10}
		w.Players[p.ServerID] = p
		s.SetECSEntity(p)
		s.SetCharacterInWorld(true)
		SendDeviceOffer(s)
		if ops := queuedOps(s); len(ops) != 1 || ops[0] != protocol.OpcodeDevice {
			t.Fatalf("the offer: %v", ops)
		}
		if id != "" {
			if err := h.handleDevice(s, incoming(protocol.OpcodeDevice, deviceAnswer(1, []byte(id)))); err != nil {
				t.Fatal(err)
			}
		}
	}
	put(1, 21, "the-first-pc-000")
	put(2, 22, "the-first-pc-000")
	put(3, 23, "the-laptop-00000")
	put(4, 24, "")
	b := NewBoxing(db, w, func(a *net.UDPAddr) net.IP { return a.IP }, nil, nil)
	d, err := b.Devices(false)
	if err != nil || boxGroups(d.Players) != "C1, C2 | C3 | C4" || d.NoDevice != 1 || d.All != 4 || d.Sizes() != [5]int{2, 1, 0, 0, 0} {
		t.Fatalf("by device: %+v %v", d, err)
	}
	if n, err := b.Sizes(); err != nil || n != [5]int{0, 0, 0, 1, 0} {
		t.Fatalf("by connection: %v %v", n, err)
	}
	b.look(time.Now())
	b.sayDevices()
}
