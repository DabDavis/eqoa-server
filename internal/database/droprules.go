package database

import (
	"errors"
	"fmt"
	"math"
	"slices"
	"strconv"
	"strings"
)

// droprules: drop chances that go by how many characters took part in the fight (handlers/droprules.go;
// jibrish, 2027-01-02), turned on, off and adjusted while the server runs. A row is a rule: kind and refs
// say which drops, creature (when set) whose. solo, duo, trio and quad are what a fight of one, two, three
// and four characters gives: with unit "times" the regular chance times that, with "percent" that chance
// itself; 0, and any larger fight, the regular chance. most is the highest chance (percent) a rule raises
// one to. No rule ever lowers a chance. buffers 1 counts as well those near with a buff from before the
// fight on someone in it. The table comes with one rule, for the hunt and gather quests, turned off.
const dropRuleSchema = `
CREATE TABLE droprules (
	id       INTEGER PRIMARY KEY AUTOINCREMENT,
	name     TEXT NOT NULL,
	enabled  INTEGER NOT NULL DEFAULT 0,
	kind     TEXT NOT NULL,
	refs     TEXT NOT NULL DEFAULT '',
	creature TEXT NOT NULL DEFAULT '',
	unit     TEXT NOT NULL DEFAULT 'times',
	solo     REAL NOT NULL DEFAULT 0,
	duo      REAL NOT NULL DEFAULT 0,
	trio     REAL NOT NULL DEFAULT 0,
	quad     REAL NOT NULL DEFAULT 0,
	most     REAL NOT NULL DEFAULT 100,
	buffers  INTEGER NOT NULL DEFAULT 0,
	note     TEXT NOT NULL DEFAULT ''
);
INSERT INTO droprules (name, kind, solo, duo, trio, most, note)
	VALUES ('Hunt and gather', 'hunt_gather', 2.4, 1.8, 1.2, 80, 'A 33% drop: about 80% alone, 60% for two, 40% for three, 33% from four up.');`

// What a drop rule is for.
const (
	DropHuntGather = "hunt_gather" // what the hunt and gather quests' loot steps drop
	DropQuest      = "quest"       // what the loot steps of the quests in refs drop
	DropItem       = "item"        // the items in refs, off a quest's step or a creature's loot tables
)

// How a drop rule's figures are read.
const (
	DropTimes   = "times"
	DropPercent = "percent"
)

// DropRule is one rule (the file's doc).
type DropRule struct {
	ID       int     `json:"id"`
	Name     string  `json:"name"`
	Enabled  bool    `json:"enabled"`
	Kind     string  `json:"kind"`
	Refs     string  `json:"refs"`
	Creature string  `json:"creature"`
	Unit     string  `json:"unit"`
	Solo     float64 `json:"solo"`
	Duo      float64 `json:"duo"`
	Trio     float64 `json:"trio"`
	Quad     float64 `json:"quad"`
	Most     float64 `json:"most"`
	Buffers  bool    `json:"buffers"`
	Note     string  `json:"note"`
}

// IDs is refs' numbers; an error names what is none.
func (r DropRule) IDs() ([]int, error) {
	var out []int
	for _, f := range strings.FieldsFunc(r.Refs, func(c rune) bool { return c == ',' || c == ' ' }) {
		n, err := strconv.Atoi(f)
		if err != nil || n <= 0 {
			return nil, fmt.Errorf("refs %q: %q is no id", r.Refs, f)
		}
		out = append(out, n)
	}
	return out, nil
}

// Check is what is wrong with a rule.
func (r DropRule) Check() error {
	if strings.TrimSpace(r.Name) == "" {
		return errors.New("give it a name")
	}
	ids, err := r.IDs()
	switch {
	case err != nil:
		return err
	case r.Kind != DropHuntGather && r.Kind != DropQuest && r.Kind != DropItem:
		return errors.New("kind is hunt_gather, quest or item")
	case r.Kind == DropHuntGather && len(ids) > 0:
		return errors.New("a hunt_gather rule takes no refs: it is for all of them")
	case r.Kind != DropHuntGather && len(ids) == 0:
		return errors.New("give refs: the quest or item ids, comma separated")
	case r.Unit != DropTimes && r.Unit != DropPercent:
		return errors.New("unit is times or percent")
	case !(r.Most > 0 && r.Most <= 100):
		return errors.New("most is above 0, to 100 percent")
	}
	for _, v := range []float64{r.Solo, r.Duo, r.Trio, r.Quad} {
		if math.IsNaN(v) || v < 0 || v > 100 {
			return errors.New("solo, duo, trio and quad are 0 to 100 (0: the regular chance)")
		}
		if r.Unit == DropTimes && v > 0 && v < 1 {
			return errors.New("a times below 1 would lower the chance: give 1 or more, or 0 for the regular chance")
		}
	}
	return nil
}

