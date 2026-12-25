package database

import "fmt"

// npctalkreach: an npcs row talked to only from nearer than any other NPC
// (entity.InteractRange), and, with a height, only from about its own level.
// The talk range looks through walls and floors, so a quest's "?" inside a
// tomb was talked to from outside it, past what guards it (a GM,
// 2026-12-24: the sunken graves of the Burial Mounds, quest 101234). It only
// ever narrows the reach. One of the row's own extras (npcRowExtras).
const npcTalkReachSchema = `
	CREATE TABLE IF NOT EXISTS npctalkreach (
		npc_row INTEGER PRIMARY KEY,
		reach   REAL NOT NULL DEFAULT 0,
		height  REAL NOT NULL DEFAULT 0,
		note    TEXT NOT NULL DEFAULT '',
		source  TEXT NOT NULL DEFAULT 'gm'
	);`

// TalkReach is how near a row's NPC is talked to from: Reach units along the
// ground, and Height units above or below it. 0 is no limit of its own.
type TalkReach struct {
	Reach, Height float32
}

// ensureNPCTalkReach makes table npctalkreach (initSchema).
func (db *SQLiteDB) ensureNPCTalkReach() error {
	if _, err := db.Exec(npcTalkReachSchema); err != nil {
		return fmt.Errorf("npctalkreach: %w", err)
	}
	return nil
}

// NPCTalkReach is every row of npctalkreach that sets a limit, by npcs row.
func (db *SQLiteDB) NPCTalkReach() (map[int64]TalkReach, error) {
	out := make(map[int64]TalkReach)
	if !tableExists(db, "npctalkreach") {
		return out, nil
	}
	rows, err := db.Query(`SELECT npc_row, reach, height FROM npctalkreach WHERE npc_row > 0 AND (reach > 0 OR height > 0)`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var id int64
		var r TalkReach
		if err := rows.Scan(&id, &r.Reach, &r.Height); err != nil {
			return nil, err
		}
		out[id] = r
	}
	return out, rows.Err()
}
