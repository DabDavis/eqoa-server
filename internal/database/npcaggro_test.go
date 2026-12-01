package database

import (
	"database/sql"
	"testing"
)

// Petition 1535: an npcaggro made before leash gets it at the next start, its
// rows kept and reading 0 (the world's leash); a row's leash and an
// aggressive of -1 (no word on aggro) read back. Made-up names.
func TestNPCAggroGainsLeash(t *testing.T) {
	path := t.TempDir() + "/old.db"
	raw, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := raw.Exec(`CREATE TABLE npcaggro (npc_name TEXT PRIMARY KEY, aggressive INTEGER NOT NULL DEFAULT 1,
		radius REAL NOT NULL DEFAULT 0, note TEXT NOT NULL DEFAULT '', source TEXT NOT NULL DEFAULT 'gm');
		INSERT INTO npcaggro (npc_name, aggressive, radius) VALUES ('test bandit', 1, 40)`); err != nil {
		t.Fatal(err)
	}
	raw.Close()
	db, err := NewSQLite(path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	rows, err := db.NPCAggroRules()
	if err != nil || len(rows) != 1 || !rows[0].Aggressive || rows[0].NoWord || rows[0].Radius != 40 || rows[0].Leash != 0 {
		t.Fatalf("the old row after the start: %+v (%v)", rows, err)
	}
	if _, err := db.Exec(`INSERT INTO npcaggro (npc_name, aggressive, leash) VALUES ('test phantom', -1, 600)`); err != nil {
		t.Fatal(err)
	}
	rows, _ = db.NPCAggroRules()
	for _, r := range rows {
		if r.Name == "test phantom" && (r.Aggressive || !r.NoWord || r.Leash != 600) {
			t.Errorf("the leash row: %+v", r)
		}
	}
	if len(rows) != 2 {
		t.Errorf("%d rows, want 2", len(rows))
	}
}

// Petition 1814: see_invis is added at the start (0 for the rows there) and
// reads back. Made-up names.
func TestNPCAggroGainsSeeInvis(t *testing.T) {
	path := t.TempDir() + "/old.db"
	raw, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := raw.Exec(`CREATE TABLE npcaggro (npc_name TEXT PRIMARY KEY, aggressive INTEGER NOT NULL DEFAULT 1,
		radius REAL NOT NULL DEFAULT 0, note TEXT NOT NULL DEFAULT '', source TEXT NOT NULL DEFAULT 'gm',
		leash REAL NOT NULL DEFAULT 0, holding INTEGER NOT NULL DEFAULT 0);
		INSERT INTO npcaggro (npc_name, aggressive) VALUES ('test wolf', 1)`); err != nil {
		t.Fatal(err)
	}
	raw.Close()
	db, err := NewSQLite(path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := db.Exec(`INSERT INTO npcaggro (npc_name, aggressive, see_invis) VALUES ('test larva', -1, 1)`); err != nil {
		t.Fatal(err)
	}
	rows, err := db.NPCAggroRules()
	if err != nil || len(rows) != 2 {
		t.Fatalf("rows %+v (%v)", rows, err)
	}
	for _, r := range rows {
		if want := r.Name == "test larva"; r.SeeInvis != want {
			t.Errorf("%s: SeeInvis %v, want %v", r.Name, r.SeeInvis, want)
		}
	}
}

// Ticket 2380: a seed row whose note names a player's pet reads PetName; a GM's
// row, or a seed row of another kind, does not. Made-up names.
func TestNPCAggroPetName(t *testing.T) {
	db, err := NewSQLite(t.TempDir() + "/pet.db")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := db.Exec(`INSERT INTO npcaggro (npc_name, aggressive, note, source) VALUES
		('test flesh ', 0, 'a summoned pet''s name (spellpattern: Test Flesh): a player''s pet recorded beside its owner, not wildlife', 'seed'),
		('test warden', 0, 'talks only', 'gm'),
		('test bandit', 1, 'bandits', 'seed')`); err != nil {
		t.Fatal(err)
	}
	rows, err := db.NPCAggroRules()
	if err != nil || len(rows) != 3 {
		t.Fatalf("%d rows (%v)", len(rows), err)
	}
	for _, r := range rows {
		if want := r.Name == "test flesh "; r.PetName != want {
			t.Errorf("%q: PetName %v, want %v", r.Name, r.PetName, want)
		}
	}
}

// npcaggroplace's see_invis: a table made before it gets the column at the
// start, -1 (no word) on its old rows, which read back as before (a word on
// aggressive, none on see_invis); a second start changes nothing; a row's
// aggressive -1 reads as no word. Made-up names.
func TestNPCAggroPlaceGainsSeeInvis(t *testing.T) {
	path := t.TempDir() + "/old.db"
	raw, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := raw.Exec(`CREATE TABLE npcaggroplace (
		id INTEGER PRIMARY KEY AUTOINCREMENT, npc_name TEXT NOT NULL, world INTEGER NOT NULL DEFAULT 0,
		x REAL NOT NULL DEFAULT 0, z REAL NOT NULL DEFAULT 0, radius REAL NOT NULL DEFAULT 0,
		aggressive INTEGER NOT NULL DEFAULT 1, note TEXT NOT NULL DEFAULT '', source TEXT NOT NULL DEFAULT 'gm',
		UNIQUE (npc_name, world, x, z, radius));
		INSERT INTO npcaggroplace (npc_name, world, x, z, radius, aggressive) VALUES ('test howler', 0, 100, 200, 300, 1)`); err != nil {
		t.Fatal(err)
	}
	raw.Close()
	for start := 1; start <= 2; start++ {
		db, err := NewSQLite(path)
		if err != nil {
			t.Fatal(err)
		}
		var n, si int
		if err := db.QueryRow(`SELECT COUNT(*), MIN(see_invis) FROM npcaggroplace`).Scan(&n, &si); err != nil || n != 1 || si != -1 {
			t.Fatalf("start %d: %d rows, see_invis %d (%v)", start, n, si, err)
		}
		rows, err := db.NPCAggroPlaces()
		if err != nil || len(rows) != 1 {
			t.Fatalf("start %d: %+v (%v)", start, rows, err)
		}
		if r := rows[0]; !r.Aggressive || r.AggroNoWord || r.SeeInvisWord || r.SeeInvis || r.Radius != 300 {
			t.Errorf("start %d: the old row reads %+v", start, r)
		}
		db.Close()
	}
	db, err := NewSQLite(path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := db.Exec(`INSERT INTO npcaggroplace (npc_name, world, x, z, radius, aggressive, see_invis)
		VALUES ('test seer', 3, 10, 20, 90, -1, 1), ('test blind', 3, 10, 20, 90, 0, 0)`); err != nil {
		t.Fatal(err)
	}
	rows, _ := db.NPCAggroPlaces()
	for _, r := range rows {
		switch r.Name {
		case "test seer":
			if r.Aggressive || !r.AggroNoWord || !r.SeeInvisWord || !r.SeeInvis {
				t.Errorf("the -1/1 row: %+v", r)
			}
		case "test blind":
			if r.Aggressive || r.AggroNoWord || !r.SeeInvisWord || r.SeeInvis {
				t.Errorf("the 0/0 row: %+v", r)
			}
		}
	}
}
