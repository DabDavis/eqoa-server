package database

import "fmt"

// npcrespawn: a GM's word on how long one NPC takes to come back after its corpse goes,
// where the world's one figure (world.respawn_after, 60 s) is wrong for it (petition 1133,
// a GM: "Crocs on crocodile island are repopping way too fast"). By the npcs row, not its
// name, since a name may stand in many places. seconds above 0; a row whose seconds are 0
// or less counts as none.
//
// max_seconds (the owner, 2026-12-03, the raid bosses' "random 7-11 h"): above seconds, the NPC comes
// back at a time between seconds and max_seconds, drawn anew for each death; 0, or not above
// seconds, is seconds exactly, as before.
const npcRespawnSchema = `
	CREATE TABLE IF NOT EXISTS npcrespawn (
		npc_row     INTEGER PRIMARY KEY,
		seconds     REAL NOT NULL,
		note        TEXT NOT NULL DEFAULT '',
		source      TEXT NOT NULL DEFAULT 'gm',
		max_seconds REAL NOT NULL DEFAULT 0
	);`

// ensureNPCRespawn makes table npcrespawn (initSchema), with its max_seconds column on a
// table from before it.
func (db *SQLiteDB) ensureNPCRespawn() error {
	if _, err := db.Exec(npcRespawnSchema); err != nil {
		return fmt.Errorf("npcrespawn: %w", err)
	}
	var n int
	if err := db.QueryRow(`SELECT COUNT(*) FROM pragma_table_info('npcrespawn') WHERE name = 'max_seconds'`).Scan(&n); err != nil {
		return fmt.Errorf("npcrespawn: %w", err)
	}
	if n == 0 {
		if _, err := db.Exec(`ALTER TABLE npcrespawn ADD COLUMN max_seconds REAL NOT NULL DEFAULT 0`); err != nil {
			return fmt.Errorf("npcrespawn: %w", err)
		}
	}
	return nil
}

// NPCRespawns is every row of npcrespawn that counts: npcs row to seconds (the shortest
// time, for a row with a window).
func (db *SQLiteDB) NPCRespawns() (map[uint32]float64, error) {
	ws, err := db.NPCRespawnWindows()
	if err != nil {
		return nil, err
	}
	out := make(map[uint32]float64, len(ws))
	for id, w := range ws {
		out[id] = w.Min
	}
	return out, nil
}

// RespawnWindow is a row's respawn time in seconds: Min, or with Max above it any time
// between the two.
type RespawnWindow struct{ Min, Max float64 }

// NPCRespawnWindows is every row of npcrespawn that counts, with its window: npcs row to
// seconds and max_seconds (0 where it is not above seconds).
func (db *SQLiteDB) NPCRespawnWindows() (map[uint32]RespawnWindow, error) {
	rows, err := db.Query(`SELECT npc_row, seconds, max_seconds FROM npcrespawn WHERE seconds > 0`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[uint32]RespawnWindow{}
	for rows.Next() {
		var id uint32
		var w RespawnWindow
		if err := rows.Scan(&id, &w.Min, &w.Max); err != nil {
			return nil, err
		}
		if w.Max <= w.Min {
			w.Max = 0
		}
		out[id] = w
	}
	return out, rows.Err()
}
