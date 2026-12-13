package handlers

import (
	"bytes"
	"encoding/binary"
	"encoding/json"
	"testing"

	"github.com/eqoa/server/internal/config"
	"github.com/eqoa/server/internal/cutscene"
	"github.com/eqoa/server/internal/entity"
	"github.com/eqoa/server/internal/protocol"
	"github.com/eqoa/server/internal/session"
	"github.com/eqoa/server/internal/worlds"
)

func TestCutsceneBoardEntryAndHandshake(t *testing.T) {
	r := newPortalRig(t)
	recipe := json.RawMessage(`[{"key":"burrow","name":"Burrow","boxes":[[900,900,1100,1100]],"entrance":{"x":1000,"y":50,"z":1150,"toward":[1000,1000]}}]`)
	SetServerWorlds([]worlds.Built{{Recipe: worlds.Recipe{World: 14, Name: "Instances", Dungeons: recipe}}})
	t.Cleanup(func() { SetServerWorlds(nil); r.gw.SetDungeons(false, 14, nil, entity.DungeonSettings{}) })
	const path = "../../tools/cutscenes/icetomb.json"
	cfg := config.DungeonsConfig{Enabled: true, Intros: map[string]string{"burrow": path}}
	if !SetupDungeons(r.gw, cfg, nil) || !r.gw.HasDungeonIntros() {
		t.Fatal("could not attach by another recipe key")
	}
	registry := NewRegistry()
	registerCutscenes(registry, r.gw)
	receive := func(s *session.Session, b []byte) {
		t.Helper()
		m := protocol.NewMessage(protocol.MessageTypeReliable, protocol.OpcodeCutscene)
		m.SetData(b)
		if err := registry.Handle(s, m); err != nil {
			t.Fatal(err)
		}
	}
	next := func(s *session.Session, kind byte, afterWarp bool) []byte {
		t.Helper()
		warped := false
		for _, m := range s.Queue().GetPending() {
			d := m.Data()
			if len(d) < 2 {
				continue
			}
			op := protocol.GameOpcode(binary.LittleEndian.Uint16(d))
			if op == protocol.OpcodeTeleport {
				warped = true
			}
			if op == protocol.OpcodeCutscene && len(d) >= 3 && d[2] == kind {
				if afterWarp && !warped {
					t.Fatal("camera armed before the transfer")
				}
				return d[3:]
			}
		}
		t.Fatalf("missing message %d", kind)
		return nil
	}
	for _, s := range []*session.Session{r.anna, r.cora} {
		s.SetServerWorlds([]uint8{14})
		sendCutsceneOffer(r.gw, s)
		if !bytes.Equal(next(s, 0, false), []byte{1}) {
			t.Fatal("incorrect offer")
		}
		receive(s, []byte{0, 1})
		receive(s, []byte{protocol.DungeonSacrificeCap, 2})
		if s.DungeonSacrifice() {
			t.Fatal("camera or unknown version enabled the sacrifice icon")
		}
		receive(s, []byte{10, 1})
		if !s.DungeonSacrifice() {
			t.Fatal("missing sacrifice HUD capability")
		}
	}
	r.group(t, r.anna, r.pa, r.cora, r.pc)
	dungeonCommand(r.gw, r.anna, "enter burrow")
	r.travel()
	a, b := next(r.anna, 1, true), next(r.cora, 1, true)
	if len(a) != 9 || len(b) != 9 || a[8] != 14 || !bytes.Equal(a[:4], b[:4]) || bytes.Equal(a[4:8], b[4:8]) {
		t.Fatal("invalid party tickets")
	}
	receive(r.anna, append([]byte{2}, a[:8]...))
	play := next(r.anna, 3, false)
	scene, err := cutscene.Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(play[:8], a[:8]) || !bytes.Equal(play[8:], scene.Append(nil)) {
		t.Fatal("client did not receive the chosen choreography")
	}
	receive(r.anna, append([]byte{4}, a[:8]...))
	receive(r.cora, append([]byte{2}, b[:8]...))
	next(r.cora, 3, false)
	receive(r.cora, append([]byte{4}, b[:8]...))
	msgs := r.msgs(r.anna)
	found := false
	for _, line := range msgs {
		if bytes.Contains([]byte(line), []byte("Combat is open.")) {
			found = true
		}
	}
	if !found {
		t.Fatalf("party release missing: %v", msgs)
	}
}

// world.dungeons.music gives a dungeon its arena track by recipe key (any case); a name the channel cannot carry,
// or a key no dungeon has, gives none.
func TestDungeonsMusicConfig(t *testing.T) {
	r := newPortalRig(t)
	recipe := json.RawMessage(`[{"key":"burrow","name":"Burrow","boxes":[[900,900,1100,1100]],"entrance":{"x":1000,"y":50,"z":1150,"toward":[1000,1000]}},` +
		`{"key":"den","name":"Den","boxes":[[1900,1900,2100,2100]],"entrance":{"x":2000,"y":50,"z":2150,"toward":[2000,2000]}}]`)
	SetServerWorlds([]worlds.Built{{Recipe: worlds.Recipe{World: 14, Name: "Instances", Dungeons: recipe}}})
	t.Cleanup(func() { SetServerWorlds(nil); r.gw.SetDungeons(false, 14, nil, entity.DungeonSettings{}) })
	cfg := config.DungeonsConfig{Enabled: true, Music: map[string]string{"Burrow": " XmasBoss ", "den": "../bad", "nowhere": "xmasboss"}}
	if !SetupDungeons(r.gw, cfg, nil) {
		t.Fatal("dungeons did not open")
	}
	got := map[string]string{}
	for _, d := range r.gw.DungeonDefs() {
		got[d.Key] = d.Music
	}
	if got["burrow"] != "xmasboss" || got["den"] != "" || len(got) != 2 {
		t.Fatalf("music by key: %v", got)
	}
}
