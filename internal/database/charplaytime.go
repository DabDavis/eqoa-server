package database

import (
	"fmt"
	"time"
)

// charplaytime is how long each character has been in the world, in seconds
// (handlers/playtime.go; /played). since is 0 for a character made after the
// table was, whose count is whole; a character older than the table has the
// Unix time its count began, as nothing kept its time before that but a
// Hardcore character's own count (hc_played), which it starts from.
const charPlayTimeSchema = `
	CREATE TABLE charplaytime (
		serverid INTEGER PRIMARY KEY,
		seconds  INTEGER NOT NULL DEFAULT 0,
		since    INTEGER NOT NULL DEFAULT 0
	)`

// ensureCharPlayTime makes the table once, with a row for every character
// there is, all in one transaction.
func (db *SQLiteDB) ensureCharPlayTime(now time.Time) error {
	var n int
	if err := db.QueryRow(`SELECT COUNT(*) FROM sqlite_master WHERE type = 'table' AND name = 'charplaytime'`).Scan(&n); err != nil {
		return fmt.Errorf("charplaytime: %w", err)
	}
	if n > 0 {
		return nil
	}
	tx, err := db.Begin()
	if err != nil {
		return fmt.Errorf("charplaytime: %w", err)
	}
	defer tx.Rollback()
	if _, err := tx.Exec(charPlayTimeSchema); err != nil {
		return fmt.Errorf("charplaytime: %w", err)
	}
	if _, err := tx.Exec(`INSERT OR IGNORE INTO charplaytime (serverid, seconds, since)
		SELECT serverid, COALESCE(hc_played, 0), ? FROM characters WHERE serverid IS NOT NULL`, now.Unix()); err != nil {
		return fmt.Errorf("charplaytime: %w", err)
	}
	return tx.Commit()
}

// AddPlayTime adds seconds in the world to each character's count, by server
// id: all of them or, on an error, none.
func (db *SQLiteDB) AddPlayTime(secs map[uint32]int64) error {
	if len(secs) == 0 {
		return nil
	}
	tx, err := db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	for id, s := range secs {
		if _, err := tx.Exec(`INSERT INTO charplaytime (serverid, seconds) VALUES (?, ?)
			ON CONFLICT (serverid) DO UPDATE SET seconds = seconds + excluded.seconds`, id, s); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// PlayTime is a character's seconds in the world as written, and the Unix time
// its count began (0: with the character).
func (db *SQLiteDB) PlayTime(serverID uint32) (seconds, since int64, err error) {
	err = db.QueryRow(`SELECT COALESCE(MAX(seconds), 0), COALESCE(MAX(since), 0) FROM charplaytime WHERE serverid = ?`,
		serverID).Scan(&seconds, &since)
	return seconds, since, err
}
