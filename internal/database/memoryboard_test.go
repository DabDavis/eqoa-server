package database

import (
	"errors"
	"fmt"
	"testing"
	"time"
)

// memoryDB is a database with accounts 1 to 3 and banned 4, and the characters 101 Ann and 102 Annalt (account 1)
// and 201 Bob (account 2).
func memoryDB(t *testing.T) *SQLiteDB {
	t.Helper()
	db, err := NewSQLite(t.TempDir() + "/eqoa.db")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	for id, status := range map[int]int{1: 1, 2: 1, 3: 0, 4: -1} {
		if _, err := db.Exec(`INSERT INTO accountinfo (accountid, username, acctstatus) VALUES (?, ?, ?)`, id, fmt.Sprint("acct", id), status); err != nil {
			t.Fatal(err)
		}
	}
	for _, c := range []struct {
		id, account, hc int
		name            string
	}{{101, 1, 0, "Ann"}, {102, 1, 1, "Annalt"}, {201, 2, 0, "Bob"}} {
		if _, err := db.Exec(`INSERT INTO characters (serverid, charName, accountid, hardcore, modelid, tclass, race, humType, level, haircolor,
			hairlength, hairstyle, faceoption, sex) VALUES (?, ?, ?, ?, 0, 0, 0, 0, 1, 0, 0, 0, 0, 0)`, c.id, c.name, c.account, c.hc); err != nil {
			t.Fatal(err)
		}
	}
	return db
}

// Rows begin hidden; a main shows one of its own account's characters alone, its alts with it, until hidden, deleted
// or another account's. Accounts may claim one character; one account has it once in any case. An alt's main is its
// account's own main. No account changes another's row; a main taken off takes its alts, and its id is never used
// again. A banned or missing account's rows are not listed, one merely inactive's are. An account has MemoryMost.
func TestMemoryBoardRows(t *testing.T) {
	db := memoryDB(t)
	now := time.Date(2026, 11, 29, 8, 0, 0, 0, time.UTC)
	add := func(account int, main int64, name, server string) int64 {
		t.Helper()
		id, err := db.AddMemory(Memory{AccountID: account, Main: main, Name: name, Server: server}, now)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		return id
	}
	refused := func(what string, err, want error) {
		t.Helper()
		if !errors.Is(err, want) {
			t.Errorf("%s: %v, want %v", what, err, want)
		}
	}
	shown := func() string {
		t.Helper()
		rows, err := db.Memories()
		if err != nil {
			t.Fatal(err)
		}
		s := ""
		for _, r := range rows {
			s += fmt.Sprintf("%s=%s ", r.Name, r.Shown)
		}
		return s
	}

	xan := add(1, 0, "Xanadu", "Hodstock")
	alt := add(1, xan, "Xanalt", "Hodstock")
	his := add(2, 0, "Xanadu", "Hodstock") // the same character, another account's
	add(3, 0, "Quiet", "Hodstock")
	add(4, 0, "Banned", "Hodstock")
	add(9, 0, "Nobody", "Hodstock")
	if got, want := shown(), "Xanadu= Xanalt= Xanadu= Quiet= "; got != want {
		t.Errorf("listed %q, want %q", got, want)
	}
	add(1, 0, "Xanadu", "Marr's Fist") // another server's is another character
	_, err := db.AddMemory(Memory{AccountID: 1, Name: "XANADU", Server: "hodstock"}, now)
	refused("twice", err, ErrMemoryTwice)
	_, err = db.AddMemory(Memory{AccountID: 2, Main: xan, Name: "Thief", Server: "Hodstock"}, now)
	refused("an alt of another account's", err, ErrMemoryGone)
	_, err = db.AddMemory(Memory{AccountID: 1, Main: alt, Name: "Deep", Server: "Hodstock"}, now)
	refused("an alt of an alt", err, ErrMemoryGone)
	for _, m := range []Memory{{AccountID: 1, Name: "X"}, {AccountID: 1, Server: "X"}, {Name: "X", Server: "X"}} {
		if _, err := db.AddMemory(m, now); err == nil {
			t.Errorf("added %+v", m)
		}
	}

	refused("another account's character", db.ShowMemory(1, xan, 201), ErrMemoryGone)
	refused("on another account's row", db.ShowMemory(2, xan, 201), ErrMemoryGone)
	refused("an alt's own", db.ShowMemory(1, alt, 101), ErrMemoryGone)
	if err := db.ShowMemory(1, xan, 101); err != nil {
		t.Fatal(err)
	}
	if got, want := shown(), "Xanadu=Ann Xanalt=Ann Xanadu= Quiet= Xanadu= "; got != want {
		t.Errorf("shown: %q, want %q", got, want)
	}
	if _, err := db.Exec(`UPDATE characters SET accountid = 2 WHERE serverid = 101`); err != nil {
		t.Fatal(err)
	}
	if got, want := shown(), "Xanadu= Xanalt= Xanadu= Quiet= Xanadu= "; got != want {
		t.Errorf("another account's now: %q, want %q", got, want)
	}
	// its own again, then made again by a wipe: the id, under another name, and a rename
	for _, c := range []struct{ what, sql, want string }{
		{"its own again", `UPDATE characters SET accountid = 1 WHERE serverid = 101`, "Ann"},
		{"another character under the id", `UPDATE characters SET charName = 'Newhere' WHERE serverid = 101`, ""},
		{"its name back", `UPDATE characters SET charName = 'Ann' WHERE serverid = 101`, "Ann"},
		{"deleted", `DELETE FROM characters WHERE serverid = 101`, ""},
		{"the name under another id", `UPDATE characters SET charName = 'Ann' WHERE serverid = 102`, ""},
	} {
		if _, err := db.Exec(c.sql); err != nil {
			t.Fatal(err)
		}
		if got, want := shown(), "Xanadu="+c.want+" Xanalt="+c.want+" Xanadu= Quiet= Xanadu= "; got != want {
			t.Errorf("%s: %q, want %q", c.what, got, want)
		}
	}
	if err := errors.Join(db.ShowMemory(1, xan, 102), db.ShowMemory(1, xan, 0)); err != nil {
		t.Fatal(err)
	}
	if got, want := shown(), "Xanadu= Xanalt= Xanadu= Quiet= Xanadu= "; got != want {
		t.Errorf("hidden: %q, want %q", got, want)
	}

	refused("another's guild", db.SetMemoryGuild(1, his, "X"), ErrMemoryGone)
	refused("another's removed", db.RemoveMemory(1, his), ErrMemoryGone)
	if err := errors.Join(db.SetMemoryGuild(2, his, "Old Guild"), db.RemoveMemory(1, xan)); err != nil {
		t.Fatal(err)
	}
	if got, want := shown(), "Xanadu= Quiet= Xanadu= "; got != want {
		t.Errorf("the main and its alt off: %q, want %q", got, want)
	}
	if err := db.RemoveMemory(2, his); err != nil {
		t.Fatal(err)
	}
	last := add(2, 0, "Last", "Hodstock")
	if err := db.RemoveMemory(2, last); err != nil {
		t.Fatal(err)
	}
	if id := add(3, 0, "Next", "Hodstock"); id <= last {
		t.Errorf("id %d used again (the last was %d)", id, last)
	}

	for i := 0; i < MemoryMost; i++ {
		add(2, 0, "Many"+string(rune('a'+i)), "Hodstock")
	}
	_, err = db.AddMemory(Memory{AccountID: 2, Name: "Toomany", Server: "Hodstock"}, now)
	refused("one too many", err, ErrMemoryFull)
}

