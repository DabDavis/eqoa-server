package polls

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"os"
)

// Count one submitted petition per row, not replies or messages. Never
// read petition text. Sources must be distinct worlds of one login service.
func countTickets(path string, counts map[int]int) error {
	db, err := connect(path, true)
	if err != nil {
		return err
	}
	defer db.Close()
	rows, err := db.Query("SELECT accountid,count(*) FROM petitions WHERE accountid>0 GROUP BY accountid")
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var account, n int
		if err := rows.Scan(&account, &n); err != nil {
			return err
		}
		counts[account] += n
	}
	return rows.Err()
}

// Publish takes the ticket snapshot before opening the poll. No partial
// poll becomes visible if a source is missing or a second poll is active.
func (s *Store) Publish(d Definition, sources []string) error {
	if err := d.Validate(); err != nil {
		return err
	}
	if len(sources) == 0 {
		return errors.New("supply at least one world database for ticket counts")
	}
	counts := make(map[int]int)
	var seen []os.FileInfo
	for _, path := range sources {
		info, err := os.Stat(path)
		if err != nil {
			return err
		}
		for _, prev := range seen {
			if os.SameFile(info, prev) {
				return fmt.Errorf("duplicate ticket source %s", path)
			}
		}
		seen = append(seen, info)
		if err := countTickets(path, counts); err != nil {
			return fmt.Errorf("read tickets from %s: %w", path, err)
		}
	}
	def, err := json.Marshal(d)
	if err != nil {
		return err
	}
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.Exec("INSERT INTO polls(id,definition) VALUES(?,?)", d.ID, string(def)); err != nil {
		return fmt.Errorf("open poll (requires a fresh ID and no active poll): %w", err)
	}
	stmt, err := tx.Prepare("INSERT INTO tickets(poll,account,submitted) VALUES(?,?,?)")
	if err != nil {
		return err
	}
	defer stmt.Close()
	for account, n := range counts {
		if _, err := stmt.Exec(d.ID, account, n); err != nil {
			return err
		}
	}
	return tx.Commit()
}

func (s *Store) End(id string) error {
	res, err := s.db.Exec("UPDATE polls SET closed=CURRENT_TIMESTAMP WHERE id=? AND closed IS NULL", id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n != 1 {
		return sql.ErrNoRows
	}
	return nil
}
