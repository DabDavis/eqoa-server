package database

import (
	"database/sql"
	"errors"
	"fmt"
	"strings"
)

// SpellbookStore queries character spell data (spells joined with spellpattern).
type SpellbookStore struct {
	db *SQLiteDB
}

// NewSpellbookStore creates a new spellbook store.
func NewSpellbookStore(db *SQLiteDB) *SpellbookStore {
	return &SpellbookStore{db: db}
}

// CharSpellEntry combines per-character spell instance data with spell pattern data.
type CharSpellEntry struct {
	// Per-instance (from spells table)
	AddedOrder    int
	OnHotBar      int
	WhereOnHotBar int
	Unk1          int
	ShowHide      int
	// Pattern data (from spellpattern)
	Pattern SpellPatternRecord
}

// GetCharacterSpells returns all spells for a character, joined with patterns:
// all it may hold, so not a GM-only spell of another account's (spellowners.go).
func (s *SpellbookStore) GetCharacterSpells(serverID uint32) ([]CharSpellEntry, error) {
	rows, err := s.db.Query(`
		SELECT s.addedorder, s.onHotBar, s.whereonBar, s.unk1, s.showhide,
			sp.spellid, sp.abilitylvl, sp.unk2, sp.unk3, sp.range, sp.casttime, sp.power,
			sp.iconColor, sp.icon, sp.scope, sp.recast, sp.eqprequire,
			sp.spellname, sp.spelldesc
		FROM spells s
		JOIN spellpattern sp ON s.spellid = sp.spellid
		WHERE s.serverid = ? AND `+spellHeldSQL+`
		ORDER BY s.addedorder
	`, serverID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var spells []CharSpellEntry
	for rows.Next() {
		var e CharSpellEntry
		err := rows.Scan(
			&e.AddedOrder, &e.OnHotBar, &e.WhereOnHotBar, &e.Unk1, &e.ShowHide,
			&e.Pattern.SpellID, &e.Pattern.AbilityLvl, &e.Pattern.Unk2, &e.Pattern.Unk3,
			&e.Pattern.Range, &e.Pattern.CastTime, &e.Pattern.Power,
			&e.Pattern.IconColor, &e.Pattern.Icon, &e.Pattern.Scope,
			&e.Pattern.Recast, &e.Pattern.EqpRequire,
			&e.Pattern.SpellName, &e.Pattern.SpellDesc,
		)
		if err != nil {
			return nil, err
		}
		spells = append(spells, e)
	}
	return spells, rows.Err()
}

// SpellRow is one row of a character's spellbook as the bar and the order
// keep it.
type SpellRow struct {
	SpellID       int
	AddedOrder    int
	OnHotBar      int
	WhereOnHotBar int
}

// GetSpellRows returns the character's spellbook rows it may hold (spellowners.go).
func (s *SpellbookStore) GetSpellRows(serverID uint32) ([]SpellRow, error) {
	rows, err := s.db.Query(`SELECT spellid, addedorder, onHotBar, whereonBar FROM spells s WHERE serverid = ? AND `+spellHeldSQL, serverID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []SpellRow
	for rows.Next() {
		var r SpellRow
		if err := rows.Scan(&r.SpellID, &r.AddedOrder, &r.OnHotBar, &r.WhereOnHotBar); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// barSlots is how many bar slots the server fills of itself: the first two
// bars' (0-9), which every client shows (bars three and four are vanilla's own).
const barSlots = 10

// PutOnFreeBarSlot puts a spell of the book on the lowest of the first two
// bars' slots that no spell is on, and returns it; ok false when each has one,
// the spell then in the book alone (jib, Slagbreath tickets 9053 and 9054).
func (s *SpellbookStore) PutOnFreeBarSlot(serverID uint32, spellID int) (slot int, ok bool, err error) {
	rows, err := s.GetSpellRows(serverID)
	if err != nil {
		return 0, false, err
	}
	var taken [barSlots]bool
	for _, r := range rows {
		if r.OnHotBar != 0 && r.WhereOnHotBar >= 0 && r.WhereOnHotBar < barSlots {
			taken[r.WhereOnHotBar] = true
		}
	}
	for slot = range taken {
		if taken[slot] {
			continue
		}
		_, err = s.db.Exec(`UPDATE spells SET onHotBar = 1, whereonBar = ? WHERE serverid = ? AND spellid = ?`, slot, serverID, spellID)
		return slot, err == nil, err
	}
	return 0, false, nil
}

// SetSpellRow writes one row's order and bar slot back.
func (s *SpellbookStore) SetSpellRow(serverID uint32, r SpellRow) error {
	_, err := s.db.Exec(`UPDATE spells SET addedorder = ?, onHotBar = ?, whereonBar = ? WHERE serverid = ? AND spellid = ?`,
		r.AddedOrder, r.OnHotBar, r.WhereOnHotBar, serverID, r.SpellID)
	return err
}

// SpellName is one spell pattern's id, name and level.
type SpellName struct {
	SpellID int
	Name    string
	Level   int
}

// SpellNames returns every spell pattern's id, name and level, in id order:
// a scroll names the spell it teaches by its own name, and nothing else.
func (s *SpellbookStore) SpellNames() ([]SpellName, error) {
	rows, err := s.db.Query(`SELECT spellid, spellname, abilitylvl FROM spellpattern ORDER BY spellid`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []SpellName
	for rows.Next() {
		var n SpellName
		if err := rows.Scan(&n.SpellID, &n.Name, &n.Level); err != nil {
			return nil, err
		}
		out = append(out, n)
	}
	return out, rows.Err()
}

// SpellIDByName is the id of the spell pattern of that name (any case, trimmed; the lowest id of
// several), ok false for none: a record the server's code goes by its name (Mr. Moogie's Duelist's
// Favor, handlers/metalmoogie.go).
func (s *SpellbookStore) SpellIDByName(name string) (id int, ok bool, err error) {
	err = s.db.QueryRow(`SELECT spellid FROM spellpattern WHERE lower(trim(spellname)) = lower(trim(?)) ORDER BY spellid LIMIT 1`,
		name).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, false, nil
	}
	if err != nil {
		return 0, false, err
	}
	return id, true, nil
}

// LevelSpellIDs is the spells a class grant gives a class by level alone
// (Granted): not a mastery's, an epic's, a quest's or a master class's.
func (s *SpellbookStore) LevelSpellIDs(class int) (map[int]bool, error) {
	rows, err := s.db.Query(`SELECT spellid, COALESCE(source, '') FROM classspells WHERE class = ?`, class)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[int]bool{}
	for rows.Next() {
		var id int
		var source string
		if err := rows.Scan(&id, &source); err != nil {
			return nil, err
		}
		if Granted(source) {
			out[id] = true
		}
	}
	return out, rows.Err()
}

// ClassSpellIDs is the spells a class has (classspells), by id: which of
// several records of one name a scroll teaches a character of the class
// (handlers/scribe.go), every source counted.
func (s *SpellbookStore) ClassSpellIDs(class int) (map[int]bool, error) {
	rows, err := s.db.Query(`SELECT spellid FROM classspells WHERE class = ?`, class)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[int]bool{}
	for rows.Next() {
		var id int
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		out[id] = true
	}
	return out, rows.Err()
}

// These Warrior abilities belong to the individual ranks that teach them.
// Other spells shared between merchants and masteries remain ordinary spells.
const (
	SpellHerosBlow     = 700787
	SpellImmortalGuard = 700790
)

var ErrSpellNeedsRank = errors.New("spell requires its class mastery rank")

func requiredSpellRank(spellID int) int {
	switch spellID {
	case SpellHerosBlow:
		return 3213
	case SpellImmortalGuard:
		return 3203
	}
	return 0
}

// AddSpell puts a spell in a character's book at display index order, off
// the bar, with no lockout and -1 at VIAbility+0x14: the record the reference server
// sends for a scroll just scribed.
func (s *SpellbookStore) AddSpell(serverID uint32, spellID, order int) error {
	const insert = `INSERT INTO spells (serverid, spellid, addedorder, onHotBar, whereonBar, unk1, showhide) `
	if rank := requiredSpellRank(spellID); rank != 0 {
		// BuyCM writes charcms before teaching the spell. Check ownership in
		// the insert itself, including ranks that cost zero points.
		res, err := s.db.Exec(insert+`SELECT ?, ?, ?, 0, -1, 0, -1
			WHERE EXISTS (SELECT 1 FROM charcms WHERE serverid = ? AND cmid = ?)`,
			serverID, spellID, order, serverID, rank)
		if err != nil {
			return err
		}
		n, err := res.RowsAffected()
		if err == nil && n == 0 {
			return ErrSpellNeedsRank
		}
		return err
	}
	_, err := s.db.Exec(insert+`VALUES (?, ?, ?, 0, -1, 0, -1)`, serverID, spellID, order)
	return err
}

// SpellPattern is one spell's pattern by id (sql.ErrNoRows for none).
func (s *SpellbookStore) SpellPattern(spellID int) (*SpellPatternRecord, error) {
	return (&SpellPatternStore{db: s.db}).GetSpellPattern(spellID)
}

// SetSpellVisual sets a spell's visual (spelleffect.fxdict, 0x00B1's DictID;
// 0 for the server's stand-in), as the GM panel's row edit makes the change:
// the row before and after written to gm_audit in the change's own
// transaction, keyed as the panel keys it, so the panel lists the change with
// the spell and can revert it. A spell with no row is given one (its line
// empty, which a cast reads as it reads no row: by the spell's name; its
// source naming the GM). Setting the visual it has changes nothing and logs
// nothing. It returns the visual before (0 for none) and the line's id (0
// when nothing changed).
func (s *SpellbookStore) SetSpellVisual(spellID int, fx uint32, who GMEdit, detail string) (before uint32, audit int64, err error) {
	if _, err := s.db.Exec(GMAuditSchema); err != nil {
		return 0, 0, err
	}
	tx, err := s.db.Begin()
	if err != nil {
		return 0, 0, err
	}
	defer tx.Rollback()
	var n int
	if err := tx.QueryRow(`SELECT COUNT(*) FROM spellpattern WHERE spellid = ?`, spellID).Scan(&n); err != nil {
		return 0, 0, err
	}
	if n == 0 {
		return 0, 0, fmt.Errorf("no spell %d", spellID)
	}
	if who.Username == "" {
		// the log names a GM by the account's name
		if err := tx.QueryRow(`SELECT username FROM accountinfo WHERE accountid = ?`, who.AccountID).Scan(&who.Username); err != nil {
			return 0, 0, fmt.Errorf("account %d: %w", who.AccountID, err)
		}
	}
	const sel = `SELECT * FROM spelleffect WHERE spellid = ?`
	prev, err := fullRow(tx, sel, spellID)
	if err != nil {
		return 0, 0, err
	}
	action := "update"
	if prev == nil {
		action = "insert"
		source := "visual set by GM " + who.Username + " in the game"
		if _, err := tx.Exec(`INSERT INTO spelleffect (spellid, line, fxdict, source) VALUES (?, '', ?, ?)`, spellID, int64(fx), source); err != nil {
			return 0, 0, err
		}
	} else {
		var old int64
		if err := tx.QueryRow(`SELECT fxdict FROM spelleffect WHERE spellid = ?`, spellID).Scan(&old); err != nil {
			return 0, 0, err
		}
		before = uint32(old)
		if before == fx {
			return before, 0, nil
		}
		if _, err := tx.Exec(`UPDATE spelleffect SET fxdict = ? WHERE spellid = ?`, int64(fx), spellID); err != nil {
			return 0, 0, err
		}
	}
	after, err := fullRow(tx, sel, spellID)
	if err != nil {
		return 0, 0, err
	}
	key := map[string]any{"spellid": int64(spellID)}
	if audit, err = auditRowChange(tx, who, action, "spelleffect", key, prev, after, detail); err != nil {
		return 0, 0, err
	}
	if err := tx.Commit(); err != nil {
		return 0, 0, err
	}
	InvalidateSpellFX()
	return before, audit, nil
}

// SpellEffect is a spell's spelleffect row: the line saying what it does
// and the visual the reference server names for it (0 when none was recorded). ok is
// false for a spell with no row. SpellEffectRow has its effects too.
func (s *SpellbookStore) SpellEffect(spellID int) (line string, fx uint32, ok bool, err error) {
	r, ok, err := s.SpellEffectRow(spellID)
	return r.Line, r.FX, ok, err
}

// SpellEffectRow is a spell's spelleffect row whole: the line, the effects
// (JSON, entity/spelljson.go; "" for none), the visual. What a spell does is
// built from both by entity.SpellDefFrom: the effects when there are any,
// else the line.
type SpellEffectRow struct {
	Line    string
	Effects string
	FX      uint32
}

// readSpellEffect reads SpellEffectRow's row (spellkept.go).
func (s *SpellbookStore) readSpellEffect(spellID int) (SpellEffectRow, bool, error) {
	var r SpellEffectRow
	var dict int64
	err := s.db.QueryRow(`SELECT line, effects, fxdict FROM spelleffect WHERE spellid = ?`, spellID).Scan(&r.Line, &r.Effects, &dict)
	if err == sql.ErrNoRows {
		return SpellEffectRow{}, false, nil
	}
	if err != nil {
		return SpellEffectRow{}, false, err
	}
	r.FX = uint32(dict)
	return r, true, nil
}

// SpellEffectsJSON is a spell's spelleffect.effects ("" for none), for a
// reader that has its line already.
func (s *SpellbookStore) SpellEffectsJSON(spellID int) (string, error) {
	r, _, err := s.SpellEffectRow(spellID)
	return r.Effects, err
}

// ensureSpellEffects adds spelleffect.effects (the workbook's effects as
// JSON, 2026-11-01) to a table made before it, its rows reading none.
func (db *SQLiteDB) ensureSpellEffects() error {
	has, err := hasColumn(db.DB, "spelleffect", "effects")
	if err != nil {
		return fmt.Errorf("spelleffect: %w", err)
	}
	if !has {
		if _, err := db.Exec(`ALTER TABLE spelleffect ADD COLUMN effects TEXT NOT NULL DEFAULT ''`); err != nil {
			return fmt.Errorf("spelleffect: %w", err)
		}
	}
	return nil
}

// AscendedSpellBases is table spellascended: each Ascended spell's base
// (spellid -> base); empty where the table is not (a server no tool has made
// one on).
func (s *SpellbookStore) AscendedSpellBases() (map[int]int, error) {
	out := map[int]int{}
	rows, err := s.db.Query(`SELECT spellid, base FROM spellascended`)
	if err != nil {
		if strings.Contains(err.Error(), "no such table") {
			return out, nil
		}
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var id, base int
		if err := rows.Scan(&id, &base); err != nil {
			return nil, err
		}
		out[id] = base
	}
	return out, rows.Err()
}

// ReplaceSpell takes every row of each spell of out out of a character's book
// and puts spell in at display index order, on the hot bar as given (an
// Ascended scroll's spell in its base's place: handlers/scribe.go), in one
// transaction: all of it or none. It returns how many rows went.
func (s *SpellbookStore) ReplaceSpell(serverID uint32, out []int, in, order, onHotBar, whereOnBar int) (int, error) {
	tx, err := s.db.Begin()
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()
	gone := 0
	for _, id := range out {
		res, err := tx.Exec(`DELETE FROM spells WHERE serverid = ? AND spellid = ?`, serverID, id)
		if err != nil {
			return 0, err
		}
		n, err := res.RowsAffected()
		if err != nil {
			return 0, err
		}
		gone += int(n)
	}
	if _, err := tx.Exec(`INSERT INTO spells (serverid, spellid, addedorder, onHotBar, whereonBar, unk1, showhide)
		VALUES (?, ?, ?, ?, ?, 0, -1)`, serverID, in, order, onHotBar, whereOnBar); err != nil {
		return 0, err
	}
	if err := tx.Commit(); err != nil {
		return 0, err
	}
	return gone, nil
}
