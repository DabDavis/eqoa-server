package database

import (
	"database/sql"
	"fmt"
	"time"
)

// norent.go: the records whose copies vanish when their holder logs out (the user,
// 2026-11-07: "yes make no rent vanish at logout", for a GM's "Make all lord nagafens drop No
// Rent temporarily, we will turn that off later"). A record of rent 0 shows NO RENT and stays off
// the auction, and until now that was all: the 36 conjured records of the old data (a magician's
// Phase Staff, a rogue's Rogue's Dagger) stay on their holders, so a record vanishes only when a row
// here names it. It goes at the holder's next login, which is its logout with any way of leaving
// counted (a dropped link, a restart, a crash), unless that login comes within five minutes of a
// logout charlogout recorded (a GM's PR #1, a GM's ruling of 2026-10-29: No Rent "means it
// vanishes if the player logs out for more than 5 minutes"; handlers/norent.go).
//
// A row's hours, when above 0, make its record last that many hours instead, logouts aside
// (norentlasts.go): its copies are not taken at a login for the time away, only when their hours
// are up.

const noRentVanishSchema = `
	CREATE TABLE IF NOT EXISTS norentvanish (
		patternid INTEGER PRIMARY KEY,
		note      TEXT NOT NULL DEFAULT '',
		source    TEXT NOT NULL DEFAULT 'gm',
		hours     INTEGER NOT NULL DEFAULT 0
	);`

// noRentAtLogout is the records whose copies vanish at a login (hours 0: today's rule).
const noRentAtLogout = `SELECT patternid FROM norentvanish WHERE hours <= 0`

func (db *SQLiteDB) ensureNoRentVanish() error {
	if _, err := db.Exec(noRentVanishSchema); err != nil {
		return fmt.Errorf("norentvanish: %w", err)
	}
	// a table made before hours came (norentlasts.go)
	if ok, err := hasColumn(db.DB, "norentvanish", "hours"); err != nil {
		return fmt.Errorf("norentvanish: %w", err)
	} else if !ok {
		if _, err := db.Exec(`ALTER TABLE norentvanish ADD COLUMN hours INTEGER NOT NULL DEFAULT 0`); err != nil {
			return fmt.Errorf("norentvanish hours: %w", err)
		}
	}
	if _, err := db.Exec(noRentClockSchema); err != nil {
		return fmt.Errorf("norentclock: %w", err)
	}
	if _, err := db.Exec(charLogoutSchema); err != nil {
		return fmt.Errorf("charlogout: %w", err)
	}
	return nil
}

// charlogout is when each character last left the world (its session's end, a shutdown's save), for its No
// Rent items (handlers/norent.go: a login within five minutes of it keeps them). Read and taken away at the next
// login; at is Unix seconds. A GM's PR #1 (bf7400b), its table as the PR has it.
const charLogoutSchema = `
	CREATE TABLE IF NOT EXISTS charlogout (
		serverid INTEGER PRIMARY KEY,
		at       INTEGER NOT NULL
	);`

// SaveLogout keeps when a character left the world.
func (db *SQLiteDB) SaveLogout(serverID uint32, at time.Time) error {
	_, err := db.Exec(`INSERT INTO charlogout (serverid, at) VALUES (?, ?)
		ON CONFLICT (serverid) DO UPDATE SET at = excluded.at`, serverID, at.Unix())
	return err
}

// TakeLogout is when a character last left the world, its row taken away with the reading; ok is false when it
// has none.
func (db *SQLiteDB) TakeLogout(serverID uint32) (at time.Time, ok bool, err error) {
	tx, err := db.Begin()
	if err != nil {
		return time.Time{}, false, err
	}
	defer tx.Rollback()
	var sec int64
	switch err := tx.QueryRow(`SELECT at FROM charlogout WHERE serverid = ?`, serverID).Scan(&sec); {
	case err == sql.ErrNoRows:
		return time.Time{}, false, nil
	case err != nil:
		return time.Time{}, false, err
	}
	if _, err := tx.Exec(`DELETE FROM charlogout WHERE serverid = ?`, serverID); err != nil {
		return time.Time{}, false, err
	}
	return time.Unix(sec, 0), true, tx.Commit()
}

// VanishNoRent takes the character's copies of norentvanish's records of hours 0 (the ones that vanish at a
// logout; those with hours last them, norentlasts.go) from its pack, its bank and what it wears, and reports
// their names, one a row.
func (db *SQLiteDB) VanishNoRent(serverID uint32) ([]string, error) {
	tx, err := db.Begin()
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	rows, err := tx.Query(`SELECT p.itemname FROM charinventory c JOIN itempattern p ON p.patternid = c.patternid
		WHERE c.serverid = ? AND c.patternid IN (`+noRentAtLogout+`) ORDER BY c.itemid`, serverID)
	if err != nil {
		return nil, err
	}
	var names []string
	for rows.Next() {
		var n string
		if err := rows.Scan(&n); err != nil {
			rows.Close()
			return nil, err
		}
		names = append(names, n)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if len(names) == 0 {
		return nil, nil
	}
	if _, err := tx.Exec(`DELETE FROM charinventory WHERE serverid = ? AND patternid IN (`+noRentAtLogout+`)`, serverID); err != nil {
		return nil, err
	}
	return names, tx.Commit()
}
