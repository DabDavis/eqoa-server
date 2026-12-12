package database

import (
	"strings"
	"testing"
)

// A GM-only spell (spellowners) shows in its owners' books alone; another
// account's character keeps its spells row but neither its book nor its bar
// rows hold it, and an owner row taken back restores it. A spell with no
// owners is everyone's.
func TestSpellOwnersKeepAGMSpellToItsOwners(t *testing.T) {
	db, err := NewSQLite(t.TempDir() + "/owners.db")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	const gm, other = 7001, 7002 // characters (serverid) of accounts 10 and 19
	insertRow(t, db, "characters", map[string]any{"serverid": gm, "accountid": 10, "charName": "Gmchar"})
	insertRow(t, db, "characters", map[string]any{"serverid": other, "accountid": 19, "charName": "Otherchar"})
	insertRow(t, db, "spellpattern", map[string]any{"spellid": 905122, "spellname": "GM Nuke", "spelldesc": ""})
	insertRow(t, db, "spellpattern", map[string]any{"spellid": 100, "spellname": "Plain", "spelldesc": ""})
	for _, q := range []string{
		`INSERT INTO spells (serverid, spellid, addedorder, onHotBar, whereonBar, unk1, showhide) VALUES
			(7001, 905122, 0, 0, -1, 0, -1), (7001, 100, 1, 0, -1, 0, -1),
			(7002, 905122, 0, 1, 9, 0, -1), (7002, 100, 1, 0, -1, 0, -1)`,
		`INSERT INTO spellowners (spellid, accountid) VALUES (905122, 1), (905122, 10)`,
	} {
		if _, err := db.Exec(q); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}
	book := NewSpellbookStore(db)
	ids := func(serverID uint32) map[int]bool {
		t.Helper()
		got := map[int]bool{}
		entries, err := book.GetCharacterSpells(serverID)
		if err != nil {
			t.Fatal(err)
		}
		for _, e := range entries {
			got[int(e.Pattern.SpellID)] = true
		}
		rows, err := book.GetSpellRows(serverID)
		if err != nil {
			t.Fatal(err)
		}
		if len(rows) != len(entries) {
			t.Fatalf("character %d: %d bar rows, %d book entries", serverID, len(rows), len(entries))
		}
		return got
	}
	if got := ids(gm); !got[905122] || !got[100] {
		t.Fatalf("owner's book = %v, want both spells", got)
	}
	if got := ids(other); got[905122] || !got[100] {
		t.Fatalf("other account's book = %v, want only the plain spell", got)
	}
	for _, c := range []struct {
		sid   uint32
		spell int64
		want  bool
	}{{gm, 905122, true}, {other, 905122, false}, {other, 100, true}} {
		ok, err := CanHoldSpell(db.DB, c.sid, c.spell)
		if err != nil || ok != c.want {
			t.Fatalf("CanHoldSpell(%d, %d) = %v, %v; want %v", c.sid, c.spell, ok, err, c.want)
		}
	}
	var n int
	if err := db.QueryRow(`SELECT COUNT(*) FROM spells WHERE serverid = 7002 AND spellid = 905122`).Scan(&n); err != nil || n != 1 {
		t.Fatalf("other account's spells row: %d, %v; want it kept", n, err)
	}
	if _, err := db.Exec(`DELETE FROM spellowners WHERE spellid = 905122`); err != nil {
		t.Fatal(err)
	}
	if got := ids(other); !got[905122] {
		t.Fatalf("with no owners the spell is everyone's again, book = %v", got)
	}
}

// insertRow adds a row to table with the given columns, every other column
// that must be set set to 0.
func insertRow(t *testing.T, db *SQLiteDB, table string, set map[string]any) {
	t.Helper()
	rows, err := db.Query(`SELECT name FROM pragma_table_info(?) WHERE "notnull" = 1 AND dflt_value IS NULL AND pk = 0`, table)
	if err != nil {
		t.Fatal(err)
	}
	var cols []string
	var args []any
	for c, v := range set {
		cols, args = append(cols, c), append(args, v)
	}
	for rows.Next() {
		var c string
		if err := rows.Scan(&c); err != nil {
			t.Fatal(err)
		}
		if _, ok := set[c]; !ok {
			cols, args = append(cols, c), append(args, 0)
		}
	}
	rows.Close()
	q := `INSERT INTO ` + table + ` (` + strings.Join(cols, ", ") + `) VALUES (?` + strings.Repeat(", ?", len(cols)-1) + `)`
	if _, err := db.Exec(q, args...); err != nil {
		t.Fatalf("%s: %v", q, err)
	}
}
