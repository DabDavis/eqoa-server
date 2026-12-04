package database

import (
	"database/sql"
	"testing"
)

// An npcrespawn table made before max_seconds (the owner, 2026-12-03) gets the column at the next
// open, its rows fixed times as before; a row given a window reads as one.
func TestNPCRespawnWindowColumnAddedToAnOlderTable(t *testing.T) {
	path := t.TempDir() + "/old.db"
	raw, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := raw.Exec(`CREATE TABLE npcrespawn (npc_row INTEGER PRIMARY KEY, seconds REAL NOT NULL,
		note TEXT NOT NULL DEFAULT '', source TEXT NOT NULL DEFAULT 'gm');
		INSERT INTO npcrespawn (npc_row, seconds) VALUES (10, 32400), (11, 0);`); err != nil {
		t.Fatal(err)
	}
	raw.Close()
	db, err := NewSQLite(path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := db.Exec(`INSERT INTO npcrespawn (npc_row, seconds, max_seconds) VALUES (12, 25200, 39600)`); err != nil {
		t.Fatal(err)
	}
	ws, err := db.NPCRespawnWindows()
	if err != nil {
		t.Fatal(err)
	}
	if len(ws) != 2 || ws[10] != (RespawnWindow{Min: 32400}) || ws[12] != (RespawnWindow{Min: 25200, Max: 39600}) {
		t.Errorf("windows %+v, want row 10 a fixed 9 h, row 12 7-11 h, row 11 none", ws)
	}
	fixed, err := db.NPCRespawns()
	if err != nil || len(fixed) != 2 || fixed[12] != 25200 {
		t.Errorf("NPCRespawns %v (%v), want the window's shortest for row 12", fixed, err)
	}
}
