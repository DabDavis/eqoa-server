package database

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"time"
)

// testersuggest.go — what a tester (a sub GM, subgm.go) suggests with /place,
// /clone (/copy), /move, /delete and /roamer (handlers/testersuggest.go). A
// suggestion is a row of testersuggestions and nothing else: no NPC row is
// made, moved or hidden until a GM approves it (handlers/testerreview.go;
// jibrish, 2026-12-01: "nothing spawns until the GM approves"). An approval is
// one transaction, the NPC's rows with their gm_audit lines (the GM's) and the
// suggestion's status; it is refused when the NPC it changes is not as it was.

const testerSuggestionsSchema = `
	CREATE TABLE IF NOT EXISTS testersuggestions (
		id        INTEGER PRIMARY KEY AUTOINCREMENT,
		kind      TEXT NOT NULL,
		npc_row   INTEGER NOT NULL,
		name      TEXT NOT NULL DEFAULT '',
		accountid INTEGER NOT NULL DEFAULT 0,
		charname  TEXT NOT NULL DEFAULT '',
		spot      TEXT NOT NULL DEFAULT 'null',
		wander    TEXT NOT NULL DEFAULT 'null',
		was       TEXT NOT NULL DEFAULT 'null',
		rev       INTEGER NOT NULL DEFAULT 1,
		status    TEXT NOT NULL DEFAULT 'waiting',
		created   TEXT NOT NULL DEFAULT '',
		review    TEXT NOT NULL DEFAULT '',
		reviewed  TEXT NOT NULL DEFAULT '',
		made_row  INTEGER NOT NULL DEFAULT 0
	);
	CREATE INDEX IF NOT EXISTS idx_testersuggestions_status ON testersuggestions(status);`

// A suggestion's kinds: a new NPC copied from its row, its row moved or given
// another wander, or its row taken out.
const (
	SuggestAdd    = "add"
	SuggestChange = "change"
	SuggestRemove = "remove"
)

// A suggestion's status: waiting for a GM, approved, denied, or withdrawn by its
// tester.
const (
	SuggestWaiting   = "waiting"
	SuggestApproved  = "approved"
	SuggestDenied    = "denied"
	SuggestWithdrawn = "withdrawn"
)

func (db *SQLiteDB) ensureTesterSuggestions() error {
	if _, err := db.Exec(testerSuggestionsSchema); err != nil {
		return fmt.Errorf("testersuggestions: %w", err)
	}
	return nil
}

// NPCSpot is what a suggestion may change of an npcs row: whether it stands in
// the shard (it is not hidden, npchidden.go), where, and its own wander's
// radius (Own false: it has none).
type NPCSpot struct {
	Stands bool     `json:"stands"`
	At     NPCClone `json:"at"`
	Own    bool     `json:"own"`
	Radius float64  `json:"radius"`
}

// TesterSuggestion is one row of testersuggestions.
type TesterSuggestion struct {
	ID        int64
	Kind      string
	Row       int64 // the NPC row it changes or takes out; an add's, the one it copies
	Name      string
	AccountID int
	CharName  string
	At        *NPCClone     // where it should stand: an add's, a move's
	Wander    *NPCWanderSet // its wander, when one was asked for
	Was       NPCSpot       // Row when it was suggested
	Rev       int           // counts its tester's changes of it
	Status    string
	Created   string
}

var (
	// ErrSuggestionStale is a suggestion its tester changed, or that was
	// decided or withdrawn, since it was read.
	ErrSuggestionStale = errors.New("its tester changed it, or it is decided already")
	// ErrSuggestionNPCChanged is one whose NPC is not as it was when suggested.
	ErrSuggestionNPCChanged = errors.New("its creature was changed since it was suggested")
)

// npcSpotTx is npcs row id's spot now and its name; sql.ErrNoRows when there is
// no such row.
func npcSpotTx(tx *sql.Tx, id int64) (NPCSpot, string, error) {
	var s NPCSpot
	var name string
	if _, err := tx.Exec(NPCHiddenSchema); err != nil {
		return s, "", err
	}
	if _, err := tx.Exec(npcWanderSchema); err != nil {
		return s, "", err
	}
	err := tx.QueryRow(`SELECT COALESCE(npc_name, ''), COALESCE(world, 0), COALESCE(x_coord, 0), COALESCE(y_coord, 0),
		COALESCE(z_coord, 0), COALESCE(facing, 0), NOT EXISTS (SELECT 1 FROM npchidden h WHERE h.npc_row = npcs.id)
		FROM npcs WHERE id = ?`, id).Scan(&name, &s.At.World, &s.At.X, &s.At.Y, &s.At.Z, &s.At.Facing, &s.Stands)
	if err != nil {
		return s, name, err
	}
	err = tx.QueryRow(`SELECT radius FROM npcwander WHERE npcid = ?`, id).Scan(&s.Radius)
	if errors.Is(err, sql.ErrNoRows) {
		return s, name, nil
	}
	s.Own = err == nil
	return s, name, err
}

