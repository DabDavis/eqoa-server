package handlers

import (
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"testing"

	"github.com/eqoa/pkg/pkg/buffer"
	"github.com/eqoa/server/internal/database"
	"github.com/eqoa/server/internal/entity"
	"github.com/eqoa/server/internal/protocol"
	"github.com/eqoa/server/internal/session"
)

// noClassRowWire is every byte a server with no classdefs row sends at the
// sites a class goes on the wire, for characters of every game class and one of
// class 15 (a GM's hand could always set one): a PS2's and a vanilla's character
// list session (every message queued, the offers after the list included), the
// creation races a vanilla is sent at its answer 1 (version 1), each
// character's world-entry dump record, its state channel record, the who list
// and the group search's results. It uses nothing this branch added, so the same
// function ran on origin/main 1e2404d2 gave goldenNoClassRow (and again on
// 35b62964, the rebase's base, the same).
func noClassRowWire(t *testing.T) []byte {
	t.Helper()
	entity.SetCharSlots(0)
	entity.SetCreationRules(entity.CreationRules{Races: true, AllClasses: true})
	t.Cleanup(func() { entity.SetCreationRules(entity.CreationRules{}) })
	db, err := database.NewSQLite(t.TempDir() + "/golden.db")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	if _, err := db.Exec(`DELETE FROM racedefs`); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`INSERT INTO racedefs (id, name, short_name, wire_race, bonus_str, body_male, body_female)
		VALUES (11, 'Hill Giant', 'HGT', 9, 25, -5117396, -5117396)`); err != nil {
		t.Fatal(err)
	}
	if err := entity.LoadRaceDefs(db); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { entity.SetRaceDefs(nil) })
	store := database.NewSQLiteCharacterStore(db)
	var out []byte
	var players []*entity.Player
	for acct := 5; acct <= 6; acct++ {
		for c := 0; c <= 15; c++ {
			if (c < 8) != (acct == 5) {
				continue
			}
			rec := &database.CharacterRecord{CharName: "Golden" + string(rune('A'+c)), AccountID: acct, Level: 10 + c, TClass: c, Race: c % 12, ModelID: 0x70D898C6}
			if err := store.Create(rec); err != nil {
				t.Fatal(err)
			}
			players = append(players, &entity.Player{Name: rec.CharName, CharServerID: uint32(rec.ServerID), Class: c, Race: c % 12, Level: rec.Level, ServerID: entity.EntityID(100 + c)})
		}
	}
	w := entity.NewWorld()
	sm := session.NewManager()
	w.SessionManager = sm
	h := &CharacterHandler{store: store, sessionManager: sm, gameWorld: w}
	queued := func(s *session.Session) {
		for _, m := range s.Queue().PeekPending() {
			out = binary.LittleEndian.AppendUint32(out, uint32(len(m.Data())))
			out = append(out, m.Data()...)
		}
	}
	for i, acct := range []int{5, 6} {
		ps2 := sm.CreateSession(testAddr(byte(40+i)), uint32(40+i), uint32(40+i), 1, 2, true)
		ps2.SetAccountID(acct)
		ps2.SetState(session.StateCharacterSelect)
		h.SendCharacterSelectEQOA(ps2)
		queued(ps2)
		van := sm.CreateSession(testAddr(byte(50+i)), uint32(50+i), uint32(50+i), 1, 2, true)
		van.SetAccountID(acct)
		van.SetState(session.StateCharacterSelect)
		h.SendCharacterSelectEQOA(van)
		m := protocol.NewMessage(protocol.MessageTypeReliable, protocol.OpcodeCreationOffer)
		m.SetData([]byte{1, 0, 0, 0})
		if err := NewCreationHandler().HandleCreationOffer(van, m); err != nil {
			t.Fatal(err)
		}
		queued(van)
	}
	var who []whoEntry
	var lfg []entity.LFGRow
	for _, p := range players {
		buf := make([]byte, 512)
		wr := buffer.NewWriter(buf)
		writeDumpRecord(wr, p)
		out = append(out, buf[:wr.Position()]...)
		out = append(out, entity.SerializePlayerUpdate(uint32(p.ServerID), p)...)
		who = append(who, whoEntry{Race: entity.WireRace(p.Race), Class: p.Class, Level: p.Level, Name: p.Name, ID: uint32(p.ServerID)})
		lfg = append(lfg, entity.LFGRow{Name: p.Name, Level: p.Level, Class: p.Class, Race: p.Race, ID: uint32(p.ServerID)})
	}
	out = append(out, whoListResponse(7, who).Data()...)
	out = append(out, lfgResultsPayload(lfg)...)
	return out
}

// goldenNoClassRow is noClassRowWire's sha256 on origin/main 1e2404d2, before
// any of classdefs.
const goldenNoClassRow = "880a60ebb0e539127b1ac8f99ef6ddbb5ac0022716ddcfff61f84c552742f550"

// A server with no classdefs row sends what origin/main sent, byte for byte, at
// every site a class goes on the wire: old characters (class 15 too), the
// creation offer's version 1, the offers after a character list (no class
// labels' offer).
func TestNoClassDefsRowIsByteIdentical(t *testing.T) {
	got := sha256.Sum256(noClassRowWire(t))
	again := sha256.Sum256(noClassRowWire(t))
	if got != again {
		t.Fatal("the capture is not deterministic")
	}
	if h := hex.EncodeToString(got[:]); h != goldenNoClassRow {
		t.Fatalf("sha256 %s, want origin/main's %s", h, goldenNoClassRow)
	}
}
