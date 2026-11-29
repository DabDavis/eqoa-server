package database

import "fmt"

// classdefs: a class this server has and the game does not, one row a class (the
// owner, 2026-11-28: "make this totem a new class called totemcaller for every
// heirloom race"; entity/class.go reads it, claude-notes/totemcaller-class-plan-20261128.md
// is the plan). It is racedefs' trick for a class: id is the class as
// characters.tclass holds it, past CLIENT's fifteen (15 to 30); wire_class the
// class of CLIENT's its characters pass as on every wire site (what they may wear,
// the PS2's word and icon); like_class the class whose formulas it borrows (HP,
// power's stats when its bonus has no +15, archetype, swing, balance rows); the
// seven bonuses go on 60 and the race's as a class's do (entity.LookupBaseStats);
// stat_mask the create page's highlighted stats (bit N stat N, STR first; 0: the
// bonus's +15 and +10); hp_factor its HP a level before stamina (0: like_class's);
// races the races creation offers it to, bit N race N (0: none: a row with no
// races is a class only a GM's hand makes). No row means what it always meant.
const classDefsSchema = `
	CREATE TABLE IF NOT EXISTS classdefs (
		id          INTEGER PRIMARY KEY,
		name        TEXT NOT NULL,
		short_name  TEXT NOT NULL DEFAULT '',
		wire_class  INTEGER NOT NULL,
		like_class  INTEGER NOT NULL,
		bonus_str   INTEGER NOT NULL DEFAULT 0,
		bonus_sta   INTEGER NOT NULL DEFAULT 0,
		bonus_agi   INTEGER NOT NULL DEFAULT 0,
		bonus_dex   INTEGER NOT NULL DEFAULT 0,
		bonus_wis   INTEGER NOT NULL DEFAULT 0,
		bonus_int   INTEGER NOT NULL DEFAULT 0,
		bonus_cha   INTEGER NOT NULL DEFAULT 0,
		stat_mask   INTEGER NOT NULL DEFAULT 0,
		hp_factor   INTEGER NOT NULL DEFAULT 0,
		races       INTEGER NOT NULL DEFAULT 0,
		description TEXT NOT NULL DEFAULT '',
		note        TEXT NOT NULL DEFAULT '',
		source      TEXT NOT NULL DEFAULT 'gm'
	);`

// ensureClassDefs makes table classdefs (initSchema): empty, so a database with
// no row is the game's fifteen classes, byte for byte.
func (db *SQLiteDB) ensureClassDefs() error {
	if _, err := db.Exec(classDefsSchema); err != nil {
		return fmt.Errorf("classdefs: %w", err)
	}
	return nil
}

// ClassDefRow is one row of classdefs.
type ClassDefRow struct {
	ID                   int
	Name, ShortName      string
	WireClass, LikeClass int
	Bonus                [7]int // STR STA AGI DEX WIS INT CHA
	StatMask             int
	HPFactor             int
	Races                int64
	Desc, Note, Source   string
}

// ClassDefRows is every row of classdefs, by id.
func (db *SQLiteDB) ClassDefRows() ([]ClassDefRow, error) {
	rows, err := db.Query(`SELECT id, name, short_name, wire_class, like_class, bonus_str, bonus_sta, bonus_agi,
		bonus_dex, bonus_wis, bonus_int, bonus_cha, stat_mask, hp_factor, races, description, note, source
		FROM classdefs ORDER BY id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []ClassDefRow
	for rows.Next() {
		var r ClassDefRow
		b := &r.Bonus
		if err := rows.Scan(&r.ID, &r.Name, &r.ShortName, &r.WireClass, &r.LikeClass, &b[0], &b[1], &b[2], &b[3],
			&b[4], &b[5], &b[6], &r.StatMask, &r.HPFactor, &r.Races, &r.Desc, &r.Note, &r.Source); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// ClassCharacter is a character of a class classdefs names: what the client's
// class labels read.
type ClassCharacter struct {
	Name  string
	Class int
	// GM, Sub, OG, HC: its name's tags, as RaceCharacter's (entity.ShownNamesOf)
	GM, Sub, OG, HC bool
}

// CharactersOfClasses is every character of those classes, offline ones too, by
// class and then name.
func (db *SQLiteDB) CharactersOfClasses(classes []int) ([]ClassCharacter, error) {
	if len(classes) == 0 {
		return nil, nil
	}
	in := make([]byte, 0, 2*len(classes))
	args := make([]any, len(classes))
	for i, c := range classes {
		if i > 0 {
			in = append(in, ',')
		}
		in = append(in, '?')
		args[i] = c
	}
	rows, err := db.Query(`SELECT c.charName, c.tclass, COALESCE(a.acctlevel, 0) >= 1, COALESCE(c.og, 0) != 0, COALESCE(c.hardcore, 0) != 0 FROM characters c
		LEFT JOIN accountinfo a ON a.accountid = c.accountid WHERE c.tclass IN (`+string(in)+`) ORDER BY c.tclass, c.charName`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []ClassCharacter
	for rows.Next() {
		var c ClassCharacter
		if err := rows.Scan(&c.Name, &c.Class, &c.GM, &c.OG, &c.HC); err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	rows.Close()
	subs := db.subGMCharacters()
	for i := range out {
		out[i].Sub = subs[out[i].Name]
	}
	return out, nil
}