// NPCSpotOf is npcs row id's spot now, hidden or not, and its name;
// sql.ErrNoRows when there is no such row.
func (db *SQLiteDB) NPCSpotOf(id int64) (NPCSpot, string, error) {
	tx, err := db.Begin()
	if err != nil {
		return NPCSpot{}, "", err
	}
	defer tx.Rollback()
	return npcSpotTx(tx, id)
}

// SaveTesterSuggestion files s, or (it has an ID) changes the waiting one of
// its ID and Rev, its Rev one more; ErrSuggestionStale when that is not there.
func (db *SQLiteDB) SaveTesterSuggestion(s *TesterSuggestion) error {
	spot, err := json.Marshal(s.At)
	if err != nil {
		return err
	}
	wander, err := json.Marshal(s.Wander)
	if err != nil {
		return err
	}
	was, err := json.Marshal(s.Was)
	if err != nil {
		return err
	}
	if s.ID != 0 {
		res, err := db.Exec(`UPDATE testersuggestions SET kind = ?, charname = ?, spot = ?, wander = ?, was = ?, rev = rev + 1
			WHERE id = ? AND rev = ? AND status = ?`, s.Kind, s.CharName, string(spot), string(wander), string(was),
			s.ID, s.Rev, SuggestWaiting)
		if err != nil {
			return err
		}
		if n, err := res.RowsAffected(); err != nil || n != 1 {
			return errors.Join(err, ErrSuggestionStale)
		}
		s.Rev++
		return nil
	}
	s.Rev, s.Status, s.Created = 1, SuggestWaiting, time.Now().UTC().Format(time.RFC3339)
	res, err := db.Exec(`INSERT INTO testersuggestions (kind, npc_row, name, accountid, charname, spot, wander, was, created)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)`, s.Kind, s.Row, s.Name, s.AccountID, s.CharName, string(spot), string(wander),
		string(was), s.Created)
	if err != nil {
		return err
	}
	s.ID, err = res.LastInsertId()
	return err
}

// WaitingTesterSuggestions is every suggestion waiting for a GM, the oldest first.
func (db *SQLiteDB) WaitingTesterSuggestions() ([]TesterSuggestion, error) {
	rows, err := db.Query(`SELECT id, kind, npc_row, name, accountid, charname, spot, wander, was, rev, status, created
		FROM testersuggestions WHERE status = ? ORDER BY id`, SuggestWaiting)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []TesterSuggestion
	for rows.Next() {
		var s TesterSuggestion
		var spot, wander, was string
		if err := rows.Scan(&s.ID, &s.Kind, &s.Row, &s.Name, &s.AccountID, &s.CharName, &spot, &wander, &was, &s.Rev,
			&s.Status, &s.Created); err != nil {
			return nil, err
		}
		if err := errors.Join(json.Unmarshal([]byte(spot), &s.At), json.Unmarshal([]byte(wander), &s.Wander),
			json.Unmarshal([]byte(was), &s.Was)); err != nil {
			return nil, fmt.Errorf("tester suggestion %d: %w", s.ID, err)
		}
		out = append(out, s)
	}
	return out, rows.Err()
}

func endSuggestion(x execer, s TesterSuggestion, status, char string, made int64) error {
	res, err := x.Exec(`UPDATE testersuggestions SET status = ?, review = ?, reviewed = ?, made_row = ?
		WHERE id = ? AND rev = ? AND status = ?`, status, char, time.Now().UTC().Format(time.RFC3339), made,
		s.ID, s.Rev, SuggestWaiting)
	if err != nil {
		return err
	}
	if n, err := res.RowsAffected(); err != nil || n != 1 {
		return errors.Join(err, ErrSuggestionStale)
	}
	return nil
}

