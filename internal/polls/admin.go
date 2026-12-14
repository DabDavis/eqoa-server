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

// FollowUp appends a ballot to the end of the open series. Each account
// must finish the preceding ballot before the game can offer this one.
func (s *Store) FollowUp(previous string, d Definition) error {
	if err := d.Validate(); err != nil {
		return err
	}
	def, err := json.Marshal(struct {
		Definition
		Follows string `json:"follows"`
	}{d, previous})
	if err != nil {
		return err
	}
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	// Schema 2 games already check the direct prerequisite. Replace the
	// old limit of one follow-up in total with one per open predecessor.
	// The empty key is reserved for the single open original (IDs are
	// nonempty). The fresh ID and open parent prevent cycles and gaps.
	// Keep the close cascade in SQLite so even an older schema 2 staff
	// tool cannot leave later ballots open after closing an earlier one.
	if _, err := tx.Exec(`
        UPDATE poll_schema SET version=2 WHERE version=1;
        CREATE UNIQUE INDEX IF NOT EXISTS one_open_successor
            ON polls(coalesce(json_extract(definition,'$.follows'),''))
            WHERE closed IS NULL;
        DROP INDEX IF EXISTS one_active;
        CREATE TRIGGER IF NOT EXISTS close_followups
        AFTER UPDATE OF closed ON polls WHEN OLD.closed IS NULL AND NEW.closed IS NOT NULL
        BEGIN
            UPDATE polls SET closed=NEW.closed WHERE closed IS NULL AND id IN (
                WITH RECURSIVE series(id) AS (
                    SELECT NEW.id
                    UNION ALL
                    SELECT p.id FROM polls p JOIN series s
                    ON json_extract(p.definition,'$.follows')=s.id
                    WHERE p.closed IS NULL
                )
                SELECT id FROM series
            );
        END;`); err != nil {
		return err
	}
	res, err := tx.Exec(`INSERT INTO polls(id,definition)
        SELECT ?,? FROM polls WHERE id=? AND closed IS NULL`, d.ID, string(def), previous)
	if err != nil {
		return fmt.Errorf("open follow-up (requires a fresh ID and no open successor): %w", err)
	}
	if n, _ := res.RowsAffected(); n != 1 {
		return errors.New("expected an open preceding poll")
	}
	if _, err := tx.Exec(`INSERT INTO tickets(poll,account,submitted)
        SELECT ?,account,submitted FROM tickets WHERE poll=?`, d.ID, previous); err != nil {
		return err
	}
	return tx.Commit()
}

// End closes this ballot and all later ones. Include the direct successor
// for files that still have the original schema 2 index and no trigger.
func (s *Store) End(id string) error {
	res, err := s.db.Exec(`UPDATE polls SET closed=CURRENT_TIMESTAMP
        WHERE closed IS NULL AND (id=?1 OR json_extract(definition,'$.follows')=?1)`, id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return sql.ErrNoRows
	}
	return nil
}
