package database

import (
	"fmt"
	"strings"
)

// cmtaken: the spells a mastery's purchase actually took out of a character's book (its
// rank's removes that the book held), so that its removal gives back only those (jib's board
// #441, owner-approved, Heirloom petition 2882: Exorcise takes Holy Word, Retribution and
// Justice, and "if they remove the mastery, give back any of the three old spells they had
// before. Don't give them ones they never had"). A row of spell 0 marks a purchase kept so
// (tracked): a rank bought before this table, with none, gives back as it always did, every
// spell it replaces.
const cmTakenSchema = `
	CREATE TABLE IF NOT EXISTS cmtaken (
		serverid INTEGER NOT NULL,
		cmid     INTEGER NOT NULL,
		spellid  INTEGER NOT NULL,
		PRIMARY KEY (serverid, cmid, spellid)
	);`

// ensureCMTaken makes table cmtaken.
func (s *SQLiteCharacterStore) ensureCMTaken() error {
	if _, err := s.db.Exec(cmTakenSchema); err != nil {
		return fmt.Errorf("cmtaken: %w", err)
	}
	return nil
}

// NoteCMTaken keeps what a purchase of rank cmID took out of the character's book (spellIDs,
// none for nothing held), the purchase marked tracked.
func (s *SQLiteCharacterStore) NoteCMTaken(serverID uint32, cmID int, spellIDs []int) error {
	if err := s.ensureCMTaken(); err != nil {
		return err
	}
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	for _, id := range append([]int{0}, spellIDs...) {
		if _, err := tx.Exec(`INSERT OR IGNORE INTO cmtaken (serverid, cmid, spellid) VALUES (?, ?, ?)`, serverID, cmID, id); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// CMTaken is what the purchases of the ranks cmIDs took out of the character's book, by rank:
// only the tracked ranks are in it (their sets hold what was taken, 0 among them).
func (s *SQLiteCharacterStore) CMTaken(serverID uint32, cmIDs []int) (map[int]map[int]bool, error) {
	out := map[int]map[int]bool{}
	if len(cmIDs) == 0 {
		return out, nil
	}
	if err := s.ensureCMTaken(); err != nil {
		return nil, err
	}
	args := []any{serverID}
	for _, id := range cmIDs {
		args = append(args, id)
	}
	rows, err := s.db.Query(`SELECT cmid, spellid FROM cmtaken WHERE serverid = ? AND cmid IN (?`+strings.Repeat(",?", len(cmIDs)-1)+`)`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var cm, spell int
		if err := rows.Scan(&cm, &spell); err != nil {
			return nil, err
		}
		if out[cm] == nil {
			out[cm] = map[int]bool{}
		}
		out[cm][spell] = true
	}
	return out, rows.Err()
}

// ClearCMTaken forgets what the ranks' purchases took (their removal gave it back).
func (s *SQLiteCharacterStore) ClearCMTaken(serverID uint32, cmIDs []int) error {
	if len(cmIDs) == 0 {
		return nil
	}
	if err := s.ensureCMTaken(); err != nil {
		return err
	}
	for _, id := range cmIDs {
		if _, err := s.db.Exec(`DELETE FROM cmtaken WHERE serverid = ? AND cmid = ?`, serverID, id); err != nil {
			return err
		}
	}
	return nil
}