// EndTesterSuggestion denies s (a GM, char) or withdraws it (its tester): its
// status alone. ErrSuggestionStale as SaveTesterSuggestion's.
func (db *SQLiteDB) EndTesterSuggestion(s TesterSuggestion, status, char string) error {
	if status != SuggestDenied && status != SuggestWithdrawn {
		return fmt.Errorf("a suggestion does not end as %q so", status)
	}
	return endSuggestion(db, s, status, char, 0)
}

// ApproveTesterSuggestion does what s suggests, for the GM who (char), all of
// it or nothing. stands is copyNPCRowTx's, for an add. It returns the row made
// or changed and the tables of its extras that changed. ErrSuggestionStale as
// SaveTesterSuggestion's; ErrSuggestionNPCChanged when its row is another name's
// now, is gone, or (but for an add) is not as it was; *ErrNPCRowInUse when a
// row to take out is named by another table.
func (db *SQLiteDB) ApproveTesterSuggestion(s TesterSuggestion, stands string, who GMEdit, char string) (int64, []string, error) {
	if _, err := db.Exec(GMAuditSchema); err != nil {
		return 0, nil, err
	}
	if err := db.ensureNPCStands(); err != nil {
		return 0, nil, err
	}
	tx, err := db.Begin()
	if err != nil {
		return 0, nil, err
	}
	defer tx.Rollback()
	fillWho(tx, &who)
	now, name, err := npcSpotTx(tx, s.Row)
	if errors.Is(err, sql.ErrNoRows) || err == nil && (name != s.Name || s.Kind != SuggestAdd && now != s.Was) {
		return 0, nil, ErrSuggestionNPCChanged
	}
	if err != nil {
		return 0, nil, err
	}
	id := s.Row
	var tables []string
	detail := fmt.Sprintf("tester suggestion %d (%s's %s of %s, row %d) approved by %s", s.ID, s.CharName, s.Kind, s.Name, s.Row, char)
	switch {
	case s.Kind == SuggestAdd && s.At != nil:
		if id, tables, err = copyNPCRowTx(tx, s.Row, *s.At, who, detail, stands); err != nil {
			return 0, nil, err
		}
	case s.Kind == SuggestRemove:
		if _, err := hideNPCRowTx(tx, who, id, detail, detail); err != nil {
			return 0, nil, err
		}
	case s.Kind == SuggestChange && (s.At != nil || s.Wander != nil):
		if s.At != nil {
			if err := moveNPCRowTx(tx, who, id, *s.At, detail); err != nil {
				return 0, nil, err
			}
		}
	default:
		return 0, nil, fmt.Errorf("suggestion %d (%s) says nothing to do", s.ID, s.Kind)
	}
	if s.Wander != nil && s.Kind != SuggestRemove {
		changed, err := setNPCWanderTx(tx, who, id, *s.Wander, detail)
		if err != nil {
			return 0, nil, err
		}
		if changed && !hasString(tables, "npcwander") {
			tables = append(tables, "npcwander")
		}
	}
	if err := endSuggestion(tx, s, SuggestApproved, char, id); err != nil {
		return 0, nil, err
	}
	return id, tables, tx.Commit()
}

// moveNPCRowTx puts npcs row id at at, no kill time, audited.
func moveNPCRowTx(tx *sql.Tx, who GMEdit, id int64, at NPCClone, detail string) error {
	before, err := fullRow(tx, `SELECT * FROM npcs WHERE id = ?`, id)
	if err != nil {
		return err
	}
	set := `x_coord = ?, y_coord = ?, z_coord = ?, facing = ?, world = ?`
	if _, ok := before["dt_kill"]; ok {
		set += `, dt_kill = NULL`
	}
	if _, err := tx.Exec(`UPDATE npcs SET `+set+` WHERE id = ?`, at.X, at.Y, at.Z, at.Facing, at.World, id); err != nil {
		return err
	}
	after, err := fullRow(tx, `SELECT * FROM npcs WHERE id = ?`, id)
	if err != nil {
		return err
	}
	_, err = auditRowChange(tx, who, "update", "npcs", map[string]any{"id": id}, before, after, detail)
	return err
}

// GetNPCHiddenToo is GetNPC, a hidden row's too: what a suggestion's ghost
// looks like (handlers/testersuggest.go).
func (s *NPCStore) GetNPCHiddenToo(id int64) (*NPCRecord, error) {
	return scanNPC(s.db.QueryRow(`SELECT `+npcColumns+` FROM npcs WHERE id = ?`, id).Scan)
}
