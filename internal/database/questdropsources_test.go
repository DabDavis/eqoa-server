package database

import "testing"

func TestDropSources(t *testing.T) {
	db, err := NewSQLite(t.TempDir() + "/d.db")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	for _, q := range []string{
		`INSERT INTO loottables (tablename, patternid) VALUES ('bandit sash', 701525), ('other', 9)`,
		`INSERT INTO lootpool (category, npc_name, patternid, minlevel, maxlevel) VALUES ('junk 1-9', 'Bandit', 701525, 3, 7)`,
		`INSERT INTO npcloot (npc_name, tablename, chance) VALUES ('bandit', 'bandit sash', 30), ('bandit henchman', 'bandit sash', 30), ('rat', 'other', 5)`,
	} {
		if _, err := db.Exec(q); err != nil {
			t.Fatal(err)
		}
	}
	got, levels, err := NewQuestStore(db).DropSources(map[int]bool{701525: true})
	if err != nil {
		t.Fatal(err)
	}
	if n := got[701525]; len(n) != 2 || n[0] != "bandit" || n[1] != "bandit henchman" || len(got) != 1 {
		t.Fatalf("sources %v", got)
	}
	// a creature's levels, a row each: its table's, then its own pool row's
	if l := levels[701525]["bandit"]; len(l) != 2 || l[0] != (DropLevels{Min: 1, Max: 60}) || l[1] != (DropLevels{Min: 3, Max: 7}) {
		t.Errorf("the bandit's levels %v", l)
	}
	if l := levels[701525]["bandit henchman"]; len(l) != 1 || l[0] != (DropLevels{Min: 1, Max: 60}) {
		t.Errorf("the henchman's levels %v", l)
	}
}