// An account's characters, and no one else's.
func TestGramAccountCharacters(t *testing.T) {
	db := memoryDB(t)
	got, err := db.GramAccountCharacters(1)
	if err != nil || len(got) != 2 || got[0].Name != "Ann" || got[0].Hardcore || got[1].Name != "Annalt" || !got[1].Hardcore || got[1].ServerID != 102 {
		t.Errorf("account 1: %+v, %v", got, err)
	}
	if got, err := db.GramAccountCharacters(9); err != nil || len(got) != 0 {
		t.Errorf("no account: %+v, %v", got, err)
	}
}

// Another server's character beside a row is kept as that server gave it, with the server, and is never looked for
// here: not even one of the same id, name and account is shown for it. An alt's is its main's. A character of this
// server shown instead, or none, forgets it. Only a main of the account's own takes one, and one that is whole. The
// control: the same character shown as this server's own.
func TestMemoryBoardShowsAnotherServersCharacter(t *testing.T) {
	db := memoryDB(t)
	row := func(m Memory) int64 {
		t.Helper()
		id, err := db.AddMemory(m, time.Now())
		if err != nil {
			t.Fatal(err)
		}
		return id
	}
	main := row(Memory{AccountID: 1, Name: "Xanadu", Server: "Hodstock"})
	alt := row(Memory{AccountID: 1, Main: main, Name: "Xanalt", Server: "Hodstock"})
	list := func(what, want string) {
		t.Helper()
		rows, err := db.Memories()
		if err != nil {
			t.Fatal(err)
		}
		got := ""
		for _, r := range rows {
			got += fmt.Sprintf("%s/%s/%d/%s ", r.Shown, r.ShownOn, r.ShownID, r.ShownName)
		}
		if got != want {
			t.Errorf("%s: %q, want %q", what, got, want)
		}
	}
	list("hidden", "//0/ //0/ ")
	if err := db.ShowMemoryOn(1, main, "v", 101, "Ann"); err != nil {
		t.Fatal(err)
	}
	list("another server's", "/v/101/Ann /v/101/Ann ")
	for what, err := range map[string]error{
		"an alt":            db.ShowMemoryOn(1, alt, "v", 101, "Ann"),
		"another account's": db.ShowMemoryOn(2, main, "v", 201, "Bob"),
	} {
		if !errors.Is(err, ErrMemoryGone) {
			t.Errorf("%s: %v", what, err)
		}
	}
	for what, err := range map[string]error{
		"no server": db.ShowMemoryOn(1, main, "", 101, "Ann"),
		"no id":     db.ShowMemoryOn(1, main, "v", 0, "Ann"),
		"no name":   db.ShowMemoryOn(1, main, "v", 101, ""),
	} {
		if err == nil {
			t.Errorf("%s: taken", what)
		}
	}
	list("unchanged", "/v/101/Ann /v/101/Ann ")
	if err := db.ShowMemory(1, main, 101); err != nil {
		t.Fatal(err)
	}
	list("this server's", "Ann//101/Ann Ann//101/Ann ")
	if err := db.ShowMemoryOn(1, main, "v", 101, "Ann"); err != nil {
		t.Fatal(err)
	}
	if err := db.ShowMemory(1, main, 0); err != nil {
		t.Fatal(err)
	}
	list("hidden again", "//0/ //0/ ")

	for _, c := range []struct {
		account int
		id      uint32
		want    string
	}{{1, 101, "Ann"}, {2, 101, ""}, {1, 999, ""}, {1, 0, ""}} {
		if got, err := db.AccountCharacterName(c.account, c.id); err != nil || got != c.want {
			t.Errorf("account %d's %d: %q, %v", c.account, c.id, got, err)
		}
	}
}

