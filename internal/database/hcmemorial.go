package database

import (
	"database/sql"
	"fmt"
)

// hcmemorial.go — which fallen Hardcore characters the Memorial of the Fallen
// lists (world.hardcore.memorial_min_level; Jibrish, 2026-12-28: "memory of
// the fallen needs to update for characters level 10+ on slagbreath that die
// in HC mode").
//
// A fall is kept on its character's row (hardcore.go), so a player deleting
// the character took its name off the memorial. With a least level set, a
// fallen character of it or higher is copied to hcmemorial as it is deleted,
// and stays listed. With none set (0) nothing is copied and every fallen
// character still on its row is listed, as before.

// ensureHCMemorial makes table hcmemorial (ensureHardcore).
func (db *SQLiteDB) ensureHCMemorial() error {
	if _, err := db.Exec(`CREATE TABLE IF NOT EXISTS hcmemorial (
		serverid  INTEGER PRIMARY KEY,  -- the deleted character's
		charName  TEXT NOT NULL,
		accountid INTEGER NOT NULL,
		hc_born   INTEGER NOT NULL DEFAULT 0,
		fallen_at INTEGER NOT NULL,
		fallen_cause TEXT NOT NULL DEFAULT '', fallen_killer TEXT NOT NULL DEFAULT '', fallen_place TEXT NOT NULL DEFAULT '',
		fallen_world INTEGER NOT NULL DEFAULT 0,
		fallen_x REAL NOT NULL DEFAULT 0, fallen_y REAL NOT NULL DEFAULT 0, fallen_z REAL NOT NULL DEFAULT 0,
		fallen_level INTEGER NOT NULL DEFAULT 0, fallen_class INTEGER NOT NULL DEFAULT 0, fallen_race INTEGER NOT NULL DEFAULT 0,
		fallen_cms INTEGER NOT NULL DEFAULT 0, fallen_played INTEGER NOT NULL DEFAULT 0
	)`); err != nil {
		return fmt.Errorf("hcmemorial: %w", err)
	}
	return nil
}

// memorialColumns are a fall's columns, the same in characters and hcmemorial.
const memorialColumns = `serverid, charName, accountid, hc_born, fallen_at, fallen_cause, fallen_killer, fallen_place,
	fallen_world, fallen_x, fallen_y, fallen_z, fallen_level, fallen_class, fallen_race, fallen_cms, fallen_played`

// SetMemorialMinLevel sets the least level the memorial lists and keeps past a
// deletion (world.hardcore.memorial_min_level; 0: every level, none kept).
func (db *SQLiteDB) SetMemorialMinLevel(level int) { db.memorialMin.Store(int32(max(level, 0))) }

// keepFallen copies a fallen Hardcore character the memorial lists to
// hcmemorial, before its row is deleted.
func (db *SQLiteDB) keepFallen(serverID uint32) error {
	least := db.memorialMin.Load()
	if least <= 0 {
		return nil
	}
	_, err := db.Exec(`INSERT OR REPLACE INTO hcmemorial (`+memorialColumns+`) SELECT `+memorialColumns+`
		FROM characters WHERE serverid = ? AND hardcore = 1 AND fallen_at > 0 AND fallen_level >= ?`, serverID, least)
	return err
}

// MemorialList is the falls the memorial shows, the newest first, at most
// limit (0: all).
func (db *SQLiteDB) MemorialList(limit int) ([]FallRecord, error) {
	return memorialList(db.DB, limit, int(db.memorialMin.Load()))
}

// MemorialListOf is MemorialList on any database (another shard's, opened
// read-only) with that shard's least level: a database without the Hardcore
// columns has none.
func MemorialListOf(q *sql.DB, limit, least int) ([]FallRecord, error) {
	if ok, err := hasColumn(q, "characters", "fallen_played"); err != nil || !ok {
		return nil, err
	}
	return memorialList(q, limit, least)
}

func memorialList(q *sql.DB, limit, least int) ([]FallRecord, error) {
	query := `SELECT ` + memorialColumns + ` FROM characters WHERE hardcore = 1 AND fallen_at > 0 AND fallen_level >= ?`
	args := []any{least}
	if least > 0 {
		// another shard's database may be of a build before the table
		kept, err := hasColumn(q, "hcmemorial", "serverid")
		if err != nil {
			return nil, err
		}
		if kept { // a row whose character is still here (a deletion that failed) is its character's
			query += ` UNION ALL SELECT ` + memorialColumns + ` FROM hcmemorial
				WHERE fallen_level >= ? AND serverid NOT IN (SELECT serverid FROM characters)`
			args = append(args, least)
		}
	}
	query += ` ORDER BY fallen_at DESC, serverid DESC`
	if limit > 0 {
		query += ` LIMIT ?`
		args = append(args, limit)
	}
	rows, err := q.Query(query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []FallRecord
	for rows.Next() {
		var f FallRecord
		if err := rows.Scan(&f.ServerID, &f.Name, &f.AccountID, &f.Born, &f.At, &f.Cause, &f.Killer, &f.Place,
			&f.World, &f.X, &f.Y, &f.Z, &f.Level, &f.Class, &f.Race, &f.CMs, &f.Played); err != nil {
			return nil, err
		}
		out = append(out, f)
	}
	return out, rows.Err()
}
