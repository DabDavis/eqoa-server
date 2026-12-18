package database

import (
	"errors"
	"slices"
	"testing"
	"time"
)

// charmercsets: kept across a reopen, by character and class; a name unique
// in any case (saving over takes the new case); ten at most; rename onto
// another's name refused; a character's deletion takes its sets.
func TestMercSpellSetsKept(t *testing.T) {
	path := t.TempDir() + "/sets.db"
	db, err := NewSQLite(path)
	if err != nil {
		t.Fatal(err)
	}
	at := time.Date(2026, 12, 18, 3, 0, 0, 0, time.UTC)
	nukes := []int{950, 0, 0, 951}
	if rep, err := db.SaveMercSpellSet(7, 13, "Nukes", nukes, at); err != nil || rep {
		t.Fatalf("save: %v %v", rep, err)
	}
	if _, err := db.SaveMercSpellSet(7, 9, "Heals", []int{1}, at); err != nil {
		t.Fatal(err)
	}
	if _, err := db.SaveMercSpellSet(8, 13, "Theirs", []int{2}, at); err != nil {
		t.Fatal(err)
	}
	db.Close()
	if db, err = NewSQLite(path); err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	sets, err := db.MercSpellSets(7, 13)
	if err != nil || len(sets) != 1 || sets[0].Name != "Nukes" || !slices.Equal(sets[0].Slots, []int{950, 0, 0, 951, 0, 0, 0, 0, 0, 0}) || !sets[0].Saved.Equal(at) {
		t.Fatalf("after a reopen: %+v %v", sets, err)
	}
	if rep, err := db.SaveMercSpellSet(7, 13, "NUKES", []int{951}, at); err != nil || !rep {
		t.Fatalf("saving over in another case: %v %v", rep, err)
	}
	if sets, _ = db.MercSpellSets(7, 13); len(sets) != 1 || sets[0].Name != "NUKES" || sets[0].Slots[0] != 951 {
		t.Fatalf("saved over: %+v", sets)
	}
	for i := 1; i < MercSpellSetsMax; i++ {
		if _, err := db.SaveMercSpellSet(7, 13, string(rune('a'+i)), nil, at); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := db.SaveMercSpellSet(7, 13, "eleventh", nil, at); !errors.Is(err, ErrMercSpellSetsFull) {
		t.Fatalf("an eleventh: %v", err)
	}
	if _, err := db.SaveMercSpellSet(7, 9, "eleventh", nil, at); err != nil {
		t.Fatalf("another class's count is its own: %v", err)
	}
	if err := db.RenameMercSpellSet(7, 13, "nukes", "B"); !errors.Is(err, ErrMercSpellSetTaken) {
		t.Fatalf("a rename onto b: %v", err)
	}
	if err := db.RenameMercSpellSet(7, 13, "nukes", "Nukes"); err != nil {
		t.Fatalf("a rename of its case: %v", err)
	}
	if err := db.RenameMercSpellSet(7, 13, "none", "x"); !errors.Is(err, ErrMercSpellSetNone) {
		t.Fatalf("a rename of none: %v", err)
	}
	if err := db.DeleteMercSpellSet(7, 13, "nukes"); err != nil {
		t.Fatal(err)
	}
	if _, ok, _ := db.MercSpellSet(7, 13, "Nukes"); ok {
		t.Fatal("deleted, still there")
	}
	if err := db.DeleteMercSpellSet(7, 13, "nukes"); !errors.Is(err, ErrMercSpellSetNone) {
		t.Fatalf("deleted twice: %v", err)
	}
	if err := db.DeleteMercs(7); err != nil {
		t.Fatal(err)
	}
	for _, class := range []int{9, 13} {
		if sets, _ := db.MercSpellSets(7, class); len(sets) != 0 {
			t.Errorf("class %d's sets outlived the character: %d", class, len(sets))
		}
	}
	if sets, _ := db.MercSpellSets(8, 13); len(sets) != 1 {
		t.Error("another character's sets went with it")
	}
}
