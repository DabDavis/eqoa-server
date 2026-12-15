package handlers

import (
	"bytes"
	"encoding/binary"
	"fmt"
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

// The stats page goes only to a client that offers it (2): one of 1 refuses a
// state with a page it does not know (Heirloom petition 4694).
func TestMercMenuStatsPage(t *testing.T) {
	r, m, _ := newMercFixture(t)
	m.hireWith(r.anna, r.pa, 9, 0, 0, -1)
	h := NewMercWindowHandler(r.gw, m)
	state := func(offer byte) []byte {
		t.Helper()
		r.drain()
		h.HandleMenuOffer(r.anna, incoming(protocol.OpcodeMercMenuOffer, []byte{offer}))
		h.HandleMenuAsk(r.anna, incoming(protocol.OpcodeMercMenuAsk, []byte{1, 0}))
		all := queuedWhole(r.anna, protocol.OpcodeMercMenuState)
		if len(all) == 0 {
			t.Fatalf("offer %d: no state", offer)
		}
		return all[len(all)-1]
	}
	if s := state(1); bytes.Contains(s, []byte("Arcane resist")) {
		t.Error("the stats sent to a client without their page")
	}
	s := state(2)
	info := r.gw.MercInfosOf(r.anna)[0]
	for _, want := range []string{"Health", fmt.Sprintf("%d / %d", info.HP, info.MaxHP), "Power", "Armor", "Stamina", "Arcane resist"} {
		if !bytes.Contains(s, []byte(want)) {
			t.Errorf("no %q in the state", want)
		}
	}
	if info.Stats[1] <= 0 {
		t.Errorf("stamina %d", info.Stats[1])
	}
	if !r.anna.Keep().MercMenuStats {
		t.Error("the page is forgotten over a keep restart")
	}
}

// A merc's starting set has bracers or a bracelet, never both, as a player
// wears them (Heirloom petition 4697).
func TestMercStartingSetForearms(t *testing.T) {
	_, m, _ := newMercFixture(t)
	worn, err := m.heirlooms(0, 0, 0, 60)
	if err != nil {
		t.Fatal(err)
	}
	slots := map[int]int{}
	for _, e := range worn {
		slots[e.EquipLoc]++
	}
	if slots[8] != 1 || slots[6] != 0 {
		t.Errorf("bracers %d, bracelets %d; want 1 and 0", slots[8], slots[6])
	}
}
