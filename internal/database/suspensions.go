package database

import (
	"database/sql"
	"errors"
	"fmt"
	"time"
)

// suspensions: a GM's timed suspensions, a row per account (handlers/suspend.go).
// Until its end the account may not sign in to this shard; each shard keeps its
// own, as chatmutes. A ban without an end is accountinfo.acctstatus.
const suspensionsSchema = `
	CREATE TABLE IF NOT EXISTS suspensions (
		accountid INTEGER PRIMARY KEY,
		until     TEXT NOT NULL,
		gm        TEXT NOT NULL DEFAULT '',
		since     TEXT NOT NULL
	)`

// Suspension is a suspensions row: the account's, until when, given by which
// GM's character, since when.
type Suspension struct {
	AccountID int
	Until     time.Time
	GM        string
	Since     time.Time
}

// ensureSuspensions makes table suspensions (initSchema).
func (db *SQLiteDB) ensureSuspensions() error {
	if _, err := db.Exec(suspensionsSchema); err != nil {
		return fmt.Errorf("suspensions: %w", err)
	}
	return nil
}

// Suspension is the account's row, ended or not; ok false: none.
func (db *SQLiteDB) Suspension(accountID int) (s Suspension, ok bool, err error) {
	var until, since string
	err = db.QueryRow(`SELECT accountid, until, gm, since FROM suspensions WHERE accountid = ?`, accountID).
		Scan(&s.AccountID, &until, &s.GM, &since)
	if errors.Is(err, sql.ErrNoRows) {
		return Suspension{}, false, nil
	}
	if err != nil {
		return Suspension{}, false, err
	}
	if s.Until, err = time.Parse(time.RFC3339, until); err != nil {
		return Suspension{}, false, fmt.Errorf("suspensions: account %d's until %q", accountID, until)
	}
	s.Since, _ = time.Parse(time.RFC3339, since)
	return s, true, nil
}

// SetSuspension keeps the account's suspension, replacing the one it had, then
// deletes every row ended by its Since.
func (db *SQLiteDB) SetSuspension(s Suspension) error {
	since := s.Since.UTC().Format(time.RFC3339)
	if _, err := db.Exec(`INSERT OR REPLACE INTO suspensions (accountid, until, gm, since) VALUES (?, ?, ?, ?)`,
		s.AccountID, s.Until.UTC().Format(time.RFC3339), s.GM, since); err != nil {
		return err
	}
	_, err := db.Exec(`DELETE FROM suspensions WHERE until <= ?`, since)
	return err
}

// ClearSuspension lifts the account's suspension.
func (db *SQLiteDB) ClearSuspension(accountID int) error {
	_, err := db.Exec(`DELETE FROM suspensions WHERE accountid = ?`, accountID)
	return err
}
