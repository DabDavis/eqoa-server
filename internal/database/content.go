package database

import (
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/eqoa/server/internal/content"
)

// The content packs (package content): what a shard keeps closed until a GM
// opens it. contentpacks is the packs and whether each is locked; contentlocks
// is what each holds, a row a thing. Both are empty on a server that never
// wrote one: nothing is locked. source says who wrote a row: gm, or the tool
// whose list it came from.
const contentSchema = `
	CREATE TABLE IF NOT EXISTS contentpacks (
		pack       TEXT PRIMARY KEY,
		title      TEXT NOT NULL DEFAULT '',
		locked     INTEGER NOT NULL DEFAULT 1,
		sort       INTEGER NOT NULL DEFAULT 0,
		note       TEXT NOT NULL DEFAULT '',
		changed    TEXT NOT NULL DEFAULT '',
		changed_by TEXT NOT NULL DEFAULT ''
	);
	CREATE TABLE IF NOT EXISTS contentlocks (
		pack   TEXT NOT NULL,
		kind   TEXT NOT NULL,
		ref    INTEGER NOT NULL,
		source TEXT NOT NULL DEFAULT 'gm',
		PRIMARY KEY (pack, kind, ref)
	);`

func (db *SQLiteDB) ensureContent() error {
	if _, err := db.Exec(contentSchema); err != nil {
		return fmt.Errorf("content packs: %w", err)
	}
	return nil
}

// ErrNoContentPack is a pack of no row.
var ErrNoContentPack = errors.New("no such content pack")

// ContentPack is a row of contentpacks, and how many locks of each kind it holds.
type ContentPack struct {
	Pack, Title        string
	Locked             bool
	Sort               int
	Note               string
	Changed, ChangedBy string
	Counts             map[content.Kind]int
	LevelCap           int // its lowest level row's; 0 none
}

