package handlers

import (
	"encoding/binary"
	"testing"

	"github.com/eqoa/server/internal/protocol"
	"github.com/eqoa/server/internal/session"
)

// gear is s's client inspecting the player of id: the answer's status, name
// and items (status -1: nothing answered).
func (w *linkWorld) gear(s *session.Session, id uint32) (status int, name string, items []inspectItem) {
	w.t.Helper()
	if err := w.h.HandleInspectAsk(s, incoming(protocol.OpcodeInspectAsk, u32b(id))); err != nil {
		w.t.Fatal(err)
	}
	status = -1
	for _, m := range drain(s) {
		if protocol.GameOpcode(binary.LittleEndian.Uint16(m)) != protocol.OpcodeInspectGear {
			w.t.Fatalf("an inspect answered with % x", m)
		}
		if got := binary.LittleEndian.Uint32(m[2:]); got != id {
			w.t.Fatalf("the answer to %d names %d", id, got)
		}
		status, m = int(m[6]), m[7:]
		if status != 1 {
			if len(m) != 0 {
				w.t.Fatalf("status %d with % x after it", status, m)
			}
			continue
		}
		n := int(m[0])
		name, m = string(m[1:1+n]), m[1+n:]
		count := int(m[0])
		m = m[1:]
		for range count {
			it := inspectItem{slot: m[0], link: binary.LittleEndian.Uint32(m[1:])}
			l := int(m[5])
			it.name, m = string(m[6:6+l]), m[6+l:]
			items = append(items, it)
		}
		if len(m) != 0 {
			w.t.Fatalf("% x left after the items", m)
		}
	}
	return status, name, items
}

// Heirloom petition 4854: a player inspects another it sees, and is sent its
// worn items, each in its slot's order as an item link whose record a click
// asks for as a chat link's (the very record); what it carries and its bank
// are not sent. The controls: a player in another world, out of reach or a
// hidden GM answers 0; a client that takes no links is not answered.
func TestInspectSendsTheWornGearAsLinks(t *testing.T) {
	w := newLinkWorld(t)
	alice, pa := w.join(1, "Alice", 25000, 16000, 0)
	alice.SetItemLinks(true)
	bob, pb := w.join(2, "Bob", 25010, 16000, 0)
	helm := w.own(pb.CharServerID, w.item("Iron Helm", 1, 50, 2), 1, 50, 0)
	sword := w.own(pb.CharServerID, w.item("Rusty Sword", 1, 50, 5), 1, 40, 0)
	w.own(pb.CharServerID, w.item("Carried Ruby", 1, 0, 0), 1, 0, 0)
	w.own(pb.CharServerID, w.item("Banked Cloak", 1, 0, 0), 1, 0, 1)
	for _, e := range []struct{ id, slot int }{{sword, 14}, {helm, 2}} {
		if err := w.inv.SetEquipLoc(pb.CharServerID, e.id, e.slot); err != nil {
			t.Fatal(err)
		}
	}
	id := w.gw.IDSeenBy(alice, pb)

	status, name, items := w.gear(alice, id)
	if status != 1 || name != "Bob" || len(items) != 2 {
		t.Fatalf("status %d, %q, %+v; want Bob's two worn items", status, name, items)
	}
	if items[0].slot != 2 || items[0].name != "Iron Helm" || items[1].slot != 14 || items[1].name != "Rusty Sword" {
		t.Errorf("items %+v, want the helm (2) then the sword (14)", items)
	}
	for _, it := range items {
		row, err := w.inv.GetCharItem(pb.CharServerID, map[string]int{"Iron Helm": helm, "Rusty Sword": sword}[it.name])
		if err != nil {
			t.Fatal(err)
		}
		if st, rec := w.ask(alice, it.link); st != 1 || string(rec) != string(recordOf(row, it.link)) {
			t.Errorf("%s's link %d asked: status %d, not its record", it.name, it.link, st)
		}
	}
	if st, _, again := w.gear(alice, id); st != 1 || again[0].link != items[0].link {
		t.Errorf("asked again: %d %+v, want the same links", st, again)
	}
	if st, _, _ := w.gear(bob, w.gw.IDSeenBy(bob, pa)); st != -1 {
		t.Errorf("a client without links answered %d", st)
	}

	pb.X = 25000 + inspectReach + 1
	if st, _, _ := w.gear(alice, id); st != 0 {
		t.Errorf("out of reach: status %d", st)
	}
	pb.X = 25010
	pb.GMHidden = true
	if st, _, _ := w.gear(alice, id); st != 0 {
		t.Errorf("a hidden GM: status %d", st)
	}
	pb.GMHidden = false
	pb.World = 3
	if st, _, _ := w.gear(alice, id); st != 0 {
		t.Errorf("another world: status %d", st)
	}
}
