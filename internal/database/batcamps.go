package database

import (
	"fmt"
	"strings"
)

// batcamps: the vampires' bat camps (entity/batcamp.go). A row is a camp's turn in its
// chain, the chain's camps in the order of ord, one up at a time in each chain: where it
// is, the NPC it is made of (copies of the row of that name nearest level), how many stand
// at once and how long after a death the next comes, how many minutes of hunting the
// carrier takes to come on average, how many minutes the camp is up and how many until
// the chain's next turn. The turns go round for ever by the clock, so a restart changes
// nothing of whose turn it is. No rows: no camps, and a vampire quest's kill step counts
// its kills as any other's.
const batCampSchema = `
	CREATE TABLE IF NOT EXISTS batcamps (
		ord         INTEGER PRIMARY KEY,
		chain       INTEGER NOT NULL DEFAULT 1,
		name        TEXT NOT NULL DEFAULT '',
		npc         TEXT NOT NULL DEFAULT 'Desmodus bat',
		world       INTEGER NOT NULL DEFAULT 0,
		x           REAL NOT NULL,
		y           REAL NOT NULL,
		z           REAL NOT NULL,
		radius      REAL NOT NULL DEFAULT 20,
		bats        INTEGER NOT NULL DEFAULT 8,
		level       INTEGER NOT NULL DEFAULT 0,
		respawn_seconds REAL NOT NULL DEFAULT 30,
		hunt_minutes REAL NOT NULL DEFAULT 110,
		up_minutes  REAL NOT NULL DEFAULT 40,
		gap_minutes REAL NOT NULL DEFAULT 5,
		note        TEXT NOT NULL DEFAULT '',
		source      TEXT NOT NULL DEFAULT 'gm'
	);`

// ensureBatCamps makes table batcamps (initSchema).
func (db *SQLiteDB) ensureBatCamps() error {
	if _, err := db.Exec(batCampSchema); err != nil {
		return fmt.Errorf("batcamps: %w", err)
	}
	return nil
}

// BatCamp is one row of batcamps that counts.
type BatCamp struct {
	Ord, Chain                  int
	Name, NPC                   string
	World                       uint8
	X, Y, Z, Radius             float32
	Bats, Level                 int
	RespawnSeconds, HuntMinutes float64
	UpMinutes, GapMinutes       float64
}

// BatCamps is every row of batcamps that counts, in order: one with an NPC, 1 to
// 20 bats, up and hunted for a minute or more.
func (db *SQLiteDB) BatCamps() ([]BatCamp, error) {
	rows, err := db.Query(`SELECT ord, chain, name, npc, world, x, y, z, radius, bats, level, respawn_seconds, hunt_minutes, up_minutes, gap_minutes
		FROM batcamps WHERE TRIM(npc) <> '' AND world BETWEEN 0 AND 255 AND radius >= 0 AND bats BETWEEN 1 AND 20
		AND respawn_seconds >= 0 AND hunt_minutes >= 1 AND up_minutes >= 1 AND gap_minutes >= 0 ORDER BY chain, ord`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []BatCamp
	for rows.Next() {
		var c BatCamp
		if err := rows.Scan(&c.Ord, &c.Chain, &c.Name, &c.NPC, &c.World, &c.X, &c.Y, &c.Z, &c.Radius, &c.Bats, &c.Level,
			&c.RespawnSeconds, &c.HuntMinutes, &c.UpMinutes, &c.GapMinutes); err != nil {
			return nil, err
		}
		c.NPC = strings.TrimSpace(c.NPC)
		out = append(out, c)
	}
	return out, rows.Err()
}
