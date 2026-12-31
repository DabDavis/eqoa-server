package database

import (
	"fmt"
	"time"
)

// charlfgclosed: the characters that closed the LFG channel with /l off
// (jibrish, 2026-12-25; handlers/lfgchannel.go), a row each, kept until /l on.
// charzoneclosed: the same for the Zone channel, /zone off (handlers/zonechat.go).
const (
	lfgClosedTable  = "charlfgclosed"
	zoneClosedTable = "charzoneclosed"
)

// ensureCharChannelsClosed makes both tables (initSchema).
func (db *SQLiteDB) ensureCharChannelsClosed() error {
	for _, table := range []string{lfgClosedTable, zoneClosedTable} {
		if _, err := db.Exec(`CREATE TABLE IF NOT EXISTS ` + table + ` (
			serverid INTEGER PRIMARY KEY,
			since    TEXT NOT NULL
		)`); err != nil {
			return fmt.Errorf("%s: %w", table, err)
		}
	}
	return nil
}

// LFGClosed is every character that closed the LFG channel.
func (db *SQLiteDB) LFGClosed() ([]uint32, error) { return db.channelClosed(lfgClosedTable) }

// ZoneClosed is every character that ignores the Zone channel.
func (db *SQLiteDB) ZoneClosed() ([]uint32, error) { return db.channelClosed(zoneClosedTable) }

func (db *SQLiteDB) channelClosed(table string) ([]uint32, error) {
	rows, err := db.Query(`SELECT serverid FROM ` + table)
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
	return db.setChannelClosed(lfgClosedTable, serverID, on)
}

// SetZoneClosed keeps the character's /zone off (on) or takes it away.
func (db *SQLiteDB) SetZoneClosed(serverID uint32, on bool) error {
	return db.setChannelClosed(zoneClosedTable, serverID, on)
}

func (db *SQLiteDB) setChannelClosed(table string, serverID uint32, on bool) error {
	if !on {
		_, err := db.Exec(`DELETE FROM `+table+` WHERE serverid = ?`, serverID)
		return err
	}
	_, err := db.Exec(`INSERT OR IGNORE INTO `+table+` (serverid, since) VALUES (?, ?)`,
		serverID, time.Now().UTC().Format(time.RFC3339))
	return err
}
