package database

import (
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"
)

// A character's saved spell sets for its mercs (handlers/mercspellsets.go; the
// owner, 2026-12-18: "for mercs save spellsets as options for players, for
// each class"): table charmercsets, a row a set: whose it is, the class of
// merc it was saved for (a set saved on one wizard is offered on every
// wizard the character hires), its name (unique within the class, any case)
// and the ten spell ids of a merc's slots (charmerc.spell_slots' form, 0 an
// empty slot), and when it was saved (RFC 3339, UTC).

// MercSpellSetsMax is how many sets a character keeps for one class.
const MercSpellSetsMax = 10

// MercSpellSetNameMax is the most characters a set's name has.
const MercSpellSetNameMax = 24

// ErrMercSpellSetsFull refuses a new set past MercSpellSetsMax.
var ErrMercSpellSetsFull = errors.New("the class's spell sets are full")

// ErrMercSpellSetNone is a set the character does not have.
var ErrMercSpellSetNone = errors.New("no such spell set")

// ErrMercSpellSetTaken refuses a rename onto another set's name.
var ErrMercSpellSetTaken = errors.New("a spell set of that name exists")

const charMercSetsSchema = `
	CREATE TABLE IF NOT EXISTS charmercsets (
		serverid INTEGER NOT NULL,
		class    INTEGER NOT NULL,
		name     TEXT NOT NULL COLLATE NOCASE,
		slots    TEXT NOT NULL DEFAULT '',
		saved    TEXT NOT NULL DEFAULT '',
		PRIMARY KEY (serverid, class, name)
	);`

// ensureMercSpellSets makes charmercsets (ensureMercs).
func (db *SQLiteDB) ensureMercSpellSets() error {
	if _, err := db.Exec(charMercSetsSchema); err != nil {
		return fmt.Errorf("charmercsets: %w", err)
	}
	return nil
}

// MercSpellSet is a saved set.
type MercSpellSet struct {
	Name  string
	Slots []int // MercSpellSlotCount ids, 0 empty
	Saved time.Time
}

// MercSpellSets is the character's sets for the class, by name (any case).
func (db *SQLiteDB) MercSpellSets(serverID uint32, class int) ([]MercSpellSet, error) {
	rows, err := db.Query(`SELECT name, slots, saved FROM charmercsets WHERE serverid = ? AND class = ? ORDER BY name COLLATE NOCASE`, serverID, class)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []MercSpellSet
	for rows.Next() {
		var s MercSpellSet
		var slots, saved string
		if err := rows.Scan(&s.Name, &slots, &saved); err != nil {
			return nil, err
		}
		s.Slots = ParseMercSpellSlots(slots)
		if s.Slots == nil {
			s.Slots = make([]int, MercSpellSlotCount)
		}
		s.Saved, _ = time.Parse(time.RFC3339, saved)
		out = append(out, s)
	}
	return out, rows.Err()
}

// MercSpellSet is the character's set of the class by name (any case); ok
// false when it has none.
func (db *SQLiteDB) MercSpellSet(serverID uint32, class int, name string) (MercSpellSet, bool, error) {
	var s MercSpellSet
	var slots, saved string
	err := db.QueryRow(`SELECT name, slots, saved FROM charmercsets WHERE serverid = ? AND class = ? AND name = ?`, serverID, class, name).
		Scan(&s.Name, &slots, &saved)
	if errors.Is(err, sql.ErrNoRows) {
		return s, false, nil
	}
	if err != nil {
		return s, false, err
	}
	s.Slots = ParseMercSpellSlots(slots)
	if s.Slots == nil {
		s.Slots = make([]int, MercSpellSlotCount)
	}
	s.Saved, _ = time.Parse(time.RFC3339, saved)
	return s, true, nil
}

// SaveMercSpellSet keeps the ten as the character's set of the class by the
// name, in place of one of that name (any case: the name takes the case
// given); a new one past MercSpellSetsMax is refused with
// ErrMercSpellSetsFull. replaced is whether one of the name was there.
func (db *SQLiteDB) SaveMercSpellSet(serverID uint32, class int, name string, slots []int, at time.Time) (replaced bool, err error) {
	name = strings.TrimSpace(name)
	if name == "" {
		return false, fmt.Errorf("charmercsets: a set with no name")
	}
	full := make([]int, MercSpellSlotCount)
	copy(full, slots)
	tx, err := db.Begin()
	if err != nil {
		return false, err
	}
	defer tx.Rollback()
	var n, same int
	if err := tx.QueryRow(`SELECT COUNT(*), COALESCE(SUM(name = ?), 0) FROM charmercsets WHERE serverid = ? AND class = ?`, name, serverID, class).
		Scan(&n, &same); err != nil {
		return false, err
	}
	replaced = same > 0
	if !replaced && n >= MercSpellSetsMax {
		return false, ErrMercSpellSetsFull
	}
	if _, err := tx.Exec(`INSERT INTO charmercsets (serverid, class, name, slots, saved) VALUES (?, ?, ?, ?, ?)
		ON CONFLICT (serverid, class, name) DO UPDATE SET name = excluded.name, slots = excluded.slots, saved = excluded.saved`,
		serverID, class, name, joinMercSpellSlots(full), at.UTC().Format(time.RFC3339)); err != nil {
		return false, err
	}
	return replaced, tx.Commit()
}

// DeleteMercSpellSet deletes the character's set of the class by name (any
// case); ErrMercSpellSetNone when it has none.
func (db *SQLiteDB) DeleteMercSpellSet(serverID uint32, class int, name string) error {
	res, err := db.Exec(`DELETE FROM charmercsets WHERE serverid = ? AND class = ? AND name = ?`, serverID, class, strings.TrimSpace(name))
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrMercSpellSetNone
	}
	return nil
}

// RenameMercSpellSet names the character's set of the class from anew:
// ErrMercSpellSetNone when there is none of the name, ErrMercSpellSetTaken
// when another set has the new name (the same set in another case is a
// rename).
func (db *SQLiteDB) RenameMercSpellSet(serverID uint32, class int, from, to string) error {
	from, to = strings.TrimSpace(from), strings.TrimSpace(to)
	if to == "" {
		return fmt.Errorf("charmercsets: a set with no name")
	}
	tx, err := db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if !strings.EqualFold(from, to) {
		var n int
		if err := tx.QueryRow(`SELECT COUNT(*) FROM charmercsets WHERE serverid = ? AND class = ? AND name = ?`, serverID, class, to).Scan(&n); err != nil {
			return err
		}
		if n > 0 {
			return ErrMercSpellSetTaken
		}
	}
	res, err := tx.Exec(`UPDATE charmercsets SET name = ? WHERE serverid = ? AND class = ? AND name = ?`, to, serverID, class, from)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrMercSpellSetNone
	}
	return tx.Commit()
}
