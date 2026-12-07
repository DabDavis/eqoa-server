package database

// SpellRank is what the one-proc rule (entity/procpick.go) ranks a proc buff by: whether a
// classspells row makes its spell a master class's ability (an MCA: source "mca" or
// "master <name>") or a level-60 epic's (GotBy), and its spellpattern level.
type SpellRank struct {
	Master, Epic bool
	Level        int
}

// SpellRanks is every spell's SpellRank, by spell id: its level from spellpattern, its
// master class or epic from any of its classspells rows.
func (db *SQLiteDB) SpellRanks() (map[int]SpellRank, error) {
	out := map[int]SpellRank{}
	if err := db.spellRankLevels(out); err != nil {
		return nil, err
	}
	// the levels' rows are closed: one connection (a second query while rows are held waits forever)
	rows, err := db.Query(`SELECT spellid, COALESCE(source, '') FROM classspells`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var id int
		var source string
		if err := rows.Scan(&id, &source); err != nil {
			return nil, err
		}
		r := out[id]
		switch GotBy(source) {
		case "master class":
			r.Master = true
		case "epic":
			r.Epic = true
		default:
			continue
		}
		out[id] = r
	}
	return out, rows.Err()
}

// spellRankLevels puts each spellpattern row's level in out.
func (db *SQLiteDB) spellRankLevels(out map[int]SpellRank) error {
	rows, err := db.Query(`SELECT spellid, COALESCE(abilitylvl, 0) FROM spellpattern`)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var id, level int
		if err := rows.Scan(&id, &level); err != nil {
			return err
		}
		r := out[id]
		r.Level = level
		out[id] = r
	}
	return rows.Err()
}