// For is whether the rule's refs name id (a quest's or an item's).
func (r DropRule) For(id int) bool {
	ids, err := r.IDs()
	return err == nil && slices.Contains(ids, id)
}

// Chance is what the rule makes of a regular chance (0 to 1) for a fight of n characters, never less
// than it; n 0 is a fight no one is known to have been in.
func (r DropRule) Chance(regular float64, n int) float64 {
	if n < 1 || n > 4 {
		return regular
	}
	v := [...]float64{r.Solo, r.Duo, r.Trio, r.Quad}[n-1]
	if r.Unit == DropPercent {
		v /= 100
	} else {
		v *= regular
	}
	return max(regular, min(v, r.Most/100))
}

// ensureDropRules makes droprules with its one rule, once: a rule a GM deletes stays gone.
func (db *SQLiteDB) ensureDropRules() error {
	var n int
	if err := db.QueryRow(`SELECT COUNT(*) FROM sqlite_master WHERE type = 'table' AND name = 'droprules'`).Scan(&n); err != nil {
		return fmt.Errorf("droprules: %w", err)
	}
	if n > 0 {
		return nil
	}
	tx, err := db.Begin()
	if err != nil {
		return fmt.Errorf("droprules: %w", err)
	}
	defer tx.Rollback()
	if _, err := tx.Exec(dropRuleSchema); err != nil {
		return fmt.Errorf("droprules: %w", err)
	}
	return tx.Commit()
}

// DropRules is every rule, in id order.
func (db *SQLiteDB) DropRules() ([]DropRule, error) {
	rows, err := db.Query(`SELECT id, name, enabled, kind, refs, creature, unit, solo, duo, trio, quad, most, buffers, note FROM droprules ORDER BY id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []DropRule{}
	for rows.Next() {
		var r DropRule
		if err := rows.Scan(&r.ID, &r.Name, &r.Enabled, &r.Kind, &r.Refs, &r.Creature, &r.Unit, &r.Solo, &r.Duo, &r.Trio, &r.Quad,
			&r.Most, &r.Buffers, &r.Note); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// SaveDropRule adds a rule (ID 0) or changes one, and returns its id.
func (db *SQLiteDB) SaveDropRule(r DropRule) (int, error) {
	if err := r.Check(); err != nil {
		return 0, err
	}
	args := []any{r.Name, r.Enabled, r.Kind, r.Refs, strings.TrimSpace(r.Creature), r.Unit, r.Solo, r.Duo, r.Trio, r.Quad, r.Most, r.Buffers, r.Note}
	if r.ID == 0 {
		res, err := db.Exec(`INSERT INTO droprules (name, enabled, kind, refs, creature, unit, solo, duo, trio, quad, most, buffers, note)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`, args...)
		if err != nil {
			return 0, err
		}
		id, err := res.LastInsertId()
		return int(id), err
	}
	res, err := db.Exec(`UPDATE droprules SET name = ?, enabled = ?, kind = ?, refs = ?, creature = ?, unit = ?, solo = ?, duo = ?,
		trio = ?, quad = ?, most = ?, buffers = ?, note = ? WHERE id = ?`, append(args, r.ID)...)
	if err != nil {
		return 0, err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return 0, fmt.Errorf("no drop rule %d", r.ID)
	}
	return r.ID, nil
}

// DeleteDropRule takes a rule away.
func (db *SQLiteDB) DeleteDropRule(id int) error {
	res, err := db.Exec(`DELETE FROM droprules WHERE id = ?`, id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return fmt.Errorf("no drop rule %d", id)
	}
	return nil
}
