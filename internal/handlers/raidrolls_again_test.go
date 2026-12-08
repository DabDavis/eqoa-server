package handlers

import (
	"encoding/binary"
	"fmt"
	"testing"
	"time"

	"github.com/eqoa/server/internal/database"
	"github.com/eqoa/server/internal/entity"
	"github.com/eqoa/server/internal/protocol"
	"github.com/eqoa/server/internal/session"
)

// rollWindows is the rolls session i was sent as windows (0x7E45), each "id:seconds",
// drained.
func (r *raidLootRig) rollWindows(i int) []string {
	var out []string
	for _, m := range r.msgs(i) {
		if opOf(m) == protocol.OpcodeRaidRoll {
			out = append(out, fmt.Sprintf("%d:%d", binary.LittleEndian.Uint32(m[2:]), binary.LittleEndian.Uint16(m[6:])))
		}
	}
	return out
}

// A seat keeps its roll until it chooses or the roll ends, wherever it is (the owner,
// 2026-12-07: a roll must "pop up and persist whereever they are, even if they die, until
// they roll / pass"), and a client that answers the raid offer again, at a login, is
// offered each roll it has not answered with its seconds left. The controls: the roll it
// answered, a client with no windows, a client whose character holds no seat, and a roll
// whose time is up are offered nothing.
func TestALoginIsOfferedItsOpenRollsAgain(t *testing.T) {
	r := newRaidLootRig(t, 4)
	r.item("Fine Steel Sword", 1, 12, 0, 5, 0, 1)
	r.item("Ring of Vox", 1, 7, 1, 0, 0, 1)
	r.windows[r.sess[1]] = true
	r.windows[r.sess[3]] = true
	r.kill(entity.LootNeedGreed, 3) // Rd fought elsewhere: no seat
	sword, ring := r.rollOf("Fine Steel Sword"), r.rollOf("Ring of Vox")
	if sword == nil || ring == nil {
		t.Fatal("no rolls")
	}
	if got := r.rollWindows(1); len(got) != 2 {
		t.Fatalf("Rb's first offer: %v", got)
	}
	r.dice = []int{40}
	r.f.h.RaidRollChoice(r.sess[1], sword.id, rollGreed)
	r.drain()

	// Rb relogs 30 seconds on: its client answers the raid offer again
	r.now = r.now.Add(30 * time.Second)
	r.f.h.OfferOpenRolls(r.sess[1])
	if got, want := fmt.Sprint(r.rollWindows(1)), fmt.Sprintf("[%d:105]", ring.id); got != want {
		t.Fatalf("Rb offered again %s, want the ring's alone with 135 - 30 seconds %s", got, want)
	}
	// and it may still choose on it
	r.dice = []int{7}
	r.f.h.RaidRollChoice(r.sess[1], ring.id, rollNeed)
	if s := seatOf(ring, r.p[1].CharServerID); s == nil || s.choice != rollNeed || s.roll != 7 {
		t.Fatalf("Rb's choice on the ring: %+v", s)
	}
	r.drain()

	// the controls
	r.f.h.OfferOpenRolls(r.sess[1])
	if got := r.rollWindows(1); len(got) != 0 {
		t.Errorf("both answered, Rb offered %v", got)
	}
	r.f.h.OfferOpenRolls(r.sess[0])
	if m := r.msgs(0); len(m) != 0 {
		t.Errorf("Ann's client shows no windows, yet was sent %d messages", len(m))
	}
	r.f.h.OfferOpenRolls(r.sess[3])
	if got := r.rollWindows(3); len(got) != 0 {
		t.Errorf("Rd holds no seat, yet was offered %v", got)
	}
	r.windows[r.sess[2]] = true
	r.now = ring.ends
	r.f.h.OfferOpenRolls(r.sess[2])
	if got := r.rollWindows(2); len(got) != 0 {
		t.Errorf("the rolls' time up, Rc offered %v", got)
	}
}

// The raid's answer of a client that shows the windows (0x7E43 1, at each login) is what
// offers it its open rolls again; an answer of 0 (no windows) offers nothing (the control).
func TestTheRaidAnswerOffersTheOpenRollsAgain(t *testing.T) {
	c := newChatWorld(t)
	alice, pa := c.join(1, "Alice", 25000, 16000, 0)
	loot := NewNPCWindowHandler(nil, nil)
	loot.playerOf = c.gw.SessionPlayer
	loot.raid.windows = func(s *session.Session) bool { return c.gw.RaidWindows(c.gw.SessionPlayer(s)) }
	rec := database.CharInventoryEntry{StackLeft: 1}
	rec.Pattern.ItemName = "Ring of Vox"
	loot.loots().rolls[5] = &lootRoll{id: 5, item: &heldItem{rec: rec}, ends: time.Now().Add(time.Minute),
		seats: []*rollSeat{{RaidSeat: entity.RaidSeat{ServerID: pa.CharServerID, Name: pa.Name}, mayNeed: true}}}
	r := NewRegistry()
	NewRaidHandler(c.gw, loot).RegisterHandlers(r)
	answer, ok := r.Get(protocol.OpcodeRaidAnswer)
	if !ok {
		t.Fatal("no raid answer handler")
	}
	rolls := func() (ids []uint32) {
		for _, m := range alice.Queue().GetPending() {
			if d := m.Data(); opOf(d) == protocol.OpcodeRaidRoll {
				ids = append(ids, binary.LittleEndian.Uint32(d[2:]))
			}
		}
		return ids
	}
	flushQueue(alice)
	if err := answer(alice, incoming(protocol.OpcodeRaidAnswer, []byte{0})); err != nil {
		t.Fatal(err)
	}
	if got := rolls(); len(got) != 0 {
		t.Fatalf("an answer of 0 was offered rolls %v", got)
	}
	if err := answer(alice, incoming(protocol.OpcodeRaidAnswer, []byte{1})); err != nil {
		t.Fatal(err)
	}
	if got := rolls(); fmt.Sprint(got) != "[5]" {
		t.Fatalf("a login's answer was offered %v, want roll 5", got)
	}
}

// seatOf is roll x's seat of character char, or nil.
func seatOf(x *lootRoll, char uint32) *rollSeat {
	for _, s := range x.seats {
		if s.ServerID == char {
			return s
		}
	}
	return nil
}
