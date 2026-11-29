package database

import (
	"fmt"
	"strconv"
	"strings"
)

// npcswing: a creature's melee attack types set by hand (Live petition 5712, Garrak, the owner's word "whatever
// garrak wants": "Add an npcswing override ... so certain creatures can have specific melee attack types assigned,
// e.g. 2 for a 2-handed swing style"; entity/npcswing.go). The attack types are an item's (itempattern.attacktype):
// 1 one-handed slash, 2 two-handed slash, 3 one-handed blunt, 4 two-handed blunt, 5 one-handed pierce, 6 two-handed
// pierce, 7 bow, 9 crossbow, 10 thrown, 0 none; -1 leaves a hand as the creature's own. The key is an NPC's name
// (NPCClassKey: lower case, trimmed, no trailing '$': every row of it and every copy) or one row, "#<npcs id>",
// ahead of its name's.
const npcSwingSchema = `
	CREATE TABLE IF NOT EXISTS npcswing (
		npc            TEXT PRIMARY KEY,
		primary_type   INTEGER NOT NULL DEFAULT -1,
		secondary_type INTEGER NOT NULL DEFAULT -1,
		note           TEXT NOT NULL DEFAULT '',
		source         TEXT NOT NULL DEFAULT 'gm'
	);`

// NPCSwingMostType is the highest attack type a row may set.
const NPCSwingMostType = 10

// NPCSwingRule is one npcswing row: each hand's attack type (-1: the creature's own).
type NPCSwingRule struct {
	Primary, Secondary int
}

// NPCSwingRules is npcswing as the world reads it: by one row's id and by a name's NPCClassKey.
type NPCSwingRules struct {
	ByRow  map[int64]NPCSwingRule
	ByName map[string]NPCSwingRule
}

// ensureNPCSwing makes table npcswing (initSchema).
func (db *SQLiteDB) ensureNPCSwing() error {
	if _, err := db.Exec(npcSwingSchema); err != nil {
		return fmt.Errorf("npcswing: %w", err)
	}
	return nil
}

// NPCSwingKey reads an npcswing key: a row ("#<id>", id above 0) or a name's NPCClassKey; ok false for neither.
func NPCSwingKey(key string) (row int64, name string, ok bool) {
	k := strings.TrimSpace(key)
	if strings.HasPrefix(k, "#") {
		id, err := strconv.ParseInt(strings.TrimSpace(k[1:]), 10, 64)
		return id, "", err == nil && id > 0
	}
	name = NPCClassKey(k)
	return 0, name, name != ""
}

// NPCSwingTypeOK is whether v is a hand's value a row may hold: -1 (its own) or an attack type 0-10.
func NPCSwingTypeOK(v int) bool { return v >= -1 && v <= NPCSwingMostType }

// NPCSwing is every usable row of npcswing (a key of a row or a name, each hand -1 or a type); the rest are skipped.
func (db *SQLiteDB) NPCSwing() (NPCSwingRules, error) {
	out := NPCSwingRules{ByRow: map[int64]NPCSwingRule{}, ByName: map[string]NPCSwingRule{}}
	if !tableExists(db, "npcswing") {
		return out, nil
	}
	rows, err := db.Query(`SELECT npc, primary_type, secondary_type FROM npcswing`)
	if err != nil {
		return out, err
	}
	defer rows.Close()
	for rows.Next() {
		var key string
		var r NPCSwingRule
		if err := rows.Scan(&key, &r.Primary, &r.Secondary); err != nil {
			return out, err
		}
		row, name, ok := NPCSwingKey(key)
		if !ok || !NPCSwingTypeOK(r.Primary) || !NPCSwingTypeOK(r.Secondary) || r.Primary < 0 && r.Secondary < 0 {
			continue
		}
		if row != 0 {
			out.ByRow[row] = r
		} else {
			out.ByName[name] = r
		}
	}
	return out, rows.Err()
}
