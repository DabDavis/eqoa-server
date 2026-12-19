package database

import "testing"

// A character's merc looting choice: off and stop until set, kept as set.
func TestMercLootChoiceKept(t *testing.T) {
	db, err := NewSQLite(t.TempDir() + "/m.db")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if p, err := db.MercLoot(7); err != nil || p.On || p.Delete {
		t.Fatalf("no row: %+v %v, want off and stop", p, err)
	}
	if err := db.SetMercLoot(7, MercLootPref{On: true, Delete: true}); err != nil {
		t.Fatal(err)
	}
	if err := db.SetMercLoot(7, MercLootPref{On: true}); err != nil {
		t.Fatal(err)
	}
	if p, err := db.MercLoot(7); err != nil || !p.On || p.Delete {
		t.Fatalf("kept %+v %v, want on and stop", p, err)
	}
	if p, _ := db.MercLoot(8); p.On {
		t.Fatal("another character's choice set")
	}
}
