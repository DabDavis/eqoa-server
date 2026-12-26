package database

import (
	"fmt"
	"time"
)

// charlfgclosed: the characters that closed the LFG channel with /l off
// (jibrish, 2026-12-25; handlers/lfgchannel.go), a row each, kept until /l on.
const charLFGClosedSchema = `
	CREATE TABLE IF NOT EXISTS charlfgclosed (
		serverid INTEGER PRIMARY KEY,
		since    TEXT NOT NULL
	)`

// ensureCharLFGClosed makes table charlfgclosed (initSchema).
func (db *SQLiteDB) ensureCharLFGClosed() error {
	if _, err := db.Exec(charLFGClosedSchema); err != nil {
		return fmt.Errorf("charlfgclosed: %w", err)
	}
	return nil
}

// LFGClosed is every character that closed the LFG channel.
func (db *SQLiteDB) LFGClosed() ([]uint32, error) {
	rows, err := db.Query(`SELECT serverid FROM charlfgclosed`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []uint32
	for rows.Next() {
		var id uint32
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		out = append(out, id)
	}
	return out, rows.Err()
}

// SetLFGClosed keeps the character's /l off (on) or takes it away.
func (db *SQLiteDB) SetLFGClosed(serverID uint32, on bool) error {
	if !on {
		_, err := db.Exec(`DELETE FROM charlfgclosed WHERE serverid = ?`, serverID)
		return err
	}
	_, err := db.Exec(`INSERT OR IGNORE INTO charlfgclosed (serverid, since) VALUES (?, ?)`,
		serverID, time.Now().UTC().Format(time.RFC3339))
	return err
}
