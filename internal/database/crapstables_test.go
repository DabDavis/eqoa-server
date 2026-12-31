package database

import "testing"

// A database that has the craps tables from before the dice were seen gets the
// table's NPC at the next start, its rows as they were; twice is once.
func TestCrapsTablesFromBeforeTheDice(t *testing.T) {
	db, err := NewSQLite(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	db.SetMaxOpenConns(1) // one memory, one database
	for _, q := range []string{`DROP TABLE IF EXISTS crapstables`,
		`CREATE TABLE crapstables (npc TEXT PRIMARY KEY COLLATE NOCASE, open INTEGER NOT NULL DEFAULT 1, stakes TEXT NOT NULL DEFAULT '10,50', most_win INTEGER NOT NULL DEFAULT 31000,
			bank INTEGER NOT NULL DEFAULT 250000, note TEXT NOT NULL DEFAULT '', source TEXT NOT NULL DEFAULT '')`,
		`INSERT INTO crapstables (npc, stakes, bank) VALUES ('Sevens Marlowe', '10,100', 200000)`} {
		if _, err := db.Exec(q); err != nil {
			t.Fatal(err)
		}
	}
	for range 2 {
		if err := db.ensureCrapsTables(); err != nil {
			t.Fatal(err)
		}
	}
	got, wrong, err := db.CrapsTables()
	if err != nil || len(wrong) != 0 || len(got) != 1 || got[0].Table != "Craps Table" || got[0].Bank != 200000 {
		t.Fatalf("%+v %v %v", got, wrong, err)
	}
}
