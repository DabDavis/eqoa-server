package database

import (
	"errors"
	"fmt"
	"strings"
	"time"
)

// The boxing rules (handlers/boxing.go): boxrules is where one player may have
// how many characters, and what is done past it; boxexempt the accounts that
// share a connection with someone else (a household), never counted with it;
// boxlog what was seen and done.
const boxingSchema = `
CREATE TABLE IF NOT EXISTS boxrules (
	id      INTEGER PRIMARY KEY AUTOINCREMENT,
	name    TEXT NOT NULL,
	world   INTEGER NOT NULL DEFAULT -1,
	x       REAL NOT NULL DEFAULT 0,
	z       REAL NOT NULL DEFAULT 0,
	radius  REAL NOT NULL DEFAULT 0,
	most    INTEGER NOT NULL,
	crowd   INTEGER NOT NULL DEFAULT 0,
	grace   INTEGER NOT NULL DEFAULT 120,
	action  TEXT NOT NULL DEFAULT 'watch',
	enabled INTEGER NOT NULL DEFAULT 1,
	note    TEXT NOT NULL DEFAULT ''
);
CREATE TABLE IF NOT EXISTS boxexempt (
	accountid INTEGER PRIMARY KEY,
	note      TEXT NOT NULL DEFAULT '',
	by        TEXT NOT NULL DEFAULT '',
	at        TEXT NOT NULL DEFAULT ''
);
CREATE TABLE IF NOT EXISTS boxlog (
	id         INTEGER PRIMARY KEY AUTOINCREMENT,
	at         TEXT NOT NULL,
	rule       TEXT NOT NULL,
	characters TEXT NOT NULL,
	what       TEXT NOT NULL
);`

func (db *SQLiteDB) ensureBoxing() error {
	if _, err := db.Exec(boxingSchema); err != nil {
		return fmt.Errorf("boxing: %w", err)
	}
	return nil
}

// What is done with a character past a rule's limit once its time is up.
const (
	BoxWatch  = "watch"  // kept in the log, no one told
	BoxWarn   = "warn"   // told, and no more
	BoxHome   = "home"   // told, then sent to its bind point
	BoxRemove = "remove" // told, then logged out
)

// BoxRule is one place's limit; World -1 is everywhere.
type BoxRule struct {
	ID      int     `json:"id"`
	Name    string  `json:"name"`
	World   int     `json:"world"`
	X       float64 `json:"x"`
	Z       float64 `json:"z"`
	Radius  float64 `json:"radius"`
	Most    int     `json:"most"`  // one player's characters there
	Crowd   int     `json:"crowd"` // only while this many of others' are there; 0 always
	Grace   int     `json:"grace_seconds"`
	Action  string  `json:"action"`
	Enabled bool    `json:"enabled"`
	Note    string  `json:"note"`
}

// Check is what is wrong with a rule.
func (r BoxRule) Check() error {
	switch {
	case strings.TrimSpace(r.Name) == "":
		return errors.New("give it a name")
	case r.Most < 1 || r.Most > 100:
		return errors.New("most is 1 to 100 characters")
	case r.Crowd < 0 || r.Grace < 0 || r.Grace > 3600:
		return errors.New("crowd is 0 or more, grace_seconds 0 to 3600")
	case r.World < -1 || r.World > 255:
		return errors.New("world is a world's index, or -1 for everywhere")
	case r.World >= 0 && r.Radius <= 0:
		return errors.New("give a radius")
	case r.Action != BoxWatch && r.Action != BoxWarn && r.Action != BoxHome && r.Action != BoxRemove:
		return errors.New("action is watch, warn, home or remove")
	case r.World < 0 && r.Action == BoxHome:
		return errors.New("a rule for everywhere cannot send home: watch, warn or remove")
	}
	return nil
}

