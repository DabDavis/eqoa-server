package database

import (
	"path/filepath"
	"testing"
	"time"
)

// A database from before the table: every character there gets a row with when
// its count began, a Hardcore one starting from its own count, and opening it
// again changes nothing. A character made after has no since; a deleted one
// leaves nothing.
func TestCharPlayTime(t *testing.T) {
	path := filepath.Join(t.TempDir(), "play.db")
	db, err := NewSQLite(path)
	if err != nil {
		t.Fatal(err)
	}
	store := NewSQLiteCharacterStore(db)
	mk := func(name string) uint32 {
		t.Helper()
		r := &CharacterRecord{AccountID: 1, CharName: name, Level: 1}
		if err := store.Create(r); err != nil {
			t.Fatal(err)
		}
		return r.ServerID
	}
	old, hc := mk("Oldtimer"), mk("Hardy")
	for _, q := range []string{`DROP TABLE charplaytime`, `UPDATE characters SET hardcore = 1, hc_played = 5000 WHERE charName = 'Hardy'`} {
		if _, err := db.Exec(q); err != nil {
			t.Fatal(err)
		}
	}
	db.Close()

	before := time.Now().Unix()
	if db, err = NewSQLite(path); err != nil {
		t.Fatal(err)
	}
	store = NewSQLiteCharacterStore(db)
	want := func(id uint32, secs int64, old bool) {
		t.Helper()
		got, since, err := db.PlayTime(id)
		if err != nil || got != secs || (since >= before) != old || (!old && since != 0) {
			t.Fatalf("character %d: %d seconds since %d (%v), want %d, older than the table %v", id, got, since, err, secs, old)
		}
	}
	want(old, 0, true)
	want(hc, 5000, true)
	fresh := mk("Fresh")
	want(fresh, 0, false)
	if err := db.AddPlayTime(map[uint32]int64{old: 60, hc: 60, fresh: 30}); err != nil {
		t.Fatal(err)
	}
	if err := db.AddPlayTime(map[uint32]int64{fresh: 45}); err != nil {
		t.Fatal(err)
	}
	db.Close()

	if db, err = NewSQLite(path); err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	want(old, 60, true)
	want(hc, 5060, true)
	want(fresh, 75, false)
	if err := NewSQLiteCharacterStore(db).Delete(old); err != nil {
		t.Fatal(err)
	}
	want(old, 0, false)
}
