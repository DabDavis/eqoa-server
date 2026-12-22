package database

import (
	"fmt"
	"time"
)

// afkXPSchema is what characters earned with nobody at the keyboard
// (entity/attend.go), a row for each time away: handlers/afkxp.go writes it as
// it grows, the GM panel's afk_xp reads it. Kept afkXPKept.
const afkXPSchema = `
CREATE TABLE IF NOT EXISTS afkxp (
	charid     INTEGER NOT NULL,
	since      TEXT NOT NULL,
	accountid  INTEGER NOT NULL,
	name       TEXT NOT NULL,
	class      INTEGER NOT NULL,
	level      INTEGER NOT NULL,
	world      INTEGER NOT NULL,
	x          REAL NOT NULL,
	z          REAL NOT NULL,
	last       TEXT NOT NULL,
	kills      INTEGER NOT NULL,
	pet_kills  INTEGER NOT NULL,
	xp         INTEGER NOT NULL,
	pet_xp     INTEGER NOT NULL,
	grp        INTEGER NOT NULL,
	grp_away   INTEGER NOT NULL,
	refused    INTEGER NOT NULL,
	PRIMARY KEY (charid, since)
);
CREATE INDEX IF NOT EXISTS afkxp_last ON afkxp (last);`

const afkXPKept = 30 * 24 * time.Hour

func (db *SQLiteDB) ensureAFKXP() error {
	if _, err := db.Exec(afkXPSchema); err != nil {
		return fmt.Errorf("afkxp: %w", err)
	}
	return nil
}

// AFKXPRow is one character's one time away.
type AFKXPRow struct {
	Character, Account         int
	Name                       string
	Class, Level, World        int
	X, Z                       float64
	Since, Last                time.Time
	Kills, PetKills            int
	XP, PetXP                  int64
	Group, GroupAway, LootHeld int
}

// SaveAFKXP writes the rows, each over what it was, and lets go of the old.
func (db *SQLiteDB) SaveAFKXP(rows []AFKXPRow, now time.Time) error {
	tx, err := db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	for _, r := range rows {
		if _, err := tx.Exec(`INSERT OR REPLACE INTO afkxp (charid, since, accountid, name, class, level, world, x, z, last, kills, pet_kills, xp, pet_xp, grp, grp_away, refused)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
			r.Character, r.Since.UTC().Format(time.RFC3339), r.Account, r.Name, r.Class, r.Level, r.World, r.X, r.Z,
			r.Last.UTC().Format(time.RFC3339), r.Kills, r.PetKills, r.XP, r.PetXP, r.Group, r.GroupAway, r.LootHeld); err != nil {
			return err
		}
	}
	if _, err := tx.Exec(`DELETE FROM afkxp WHERE last < ?`, now.Add(-afkXPKept).UTC().Format(time.RFC3339)); err != nil {
		return err
	}
	return tx.Commit()
}

// AFKXP is the times away with a kill or a refusal since from, the most pet
// experience first; char 0 is everyone.
func (db *SQLiteDB) AFKXP(from time.Time, char, limit int) ([]AFKXPRow, error) {
	rows, err := db.Query(`SELECT charid, since, accountid, name, class, level, world, x, z, last, kills, pet_kills, xp, pet_xp, grp, grp_away, refused
		FROM afkxp WHERE last >= ? AND (? = 0 OR charid = ?) ORDER BY pet_xp DESC, xp DESC, refused DESC, charid LIMIT ?`,
		from.UTC().Format(time.RFC3339), char, char, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []AFKXPRow
	for rows.Next() {
		var r AFKXPRow
		var since, last string
		if err := rows.Scan(&r.Character, &since, &r.Account, &r.Name, &r.Class, &r.Level, &r.World, &r.X, &r.Z, &last,
			&r.Kills, &r.PetKills, &r.XP, &r.PetXP, &r.Group, &r.GroupAway, &r.LootHeld); err != nil {
			return nil, err
		}
		if r.Since, err = time.Parse(time.RFC3339, since); err != nil {
			return nil, fmt.Errorf("afkxp: character %d: %w", r.Character, err)
		}
		if r.Last, err = time.Parse(time.RFC3339, last); err != nil {
			return nil, fmt.Errorf("afkxp: character %d: %w", r.Character, err)
		}
		out = append(out, r)
	}
	return out, rows.Err()
}