// BoxRules is every rule.
func (db *SQLiteDB) BoxRules() ([]BoxRule, error) {
	rows, err := db.Query(`SELECT id, name, world, x, z, radius, most, crowd, grace, action, enabled, note FROM boxrules ORDER BY id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []BoxRule{}
	for rows.Next() {
		var r BoxRule
		if err := rows.Scan(&r.ID, &r.Name, &r.World, &r.X, &r.Z, &r.Radius, &r.Most, &r.Crowd, &r.Grace, &r.Action, &r.Enabled, &r.Note); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// SaveBoxRule adds a rule (ID 0) or changes one, and returns its id.
func (db *SQLiteDB) SaveBoxRule(r BoxRule) (int, error) {
	if err := r.Check(); err != nil {
		return 0, err
	}
	args := []any{r.Name, r.World, r.X, r.Z, r.Radius, r.Most, r.Crowd, r.Grace, r.Action, r.Enabled, r.Note}
	if r.ID == 0 {
		res, err := db.Exec(`INSERT INTO boxrules (name, world, x, z, radius, most, crowd, grace, action, enabled, note)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`, args...)
		if err != nil {
			return 0, err
		}
		id, err := res.LastInsertId()
		return int(id), err
	}
	res, err := db.Exec(`UPDATE boxrules SET name = ?, world = ?, x = ?, z = ?, radius = ?, most = ?, crowd = ?, grace = ?,
		action = ?, enabled = ?, note = ? WHERE id = ?`, append(args, r.ID)...)
	if err != nil {
		return 0, err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return 0, fmt.Errorf("no boxing rule %d", r.ID)
	}
	return r.ID, nil
}

// DeleteBoxRule takes a rule away.
func (db *SQLiteDB) DeleteBoxRule(id int) error {
	res, err := db.Exec(`DELETE FROM boxrules WHERE id = ?`, id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return fmt.Errorf("no boxing rule %d", id)
	}
	return nil
}

// BoxExempt is the accounts never counted with others on their connection,
// and why.
func (db *SQLiteDB) BoxExempt() (map[int]string, error) {
	rows, err := db.Query(`SELECT accountid, note FROM boxexempt`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[int]string{}
	for rows.Next() {
		var id int
		var note string
		if err := rows.Scan(&id, &note); err != nil {
			return nil, err
		}
		out[id] = note
	}
	return out, rows.Err()
}

// SetBoxExempt exempts an account, or takes the exemption back.
func (db *SQLiteDB) SetBoxExempt(account int, on bool, note, by string, at time.Time) error {
	if !on {
		_, err := db.Exec(`DELETE FROM boxexempt WHERE accountid = ?`, account)
		return err
	}
	_, err := db.Exec(`INSERT INTO boxexempt (accountid, note, by, at) VALUES (?, ?, ?, ?)
		ON CONFLICT(accountid) DO UPDATE SET note = excluded.note, by = excluded.by, at = excluded.at`,
		account, note, by, at.UTC().Format(time.RFC3339))
	return err
}

// BoxLogRow is one thing seen or done.
type BoxLogRow struct {
	ID         int    `json:"id"`
	At         string `json:"at"`
	Rule       string `json:"rule"`
	Characters string `json:"characters"`
	What       string `json:"what"`
}

// boxLogKept is how many rows of it are kept.
const boxLogKept = 5000

// LogBoxing keeps one, and lets the oldest go.
func (db *SQLiteDB) LogBoxing(rule, characters, what string, at time.Time) error {
	res, err := db.Exec(`INSERT INTO boxlog (at, rule, characters, what) VALUES (?, ?, ?, ?)`, at.UTC().Format(time.RFC3339), rule, characters, what)
	if err != nil {
		return err
	}
	if id, _ := res.LastInsertId(); id%100 == 0 {
		_, err = db.Exec(`DELETE FROM boxlog WHERE id <= ?`, id-boxLogKept)
	}
	return err
}

// BoxLog is the newest limit rows, newest first.
func (db *SQLiteDB) BoxLog(limit int) ([]BoxLogRow, error) {
	rows, err := db.Query(`SELECT id, at, rule, characters, what FROM boxlog ORDER BY id DESC LIMIT ?`, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []BoxLogRow{}
	for rows.Next() {
		var r BoxLogRow
		if err := rows.Scan(&r.ID, &r.At, &r.Rule, &r.Characters, &r.What); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}
