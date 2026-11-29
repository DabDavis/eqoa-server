package database

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"sort"
	"strings"
)

// copyedits.go — a GM's edit of a copy record survives the start's syncs (the owner, 2026-11-29: GM forestwood's panel
// edits of Ascended and imported copies "didn't stick": Ascended Keeper's Mace's slot, Ascended Keeper's Focus's
// classes, Ascended Chosen's Baton's attack type, Ascended Warmonger's Club's slot and damage, the icons of Sapphyra's
// Sword and Tower of Woe's imported copies, all put back to their bases' at the next start by SyncAscendedCopies and
// SyncImportedCopies, with no audit row).
//
// Table itemcopysynced keeps, for every copy either sync looks after, the values its last sync left on the copy (vals)
// and the columns that are the copy's own (own). At a start, before a copy is made its base again, each of its
// columns that no longer holds what the last sync left was changed since by someone else (a GM, the panel, a petition's
// fix): that column joins own. A column in own keeps the copy's value through every sync after; the rest still follow
// the base. A copy synced for the first time has no vals, so nothing of it is taken as an edit (its present values are
// what the old code left). To give a column back to its base, take it out of own (or delete the copy's row).
const copySyncedSchema = `CREATE TABLE IF NOT EXISTS itemcopysynced (
	patternid INTEGER PRIMARY KEY,
	vals      TEXT NOT NULL DEFAULT '',
	own       TEXT NOT NULL DEFAULT ''
)`

// copyEdits is a copy's row before its sync and the columns it keeps.
type copyEdits struct {
	id   int
	cur  map[string]any
	keep []string
}

// copyRow reads a copy's columns (all but patternid) as values that compare by their text.
func copyRow(tx *sql.Tx, id int, cols []string) (map[string]any, error) {
	var qs []string
	var names []string
	for _, c := range cols {
		if strings.EqualFold(c, "patternid") {
			continue
		}
		qs = append(qs, `"`+c+`"`)
		names = append(names, c)
	}
	vals := make([]any, len(names))
	ptrs := make([]any, len(names))
	for i := range vals {
		ptrs[i] = &vals[i]
	}
	if err := tx.QueryRow(`SELECT `+strings.Join(qs, ", ")+` FROM itempattern WHERE patternid = ?`, id).Scan(ptrs...); err != nil {
		return nil, err
	}
	out := make(map[string]any, len(names))
	for i, n := range names {
		v := vals[i]
		if b, ok := v.([]byte); ok {
			v = string(b)
		}
		out[n] = v
	}
	return out, nil
}

// copyValueText is a value as copyedits compares it: its text, NULL apart.
func copyValueText(v any) string {
	if v == nil {
		return "\x00NULL"
	}
	return fmt.Sprint(v)
}

// copyEditsBefore reads a copy before its sync: its row, and the columns it keeps (those in own, and those changed
// since the last sync's vals). ruled are columns its sync has a rule of its own for (an Ascended copy's race mask and
// look: ascended.go), never taken as an edit here.
func copyEditsBefore(tx *sql.Tx, id int, cols []string, ruled map[string]bool) (*copyEdits, error) {
	if _, err := tx.Exec(copySyncedSchema); err != nil {
		return nil, err
	}
	cur, err := copyRow(tx, id, cols)
	if err != nil {
		return nil, err
	}
	var valsText, ownText string
	switch err := tx.QueryRow(`SELECT vals, own FROM itemcopysynced WHERE patternid = ?`, id).Scan(&valsText, &ownText); {
	case err == sql.ErrNoRows:
	case err != nil:
		return nil, err
	}
	keep := map[string]bool{}
	for _, c := range strings.Split(ownText, ",") {
		if c = strings.TrimSpace(c); c != "" && !ruled[strings.ToLower(c)] {
			keep[c] = true
		}
	}
	if valsText != "" {
		var last map[string]string
		if err := json.Unmarshal([]byte(valsText), &last); err == nil {
			for c, v := range cur {
				if was, ok := last[c]; ok && was != copyValueText(v) && !ruled[strings.ToLower(c)] {
					keep[c] = true
				}
			}
		}
	}
	e := &copyEdits{id: id, cur: cur}
	for c := range keep {
		if _, ok := cur[c]; ok {
			e.keep = append(e.keep, c)
		}
	}
	sort.Strings(e.keep)
	return e, nil
}

// after puts the kept columns back on the copy the sync has just written, and remembers what this sync left and
// which columns are the copy's own. It reports whether the copy differs from what it was before the sync.
func (e *copyEdits) after(tx *sql.Tx, cols []string) (bool, error) {
	if len(e.keep) > 0 {
		var sets []string
		var args []any
		for _, c := range e.keep {
			sets = append(sets, `"`+c+`" = ?`)
			args = append(args, e.cur[c])
		}
		args = append(args, e.id)
		if _, err := tx.Exec(`UPDATE itempattern SET `+strings.Join(sets, ", ")+` WHERE patternid = ?`, args...); err != nil {
			return false, err
		}
	}
	now, err := copyRow(tx, e.id, cols)
	if err != nil {
		return false, err
	}
	vals := make(map[string]string, len(now))
	changed := false
	for c, v := range now {
		vals[c] = copyValueText(v)
		if vals[c] != copyValueText(e.cur[c]) {
			changed = true
		}
	}
	b, err := json.Marshal(vals)
	if err != nil {
		return false, err
	}
	_, err = tx.Exec(`INSERT INTO itemcopysynced (patternid, vals, own) VALUES (?, ?, ?)
		ON CONFLICT(patternid) DO UPDATE SET vals = excluded.vals, own = excluded.own`, e.id, string(b), strings.Join(e.keep, ","))
	return changed, err
}
