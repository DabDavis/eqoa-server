package database

import (
	"time"
)

// norentlasts.go — No Rent that lasts its hours (jibrish, 2026-12-07, of Vallon's Blade: "set it to
// 3 days no rent", "so after 72 hours, no matter what, it vanishes"). A norentvanish row of hours
// above 0 makes each copy of its record go that many hours after it was first held, its holder in
// the world or not, and never for a logout (norent.go's rule is the rows of hours 0).
//
// No time an item was got is kept anywhere else, so norentclock keeps one a copy, by its row
// (charinventory.itemid, AUTOINCREMENT, which a move to the bank, a withdrawal by another of the
// account's characters, wearing it and taking it off all keep): since is when NoRentClocks first saw
// it held. The copies held when a record is first listed start their hours then (jibrish, the same
// day: the ones held get their 72 hours from when the timer goes live). A copy keeps its row while
// it lasts: the merchants' buyback, the mail, the auction and the mercenaries refuse every record
// norentvanish names (buyback.go, mail.go, handlers/mercinv.go). handlers/norent.go takes the copies
// whose hours are up, at a login and in its sweep.

const noRentClockSchema = `
	CREATE TABLE IF NOT EXISTS norentclock (
		itemid    INTEGER PRIMARY KEY,
		patternid INTEGER NOT NULL,
		since     INTEGER NOT NULL
	);`

// NoRentDue is a copy whose hours are up.
type NoRentDue struct {
	ItemID    int
	ServerID  uint32
	PatternID int
	Name      string
	Location  int // LocPack .. LocBankKept
	EquipLoc  int // -1: not worn
	Stack     int
	Since     time.Time
	Hours     int
}

// NoRentClocks drops the clocks of copies gone (or of records no longer lasting), starts the clock of
// every copy of a lasting record held with none at now, and gives back the copies whose hours are up
// at now, by row.
func (db *SQLiteDB) NoRentClocks(now time.Time) ([]NoRentDue, error) {
	tx, err := db.Begin()
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	if _, err := tx.Exec(`DELETE FROM norentclock WHERE NOT EXISTS (SELECT 1 FROM charinventory c
		JOIN norentvanish v ON v.patternid = c.patternid
		WHERE c.itemid = norentclock.itemid AND c.patternid = norentclock.patternid AND v.hours > 0)`); err != nil {
		return nil, err
	}
	if _, err := tx.Exec(`INSERT OR IGNORE INTO norentclock (itemid, patternid, since)
		SELECT c.itemid, c.patternid, ? FROM charinventory c JOIN norentvanish v ON v.patternid = c.patternid
		WHERE v.hours > 0`, now.Unix()); err != nil {
		return nil, err
	}
	rows, err := tx.Query(`SELECT c.itemid, c.serverid, c.patternid, p.itemname, c.location, c.equiploc, c.stackleft,
			k.since, v.hours
		FROM norentclock k
		JOIN charinventory c ON c.itemid = k.itemid
		JOIN norentvanish v ON v.patternid = c.patternid
		JOIN itempattern p ON p.patternid = c.patternid
		WHERE v.hours > 0 AND k.since + v.hours * 3600 <= ?
		ORDER BY k.itemid`, now.Unix())
	if err != nil {
		return nil, err
	}
	var due []NoRentDue
	for rows.Next() {
		var d NoRentDue
		var since int64
		if err := rows.Scan(&d.ItemID, &d.ServerID, &d.PatternID, &d.Name, &d.Location, &d.EquipLoc, &d.Stack,
			&since, &d.Hours); err != nil {
			rows.Close()
			return nil, err
		}
		d.Since = time.Unix(since, 0)
		due = append(due, d)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return due, tx.Commit()
}
