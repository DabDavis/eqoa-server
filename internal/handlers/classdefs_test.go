package handlers

import (
	"bytes"
	"encoding/binary"
	"testing"

	"github.com/eqoa/pkg/pkg/buffer"
	"github.com/eqoa/server/internal/database"
	"github.com/eqoa/server/internal/entity"
	"github.com/eqoa/server/internal/protocol"
	"github.com/eqoa/server/internal/session"
)

// totemcallerRow writes the Totemcaller's classdefs row (wire and like class the
// Shaman's, the owner's 2026-11-28 choice) and loads it.
func totemcallerRow(t *testing.T, db *database.SQLiteDB) {
	t.Helper()
	if _, err := db.Exec(`INSERT INTO classdefs (id, name, short_name, wire_class, like_class, bonus_str, bonus_sta,
		bonus_dex, bonus_wis, bonus_int, races, description) VALUES (15, 'Totemcaller', 'TOT', 8, 8, -10, 10, -5, 15, -10, ?, 'Spirits.')`,
		int64(1)<<10|((int64(1)<<23)-1)<<11); err != nil {
		t.Fatal(err)
	}
	if err := entity.LoadClassDefs(db); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { entity.SetClassDefs(nil) })
}

// listClassesOf is each character's class in a character list (0x002C):
// the third zigzag after its name.
func listClassesOf(t *testing.T, d []byte, gear int) map[string]int64 {
	t.Helper()
	pos := 2
	zz := func() int64 {
		var u uint64
		for shift := 0; ; shift += 7 {
			b := d[pos]
			pos++
			u |= uint64(b&0x7F) << shift
			if b&0x80 == 0 {
				break
			}
		}
		return int64(u>>1) ^ -int64(u&1)
	}
	out := map[string]int64{}
	n := zz()
	for i := int64(0); i < n; i++ {
		l := int(binary.LittleEndian.Uint32(d[pos:]))
		name := string(d[pos+4 : pos+4+l])
		pos += 4 + l
		var f [9]int64
		for k := range f {
			f[k] = zz()
		}
		out[name] = f[2]
		pos += gear
	}
	return out
}

