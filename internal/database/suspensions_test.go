package database

import (
	"path/filepath"
	"testing"
	"time"
)

// A table from before the reason and the giving account gets both columns, its
// rows kept.
func TestSuspensionsOlderTable(t *testing.T) {
	db, err := NewSQLite(filepath.Join(t.TempDir(), "s.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	for _, q := range []string{
		`DROP TABLE suspensions`,
		`CREATE TABLE suspensions (accountid INTEGER PRIMARY KEY, until TEXT NOT NULL, gm TEXT NOT NULL DEFAULT '', since TEXT NOT NULL)`,
		`INSERT INTO suspensions VALUES (7, '2030-01-01T00:00:00Z', 'Old', '2029-12-31T00:00:00Z')`,
	} {
		if _, err := db.Exec(q); err != nil {
			t.Fatal(err)
		}
	}
	if err := db.ensureSuspensions(); err != nil {
		t.Fatal(err)
	}
	if err := db.ensureSuspensions(); err != nil {
		t.Fatalf("a second time: %v", err)
	}
	s, ok, err := db.Suspension(7)
	if err != nil || !ok || s.GM != "Old" || s.Reason != "" || s.ByAccount != 0 {
		t.Fatalf("the old row: %+v %v %v", s, ok, err)
	}
	at := time.Date(2029, 6, 1, 0, 0, 0, 0, time.UTC)
	if err := db.SetSuspension(Suspension{AccountID: 8, Until: at.Add(time.Hour), GM: "G", Since: at, Reason: "r", ByAccount: 9}); err != nil {
		t.Fatal(err)
	}
	if s, ok, err = db.Suspension(8); err != nil || !ok || s.Reason != "r" || s.ByAccount != 9 {
		t.Fatalf("a new row: %+v %v %v", s, ok, err)
	}
}
