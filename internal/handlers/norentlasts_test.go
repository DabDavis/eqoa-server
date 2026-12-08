package handlers

import (
	"bytes"
	"testing"
	"time"

	"github.com/eqoa/server/internal/database"
	"github.com/eqoa/server/internal/entity"
	"github.com/eqoa/server/internal/session"
)

// A record that lasts its hours (norentvanish hours 72, jibrish, 2026-12-07, of Vallon's Blade) is
// not taken at a login for the time away, even one with no logout row (which takes the records of
// hours 0); the login after its hours are up takes it before the items are read, and keeps its
// name to tell.
func TestNoRentLastsItsHoursAtTheLogin(t *testing.T) {
	db, err := database.NewSQLite(t.TempDir() + "/lasts.db")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := db.Exec(`INSERT INTO itempattern (patternid, itemcost, unk1, itemicon, unk2, equipslot, unk3, trade, rent, unk4,
		attacktype, weapondamage, unk5, levelreq, maxstack, maxhp, duration, classuse, raceuse, procanim, lore, unk6, craft,
		itemname, itemdesc, model, color)
		VALUES (1, 0, 0, 1, 0, 12, 0, 1, 0, 0, 1, 0, 0, 60, 1, 100, 0, 32767, 1023, 0, 1, 0, 0, 'Made-up Blade', '', 0, 0)`); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`INSERT INTO norentvanish (patternid, note, hours) VALUES (1, 'test', 72)`); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`INSERT INTO charinventory (itemid, serverid, stackleft, remainHP, remaincharge, patternid, equiploc,
		location, listnumber) VALUES (20, 7, 1, 100, 0, 1, -1, 0, 1)`); err != nil {
		t.Fatal(err)
	}
	held := func() bool {
		t.Helper()
		var n int
		if err := db.QueryRow(`SELECT COUNT(*) FROM charinventory WHERE serverid = 7`).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n > 0
	}
	t0 := time.Date(2026, 12, 8, 3, 0, 0, 0, time.UTC)
	now := t0
	old := noRentNow
	noRentNow = func() time.Time { return now }
	t.Cleanup(func() { noRentNow = old })
	h := NewCharacterHandler(database.NewSQLiteCharacterStore(db), nil, nil, database.NewSpellbookStore(db))

	h.vanishNoRent(7) // no logout row: the hours-0 rule would take it
	if !held() {
		t.Fatal("a lasting blade went at a login with its hours to run")
	}
	now = t0.Add(71 * time.Hour)
	h.vanishNoRent(7)
	if !held() {
		t.Fatal("the blade went an hour short")
	}
	now = t0.Add(72 * time.Hour)
	h.vanishNoRent(7)
	if held() {
		t.Fatal("the blade stayed past its 72 hours")
	}
	vanishedMu.Lock()
	ran := lasted[7]
	delete(lasted, 7)
	vanishedMu.Unlock()
	if len(ran) != 1 || ran[0] != "Made-up Blade" {
		t.Errorf("kept to tell: %v", ran)
	}
}

// The sweep, its hours up: a worn copy in the world comes off and leaves as the item menu's Destroy
// takes it (0x0040 for its slot, then 0x003C), its holder told at once; another character's copy,
// not in the world, leaves its bank and is kept to tell at its entry. Before its hours, nothing
// moves; the copies held when the sweep first runs start their hours then.
func TestTheNoRentSweepTakesWhatLastedItsHours(t *testing.T) {
	f := newGearFixture(t)
	blade := f.pattern("Made-up Blade", 12, 1, 0)
	if _, err := f.db.Exec(`INSERT INTO norentvanish (patternid, note, hours) VALUES (?, 'test', 72)`, blade); err != nil {
		t.Fatal(err)
	}
	worn := f.own(blade, 16)
	f.loadList()
	away := &database.CharacterRecord{CharName: "Away", AccountID: 2}
	if err := database.NewSQLiteCharacterStore(f.db).Create(away); err != nil {
		t.Fatal(err)
	}
	banked, err := f.inv.AddCharItem(away.ServerID, blade, 1, 0, 0, database.LocBank)
	if err != nil {
		t.Fatal(err)
	}
	old := noRentSessionOf
	noRentSessionOf = func(_ *entity.World, _ *session.Manager, serverID uint32) *session.Session {
		if serverID == f.sid {
			return f.sess
		}
		return nil
	}
	t.Cleanup(func() { noRentSessionOf = old })

	t0 := time.Date(2026, 12, 8, 3, 0, 0, 0, time.UTC)
	f.h.sweepNoRent(f.db, t0)
	f.h.sweepNoRent(f.db, t0.Add(72*time.Hour-time.Second))
	if got := f.sess.Queue().GetPending(); len(got) != 0 {
		t.Fatalf("sent before the hours were up: %d messages", len(got))
	}
	if rows := f.rowsLeft(); rows[worn] != 1 {
		t.Fatalf("the worn blade went early: %v", rows)
	}

	f.h.sweepNoRent(f.db, t0.Add(72*time.Hour))
	var got [][]byte
	for _, m := range f.sess.Queue().GetPending() {
		got = append(got, append([]byte(nil), m.Data()...))
	}
	if len(got) < 3 || !bytes.Equal(got[0], []byte{0x40, 0x00, 16}) || !bytes.Equal(got[1], []byte{0x3C, 0x00, 0x00, 0x00, 0x02}) {
		t.Fatalf("the worn blade's messages: % x", got)
	}
	var words []byte // the chat's UTF-16
	for _, c := range "time ran out" {
		words = append(words, byte(c), 0)
	}
	if !bytes.Contains(got[len(got)-1], words) {
		t.Errorf("its holder not told: % x", got[len(got)-1])
	}
	if rows := f.rowsLeft(); len(rows) != 0 || len(f.worn()) != 0 || len(sessionInvList(f.sess).itemIDs()) != 0 {
		t.Errorf("after the sweep: rows %v, worn %v, list %v", rows, f.worn(), sessionInvList(f.sess).itemIDs())
	}
	var n int
	if err := f.db.QueryRow(`SELECT COUNT(*) FROM charinventory WHERE itemid = ?`, banked).Scan(&n); err != nil || n != 0 {
		t.Errorf("the banked blade of a character away: %d rows (%v), want none", n, err)
	}
	vanishedMu.Lock()
	ran := lasted[away.ServerID]
	delete(lasted, away.ServerID)
	vanishedMu.Unlock()
	if len(ran) != 1 || ran[0] != "Made-up Blade" {
		t.Errorf("kept to tell the character away: %v", ran)
	}
	vanishedMu.Lock()
	mine := lasted[f.sid]
	vanishedMu.Unlock()
	if len(mine) != 0 {
		t.Errorf("the one told at once kept to tell again: %v", mine)
	}
}
