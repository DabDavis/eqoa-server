package database

import (
	"fmt"
	"time"
)

// newyearpops: who shared the New Year's party with whom (handlers/partypopper.go;
// jibrish, 2026-12-28: "It cant be the same person. If you get popped on it
// also counts for your quest credit to"). A row is a character and another
// account it popped a Party Popper on or was popped by, once however often;
// wish is what being popped by that account gave: 0 it has not been, 1 to 8 the
// New Year's Wish, 9 popped with all eight held.
const newYearPopsSchema = `
	CREATE TABLE IF NOT EXISTS newyearpops (
		serverid INTEGER NOT NULL,
		partner  INTEGER NOT NULL,
		wish     INTEGER NOT NULL DEFAULT 0,
		at       TEXT NOT NULL DEFAULT '',
		PRIMARY KEY (serverid, partner)
	)`

func (db *SQLiteDB) ensureNewYearPops() error {
	if _, err := db.Exec(newYearPopsSchema); err != nil {
		return fmt.Errorf("newyearpops: %w", err)
	}
	return nil
}

// NewYearPops is the accounts a character shared the party with, each with the
// wish it gave.
func (db *SQLiteDB) NewYearPops(serverID uint32) (map[int]int, error) {
	rows, err := db.Query(`SELECT partner, wish FROM newyearpops WHERE serverid = ?`, serverID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[int]int{}
	for rows.Next() {
		var partner, wish int
		if err := rows.Scan(&partner, &wish); err != nil {
			return nil, err
		}
		out[partner] = wish
	}
	return out, rows.Err()
}

// SetNewYearPop keeps that a character shared the party with an account, and its wish.
func (db *SQLiteDB) SetNewYearPop(serverID uint32, partner, wish int) error {
	_, err := db.Exec(`INSERT INTO newyearpops (serverid, partner, wish, at) VALUES (?, ?, ?, ?)
		ON CONFLICT (serverid, partner) DO UPDATE SET wish = excluded.wish`, serverID, partner, wish, time.Now().UTC().Format(time.RFC3339))
	return err
}
