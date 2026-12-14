package database

import (
	"path/filepath"
	"testing"
	"time"
)

func TestTunarWealthUpgrade(t *testing.T) {
	db, err := NewSQLite(filepath.Join(t.TempDir(), "wealth.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	// Start with the previous schema, as on an older read-only peer.
	if _, err := db.Exec(`ALTER TABLE tunar_wealth DROP COLUMN accounts;
		ALTER TABLE tunar_wealth DROP COLUMN pending_tunar;
		INSERT INTO tunar_wealth (hour,bank) VALUES (3600,123)`); err != nil {
		t.Fatal(err)
	}
	checkOld := func() {
		t.Helper()
		rows, err := TunarWealthSince(db, time.Unix(0, 0))
		if err != nil || len(rows) != 1 || rows[0].Accounts != nil || rows[0].Supply() != 123 {
			t.Fatalf("historical snapshot: %v, %v", rows, err)
		}
	}
	checkOld()
	for range 2 {
		if err := db.ensureEconomy(); err != nil {
			t.Fatal(err)
		}
		checkOld()
	}
	if db.HasTunarWealth(3600) {
		t.Fatal("old snapshot blocks same-hour refresh")
	}
	if err := db.SaveTunarWealth(TunarWealth{Hour: 7200, Accounts: new(int), Mail: 7}); err != nil {
		t.Fatal(err)
	}
	rows, err := TunarWealthSince(db, time.Unix(0, 0))
	if err != nil || len(rows) != 2 || rows[0].Bank != 123 || rows[1].Accounts == nil ||
		*rows[1].Accounts != 0 || rows[1].Supply() != 7 {
		t.Fatalf("upgrade: %v, %v", rows, err)
	}
}
