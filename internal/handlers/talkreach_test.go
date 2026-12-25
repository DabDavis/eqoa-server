package handlers

import (
	"net"
	"path/filepath"
	"strings"
	"testing"

	"github.com/eqoa/server/internal/database"
	"github.com/eqoa/server/internal/entity"
	"github.com/eqoa/server/internal/protocol"
	"github.com/eqoa/server/internal/session"
)

// An npctalkreach row narrows where its NPC is talked to from: a quest's "?"
// inside a tomb answers from inside, not from the ramp before the opening nor
// from the mound above, though both are within InteractRange. An NPC with no
// row is talked to from the usual range, and a row deleted gives it back.
func TestATombIsTalkedToFromInsideAlone(t *testing.T) {
	db, err := database.NewSQLite(filepath.Join(t.TempDir(), "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := db.Exec(`INSERT INTO npctalkreach (npc_row, reach, height) VALUES (800, 4.5, 3)`); err != nil {
		t.Fatal(err)
	}
	w := entity.NewWorld()
	mgr := session.NewManager()
	w.SessionManager = mgr
	for _, id := range []entity.EntityID{800, 801} {
		w.NPCs[id] = &entity.NPC{ServerID: id, Name: "?", NPCType: 0x80, X: 100, Y: 67, Z: 200}
	}
	if n, err := w.LoadTalkReach(db); err != nil || n != 1 {
		t.Fatalf("LoadTalkReach: %d, %v; want 1 row", n, err)
	}
	h := NewInteractHandler(mgr)
	h.SetGameWorld(w)
	port := 0
	refused := func(npc entity.EntityID, dx, dy, dz float32) bool {
		t.Helper()
		port++
		s := mgr.CreateSession(&net.UDPAddr{IP: net.IPv4(10, 0, 0, byte(port)), Port: 7000 + port}, uint32(port), 1, 1, 2, true)
		p := &entity.Player{ServerID: entity.EntityID(1000 + port), Name: "Digger", X: 100 + dx, Y: 67 + dy, Z: 200 + dz}
		w.Players[p.ServerID] = p
		s.SetECSEntity(p)
		s.SetCharacterInWorld(true)
		vs := entity.GetOrCreateVisibility(s)
		vs.ChannelEntity[1], vs.ChannelObjectID[1] = npc, 100002
		msg := protocol.NewMessage(protocol.MessageTypeReliable, protocol.OpcodeInteract)
		msg.SetData([]byte{0xA2, 0x86, 0x01, 0x00})
		if err := h.HandleInteract(s, msg); err != nil {
			t.Fatal(err)
		}
		for _, m := range s.Queue().GetPending() {
			if strings.Contains(strings.ReplaceAll(string(m.Data()), "\x00", ""), talkOutOfReachLine) {
				return true
			}
		}
		return false
	}
	for _, c := range []struct {
		where      string
		dx, dy, dz float32
		tomb, open bool // refused by the one with a row, by the one without
	}{
		{"beside it", 0, 0, -3, false, false},
		{"the chamber's back", 0, 0, 4.4, false, false},
		{"the ramp before the opening", 0, 1, -5.2, true, false},
		{"on the mound above", 0, 7, 0, true, false},
		{"far off", 0, 0, -11, true, true},
	} {
		if got := refused(800, c.dx, c.dy, c.dz); got != c.tomb {
			t.Errorf("%s: the tomb's refused = %v, want %v", c.where, got, c.tomb)
		}
		if got := refused(801, c.dx, c.dy, c.dz); got != c.open {
			t.Errorf("%s: the ordinary one's refused = %v, want %v", c.where, got, c.open)
		}
	}
	if _, err := db.Exec(`DELETE FROM npctalkreach`); err != nil {
		t.Fatal(err)
	}
	if _, err := w.LoadTalkReach(db); err != nil {
		t.Fatal(err)
	}
	if refused(800, 0, 7, 0) {
		t.Error("its row deleted, it still refuses a talk within InteractRange")
	}
}
