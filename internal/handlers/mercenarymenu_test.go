package handlers

import (
	"bytes"
	"encoding/binary"
	"testing"

	"github.com/eqoa/server/internal/entity"
	"github.com/eqoa/server/internal/protocol"
)

func TestMercNativeMenu(t *testing.T) {
	r, m, db := newMercFixture(t)
	m.hireWith(r.anna, r.pa, 9, 0, 0, -1)
	h := NewMercWindowHandler(r.gw, m)
	r.drain()
	request := func(op byte, fields []byte) {
		t.Helper()
		d := append([]byte{1, op}, fields...)
		if err := h.HandleMenuAsk(r.anna, incoming(protocol.OpcodeMercMenuAsk, d)); err != nil {
			t.Fatal(err)
		}
	}
	request(0, nil)
	if len(queuedWhole(r.anna, protocol.OpcodeMercMenuState)) != 0 {
		t.Fatal("menu sent without negotiation")
	}
	h.HandleMenuOffer(r.anna, incoming(protocol.OpcodeMercMenuOffer, []byte{1}))
	if !r.anna.MercMenu() || !r.anna.Keep().MercMenu {
		t.Fatal("menu negotiation not kept")
	}
	request(0, nil)
	states := queuedWhole(r.anna, protocol.OpcodeMercMenuState)
	if len(states) != 1 || len(states[0]) < 18 || states[0][2] != 1 || states[0][5] != 1 {
		t.Fatalf("no populated menu: %v", states)
	}
	if len(states[0]) <= 128 || !bytes.Contains(states[0], []byte("Surname")) {
		t.Fatal("the full build page was truncated from the menu state")
	}
	row, _, _ := db.Merc(r.pa.CharServerID, 1)
	r.anna.SetVisibilityState(&entity.VisibilityState{ChannelEntity: []entity.EntityID{r.gw.MercOf(r.anna)}, ChannelObjectID: []uint32{123456}})
	request(0, nil)
	states = queuedWhole(r.anna, protocol.OpcodeMercMenuState)
	if got := binary.LittleEndian.Uint32(states[len(states)-1][14:18]); got != 123456 {
		t.Fatalf("preview used internal entity ID instead of the client's object ID: %d", got)
	}
	set := func(token uint64, name string, field byte, value string) {
		fields := make([]byte, 8)
		binary.LittleEndian.PutUint64(fields, token)
		fields = append(fields, byte(len(name)))
		fields = append(fields, name...)
		fields = append(fields, field, byte(len(value)))
		fields = append(fields, value...)
		request(1, fields)
	}
	token := uint64(row.Hired.UnixNano())
	set(token, row.Name, 3, "Offensive")
	got, _, _ := db.Merc(r.pa.CharServerID, 1)
	if !got.Offensive {
		t.Fatal("healer mode was not persisted")
	}
	set(token, row.Name, 3, "made-up mode")
	got, _, _ = db.Merc(r.pa.CharServerID, 1)
	if !got.Offensive {
		t.Fatal("invalid choice changed the mode")
	}
	set(token+1, row.Name, 3, "Defensive")
	got, _, _ = db.Merc(r.pa.CharServerID, 1)
	if !got.Offensive {
		t.Fatal("stale hire changed the current mercenary")
	}
	set(token, "AnotherHire", 3, "Defensive")
	got, _, _ = db.Merc(r.pa.CharServerID, 1)
	if !got.Offensive {
		t.Fatal("wrong identity changed the hire")
	}
	set(token, row.Name, 3, "Defensive")
	got, _, _ = db.Merc(r.pa.CharServerID, 1)
	if got.Offensive {
		t.Fatal("defensive choice failed")
	}
	set(token, row.Name, 2, "Camp")
	set(token, row.Name, 2, "Camp")
	info := r.gw.MercInfosOf(r.anna)
	if len(info) != 1 || !info[0].Camp {
		t.Fatal("retrying Camp broke the camp")
	}
	set(token, row.Name, 2, "Follow")
	if r.gw.MercInfosOf(r.anna)[0].Camp {
		t.Fatal("Follow failed to leave camp")
	}
}
