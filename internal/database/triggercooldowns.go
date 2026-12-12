package database

import (
	"fmt"
	"strings"
	"time"
)

// triggercooldowns: a GM trigger's lock kept shut after its run, in the database,
// so a restart does not open it (the owner, 2026-12-12: Cazic Thule's statue "needs
// a repop time ... he couldn't be chain popped"). A run's lock lives in memory
// alone: a keep restart carries it (handlers/gmtriggerkeep.go), a cold start (a
// crash, the swap with no one in, the GM panel's restart) ends it, and with it a
// raid boss's wait between wakings. A cooldown step (TriggerCooldown) writes its
// run's lock here with the time it opens again; until then no trigger of that lock
// fires, as while a run of it lives. A row past its time is nothing; deleting a row
// opens its lock at once (the engine reads the table again with the triggers').
const triggerCooldownsSchema = `
	CREATE TABLE IF NOT EXISTS triggercooldowns (
		lockname TEXT PRIMARY KEY,
		until    INTEGER NOT NULL DEFAULT 0,
		trig     TEXT NOT NULL DEFAULT '',
		by       TEXT NOT NULL DEFAULT '',
		set_at   TEXT NOT NULL DEFAULT ''
	);`

// TriggerMaxCooldown is the longest a cooldown step keeps its lock shut: a week.
const TriggerMaxCooldown = 7 * 24 * 3600

// ensureTriggerCooldowns makes table triggercooldowns (initSchema).
func (db *SQLiteDB) ensureTriggerCooldowns() error {
	if _, err := db.Exec(triggerCooldownsSchema); err != nil {
		return fmt.Errorf("triggercooldowns: %w", err)
	}
	return nil
}

// TriggerCooldowns is every lock still shut at now, by its name, with the time it
// opens again.
func (db *SQLiteDB) TriggerCooldowns(now time.Time) (map[string]time.Time, error) {
	rows, err := db.Query(`SELECT lockname, until FROM triggercooldowns WHERE until > ?`, now.Unix())
	if err != nil {
		return nil, fmt.Errorf("triggercooldowns: %w", err)
	}
	defer rows.Close()
	out := map[string]time.Time{}
	for rows.Next() {
		var lock string
		var until int64
		if err := rows.Scan(&lock, &until); err != nil {
			return nil, fmt.Errorf("triggercooldowns: %w", err)
		}
		out[lock] = time.Unix(until, 0)
	}
	return out, rows.Err()
}

// SetTriggerCooldown keeps lock shut until then, set by the trigger called trig as
// fired by by. The lock's row, if it has one, takes this time.
func (db *SQLiteDB) SetTriggerCooldown(lock string, until time.Time, trig, by string, now time.Time) error {
	lock = strings.TrimSpace(lock)
	if lock == "" {
		return fmt.Errorf("a cooldown needs its trigger's lock")
	}
	_, err := db.Exec(`INSERT INTO triggercooldowns (lockname, until, trig, by, set_at) VALUES (?, ?, ?, ?, ?)
		ON CONFLICT(lockname) DO UPDATE SET until = excluded.until, trig = excluded.trig, by = excluded.by, set_at = excluded.set_at`,
		lock, until.Unix(), trig, by, now.UTC().Format(time.RFC3339))
	if err != nil {
		return fmt.Errorf("triggercooldowns: %w", err)
	}
	return nil
}
