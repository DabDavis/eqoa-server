package database

import (
	"context"
	"path/filepath"
	"testing"
)

// The game's connection leaves the log alone and the second one moves it into
// the file, while the game holds a write of its own.
func TestCheckpointBesideTheGame(t *testing.T) {
	db, err := NewSQLite(filepath.Join(t.TempDir(), "ckpt.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if db.ckpt == nil {
		t.Fatal("no second connection")
	}
	var own int
	if err := db.QueryRow(`PRAGMA wal_autocheckpoint`).Scan(&own); err != nil || own != walOwnPages {
		t.Fatalf("the game's own checkpoint at %d pages, %v; want %d", own, err, walOwnPages)
	}
	if _, err := db.Exec(`CREATE TABLE ckpt_t (b BLOB)`); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 1500; i++ { // past SQLite's own 1,000 pages
		if _, err := db.Exec(`INSERT INTO ckpt_t VALUES (zeroblob(4000))`); err != nil {
			t.Fatal(err)
		}
	}
	tx, err := db.Begin()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := tx.Exec(`INSERT INTO ckpt_t VALUES (zeroblob(10))`); err != nil {
		t.Fatal(err)
	}
	pages, moved, err := db.ckpt.checkpoint(context.Background())
	if err != nil {
		t.Fatalf("a checkpoint beside an open write: %v", err)
	}
	if pages <= 1000 || moved != pages {
		t.Errorf("%d of %d pages moved, want all of more than 1,000", moved, pages)
	}
	if err := tx.Commit(); err != nil {
		t.Fatalf("the write open over it: %v", err)
	}
	var n int
	if err := db.QueryRow(`SELECT count(*) FROM ckpt_t`).Scan(&n); err != nil || n != 1501 {
		t.Errorf("%d rows, %v; want 1501", n, err)
	}
}

// A database in memory has no second connection and closes as before.
func TestCheckpointNoneInMemory(t *testing.T) {
	db, err := NewSQLite(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	if db.ckpt != nil {
		t.Error("a second connection to a database in memory")
	}
	if err := db.Close(); err != nil {
		t.Error(err)
	}
}
