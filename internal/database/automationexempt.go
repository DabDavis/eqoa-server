package database

import (
	"fmt"
	"time"
)

// automationExemptSchema is the players a GM lets keep some of what
// world.automation_limits turns off (handlers/automation.go), a feature a row:
// who allowed it and when. An account's, so it outlives its characters and a
// wipe (cmd/livereset keeps it).
const automationExemptSchema = `
CREATE TABLE IF NOT EXISTS autoexempt (
	accountid INTEGER NOT NULL,
	feature   TEXT NOT NULL,
	note      TEXT NOT NULL DEFAULT '',
	by        TEXT NOT NULL DEFAULT '',
	at        TEXT NOT NULL DEFAULT '',
	PRIMARY KEY (accountid, feature)
);`

func (db *SQLiteDB) ensureAutomationExempt() error {
	if _, err := db.Exec(automationExemptSchema); err != nil {
		return fmt.Errorf("autoexempt: %w", err)
	}
	return nil
}

// AutomationExemptRow is one feature one account may use.
type AutomationExemptRow struct {
	AccountID int    `json:"accountid"`
	Feature   string `json:"feature"`
	Note      string `json:"note"`
	By        string `json:"by"`
	At        string `json:"at"`
}

// AutomationExempt is every exemption, by account.
func (db *SQLiteDB) AutomationExempt() ([]AutomationExemptRow, error) {
	rows, err := db.Query(`SELECT accountid, feature, note, by, at FROM autoexempt ORDER BY accountid, feature`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []AutomationExemptRow{}
	for rows.Next() {
		var r AutomationExemptRow
		if err := rows.Scan(&r.AccountID, &r.Feature, &r.Note, &r.By, &r.At); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// SetAutomationExempt allows an account the features, or takes them back, all
// or none of them.
func (db *SQLiteDB) SetAutomationExempt(account int, features []string, on bool, note, by string, at time.Time) error {
	tx, err := db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	for _, f := range features {
		if on {
			_, err = tx.Exec(`INSERT INTO autoexempt (accountid, feature, note, by, at) VALUES (?, ?, ?, ?, ?)
				ON CONFLICT(accountid, feature) DO UPDATE SET note = excluded.note, by = excluded.by, at = excluded.at`,
				account, f, note, by, at.UTC().Format(time.RFC3339))
		} else {
			_, err = tx.Exec(`DELETE FROM autoexempt WHERE accountid = ? AND feature = ?`, account, f)
		}
		if err != nil {
			return err
		}
	}
	return tx.Commit()
}
