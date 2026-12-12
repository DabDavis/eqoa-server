package database

import (
	"database/sql"
	"strings"
)

// ascendedtier.go — Ascended tiers: a zone's or a boss's Ascended gear a percent of its own (the owner, 2026-12-11:
// the Isle of Dread's bosses' Ascended loot at +30% from the base, "so we can adjust it per zone or per boss at will
// without impacting existing heirloom gear").
//
// Table ascendedtier names each tier and its percent. An Ascended record joins a tier by its itemascended.tier (a
// column the start adds, ascendedTierMigrate). A record with no tier, or a tier the table does not name, is the rule's
// own +AscendedPercent, so every Ascended record made before tiers is as it was. A tier is any name: a zone's
// ("isle of dread") or one boss's ("dracoliche"); a record is in one tier, since a base has one Ascended record.
//
// What a tier's percent scales is what the rule scales (ascended.go): the record's figures, made again from its base at
// every start (SyncAscendedCopies), its use effects' "by N", and the proc and hit effect read by its base's name
// (entity/ascended.go, read again every minute). So a GM who changes a tier's percent sees the procs change within a
// minute and the records' figures at the next start. Every holder's copy is the record, so a change reaches the gear
// already looted: to keep what was looted as it was, give the holders a record of their own first (a Legacy record).
//
// Tiers are Heirloom's: the shard sync (tools/shard_sync_20261115.py) copies only the tables of its SPECS, and neither
// ascendedtier, itemlegacy, an Ascended record (itemascended) nor a Legacy record is ever copied to Live.
const AscendedTierSchema = `CREATE TABLE IF NOT EXISTS ascendedtier (
	tier    TEXT PRIMARY KEY COLLATE NOCASE,
	percent INTEGER NOT NULL CHECK (percent BETWEEN 0 AND 1000),
	note    TEXT NOT NULL DEFAULT ''
)`

// ascendedTierMigrate makes tables ascendedtier and itemlegacy and adds tier to an itemascended made before it.
func ascendedTierMigrate(tx *sql.Tx) error {
	for _, q := range []string{AscendedTierSchema, ItemLegacySchema} {
		if _, err := tx.Exec(q); err != nil {
			return err
		}
	}
	have, err := tableColumns(tx, "itemascended")
	if err != nil {
		return err
	}
	for _, c := range have {
		if strings.EqualFold(c, "tier") {
			return nil
		}
	}
	_, err = tx.Exec(`ALTER TABLE itemascended ADD COLUMN tier TEXT NOT NULL DEFAULT ''`)
	return err
}

// ascendedPercentSQL is an itemascended row's (a) percent: its tier's, else the rule's.
const ascendedPercentSQL = `COALESCE((SELECT t.percent FROM ascendedtier t WHERE t.tier = a.tier AND a.tier <> ''), ` +
	`%d)`

// AscendedTierPercents maps each raid or quest Ascended record whose tier's percent is not the rule's own
// (AscendedPercent) to that percent (copy -> percent). A database without tiers has none.
func AscendedTierPercents(db *sql.DB) (map[int]int, error) {
	m := map[int]int{}
	var tiers, col int
	if err := db.QueryRow(`SELECT (SELECT count(*) FROM sqlite_master WHERE type = 'table' AND name = 'ascendedtier'),
		(SELECT count(*) FROM pragma_table_info('itemascended') WHERE name = 'tier')`).Scan(&tiers, &col); err != nil {
		return nil, err
	}
	if tiers == 0 || col == 0 {
		return m, nil
	}
	rows, err := db.Query(`SELECT a.patternid, t.percent FROM itemascended a JOIN ascendedtier t ON t.tier = a.tier
		WHERE a.tier <> '' AND a.source <> ? AND t.percent <> ?`, AscendedCraftSource, AscendedPercent)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var id, pct int
		if err := rows.Scan(&id, &pct); err != nil {
			return nil, err
		}
		m[id] = pct
	}
	return m, rows.Err()
}

// AscendedFigureAt is a figure as an Ascended record of percent has it (AscendedFigure's rounding: half up, a figure of
// 0 or below as it is).
func AscendedFigureAt(v, percent int) int {
	if v <= 0 {
		return v
	}
	return (v*(100+percent) + 50) / 100
}

// ascendedLineAt is ascendedLine at percent.
func ascendedLineAt(percent int) func(string) string {
	if percent == AscendedPercent {
		return ascendedLine
	}
	return func(line string) string {
		return scaleAscendedLine(line, func(v int) int { return AscendedFigureAt(v, percent) })
	}
}

// LegacySuffix ends a Legacy record's name: the gear a player looted kept as it was when its drop's record changed (the
// owner, 2026-12-11: "name any existing loot on characters on heirloom -legacy at the end of the item name").
const LegacySuffix = " -Legacy"

// ItemLegacySchema is table itemlegacy: each Legacy record (patternid), the record whose proc and hit effect it keeps
// (base: the regular record, also for the Legacy of an Ascended record) and how much more they are (percent: the
// Ascended record's when it was made Legacy, 0 for a regular one). A Legacy record is a frozen copy no start's sync
// touches; only its proc and hit effect, read by its base's record and name, need this table (entity/ascended.go).
const ItemLegacySchema = `CREATE TABLE IF NOT EXISTS itemlegacy (
	patternid INTEGER PRIMARY KEY,
	base      INTEGER NOT NULL,
	percent   INTEGER NOT NULL DEFAULT 0 CHECK (percent BETWEEN 0 AND 1000),
	made      TEXT NOT NULL DEFAULT '',
	source    TEXT NOT NULL DEFAULT ''
)`

// LegacyItem is a Legacy record's base and percent (ItemLegacySchema).
type LegacyItem struct{ Base, Percent int }

// LegacyMap reads table itemlegacy (Legacy record -> its base and percent); none when there is no table.
func LegacyMap(db *sql.DB) (map[int]LegacyItem, error) {
	m := map[int]LegacyItem{}
	var n int
	if err := db.QueryRow(`SELECT count(*) FROM sqlite_master WHERE type = 'table' AND name = 'itemlegacy'`).Scan(&n); err != nil || n == 0 {
		return m, err
	}
	rows, err := db.Query(`SELECT patternid, base, percent FROM itemlegacy`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var id int
		var l LegacyItem
		if err := rows.Scan(&id, &l.Base, &l.Percent); err != nil {
			return nil, err
		}
		m[id] = l
	}
	return m, rows.Err()
}

// LegacyBaseName is a Legacy record's name without LegacySuffix (any case), and without the Ascended prefix (the
// name its base's proc and hit effect are read by); a name as it is without the suffix.
func LegacyBaseName(name string) string {
	s := strings.TrimSpace(name)
	if len(s) >= len(LegacySuffix) && strings.EqualFold(s[len(s)-len(LegacySuffix):], LegacySuffix) {
		return AscendedBaseName(strings.TrimSpace(s[:len(s)-len(LegacySuffix)]))
	}
	return s
}
