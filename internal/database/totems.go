package database

import "fmt"

// totems: the Totemcaller's totems, one row a totem spell (the owner,
// 2026-11-28; entity/totem.go, claude-notes/totemcaller-class-plan-20261128.md
// §7). spellid is the spell in the caster's book that plants it (a spellpattern
// row whose landing, with this row, is the planting); name, model (a CHAR.ESF
// DictID, signed as npcs.modelid) and size its body; hp what it starts at and
// drain what it loses each regen tick (6 s: 5000 and 100 are five minutes),
// its hit points on the pet bar its owner's timer; pulse_spell the spellpattern
// row it casts as its owner's proxy every pulse_every_ms, on its owner's group
// (and raid: targets 1), on every friendly player (2) or on creatures (3) within
// radius of it; aura an npctint row's name for vanilla's look (none on a PS2).
// No row: no totem, the spell lands as any other.
const totemsSchema = `
	CREATE TABLE IF NOT EXISTS totems (
		spellid        INTEGER PRIMARY KEY,
		name           TEXT NOT NULL,
		model          INTEGER NOT NULL,
		size           REAL NOT NULL DEFAULT 1,
		hp             INTEGER NOT NULL DEFAULT 5000,
		drain          INTEGER NOT NULL DEFAULT 100,
		pulse_spell    INTEGER NOT NULL DEFAULT 0,
		pulse_every_ms INTEGER NOT NULL DEFAULT 6000,
		radius         REAL NOT NULL DEFAULT 20,
		targets        INTEGER NOT NULL DEFAULT 0,
		aura           TEXT NOT NULL DEFAULT '',
		note           TEXT NOT NULL DEFAULT '',
		source         TEXT NOT NULL DEFAULT 'gm'
	);`

// The totems' targets.
const (
	TotemGroup     = 0 // its owner's group, its owner too
	TotemRaid      = 1 // its owner's raid, else group
	TotemFriendly  = 2 // every player not a foe of its owner
	TotemCreatures = 3 // creatures (and its owner's PvP foes)
)

// ensureTotems makes table totems (initSchema), empty.
func (db *SQLiteDB) ensureTotems() error {
	if _, err := db.Exec(totemsSchema); err != nil {
		return fmt.Errorf("totems: %w", err)
	}
	return nil
}

// TotemRow is one row of totems.
type TotemRow struct {
	SpellID    int
	Name       string
	Model      int64
	Size       float64
	HP, Drain  int
	PulseSpell int
	PulseEvery int // ms
	Radius     float64
	Targets    int
	Aura       string
	Note       string
	Source     string
}

// TotemRows is every row of totems, by spell.
func (db *SQLiteDB) TotemRows() ([]TotemRow, error) {
	rows, err := db.Query(`SELECT spellid, name, model, size, hp, drain, pulse_spell, pulse_every_ms, radius, targets,
		aura, note, source FROM totems ORDER BY spellid`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []TotemRow
	for rows.Next() {
		var r TotemRow
		if err := rows.Scan(&r.SpellID, &r.Name, &r.Model, &r.Size, &r.HP, &r.Drain, &r.PulseSpell, &r.PulseEvery,
			&r.Radius, &r.Targets, &r.Aura, &r.Note, &r.Source); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// CheckTotemRow is why a row cannot be a totem, "" when it can.
func CheckTotemRow(r TotemRow) string {
	switch {
	case r.SpellID <= 0:
		return "spellid is the spell that plants it"
	case r.Name == "" || len(r.Name) > 23:
		return "a totem's name is 1 to 23 bytes (the channel's)"
	case r.Model == 0:
		return "a totem needs a body (model)"
	case r.Size <= 0 || r.Size > 10:
		return "size is above 0, at most 10"
	case r.HP < 1 || r.HP > 1000000:
		return "hp is 1 to 1000000"
	case r.Drain < 1 || r.Drain > r.HP:
		return "drain is 1 to its hp (a totem with none would stand for ever)"
	case r.PulseSpell < 0 || r.PulseSpell == r.SpellID:
		return "pulse_spell is another spell's id, or 0 for none"
	case r.PulseSpell > 0 && (r.PulseEvery < 1000 || r.PulseEvery > 600000):
		return "pulse_every_ms is 1000 to 600000"
	case r.Radius < 0 || r.Radius > 100:
		return "radius is 0 to 100"
	case r.Targets < TotemGroup || r.Targets > TotemCreatures:
		return "targets is 0 group, 1 raid, 2 friendly players, 3 creatures"
	}
	return ""
}
