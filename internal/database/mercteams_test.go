package database

import (
	"database/sql"
	"errors"
	"reflect"
	"testing"
	"time"

	_ "modernc.org/sqlite"
)

func mercTeamsDB(t *testing.T) *SQLiteDB {
	t.Helper()
	db, err := NewSQLite(t.TempDir() + "/teams.db")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	return db
}

// every charmercitem row of every character, for comparing.
func mercItemRows(t *testing.T, db *SQLiteDB) []string {
	t.Helper()
	rows, err := db.Query(`SELECT id || '/' || serverid || '/' || slot || '/' || patternid || '/' || stack || '/' || remainhp || '/' ||
		charges || '/' || equiploc || '/' || wore FROM charmercitem ORDER BY id`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var s string
		if err := rows.Scan(&s); err != nil {
			t.Fatal(err)
		}
		out = append(out, s)
	}
	return out
}

func addMercItem(t *testing.T, db *SQLiteDB, char uint32, slot, pattern, stack, equip int) int {
	t.Helper()
	res, err := db.Exec(`INSERT INTO charmercitem (serverid, slot, patternid, stack, remainhp, charges, equiploc) VALUES (?, ?, ?, ?, 77, 3, ?)`,
		char, slot, pattern, stack, equip)
	if err != nil {
		t.Fatal(err)
	}
	id, _ := res.LastInsertId()
	return int(id)
}

