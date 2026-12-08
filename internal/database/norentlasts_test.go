package database

import (
	"testing"
	"time"
)

// lastsDB is a database with a record that lasts 72 hours (1, Vallon's Blade, as jibrish set it on
// 2026-12-07) and one that vanishes at a logout (2, hours 0), made-up holders' rows added by row.
func lastsDB(t *testing.T) (*SQLiteDB, func(id, serverID, pattern, location, equiploc int)) {
	t.Helper()
	db, err := NewSQLite(t.TempDir() + "/lasts.db")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	for _, it := range []struct {
		id   int
		name string
	}{{1, "Vallon's Blade"}, {2, "Phase Gladius"}} {
		if _, err := db.Exec(`INSERT INTO itempattern (patternid, itemcost, unk1, itemicon, unk2, equipslot, unk3, trade, rent, unk4,
			attacktype, weapondamage, unk5, levelreq, maxstack, maxhp, duration, classuse, raceuse, procanim, lore, unk6, craft,
			itemname, itemdesc, model, color)
			VALUES (?, 0, 0, 1, 0, 12, 0, 1, 0, 0, 1, 0, 0, 60, 1, 100, 0, 32767, 1023, 0, 1, 0, 0, ?, '', 0, 0)`, it.id, it.name); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := db.Exec(`INSERT INTO norentvanish (patternid, note, hours) VALUES (1, 'test', 72), (2, 'test', 0)`); err != nil {
		t.Fatal(err)
	}
	row := func(id, serverID, pattern, location, equiploc int) {
		t.Helper()
		if _, err := db.Exec(`INSERT INTO charinventory (itemid, serverid, stackleft, remainHP, remaincharge, patternid, equiploc,
			location, listnumber) VALUES (?, ?, 1, 100, 0, ?, ?, ?, ?)`, id, serverID, pattern, equiploc, location, id); err != nil {
			t.Fatal(err)
		}
	}
	return db, row
}

func dueIDs(t *testing.T, db *SQLiteDB, at time.Time) []int {
	t.Helper()
	due, err := db.NoRentClocks(at)
	if err != nil {
		t.Fatal(err)
	}
	var ids []int
	for _, d := range due {
		ids = append(ids, d.ItemID)
	}
	return ids
}

// jibrish, 2026-12-07, of Vallon's Blade: "so after 72 hours, no matter what, it vanishes". Each
// held copy of a record of hours 72 starts its clock the first time NoRentClocks sees it (the
// ones held then start then), and is due 72 hours on, worn or banked, its holder's logouts aside;
// a copy got later has its own clock; a clock goes with its copy, and with its record's hours.
// The controls: a copy a second short is not due; a record of hours 0 has no clock and still goes
// at a login (VanishNoRent), which leaves the lasting copies alone.
func TestNoRentLastsItsHours(t *testing.T) {
	db, row := lastsDB(t)
	row(10, 7, 1, LocPack, 16) // worn
	row(11, 8, 1, LocBank, -1) // in another's bank
	row(12, 7, 2, LocPack, -1) // vanishes at a logout
	t0 := time.Date(2026, 12, 8, 3, 0, 0, 0, time.UTC)
	if ids := dueIDs(t, db, t0); len(ids) != 0 {
		t.Fatalf("due at the first look: %v", ids)
	}
	var clocks, since int64
	if err := db.QueryRow(`SELECT COUNT(*), MIN(since) FROM norentclock`).Scan(&clocks, &since); err != nil {
		t.Fatal(err)
	}
	if clocks != 2 || since != t0.Unix() {
		t.Fatalf("clocks %d from %d, want the two blades' from %d", clocks, since, t0.Unix())
	}
	names, err := db.VanishNoRent(7)
	if err != nil {
		t.Fatal(err)
	}
	if len(names) != 1 || names[0] != "Phase Gladius" {
		t.Errorf("a login took %v, want the gladius alone", names)
	}

	row(13, 9, 1, LocPack, -1) // got ten hours on
	if ids := dueIDs(t, db, t0.Add(10*time.Hour)); len(ids) != 0 {
		t.Fatalf("due ten hours on: %v", ids)
	}
	if ids := dueIDs(t, db, t0.Add(72*time.Hour-time.Second)); len(ids) != 0 {
		t.Fatalf("due a second short: %v", ids)
	}
	due, err := db.NoRentClocks(t0.Add(72 * time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	if len(due) != 2 || due[0].ItemID != 10 || due[1].ItemID != 11 {
		t.Fatalf("due at 72 hours: %+v, want the first two blades", due)
	}
	if d := due[0]; d.ServerID != 7 || d.PatternID != 1 || d.Name != "Vallon's Blade" || d.Location != LocPack || d.EquipLoc != 16 ||
		d.Stack != 1 || d.Hours != 72 || !d.Since.Equal(t0) {
		t.Errorf("the worn blade: %+v", d)
	}
	if d := due[1]; d.ServerID != 8 || d.Location != LocBank || d.EquipLoc != -1 {
		t.Errorf("the banked blade: %+v", d)
	}

	// the worn one taken: its clock goes at the next look
	if _, err := db.Exec(`DELETE FROM charinventory WHERE itemid = 10`); err != nil {
		t.Fatal(err)
	}
	if ids := dueIDs(t, db, t0.Add(72*time.Hour)); len(ids) != 1 || ids[0] != 11 {
		t.Fatalf("due after the worn one went: %v", ids)
	}
	if ids := dueIDs(t, db, t0.Add(82*time.Hour)); len(ids) != 2 || ids[0] != 11 || ids[1] != 13 {
		t.Fatalf("due 82 hours on: %v, want the banked one and the later one", ids)
	}

	// a record no longer lasting drops its clocks
	if _, err := db.Exec(`UPDATE norentvanish SET hours = 0 WHERE patternid = 1`); err != nil {
		t.Fatal(err)
	}
	if ids := dueIDs(t, db, t0.Add(82*time.Hour)); len(ids) != 0 {
		t.Fatalf("due with the record's hours 0: %v", ids)
	}
	if err := db.QueryRow(`SELECT COUNT(*) FROM norentclock`).Scan(&clocks); err != nil || clocks != 0 {
		t.Errorf("%d clocks left (%v), want none", clocks, err)
	}
}

// A norentvanish made before hours came (every shard's) gains the column at the start, each row
// hours 0: today's rule, a logout's.
func TestNoRentVanishGainsHours(t *testing.T) {
	db, err := NewSQLite(t.TempDir() + "/old.db")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	for _, q := range []string{
		`DROP TABLE norentvanish`,
		`DROP TABLE norentclock`,
		`CREATE TABLE norentvanish (patternid INTEGER PRIMARY KEY, note TEXT NOT NULL DEFAULT '', source TEXT NOT NULL DEFAULT 'gm')`,
		`INSERT INTO norentvanish (patternid, note) VALUES (5, 'old')`,
	} {
		if _, err := db.Exec(q); err != nil {
			t.Fatalf("%v: %s", err, q)
		}
	}
	if err := db.ensureNoRentVanish(); err != nil {
		t.Fatal(err)
	}
	var hours, clocks int
	if err := db.QueryRow(`SELECT hours FROM norentvanish WHERE patternid = 5`).Scan(&hours); err != nil || hours != 0 {
		t.Errorf("the old row's hours %d (%v), want 0", hours, err)
	}
	if err := db.QueryRow(`SELECT COUNT(*) FROM norentclock`).Scan(&clocks); err != nil {
		t.Errorf("norentclock: %v", err)
	}
	if err := db.ensureNoRentVanish(); err != nil {
		t.Errorf("a second start: %v", err)
	}
}
