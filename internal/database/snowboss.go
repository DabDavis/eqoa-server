package database

import (
	"fmt"
)

// snowboss.go — the snowball boss's count (entity/snowboss.go: the Giant Snowman of Freeport). Table snowboss
// names an npcs row only snowballs hurt: how many it takes (needed), how many it has taken this round, how far
// it reaches, how often it pelts, how long it lies melted before its season goes off, and that season (table
// npcseason, which a GM trigger's season step turns). Table snowbosshits is what each character landed, by round.

// snowBossSchema is shared with tools/snowman_20261225.py, whose data step runs before the server that makes it.
const snowBossSchema = `
	CREATE TABLE IF NOT EXISTS snowboss (
		npc_id INTEGER PRIMARY KEY,
		needed INTEGER NOT NULL DEFAULT 4000000,
		taken  INTEGER NOT NULL DEFAULT 0,
		radius REAL    NOT NULL DEFAULT 45,
		every  REAL    NOT NULL DEFAULT 3,
		linger REAL    NOT NULL DEFAULT 180,
		melted INTEGER NOT NULL DEFAULT 0,
		round  INTEGER NOT NULL DEFAULT 1,
		season TEXT    NOT NULL DEFAULT '',
		note   TEXT    NOT NULL DEFAULT ''
	);
	CREATE TABLE IF NOT EXISTS snowbosshits (
		npc_id   INTEGER NOT NULL,
		round    INTEGER NOT NULL,
		serverid INTEGER NOT NULL,
		name     TEXT    NOT NULL DEFAULT '',
		hits     INTEGER NOT NULL DEFAULT 0,
		PRIMARY KEY (npc_id, round, serverid)
	);`

// SnowBoss is a row of table snowboss. Melted is when it melted (Unix seconds), 0 while it stands.
type SnowBoss struct {
	NPCID                 int64
	Needed, Taken, Round  int
	Radius, Every, Linger float64
	Melted                int64
	Season                string
}

// SnowBossHit is what one character has landed on a snowball boss in a round.
type SnowBossHit struct {
	ServerID uint32
	Name     string
	Hits     int
}

// ensureSnowBoss makes tables snowboss and snowbosshits (initSchema).
func (db *SQLiteDB) ensureSnowBoss() error {
	if _, err := db.Exec(snowBossSchema); err != nil {
		return fmt.Errorf("snowboss: %w", err)
	}
	return nil
}

// SnowBosses is table snowboss.
func (db *SQLiteDB) SnowBosses() ([]SnowBoss, error) {
	rows, err := db.Query(`SELECT npc_id, needed, taken, radius, every, linger, melted, round, season FROM snowboss`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []SnowBoss
	for rows.Next() {
		var b SnowBoss
		if err := rows.Scan(&b.NPCID, &b.Needed, &b.Taken, &b.Radius, &b.Every, &b.Linger, &b.Melted, &b.Round, &b.Season); err != nil {
			return nil, err
		}
		out = append(out, b)
	}
	return out, rows.Err()
}

// SnowBossHits is what each character has landed on the boss in a round.
func (db *SQLiteDB) SnowBossHits(npc int64, round int) ([]SnowBossHit, error) {
	rows, err := db.Query(`SELECT serverid, name, hits FROM snowbosshits WHERE npc_id = ? AND round = ?`, npc, round)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []SnowBossHit
	for rows.Next() {
		var h SnowBossHit
		if err := rows.Scan(&h.ServerID, &h.Name, &h.Hits); err != nil {
			return nil, err
		}
		out = append(out, h)
	}
	return out, rows.Err()
}

// SaveSnowBoss writes a boss's count and the throwers whose counts changed, in one transaction.
func (db *SQLiteDB) SaveSnowBoss(npc int64, taken, round int, melted int64, hits []SnowBossHit) error {
	tx, err := db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.Exec(`UPDATE snowboss SET taken = ?, round = ?, melted = ? WHERE npc_id = ?`, taken, round, melted, npc); err != nil {
		return err
	}
	for _, h := range hits {
		if _, err := tx.Exec(`INSERT INTO snowbosshits (npc_id, round, serverid, name, hits) VALUES (?, ?, ?, ?, ?)
			ON CONFLICT (npc_id, round, serverid) DO UPDATE SET hits = excluded.hits, name = excluded.name`,
			npc, round, h.ServerID, h.Name, h.Hits); err != nil {
			return err
		}
	}
	return tx.Commit()
}
