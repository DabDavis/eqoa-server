package database

import "testing"

// The memorial with a least level: lower falls left out, and a listed
// character still listed once its player deletes it. With none: every fall,
// until its character is deleted.
func TestMemorialLeastLevel(t *testing.T) {
	for _, tc := range []struct {
		least         int
		before, after string
	}{{0, "Ten Nine", "Nine"}, {10, "Ten", "Ten"}} {
		db, err := NewSQLite(t.TempDir() + "/memorial.db")
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { db.Close() })
		db.SetMemorialMinLevel(tc.least)
		store := NewSQLiteCharacterStore(db)
		ids := map[string]uint32{}
		for i, name := range []string{"Nine", "Ten", "Alive"} {
			rec := CharacterRecord{CharName: name, AccountID: 5, Level: 9 + i, TClass: 3}
			if err := store.Create(&rec); err != nil {
				t.Fatal(err)
			}
			if _, err := db.ChooseHardcore(rec.ServerID, true); err != nil {
				t.Fatal(err)
			}
			ids[name] = rec.ServerID
			if name == "Alive" {
				continue
			}
			if fell, err := db.Fall(FallRecord{ServerID: rec.ServerID, At: int64(1000 + i), Cause: "creature", Killer: "a rat",
				Place: "Halas", World: 1, X: 1.5, Level: 9 + i, Class: 3, Race: 2, CMs: 4, Played: 60}); err != nil || !fell {
				t.Fatalf("%s: %v %v", name, fell, err)
			}
		}
		names := func() (s string) {
			falls, err := db.MemorialList(0)
			if err != nil {
				t.Fatal(err)
			}
			for i, f := range falls {
				if i > 0 {
					s += " "
				}
				s += f.Name
			}
			return s
		}
		if got := names(); got != tc.before {
			t.Errorf("least %d: %q, want %q", tc.least, got, tc.before)
		}
		was, _ := db.MemorialList(1)
		for _, name := range []string{"Ten", "Alive"} {
			if err := store.Delete(ids[name]); err != nil {
				t.Fatal(err)
			}
		}
		if got := names(); got != tc.after {
			t.Errorf("least %d, deleted: %q, want %q", tc.least, got, tc.after)
		}
		if tc.least > 0 {
			now, _ := MemorialListOf(db.DB, 1, tc.least)
			if len(now) != 1 || len(was) != 1 || now[0] != was[0] {
				t.Errorf("the kept fall %+v, was %+v", now, was)
			}
		}
	}
}
