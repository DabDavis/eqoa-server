package database

import (
	"database/sql"
	"reflect"
	"testing"
)

// npcloot.chances: each roll's own chance, in turn (handlers/loot.go rollLoot).

// A list reads as its chances in turn, spaces and fractions kept; empty is
// none; a chance below 0, above 100, empty or unreadable is an error.
func TestParseLootChances(t *testing.T) {
	for _, c := range []struct {
		in   string
		want []float64
	}{
		{"100,75,20", []float64{100, 75, 20}},
		{" 100 , 0.5 ", []float64{100, 0.5}},
		{"0", []float64{0}},
		{"", nil},
		{"  ", nil},
	} {
		got, err := ParseLootChances(c.in)
		if err != nil || !reflect.DeepEqual(got, c.want) {
			t.Errorf("%q: %v (%v), want %v", c.in, got, err, c.want)
		}
	}
	for _, bad := range []string{"100,150", "-1", "100,,20", "x", "NaN", "100;75", "100,"} {
		if got, err := ParseLootChances(bad); err == nil {
			t.Errorf("%q read as %v, want an error", bad, got)
		}
	}
}

// An npcloot made before chances and anylevel gets the columns at the next start, its rows
// kept and rolling as before (rolls rolls at chance); a chances list set then
// reads back a roll each. The control: a new database has it from the start.
func TestNPCLootGainsChances(t *testing.T) {
	path := t.TempDir() + "/old.db"
	raw, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := raw.Exec(`CREATE TABLE npcloot (npc_name TEXT NOT NULL, tablename TEXT NOT NULL,
		chance INTEGER NOT NULL DEFAULT 25, rolls INTEGER NOT NULL DEFAULT 1, note TEXT NOT NULL DEFAULT '',
		source TEXT NOT NULL DEFAULT 'gm', PRIMARY KEY (npc_name, tablename));
		INSERT INTO npcloot (npc_name, tablename, chance, rolls) VALUES ('snowgrin', 'boss snowgrin', 100, 10)`); err != nil {
		t.Fatal(err)
	}
	if has, _ := hasColumn(raw, "npcloot", "chances"); has {
		t.Fatal("the old table already has chances")
	}
	raw.Close()

	db, err := NewSQLite(path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	inv := NewInventoryStore(db)
	rolls, err := inv.NPCLootRolls("Snowgrin", 54)
	if err != nil || len(rolls) != 1 || rolls[0].Chance != 100 || rolls[0].Rolls != 10 || rolls[0].Chances != nil ||
		rolls[0].RollCount() != 10 || rolls[0].AnyLevel {
		t.Fatalf("the old row after the start: %+v (%v)", rolls, err)
	}
	if _, err := db.Exec(`UPDATE npcloot SET chances = '100,75,20' WHERE npc_name = 'snowgrin'`); err != nil {
		t.Fatal(err)
	}
	rolls, err = inv.NPCLootRolls("snowgrin", 54)
	if err != nil || len(rolls) != 1 || !reflect.DeepEqual(rolls[0].Chances, []float64{100, 75, 20}) || rolls[0].RollCount() != 3 {
		t.Fatalf("chances read back as %+v (%v)", rolls, err)
	}

	if _, err := db.Exec(`UPDATE npcloot SET anylevel = 1 WHERE npc_name = 'snowgrin'`); err != nil {
		t.Fatal(err)
	}
	if rolls, err = inv.NPCLootRolls("snowgrin", 54); err != nil || len(rolls) != 1 || !rolls[0].AnyLevel {
		t.Fatalf("anylevel read back as %+v (%v)", rolls, err)
	}

	fresh, err := NewSQLite(t.TempDir() + "/new.db")
	if err != nil {
		t.Fatal(err)
	}
	defer fresh.Close()
	if has, err := hasColumn(fresh.DB, "npcloot", "chances"); err != nil || !has {
		t.Errorf("the control: a new database's npcloot lacks chances (%v)", err)
	}
	if has, err := hasColumn(fresh.DB, "npcloot", "anylevel"); err != nil || !has {
		t.Errorf("the control: a new database's npcloot lacks anylevel (%v)", err)
	}
}