// A Totemcaller passes as a Shaman to a client that never answers the class
// labels' offer (a PS2, an older vanilla): its character list, its dump record,
// its state channel, the who list and the group search say 8, and it is sent no
// list; a client that answers 1 is sent the list (its name under Totemcaller),
// before the world and again at a login's world entry; the other classes are as
// they were.
func TestAPS2SeesAShaman(t *testing.T) {
	entity.SetCharSlots(0)
	db, err := database.NewSQLite(t.TempDir() + "/totem.db")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	totemcallerRow(t, db)
	store := database.NewSQLiteCharacterStore(db)
	tot := &database.CharacterRecord{CharName: "Totemguy", AccountID: 5, Level: 12, TClass: 15, Race: 11}
	sha := &database.CharacterRecord{CharName: "Shamguy", AccountID: 5, Level: 12, TClass: 8, Race: 5}
	wiz := &database.CharacterRecord{CharName: "Wizguy", AccountID: 5, Level: 12, TClass: 13, Race: 8}
	for _, r := range []*database.CharacterRecord{tot, sha, wiz} {
		if err := store.Create(r); err != nil {
			t.Fatal(err)
		}
	}
	w := entity.NewWorld()
	sm := session.NewManager()
	w.SessionManager = sm
	h := &CharacterHandler{store: store, sessionManager: sm, gameWorld: w}
	labels := NewClassLabelsHandler(w, db)

	ps2 := sm.CreateSession(testAddr(61), 61, 61, 1, 2, true)
	ps2.SetAccountID(5)
	ps2.SetState(session.StateCharacterSelect)
	h.SendCharacterSelectEQOA(ps2)
	classes := listClassesOf(t, sentOp(ps2, protocol.OpcodeCharacterSelect), entity.DiscGearSize)
	if classes["Totemguy"] != 8 || classes["Shamguy"] != 8 || classes["Wizguy"] != 13 {
		t.Fatalf("the list's classes: %v", classes)
	}
	if offer := sentOp(ps2, protocol.OpcodeClassLabels); !bytes.Equal(offer, []byte{0x98, 0x7E, 1, 0, 0, 0}) {
		t.Fatalf("the offer: %x", offer)
	}
	if sentOp(ps2, protocol.OpcodeClassLabelsData) != nil {
		t.Fatal("a client that never answered was sent the list")
	}
	// the dump record, the channel, who and LFG: the Shaman's
	p := &entity.Player{Name: "Totemguy", CharServerID: uint32(tot.ServerID), Class: 15, Race: 11, Level: 12, ServerID: 101}
	s8 := &entity.Player{Name: "Totemguy", CharServerID: uint32(tot.ServerID), Class: 8, Race: 11, Level: 12, ServerID: 101}
	dump := func(p *entity.Player) []byte {
		buf := make([]byte, 512)
		wr := buffer.NewWriter(buf)
		writeDumpRecord(wr, p)
		return buf[:wr.Position()]
	}
	if !bytes.Equal(dump(p), dump(s8)) {
		t.Error("the dump record is not a Shaman's")
	}
	if got := entity.SerializePlayerUpdate(101, p)[145]; got != 8 {
		t.Errorf("channel byte 145: %d", got)
	}
	lfg := lfgResultsPayload([]entity.LFGRow{{Name: p.Name, Level: 12, Class: 15, Race: 11}})
	if !bytes.Equal(lfg, lfgResultsPayload([]entity.LFGRow{{Name: p.Name, Level: 12, Class: 8, Race: 11}})) {
		t.Error("the group search's row is not a Shaman's")
	}
	if title, _ := w.TargetInfoLines(nil, p); title != "Totemcaller" {
		t.Errorf("the title line: %q", title)
	}

	// vanilla answers 1: the list, its name under the class
	van := sm.CreateSession(testAddr(62), 62, 62, 1, 2, true)
	van.SetAccountID(5)
	van.SetState(session.StateCharacterSelect)
	h.SendCharacterSelectEQOA(van)
	ans := protocol.NewMessage(protocol.MessageTypeReliable, protocol.OpcodeClassLabels)
	ans.SetData([]byte{1, 0, 0, 0})
	if err := labels.HandleClassLabels(van, ans); err != nil {
		t.Fatal(err)
	}
	list := sentOp(van, protocol.OpcodeClassLabelsData)
	if len(list) < 6 || list[2] != 1 || list[3] != 15 || list[4] != 8 || !bytes.Contains(list, []byte("Totemcaller")) || !bytes.Contains(list, []byte("Totemguy")) || bytes.Contains(list, []byte("Shamguy")) {
		t.Fatalf("the list: %x", list)
	}
	if sentOp(ps2, protocol.OpcodeClassLabelsData) != nil {
		t.Fatal("the PS2 was sent the list at another's answer")
	}
	// nothing new: nothing more; a login's world entry sends it again
	count := func(s *session.Session) int {
		n := 0
		for _, m := range s.Queue().PeekPending() {
			if d := m.Data(); len(d) >= 2 && opcode(d) == protocol.OpcodeClassLabelsData {
				n++
			}
		}
		return n
	}
	if w.RefreshClassLabels(db) != 0 || count(van) != 1 {
		t.Errorf("an unchanged list went again: %d", count(van))
	}
	h.resendPregameExtras(van)
	h.resendPregameExtras(ps2)
	if count(van) != 2 || count(ps2) != 0 {
		t.Errorf("at world entry: vanilla %d lists, the PS2 %d", count(van), count(ps2))
	}
}

// With no classdefs row a character list offers no class labels, and the
// answer to an offer never made sends nothing.
func TestNoClassLabelsWithNoRow(t *testing.T) {
	entity.SetClassDefs(nil)
	db, err := database.NewSQLite(t.TempDir() + "/none.db")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	store := database.NewSQLiteCharacterStore(db)
	if err := store.Create(&database.CharacterRecord{CharName: "Oddball", AccountID: 5, Level: 1, TClass: 15}); err != nil {
		t.Fatal(err)
	}
	w := entity.NewWorld()
	sm := session.NewManager()
	w.SessionManager = sm
	h := &CharacterHandler{store: store, sessionManager: sm, gameWorld: w}
	s := sm.CreateSession(testAddr(63), 63, 63, 1, 2, true)
	s.SetAccountID(5)
	s.SetState(session.StateCharacterSelect)
	h.SendCharacterSelectEQOA(s)
	ans := protocol.NewMessage(protocol.MessageTypeReliable, protocol.OpcodeClassLabels)
	ans.SetData([]byte{1, 0, 0, 0})
	if err := NewClassLabelsHandler(w, db).HandleClassLabels(s, ans); err != nil {
		t.Fatal(err)
	}
	if sentOp(s, protocol.OpcodeClassLabels) != nil || sentOp(s, protocol.OpcodeClassLabelsData) != nil {
		t.Fatal("class labels with no row")
	}
	if c := listClassesOf(t, sentOp(s, protocol.OpcodeCharacterSelect), entity.DiscGearSize)["Oddball"]; c != 15 {
		t.Fatalf("a class 15 with no row went as %d", c)
	}
}