// The table of before two servers shared the board is given its column, once, and its rows, ids and the characters
// they show are as they were.
func TestMemoryBoardOfBeforeItWasShared(t *testing.T) {
	path := t.TempDir() + "/eqoa.db"
	db, err := NewSQLite(path)
	if err != nil {
		t.Fatal(err)
	}
	for _, q := range []string{
		`DROP TABLE memoryboard`,
		`CREATE TABLE memoryboard (id INTEGER PRIMARY KEY AUTOINCREMENT, accountid INTEGER NOT NULL, main INTEGER NOT NULL DEFAULT 0,
			name TEXT NOT NULL, server TEXT NOT NULL, guild TEXT NOT NULL DEFAULT '', shown INTEGER NOT NULL DEFAULT 0,
			shownname TEXT NOT NULL DEFAULT '', added TEXT NOT NULL DEFAULT '')`,
		`INSERT INTO accountinfo (accountid, username) VALUES (1, 'acct1')`,
		`INSERT INTO characters (serverid, charName, accountid, modelid, tclass, race, humType, level, haircolor, hairlength, hairstyle,
			faceoption, sex) VALUES (101, 'Ann', 1, 0, 0, 0, 0, 1, 0, 0, 0, 0, 0)`,
		`INSERT INTO memoryboard (id, accountid, main, name, server, guild, shown, shownname) VALUES
			(7, 1, 0, 'Xanadu', 'Hodstock', 'Old Guard', 101, 'Ann'), (9, 1, 7, 'Xanalt', 'Hodstock', '', 0, ''),
			(44, 1, 0, 'Solo', 'Hodstock', '', 0, '')`,
	} {
		if _, err := db.Exec(q); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}
	db.Close()
	want := "[{7 1 0 Xanadu Hodstock Old Guard Ann  101 Ann} {9 1 7 Xanalt Hodstock  Ann  101 Ann} {44 1 0 Solo Hodstock    0 }]"
	for range 2 {
		if db, err = NewSQLite(path); err != nil {
			t.Fatal(err)
		}
		rows, err := db.Memories()
		if got := fmt.Sprint(rows); err != nil || got != want {
			t.Errorf("%s, %v\nwant %s", got, err, want)
		}
		if err := db.ensureMemoryBoard(); err != nil {
			t.Error(err)
		}
		db.Close()
	}
	if db, err = NewSQLite(path); err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if id, err := db.AddMemory(Memory{AccountID: 1, Name: "New", Server: "Hodstock"}, time.Now()); err != nil || id != 45 {
		t.Errorf("the next row: %d, %v", id, err)
	}
}
