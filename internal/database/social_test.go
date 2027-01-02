package database

import (
	"slices"
	"testing"
)

// The buddy and ignore lists, kept by character id: a buddy is read as its
// character is now, and a deleted character's lists go with it.
func TestTheSocialListsAreKept(t *testing.T) {
	db, err := NewSQLite(t.TempDir() + "/social.db")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	chars := NewSQLiteCharacterStore(db)
	anna := &CharacterRecord{CharName: "Anna", AccountID: 1, Level: 12, TClass: 1, Race: 2}
	bert := &CharacterRecord{CharName: "Bert", AccountID: 1, Level: 30, TClass: 5, Race: 3}
	for _, c := range []*CharacterRecord{anna, bert} {
		if err := chars.Create(c); err != nil {
			t.Fatal(err)
		}
	}
	a, b := uint32(anna.ServerID), uint32(bert.ServerID)
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	ignores := func(char uint32) []IgnoreName {
		t.Helper()
		l, err := db.Ignores(char)
		must(err)
		return l
	}
	buddies := func(char uint32) []BuddyRecord {
		t.Helper()
		l, err := db.Buddies(char)
		must(err)
		return l
	}

	must(db.AddIgnore(a, IgnoreName{ID: 2, Name: "Gone"}))
	must(db.AddIgnore(a, IgnoreName{ID: 1, Name: "Bert"}))
	if got, want := ignores(a), []IgnoreName{{1, "Bert"}, {2, "Gone"}}; !slices.Equal(got, want) {
		t.Errorf("ignores %v, want %v", got, want)
	}
	for _, want := range []bool{true, false} {
		on, err := db.RemoveIgnore(a, 1)
		must(err)
		if on != want {
			t.Errorf("removed %v, want %v", on, want)
		}
	}

	must(db.AddBuddies(BuddyRecord{ID: a}, BuddyRecord{ID: b}))
	must(db.AddBuddies(BuddyRecord{ID: a}, BuddyRecord{ID: b})) // again: nothing
	if got, want := buddies(a), []BuddyRecord{{ID: b, Name: "Bert", Class: 5, Race: 3, Level: 30}}; !slices.Equal(got, want) {
		t.Errorf("Anna's buddies %v, want %v", got, want)
	}
	must(db.RemoveBuddy(a, b))
	if len(buddies(a)) != 0 || len(buddies(b)) != 1 {
		t.Errorf("one side removed: %v / %v", buddies(a), buddies(b))
	}

	must(db.AddBuddies(BuddyRecord{ID: a}, BuddyRecord{ID: b}))
	must(db.SetAnon(a, true))
	must(db.SetAnon(a, true)) // again: nothing
	must(db.SetAnon(b, true))
	must(chars.Delete(a))
	if anons, err := db.Anons(); err != nil || !slices.Equal(anons, []uint32{b}) {
		t.Errorf("anonymous after Anna is deleted: %v (%v), want Bert alone", anons, err)
	}
	if len(ignores(a)) != 0 || len(buddies(b)) != 0 {
		t.Errorf("a deleted character left: ignores %v, on Bert's list %v", ignores(a), buddies(b))
	}
	var n int
	must(db.QueryRow(`SELECT COUNT(*) FROM charbuddy`).Scan(&n))
	if n != 0 {
		t.Errorf("%d buddy rows left", n)
	}
}

// BuddyOf is the lists a character is on: one side taken off leaves the other.
func TestBuddyOf(t *testing.T) {
	db, err := NewSQLite(t.TempDir() + "/buddyof.db")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	for _, id := range []uint32{7, 9} {
		if err := db.AddBuddies(BuddyRecord{ID: id}, BuddyRecord{ID: 40}); err != nil {
			t.Fatal(err)
		}
	}
	if err := db.RemoveBuddy(7, 40); err != nil {
		t.Fatal(err)
	}
	if got, err := db.BuddyOf(40); err != nil || len(got) != 1 || got[0] != 9 {
		t.Errorf("who lists 40: %v, %v", got, err)
	}
	if got, err := db.BuddyOf(7); err != nil || len(got) != 1 || got[0] != 40 {
		t.Errorf("who lists 7: %v, %v", got, err)
	}
}