// ContentPacks is every pack, by sort, then name.
func (db *SQLiteDB) ContentPacks() ([]ContentPack, error) {
	rows, err := db.Query(`SELECT pack, title, locked, sort, note, changed, changed_by FROM contentpacks ORDER BY sort, pack`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []ContentPack
	at := map[string]int{}
	for rows.Next() {
		p := ContentPack{Counts: map[content.Kind]int{}}
		if err := rows.Scan(&p.Pack, &p.Title, &p.Locked, &p.Sort, &p.Note, &p.Changed, &p.ChangedBy); err != nil {
			return nil, err
		}
		at[p.Pack] = len(out)
		out = append(out, p)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	rows.Close()
	counts, err := db.Query(`SELECT pack, kind, COUNT(*), MIN(CAST(ref AS INTEGER)) FROM contentlocks GROUP BY pack, kind`)
	if err != nil {
		return nil, err
	}
	defer counts.Close()
	for counts.Next() {
		var pack, kind string
		var n, low int
		if err := counts.Scan(&pack, &kind, &n, &low); err != nil {
			return nil, err
		}
		if i, ok := at[pack]; ok {
			out[i].Counts[content.Kind(kind)] = n
			if content.Kind(kind) == content.Level {
				out[i].LevelCap = low
			}
		}
	}
	return out, counts.Err()
}

// ContentSet is what the packs lock now (nil: nothing), with a warning for each
// kind of row that locks nothing: a pack of no row, a kind there is none of.
func (db *SQLiteDB) ContentSet() (*content.Set, []string, error) {
	packs, err := db.ContentPacks()
	if err != nil {
		return nil, nil, err
	}
	known := map[string]bool{}
	in := make([]content.Pack, len(packs))
	for i, p := range packs {
		in[i] = content.Pack{Name: p.Pack, Title: p.Title, Locked: p.Locked}
		known[p.Pack] = true
	}
	rows, err := db.Query(`SELECT pack, kind, ref FROM contentlocks`)
	if err != nil {
		return nil, nil, err
	}
	defer rows.Close()
	var locks []content.Lock
	bad := map[string]int{}
	var order []string
	warn := func(s string) {
		if bad[s] == 0 {
			order = append(order, s)
		}
		bad[s]++
	}
	for rows.Next() {
		var pack, kind string
		var raw any
		if err := rows.Scan(&pack, &kind, &raw); err != nil {
			return nil, nil, err
		}
		k, err := content.ParseKind(kind)
		var ref int64
		if err == nil {
			ref, err = contentRef(k, raw)
		}
		switch {
		case !known[pack]:
			warn(fmt.Sprintf("pack %q has no contentpacks row", pack))
		case err != nil:
			warn(err.Error())
		default:
			locks = append(locks, content.Lock{Pack: pack, Kind: k, Ref: ref})
		}
	}
	if err := rows.Err(); err != nil {
		return nil, nil, err
	}
	var warnings []string
	for _, s := range order {
		warnings = append(warnings, fmt.Sprintf("%d rows lock nothing: %s", bad[s], s))
	}
	set := content.Make(in, locks)
	if len(set.Refs(content.Feature)) > 0 {
		rows.Close()
		spells, err := db.featureSpells()
		if err != nil {
			return nil, nil, err
		}
		set.Features(spells)
	}
	return set, warnings, nil
}

// contentRef is a lock's ref off its row: a number, but for a feature its name.
func contentRef(k content.Kind, raw any) (int64, error) {
	if b, ok := raw.([]byte); ok {
		raw = string(b)
	}
	if k == content.Feature {
		return content.ParseFeature(fmt.Sprint(raw))
	}
	if n, ok := raw.(int64); ok {
		return n, nil
	}
	return 0, fmt.Errorf("%s %v is no id", k, raw)
}

// contentRefValue is a lock's ref as its row keeps it.
func contentRefValue(k content.Kind, ref int64) any {
	if k == content.Feature {
		return content.FeatureName(ref)
	}
	return ref
}

// vampireSpells is the vampires' abilities (tools/seed_vampires.py).
var vampireSpells = map[int64]bool{1807: true, 1823: true, 760001: true, 760002: true, 760003: true, 760004: true,
	760005: true, 760006: true, 760007: true}

// featureSpells is the features' own abilities and forms: the vampires', and the
// weres' (IsWereAbility).
func (db *SQLiteDB) featureSpells() (map[int64][]int64, error) {
	rows, err := db.Query(`SELECT spellid, COALESCE(spellname, ''), COALESCE(spelldesc, '') FROM spellpattern`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[int64][]int64{}
	for rows.Next() {
		var id int64
		var name, desc string
		if err := rows.Scan(&id, &name, &desc); err != nil {
			return nil, err
		}
		switch {
		case vampireSpells[id]:
			out[content.Vampire] = append(out[content.Vampire], id)
		case IsWereAbility(name, desc):
			out[content.Were] = append(out[content.Were], id)
		}
	}
	return out, rows.Err()
}

// ContentLocksOf is a pack's locks of a kind ("" every kind), at most max, by
// kind and ref, and how many there are in all.
func (db *SQLiteDB) ContentLocksOf(pack string, kind content.Kind, max int) ([]content.Lock, int, error) {
	where, args := `pack = ?`, []any{pack}
	if kind != "" {
		where, args = where+` AND kind = ?`, append(args, string(kind))
	}
	var n int
	if err := db.QueryRow(`SELECT COUNT(*) FROM contentlocks WHERE `+where, args...).Scan(&n); err != nil {
		return nil, 0, err
	}
	rows, err := db.Query(`SELECT pack, kind, ref FROM contentlocks WHERE `+where+` ORDER BY kind, ref LIMIT ?`, append(args, max)...)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()
	var out []content.Lock
	for rows.Next() {
		var l content.Lock
		var raw any
		if err := rows.Scan(&l.Pack, &l.Kind, &raw); err != nil {
			return nil, 0, err
		}
		if l.Ref, err = contentRef(l.Kind, raw); err != nil {
			continue // ContentSet warns of it
		}
		out = append(out, l)
	}
	return out, n, rows.Err()
}

// SetContentPack locks or unlocks a pack, with its gm_audit line (revert puts
// it back). changed is false when it stood so already; audit is the line's id.
func (db *SQLiteDB) SetContentPack(who GMEdit, pack string, locked bool) (p ContentPack, changed bool, audit int64, err error) {
	tx, err := db.Begin()
	if err != nil {
		return p, false, 0, err
	}
	defer tx.Rollback()
	const q = `SELECT * FROM contentpacks WHERE pack = ?`
	read := func() error {
		return tx.QueryRow(`SELECT pack, title, locked, sort, note, changed, changed_by FROM contentpacks WHERE pack = ?`, pack).
			Scan(&p.Pack, &p.Title, &p.Locked, &p.Sort, &p.Note, &p.Changed, &p.ChangedBy)
	}
	if err := read(); errors.Is(err, sql.ErrNoRows) {
		return p, false, 0, ErrNoContentPack
	} else if err != nil {
		return p, false, 0, err
	}
	if p.Locked == locked {
		return p, false, 0, nil
	}
	before, err := fullRow(tx, q, pack)
	if err != nil {
		return p, false, 0, err
	}
	if _, err := tx.Exec(`UPDATE contentpacks SET locked = ?, changed = ?, changed_by = ? WHERE pack = ?`,
		locked, time.Now().UTC().Format(time.RFC3339), who.Username, pack); err != nil {
		return p, false, 0, err
	}
	after, err := fullRow(tx, q, pack)
	if err != nil {
		return p, false, 0, err
	}
	verb := "unlocked"
	if locked {
		verb = "locked"
	}
	if audit, err = auditRowChange(tx, who, "update", "contentpacks", map[string]any{"pack": pack}, before, after,
		"content pack "+pack+" "+verb); err != nil {
		return p, false, 0, err
	}
	if err := read(); err != nil {
		return p, false, 0, err
	}
	return p, true, audit, tx.Commit()
}

// SetContentLock puts one lock in a pack (on) or takes it out, with its
// gm_audit line. changed is false when it stood so already.
func (db *SQLiteDB) SetContentLock(who GMEdit, pack string, kind content.Kind, ref int64, on bool) (changed bool, audit int64, err error) {
	tx, err := db.Begin()
	if err != nil {
		return false, 0, err
	}
	defer tx.Rollback()
	var n int
	if err := tx.QueryRow(`SELECT COUNT(*) FROM contentpacks WHERE pack = ?`, pack).Scan(&n); err != nil {
		return false, 0, err
	}
	if n == 0 {
		return false, 0, ErrNoContentPack
	}
	const q = `SELECT * FROM contentlocks WHERE pack = ? AND kind = ? AND ref = ?`
	val := contentRefValue(kind, ref)
	row, err := fullRow(tx, q, pack, string(kind), val)
	if err != nil {
		return false, 0, err
	}
	if (row != nil) == on {
		return false, 0, nil
	}
	key := map[string]any{"pack": pack, "kind": string(kind), "ref": val}
	what := fmt.Sprintf("content pack %s: %s %v ", pack, kind, val)
	if on {
		if _, err = tx.Exec(`INSERT INTO contentlocks (pack, kind, ref, source) VALUES (?, ?, ?, 'gm')`, pack, string(kind), val); err != nil {
			return false, 0, err
		}
		after, err := fullRow(tx, q, pack, string(kind), val)
		if err != nil {
			return false, 0, err
		}
		if audit, err = auditRowChange(tx, who, "insert", "contentlocks", key, nil, after, what+"added"); err != nil {
			return false, 0, err
		}
	} else {
		if _, err = tx.Exec(`DELETE FROM contentlocks WHERE pack = ? AND kind = ? AND ref = ?`, pack, string(kind), val); err != nil {
			return false, 0, err
		}
		if audit, err = auditRowChange(tx, who, "delete", "contentlocks", key, row, nil, what+"removed"); err != nil {
			return false, 0, err
		}
	}
	return true, audit, tx.Commit()
}

// ContentRefName is what a lock names, as a listing says it ("" unknown).
func (db *SQLiteDB) ContentRefName(kind content.Kind, ref int64) string {
	if kind == content.Feature {
		return content.FeatureName(ref)
	}
	q := map[content.Kind]string{
		content.NPC:     `SELECT npc_name FROM npcs WHERE id = ?`,
		content.Quest:   `SELECT name FROM quests WHERE questid = ?`,
		content.Item:    `SELECT itemname FROM itempattern WHERE patternid = ?`,
		content.Spell:   `SELECT spellname FROM spellpattern WHERE spellid = ?`,
		content.Recipe:  `SELECT name FROM craftrecipes WHERE id = ?`,
		content.Trigger: `SELECT name FROM gmtriggers WHERE slot = ?`,
	}[kind]
	if q == "" {
		return ""
	}
	var name sql.NullString
	if err := db.QueryRow(q, ref).Scan(&name); err != nil {
		return ""
	}
	return strings.TrimSpace(name.String)
}

// spellLocked is whether a locked pack keeps the spell from the character: what
// a creation, a level and a template give passes it over.
func spellLocked(serverID uint32, spellID int) bool {
	_, locked := content.LockedFor(serverID, content.Spell, int64(spellID))
	return locked
}