// A team keeps every column of its mercs' rows but their rest and hire time;
// saved again it holds the new mercs alone and its name; another character's
// and the other team are left; a deleted character's go with its mercs.
func TestMercTeamsKept(t *testing.T) {
	db := mercTeamsDB(t)
	at := time.Unix(1_800_000_000, 0).UTC()
	full := MercRow{ServerID: 5, Slot: 2, Name: "Ithiel", Class: 13, Race: 2, Sex: 1, Face: 1, HairColor: 2, HairLength: 3, HairStyle: 4,
		Stance: 3, Path: 1, Pet: "air", Offensive: true, SpellsOff: []int{4, 9}, AoE: true, Master: "Lich",
		SpellSlots: []int{1, 0, 3, 0, 0, 0, 0, 0, 0, 10}, HideHelm: true, HideLook: true, Were: "Feral Form", Surname: "Vale"}
	// every field of a row is set, so one a new column adds is seen here
	for v, i := reflect.ValueOf(full), 0; i < v.NumField(); i++ {
		if f := v.Type().Field(i).Name; v.Field(i).IsZero() && f != "DeadUntil" && f != "Hired" {
			t.Errorf("the test's merc sets no %s: set it, so a team is seen to keep it", f)
		}
	}
	hired := full
	hired.DeadUntil, hired.Hired = at.Add(time.Minute), at
	if err := db.SaveMercTeam(5, 1, []MercRow{hired, {Slot: 3, Name: "Jorador", Class: 9, Path: -1}}, at); err != nil {
		t.Fatal(err)
	}
	if err := db.SaveMercTeam(5, 2, []MercRow{{Slot: 1, Name: "Other", Path: -1}}, at); err != nil {
		t.Fatal(err)
	}
	if err := db.SaveMercTeam(6, 1, []MercRow{{Slot: 1, Name: "Hers", Path: -1}}, at); err != nil {
		t.Fatal(err)
	}
	teams, err := db.MercTeams(5)
	if err != nil || len(teams) != 2 || len(teams[1].Mercs) != 2 || !teams[1].Saved.Equal(at) {
		t.Fatalf("teams: %+v %v", teams, err)
	}
	if got := teams[1].Mercs[0]; !reflect.DeepEqual(got, full) {
		t.Errorf("kept\n%+v, saved\n%+v", got, full)
	}
	if got := teams[1].Mercs[1]; got.SpellSlots != nil || got.Path != -1 || got.ServerID != 5 {
		t.Errorf("its second: %+v", got)
	}
	if teams[1].Label() != "Team 1" || teams[2].Label() != "Team 2" {
		t.Errorf("with no names: %q and %q", teams[1].Label(), teams[2].Label())
	}
	if err := db.SetMercTeamName(5, 1, "Raid"); err != nil {
		t.Fatal(err)
	}
	if err := db.SetMercTeamName(7, 1, "None"); err == nil {
		t.Error("a team that is not there was named")
	}
	if err := db.SaveMercTeam(5, 1, []MercRow{{Slot: 1, Name: "New", Class: 4, Path: -1}}, at.Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	teams, _ = db.MercTeams(5)
	if len(teams[1].Mercs) != 1 || teams[1].Mercs[0].Name != "New" || teams[1].Label() != "Raid" || teams[2].Mercs[0].Name != "Other" {
		t.Errorf("saved again: %+v", teams)
	}
	for _, bad := range []struct {
		team int
		n    int
	}{{0, 1}, {MercTeamSlots + 1, 1}, {1, 0}, {1, MercSlots + 1}} {
		if err := db.SaveMercTeam(5, bad.team, make([]MercRow, bad.n), at); err == nil {
			t.Errorf("team %d of %d mercs was saved", bad.team, bad.n)
		}
	}
	if err := db.DeleteMercs(5); err != nil {
		t.Fatal(err)
	}
	if teams, _ := db.MercTeams(5); len(teams) != 0 {
		t.Errorf("a deleted character's teams: %+v", teams)
	}
	if teams, _ := db.MercTeams(6); len(teams) != 1 {
		t.Error("another character's team went with it")
	}
}

// A swap moves no record from its place and changes nothing of it but where it
// is worn and its wore; what a place holds with no merc before or after goes
// to the keeping; another character's rows are left. Refused (the hires
// changed meanwhile, a record to be worn elsewhere now, a place that is not
// kept, another's row), nothing at all is changed.
func TestSwapMercsIsAllOrNothing(t *testing.T) {
	db := mercTeamsDB(t)
	was := []MercRow{{ServerID: 5, Slot: 1, Name: "Wa", Class: 0, Path: -1}, {ServerID: 5, Slot: 2, Name: "Cl", Class: 9, Path: -1}}
	for _, r := range append([]MercRow{{ServerID: 6, Slot: 1, Name: "Hers", Class: 2, Path: -1}}, was...) {
		if err := db.SetMerc(r); err != nil {
			t.Fatal(err)
		}
	}
	plate := addMercItem(t, db, 5, 1, 100, 1, 5)
	potion := addMercItem(t, db, 5, 1, 101, 40, -1)
	mace := addMercItem(t, db, 5, 2, 102, 1, 14)
	stray := addMercItem(t, db, 5, 3, 103, 1, 4) // no hire there
	hers := addMercItem(t, db, 6, 1, 100, 1, 5)
	before := mercItemRows(t, db)
	next := []MercRow{{ServerID: 5, Slot: 1, Name: "Wi", Class: 13, Path: 1}, {ServerID: 5, Slot: 3, Name: "Mo", Class: 4, Path: -1}}

	refused := func(name string, want error, was, next []MercRow, fits ...MercItemFit) {
		t.Helper()
		err := db.SwapMercs(5, was, next, fits)
		if err == nil || want != nil && !errors.Is(err, want) {
			t.Errorf("%s: %v", name, err)
		}
		if got := mercItemRows(t, db); !reflect.DeepEqual(got, before) {
			t.Errorf("%s changed the items:\n%v, were\n%v", name, got, before)
		}
		rows, _ := db.Mercs(5)
		if len(rows) != 2 || rows[0].Name != "Wa" || rows[1].Name != "Cl" {
			t.Errorf("%s changed the hires: %+v", name, rows)
		}
	}
	other := []MercRow{was[0], {ServerID: 5, Slot: 2, Name: "Cl", Class: 8, Path: -1}}
	refused("a hire of another class now", ErrMercsChanged, other, next)
	refused("a hire more than was read", ErrMercsChanged, was[:1], next)
	refused("a hire that has gone", ErrMercsChanged, append(was[:2:2], MercRow{ServerID: 5, Slot: 3, Name: "Go"}), next)
	refused("a record to be worn that is another place's", ErrMercsChanged, was, next, MercItemFit{ID: mace, Slot: 1, EquipLoc: 14})
	refused("another character's record", ErrMercsChanged, was, next, MercItemFit{ID: hers, Slot: 1, EquipLoc: 5})
	refused("a record of a place not kept", nil, was, next, MercItemFit{ID: mace, Slot: 2, EquipLoc: 14})
	refused("another character's merc", nil, was, []MercRow{{ServerID: 6, Slot: 1, Name: "No"}})
	refused("two in a place", nil, was, []MercRow{next[0], next[0]})
	refused("a place there is not", nil, was, []MercRow{{ServerID: 5, Slot: 4, Name: "No"}})
	refused("no merc", nil, was, nil)

	gone := addMercItem(t, db, 5, 1, 104, 1, -1)
	if err := db.UseMercItem(5, gone, 1); err != nil { // used up since it was read
		t.Fatal(err)
	}
	if err := db.SwapMercs(5, was, next, []MercItemFit{
		{ID: plate, Slot: 1, EquipLoc: -1, Wore: map[int]int{13: -1, 0: 5}},
		{ID: potion, Slot: 1, EquipLoc: -1, Wore: map[int]int{0: -1}},
		{ID: gone, Slot: 1, EquipLoc: -1, Wore: map[int]int{0: -1}},
	}); err != nil {
		t.Fatal(err)
	}
	want := []string{
		"1/5/1/100/1/77/3/-1/0:5,13:-1", // the plate, carried, its place's
		"2/5/1/101/40/77/3/-1/0:-1",     // the potions, all forty
		"3/5/0/102/1/77/3/-1/",          // the place with no merc now: the keeping
		"4/5/0/103/1/77/3/-1/",          // and the one with none before
		"5/6/1/100/1/77/3/5/",           // another character's
	}
	if got := mercItemRows(t, db); !reflect.DeepEqual(got, want) || stray != 4 {
		t.Errorf("after the swap:\n%v, want\n%v", got, want)
	}
	rows, _ := db.Mercs(5)
	if len(rows) != 2 || rows[0].Name != "Wi" || rows[0].Class != 13 || rows[0].Path != 1 || rows[1].Slot != 3 || rows[1].Name != "Mo" {
		t.Errorf("the hires: %+v", rows)
	}
	if hers, _ := db.Mercs(6); len(hers) != 1 || hers[0].Name != "Hers" {
		t.Errorf("another character's hire: %+v", hers)
	}
}

// A database from before the teams opens with each item as it was, its wore
// empty, and the teams' tables made; a second open changes nothing. A
// charmercteammerc without a column added since gets it.
func TestMercTeamsMigration(t *testing.T) {
	path := t.TempDir() + "/old.db"
	raw, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	for _, q := range []string{
		`CREATE TABLE charmercitem (id INTEGER PRIMARY KEY AUTOINCREMENT, serverid INTEGER NOT NULL, slot INTEGER NOT NULL,
			patternid INTEGER NOT NULL, stack INTEGER NOT NULL DEFAULT 1, remainhp INTEGER NOT NULL DEFAULT 0,
			charges INTEGER NOT NULL DEFAULT 0, equiploc INTEGER NOT NULL DEFAULT -1, added TEXT NOT NULL DEFAULT '')`,
		`INSERT INTO charmercitem (serverid, slot, patternid, stack, remainhp, charges, equiploc) VALUES (5, 1, 100, 1, 77, 3, 5)`,
		`CREATE TABLE charmercteammerc (team INTEGER NOT NULL, serverid INTEGER NOT NULL, slot INTEGER NOT NULL DEFAULT 1,
			name TEXT NOT NULL, class INTEGER NOT NULL, race INTEGER NOT NULL, sex INTEGER NOT NULL DEFAULT 0,
			face INTEGER NOT NULL DEFAULT 0, hair_color INTEGER NOT NULL DEFAULT 0, hair_length INTEGER NOT NULL DEFAULT 0,
			hair_style INTEGER NOT NULL DEFAULT 0, stance INTEGER NOT NULL DEFAULT 2, dead_until TEXT NOT NULL DEFAULT '',
			hired TEXT NOT NULL DEFAULT '', PRIMARY KEY (serverid, team, slot))`,
	} {
		if _, err := raw.Exec(q); err != nil {
			t.Fatal(err)
		}
	}
	raw.Close()
	for range 2 {
		db, err := NewSQLite(path)
		if err != nil {
			t.Fatal(err)
		}
		if got := mercItemRows(t, db); !reflect.DeepEqual(got, []string{"1/5/1/100/1/77/3/5/"}) {
			t.Errorf("the item after the open: %v", got)
		}
		if err := db.SaveMercTeam(5, 1, []MercRow{{Slot: 1, Name: "Ithiel", Surname: "Vale", Path: 1}}, time.Now()); err != nil {
			t.Fatal(err)
		}
		if teams, err := db.MercTeams(5); err != nil || teams[1].Mercs[0].Surname != "Vale" || teams[1].Mercs[0].Path != 1 {
			t.Fatalf("a team in the table made before: %+v %v", teams, err)
		}
		db.Close()
	}
}

func TestMercWore(t *testing.T) {
	for s, want := range map[string]map[int]int{
		"":                     {},
		"0:5,13:-1":            {0: 5, 13: -1},
		" 0 : 5 ,x:1,2,3:y,4:": {0: 5},
		"7:-9":                 {7: -1},
	} {
		if got := parseMercWore(s); !reflect.DeepEqual(got, want) {
			t.Errorf("%q reads %v, want %v", s, got, want)
		}
	}
	if got := formatMercWore(map[int]int{13: -1, 0: 5, 9: 14}); got != "0:5,9:14,13:-1" {
		t.Errorf("written %q", got)
	}
}
