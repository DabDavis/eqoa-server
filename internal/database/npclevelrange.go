package database

import "fmt"

// npclevelrange: how far a creature's level goes from its row's, a level drawn
// afresh each life (entity/levelroll.go; the owner, 2026-12-30: "level variance
// amongst camps is sometimes lacking, like some will all be the same level").
// A row is a GM's word on one name (NPCClassKey: any case, trimmed), or on one
// npcs row ("#<row>", ahead of its name's), over the server's own rule
// (world.level_spread) and what that leaves at its row's level: below and above
// are how many levels under and over it a life may be, 0 and 0 always the row's.
const npcLevelRangeSchema = `
	CREATE TABLE IF NOT EXISTS npclevelrange (
		name   TEXT PRIMARY KEY,
		below  INTEGER NOT NULL DEFAULT 0,
		above  INTEGER NOT NULL DEFAULT 0,
		note   TEXT NOT NULL DEFAULT '',
		source TEXT NOT NULL DEFAULT 'gm'
	);`

// LevelRangeMost is the furthest a creature's level goes either way.
const LevelRangeMost = 10

// LevelRange is how many levels under and over its row's a creature's may be.
type LevelRange struct{ Below, Above int }

// ensureNPCLevelRange makes table npclevelrange (initSchema).
func (db *SQLiteDB) ensureNPCLevelRange() error {
	if _, err := db.Exec(npcLevelRangeSchema); err != nil {
		return fmt.Errorf("npclevelrange: %w", err)
	}
	return nil
}

// NPCLevelRanges is every row of npclevelrange by its name's NPCClassKey or its
// "#<row>", each way held to 0 to LevelRangeMost (a blank name left out).
func (db *SQLiteDB) NPCLevelRanges() (map[string]LevelRange, error) {
	out := make(map[string]LevelRange)
	if !tableExists(db, "npclevelrange") {
		return out, nil
	}
	rows, err := db.Query(`SELECT name, below, above FROM npclevelrange`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var name string
		var r LevelRange
		if err := rows.Scan(&name, &r.Below, &r.Above); err != nil {
			return nil, err
		}
		if k := NPCClassKey(name); k != "" {
			out[k] = LevelRange{Below: min(max(r.Below, 0), LevelRangeMost), Above: min(max(r.Above, 0), LevelRangeMost)}
		}
	}
	return out, rows.Err()
}
