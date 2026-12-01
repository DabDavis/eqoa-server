package database

import (
	"path/filepath"
	"testing"
)

// A sub GM is an account of subgm_moves (the owner, 2026-12-01: "take away
// everything but /fly /speed /goto /gotoplayer the click to teleport on map";
// subgm.go): SubGM reads it at each call. The controls: an account with no row,
// an account whose old gm_testers row says subgm (the panel's, nothing in the
// game now), a row taken away, and a server whose table is missing (an error,
// read in the game as no).
func TestASubGMIsASubGMMovesRow(t *testing.T) {
	db, err := NewSQLite(filepath.Join(t.TempDir(), "subgm.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	s := NewSQLiteAccountStore(db)
	if _, err := db.Exec(`CREATE TABLE gm_testers (accountid INTEGER PRIMARY KEY, granted_by TEXT NOT NULL DEFAULT '',
		granted_at TEXT NOT NULL DEFAULT '', note TEXT NOT NULL DEFAULT '', subgm INTEGER NOT NULL DEFAULT 0);
		INSERT INTO gm_testers (accountid, subgm) VALUES (130, 1);
		INSERT INTO subgm_moves (accountid, granted_by, granted_at, note) VALUES (94, 'test', '2026-12-01', 'moves')`); err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		id   int
		want bool
	}{{94, true}, {130, false}, {7, false}} {
		if got, err := s.SubGM(c.id); err != nil || got != c.want {
			t.Errorf("account %d: %v (%v), want %v", c.id, got, err, c.want)
		}
	}
	if _, err := db.Exec(`DELETE FROM subgm_moves WHERE accountid = 94`); err != nil {
		t.Fatal(err)
	}
	if got, _ := s.SubGM(94); got {
		t.Error("the row taken away, still a sub GM")
	}
	if _, err := db.Exec(`DROP TABLE subgm_moves`); err != nil {
		t.Fatal(err)
	}
	if got, err := s.SubGM(94); err == nil || got {
		t.Errorf("no table: %v, %v; want an error", got, err)
	}
}
