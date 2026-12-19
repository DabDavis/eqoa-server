package database

import (
	"database/sql"
	"fmt"
	"time"
)

// charmercloot: each character's merc looting (handlers/mercloot.go, the
// owner 2026-12-19: "lets add the ability to toggle mercs to loot for players
// if the group has the kill"), a row each, so the choice outlives a logout and
// any restart. loot is 1 when its mercs loot its group's kills for it; full is
// what they do when its pack is full: "stop" (leave the rest on the corpse) or
// "delete" (destroy the pack's cheapest item for a better one). A character
// with no row loots nothing and stops when full. since is when (UTC, RFC 3339).
const charMercLootSchema = `
	CREATE TABLE IF NOT EXISTS charmercloot (
		serverid INTEGER PRIMARY KEY,
		loot     INTEGER NOT NULL DEFAULT 0,
		full     TEXT NOT NULL DEFAULT 'stop',
		since    TEXT NOT NULL DEFAULT ''
	);`

// The full modes.
const (
	MercLootFullStop   = "stop"
	MercLootFullDelete = "delete"
)

// MercLootPref is a character's merc looting.
type MercLootPref struct {
	On     bool
	Delete bool // when full, destroy the cheapest (else stop)
}

func (db *SQLiteDB) ensureCharMercLoot() error {
	if _, err := db.Exec(charMercLootSchema); err != nil {
		return fmt.Errorf("charmercloot: %w", err)
	}
	return nil
}

// MercLoot is the character's merc looting: its row, else off and stop.
func (db *SQLiteDB) MercLoot(serverID uint32) (MercLootPref, error) {
	var on int
	var full string
	err := db.QueryRow(`SELECT loot, full FROM charmercloot WHERE serverid = ?`, serverID).Scan(&on, &full)
	if err == sql.ErrNoRows {
		return MercLootPref{}, nil
	}
	if err != nil {
		return MercLootPref{}, err
	}
	return MercLootPref{On: on != 0, Delete: full == MercLootFullDelete}, nil
}

// SetMercLoot keeps the character's merc looting.
func (db *SQLiteDB) SetMercLoot(serverID uint32, p MercLootPref) error {
	on, full := 0, MercLootFullStop
	if p.On {
		on = 1
	}
	if p.Delete {
		full = MercLootFullDelete
	}
	_, err := db.Exec(`INSERT INTO charmercloot (serverid, loot, full, since) VALUES (?, ?, ?, ?)
		ON CONFLICT(serverid) DO UPDATE SET loot = excluded.loot, full = excluded.full, since = excluded.since`,
		serverID, on, full, time.Now().UTC().Format(time.RFC3339))
	return err
}
