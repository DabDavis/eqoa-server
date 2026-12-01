package database

import (
	"fmt"
	"strings"
)

// balancelevel and balancecon: the game's balance (entity/balance.go), the
// GMs' to tune in the panel. The reference server's measured formulas stay as they are
// (offence.go, defence.go, stats.go); these scale what goes into a fight
// and what comes out of it.
//
// balancelevel, by an NPC's level (the levels between two rows take the
// straight line between them; below the first and past the last, the end
// row's): hp_pct its hit points (a percent of the server's 60 a level),
// damage_pct its melee hits, con_pct how much of balancecon's effect its
// level takes (0 none: a low level's own hit points and floor already climb
// a third or more in three levels; 100 all of it), and pet_hp_pct and
// pet_damage_pct a summoned pet's of that level (its hit points, and all
// the damage it deals).
//
// balancecon, by an NPC's level minus its foe's (a player's, or a pet's
// own), the con: damage_pct the NPC's melee hits on that foe, taken_pct the
// damage the foe deals the NPC (melee, spells, damage over time, procs,
// shields; a pet's too). Between two rows the line; past the last, the end
// row's. root_resist_pct and root_break_pct are a root's (and the resist a
// snare's) on an NPC of that con on its caster: the chance it does not take
// hold when it lands, and the chance each hit on a rooted NPC frees it (a
// hit by anyone, at the attacker's con); neither is scaled by the level's
// con_pct.
//
// balanceclasslevel, by a player's class and level: melee_taken_pct the
// class's share of balanceclass taken further at the level, a percent (the
// line between a class's rows by level; below its first and past its last,
// the end row's; a class with no rows 100): a class's strength that changes
// with its level (a shadow knight's taps from 20, a melee class's hit points
// at 45-60) is shaped here where the one figure of balanceclass cannot.
// pet_hp_pct is a SUMMONED pet's hit points by its owner's class and level,
// a percent of balancelevel's pet_hp_pct (the same line): each class's pets
// lag their owner their own way (a magician's last is level 47's Ghilan, an
// enchanter's come every eight to ten levels), which balancelevel's one
// column by level cannot follow. dealt_pct is the share of a player's own
// damage (its melee, its spells and their ticks, procs and damage shields)
// that lands on an NPC, by the player's class and level, after the con's
// taken_pct (the same line; 100 all of it): a fight's LENGTH by class where
// melee_taken_pct is its danger, for a class whose fights outlast it (a
// rooting wizard of 8-18 out of power with a roamer's crits still to come).
//
// balanceclass, by a player's class (0 warrior ... 14 alchemist):
// melee_taken_pct the share of an NPC's melee hit the class takes (after
// balancelevel's and balancecon's): what holds the classes' spread at a fight's
// end where their own hit points, AC and archetype leave it too wide. A class
// with no row takes all of it.
//
// balancelevel's regen_pct is what a creature of the level heals out of a
// fight at each heal, a percent of its most: the first 10 s after its fight,
// then one every 6 s until whole (entity/npcregen.go; 15, a GM's, is the
// column's default; 20 the rate with no rows).
//
// balancelevel's art_cooldown_ms is by a PLAYER's level, the one column that
// is: the global cooldown of the combat arts (an ability with no cast time
// cast at a creature), the milliseconds from one's start before another may
// start (entity/balance.go ArtCooldown).
//
// balancelevel's player_melee_pct is the share of a player's own melee (its
// auto-attack's hits) that lands on an NPC of the level (100 all of it; the
// user, 2026-11-04: at levels 1-10 the creatures' hit points lower and
// "players melee damage lower also"), times balanceclasslevel's
// melee_dealt_pct for the player's class and level: spells, procs and damage
// shields not.
//
// balancelevel's pet_special_hits is by a summoned pet's balance level (its
// owner's, as pet_damage_pct): how many of its own melee hits a
// necromancer's spectre's instant lands in one blow (entity/petrotation.go),
// read when it lands; 1.5 is the column's default and the seed's
// (BalancePetSpecialHitsDefault: the user's "harm touch like move, not as
// much damage but sizable", one and a half of its hits, under a shadow
// knight's Harm Touch at 44-60 where the 3 of its first day was over twice
// one), 0 the instant's visual alone.
//
// A table with no rows changes nothing. source: gm, or seed for the rows
// this file gives a table it makes (the tuning of 2026-10-29,
// claude-notes/balance-20261029.md). A column added to a table made before it
// (balanceColumns) takes the seed's value on the rows still the seed's, and a
// seed value changed since (BalanceSeedRevisions) is taken by the rows still
// at the old one.
const balanceSchema = `
	CREATE TABLE IF NOT EXISTS balancelevel (
		level          INTEGER PRIMARY KEY,
		hp_pct         REAL NOT NULL DEFAULT 100,
		damage_pct     REAL NOT NULL DEFAULT 100,
		con_pct        REAL NOT NULL DEFAULT 100,
		pet_hp_pct     REAL NOT NULL DEFAULT 100,
		pet_damage_pct REAL NOT NULL DEFAULT 100,
		art_cooldown_ms REAL NOT NULL DEFAULT 0,
		regen_pct      REAL NOT NULL DEFAULT 15,
		pet_special_hits REAL NOT NULL DEFAULT 1.5,
		player_melee_pct REAL NOT NULL DEFAULT 100,
		note           TEXT NOT NULL DEFAULT '',
		source         TEXT NOT NULL DEFAULT 'gm'
	);
	CREATE TABLE IF NOT EXISTS balancecon (
		diff       INTEGER PRIMARY KEY,
		damage_pct REAL NOT NULL DEFAULT 100,
		taken_pct  REAL NOT NULL DEFAULT 100,
		root_resist_pct REAL NOT NULL DEFAULT 0,
		root_break_pct  REAL NOT NULL DEFAULT 0,
		note       TEXT NOT NULL DEFAULT '',
		source     TEXT NOT NULL DEFAULT 'gm'
	);
	CREATE TABLE IF NOT EXISTS balanceclass (
		class           INTEGER PRIMARY KEY,
		melee_taken_pct REAL NOT NULL DEFAULT 100,
		note            TEXT NOT NULL DEFAULT '',
		source          TEXT NOT NULL DEFAULT 'gm'
	);
	CREATE TABLE IF NOT EXISTS balanceclasslevel (
		class           INTEGER NOT NULL,
		level           INTEGER NOT NULL,
		melee_taken_pct REAL NOT NULL DEFAULT 100,
		pet_hp_pct      REAL NOT NULL DEFAULT 100,
		dealt_pct       REAL NOT NULL DEFAULT 100,
		melee_dealt_pct REAL NOT NULL DEFAULT 100,
		note            TEXT NOT NULL DEFAULT '',
		source          TEXT NOT NULL DEFAULT 'gm',
		PRIMARY KEY (class, level)
	);`

// BalanceLevel is one row of balancelevel.
type BalanceLevel struct {
	ConPct                 float64
	Level                  int
	HPPct, DamagePct       float64
	PetHPPct, PetDamagePct float64
	// ArtCooldownMS is by a player's level (the file's doc)
	ArtCooldownMS float64
	// RegenPct is what a creature of the level heals at each heal out of a
	// fight (entity/npcregen.go), a percent of its maximum
	RegenPct float64
	// PetSpecialHits is how many of a spectre's own melee hits its instant
	// lands, by the pet's balance level (the file's doc)
	PetSpecialHits float64
	// PlayerMeleePct is the share of a player's own melee that lands on an
	// NPC of the level (the file's doc); 0 in a row made in code is all of
	// it, as 100
	PlayerMeleePct float64
	Note           string
}

// PlayerMelee is the row's player_melee_pct, 100 when it was made in code
// without one.
func (r BalanceLevel) PlayerMelee() float64 {
	if r.PlayerMeleePct <= 0 {
		return 100
	}
	return r.PlayerMeleePct
}

// BalanceClass is one row of balanceclass.
type BalanceClass struct {
	Class         int
	MeleeTakenPct float64
	Note          string
}

// BalanceClassLevel is one row of balanceclasslevel.
type BalanceClassLevel struct {
	Class, Level  int
	MeleeTakenPct float64
	// PetHPPct is a summoned pet's hit points by its owner's class and
	// level, a percent of balancelevel's (the file's doc)
	PetHPPct float64
	// DealtPct is the share of the player's own damage that lands on an NPC
	// (the file's doc); 0 in a row made in code is all of it, as 100
	DealtPct float64
	// MeleeDealtPct is the share of the player's own melee (its auto-attack's
	// hits) that lands, times DealtPct's; 0 in a row made in code is all of
	// it, as 100 (the user, 2026-11-04: at levels 1-10 "players melee damage
	// lower", "healers/casters do more melee damage")
	MeleeDealtPct float64
	Note          string
}

// Dealt is the row's dealt_pct, 100 when it was made in code without one.
func (r BalanceClassLevel) Dealt() float64 {
	if r.DealtPct <= 0 {
		return 100
	}
	return r.DealtPct
}

// MeleeDealt is the row's melee_dealt_pct, 100 when it was made in code
// without one.
func (r BalanceClassLevel) MeleeDealt() float64 {
	if r.MeleeDealtPct <= 0 {
		return 100
	}
	return r.MeleeDealtPct
}

// balanceColumn is a column added to a balance table after the table was
// first made: its declaration, and the seed rows' value of it by key.
type balanceColumn struct {
	table, col, decl, key string
	seed                  func() map[int]float64
}

// balanceColumns are the columns added since 2026-10-29's first tables.
var balanceColumns = []balanceColumn{
	{"balancelevel", "regen_pct", "REAL NOT NULL DEFAULT 15", "level", func() map[int]float64 {
		m := map[int]float64{}
		for _, r := range BalanceSeedLevels {
			m[r.Level] = r.RegenPct
		}
		return m
	}},
	{"balancecon", "root_resist_pct", "REAL NOT NULL DEFAULT 0", "diff", func() map[int]float64 {
		m := map[int]float64{}
		for _, r := range BalanceSeedCons {
			m[r.Diff] = r.RootResistPct
		}
		return m
	}},
	{"balancecon", "root_break_pct", "REAL NOT NULL DEFAULT 0", "diff", func() map[int]float64 {
		m := map[int]float64{}
		for _, r := range BalanceSeedCons {
			m[r.Diff] = r.RootBreakPct
		}
		return m
	}},
	{"balancelevel", "art_cooldown_ms", "REAL NOT NULL DEFAULT 0", "level", func() map[int]float64 {
		m := map[int]float64{}
		for _, r := range BalanceSeedLevels {
			m[r.Level] = r.ArtCooldownMS
		}
		return m
	}},
	// a balanceclasslevel made before its pet column (no seed rows of it
	// anywhere live: the table and the column are of 2026-10-30)
	{"balanceclasslevel", "pet_hp_pct", "REAL NOT NULL DEFAULT 100", "class", func() map[int]float64 { return nil }},
	// and before its dealt column (the production server's of 2026-10-30 00:27, which
	// tools/retune_balance.py writes it in): every row all of its damage
	{"balanceclasslevel", "dealt_pct", "REAL NOT NULL DEFAULT 100", "class", func() map[int]float64 { return nil }},
	// and before its melee column (2026-11-04): every row all of its melee,
	// as before; the fit of levels 1-10 writes its rows
	{"balanceclasslevel", "melee_dealt_pct", "REAL NOT NULL DEFAULT 100", "class", func() map[int]float64 { return nil }},
	// the spectre's instant (2026-10-30): every row the column's default,
	// which is the seed's (BalancePetSpecialHitsDefault)
	{"balancelevel", "pet_special_hits", "REAL NOT NULL DEFAULT 1.5", "level", func() map[int]float64 { return nil }},
	// and before the players' melee on a level (2026-11-04): every row all of
	// it, as before, whatever the seed says (the seed's hit points at 1-10
	// came down with its cut, and an older table's did not:
	// tools/refit_low_levels.py writes both)
	{"balancelevel", "player_melee_pct", "REAL NOT NULL DEFAULT 100", "level", func() map[int]float64 { return nil }},
}

// BalancePetSpecialHitsDefault is pet_special_hits' default and every seed
// row's: a spectre's instant is three of its melee hits in one blow.
const BalancePetSpecialHitsDefault = 1.5

// The seed rows take pet_special_hits' default where they name none, so that
// balanceseed.go's rows stay as the tuning wrote them.
func init() {
	for i := range BalanceSeedLevels {
		if BalanceSeedLevels[i].PetSpecialHits == 0 {
			BalanceSeedLevels[i].PetSpecialHits = BalancePetSpecialHitsDefault
		}
	}
}

// BalanceSeedRevision is a seed column's values changed (balanceseed.go):
// by key, the value a row of source seed had and the one it takes.
type BalanceSeedRevision struct {
	Table, Col, Key string
	Old, New        map[int]float64
}

// reviseBalanceSeeds takes the rows still the seed's and still at a
// revision's old value to its new one (BalanceSeedRevisions).
func (db *SQLiteDB) reviseBalanceSeeds() error {
	for _, r := range BalanceSeedRevisions {
		for k, old := range r.Old {
			nv, ok := r.New[k]
			if !ok {
				continue
			}
			if _, err := db.Exec(`UPDATE `+r.Table+` SET `+r.Col+` = ? WHERE `+r.Key+` = ? AND source = 'seed' AND `+r.Col+` = ?`,
				nv, k, old); err != nil {
				return fmt.Errorf("%s.%s: %w", r.Table, r.Col, err)
			}
		}
	}
	return nil
}

// ensureBalanceColumns adds the columns a table made before them lacks, each
// with the seed's value on the rows still the seed's (source seed).
func (db *SQLiteDB) ensureBalanceColumns() error {
	for _, c := range balanceColumns {
		has, err := hasColumn(db.DB, c.table, c.col)
		if err != nil {
			return fmt.Errorf("%s.%s: %w", c.table, c.col, err)
		}
		if has {
			continue
		}
		if _, err := db.Exec(`ALTER TABLE ` + c.table + ` ADD COLUMN ` + c.col + ` ` + c.decl); err != nil {
			return fmt.Errorf("%s.%s: %w", c.table, c.col, err)
		}
		for k, v := range c.seed() {
			if _, err := db.Exec(`UPDATE `+c.table+` SET `+c.col+` = ? WHERE `+c.key+` = ? AND source = 'seed'`, v, k); err != nil {
				return fmt.Errorf("%s.%s: %w", c.table, c.col, err)
			}
		}
	}
	return nil
}

// BalanceCon is one row of balancecon.
type BalanceCon struct {
	Diff                int
	DamagePct, TakenPct float64
	// RootResistPct and RootBreakPct: a root's on an NPC of this con (the
	// file's doc)
	RootResistPct, RootBreakPct float64
	Note                        string
}

// ensureBalance makes tables balancelevel and balancecon (initSchema), each
// with its seed rows when it is made: a database that has the tables keeps
// what is in them, rows a GM took out included.
func (db *SQLiteDB) ensureBalance() error {
	fresh := map[string]bool{}
	for _, t := range []string{"balancelevel", "balancecon", "balanceclass", "balanceclasslevel"} {
		var n int
		if err := db.QueryRow(`SELECT count(*) FROM sqlite_master WHERE type = 'table' AND name = ?`, t).Scan(&n); err != nil {
			return fmt.Errorf("%s: %w", t, err)
		}
		fresh[t] = n == 0
	}
	if _, err := db.Exec(balanceSchema); err != nil {
		return fmt.Errorf("balance: %w", err)
	}
	if err := db.ensureBalanceColumns(); err != nil {
		return err
	}
	if err := db.reviseBalanceSeeds(); err != nil {
		return err
	}
	if fresh["balancelevel"] {
		for _, r := range BalanceSeedLevels {
			if _, err := db.Exec(`INSERT OR IGNORE INTO balancelevel (level, hp_pct, damage_pct, con_pct, pet_hp_pct, pet_damage_pct,
				art_cooldown_ms, regen_pct, pet_special_hits, player_melee_pct, note, source) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, 'seed')`,
				r.Level, r.HPPct, r.DamagePct, r.ConPct, r.PetHPPct, r.PetDamagePct, r.ArtCooldownMS, r.RegenPct, r.PetSpecialHits,
				r.PlayerMelee(), r.Note); err != nil {
				return fmt.Errorf("balancelevel: %w", err)
			}
		}
	}
	if fresh["balancecon"] {
		for _, r := range BalanceSeedCons {
			if _, err := db.Exec(`INSERT OR IGNORE INTO balancecon (diff, damage_pct, taken_pct, root_resist_pct, root_break_pct,
				note, source) VALUES (?, ?, ?, ?, ?, ?, 'seed')`, r.Diff, r.DamagePct, r.TakenPct, r.RootResistPct,
				r.RootBreakPct, r.Note); err != nil {
				return fmt.Errorf("balancecon: %w", err)
			}
		}
	}
	// balanceclasslevel's seed rows go with the con and level seeds of the
	// same tuning (2026-10-30): a database whose balance tables were made
	// before gets the table empty, as tools/tune_balance.py fills it with
	// the rest of that tuning (and tools/retune_balance.py moves it to the
	// re-fit the seeds hold); seeded on its own, its shares would multiply
	// balanceclass's older ones (a rogue's 65% times its 40-70%) under the
	// older con rows
	if fresh["balanceclasslevel"] && fresh["balancelevel"] {
		for _, r := range BalanceSeedClassLevels {
			if _, err := db.Exec(`INSERT OR IGNORE INTO balanceclasslevel (class, level, melee_taken_pct, pet_hp_pct, dealt_pct,
				melee_dealt_pct, note, source) VALUES (?, ?, ?, ?, ?, ?, ?, 'seed')`, r.Class, r.Level, r.MeleeTakenPct, r.PetHPPct,
				r.Dealt(), r.MeleeDealt(), r.Note); err != nil {
				return fmt.Errorf("balanceclasslevel: %w", err)
			}
		}
	}
	if fresh["balanceclass"] {
		for _, r := range BalanceSeedClasses {
			if _, err := db.Exec(`INSERT OR IGNORE INTO balanceclass (class, melee_taken_pct, note, source)
				VALUES (?, ?, ?, 'seed')`, r.Class, r.MeleeTakenPct, r.Note); err != nil {
				return fmt.Errorf("balanceclass: %w", err)
			}
		}
	}
	return nil
}

// BalanceClassLevels is every row of balanceclasslevel, by class and level.
func (db *SQLiteDB) BalanceClassLevels() ([]BalanceClassLevel, error) {
	rows, err := db.Query(`SELECT class, level, melee_taken_pct, pet_hp_pct, dealt_pct, melee_dealt_pct, note FROM balanceclasslevel
		ORDER BY class, level`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []BalanceClassLevel
	for rows.Next() {
		var r BalanceClassLevel
		if err := rows.Scan(&r.Class, &r.Level, &r.MeleeTakenPct, &r.PetHPPct, &r.DealtPct, &r.MeleeDealtPct, &r.Note); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// BalanceClasses is every row of balanceclass, by class.
func (db *SQLiteDB) BalanceClasses() ([]BalanceClass, error) {
	rows, err := db.Query(`SELECT class, melee_taken_pct, note FROM balanceclass ORDER BY class`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []BalanceClass
	for rows.Next() {
		var r BalanceClass
		if err := rows.Scan(&r.Class, &r.MeleeTakenPct, &r.Note); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// BalanceLevels is every row of balancelevel, by level.
func (db *SQLiteDB) BalanceLevels() ([]BalanceLevel, error) {
	rows, err := db.Query(`SELECT level, hp_pct, damage_pct, con_pct, pet_hp_pct, pet_damage_pct, art_cooldown_ms, regen_pct,
		pet_special_hits, player_melee_pct, note FROM balancelevel ORDER BY level`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []BalanceLevel
	for rows.Next() {
		var r BalanceLevel
		if err := rows.Scan(&r.Level, &r.HPPct, &r.DamagePct, &r.ConPct, &r.PetHPPct, &r.PetDamagePct, &r.ArtCooldownMS,
			&r.RegenPct, &r.PetSpecialHits, &r.PlayerMeleePct, &r.Note); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// BalanceCons is every row of balancecon, by diff.
func (db *SQLiteDB) BalanceCons() ([]BalanceCon, error) {
	rows, err := db.Query(`SELECT diff, damage_pct, taken_pct, root_resist_pct, root_break_pct, note FROM balancecon ORDER BY diff`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []BalanceCon
	for rows.Next() {
		var r BalanceCon
		if err := rows.Scan(&r.Diff, &r.DamagePct, &r.TakenPct, &r.RootResistPct, &r.RootBreakPct, &r.Note); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// BalanceProblems is what is wrong with a row of a balance table, "" for
// nothing: a percent below 1 or past 10000 (con_pct is checked as
// BalanceConPctProblem), a level below 1 or past 100, a diff past 20 either
// way, a class not 0-14.
func BalanceProblems(table string, level int, pcts ...float64) string {
	var bad []string
	switch table {
	case "balancelevel":
		if level < 1 || level > 100 {
			bad = append(bad, fmt.Sprintf("level %d is not 1-100", level))
		}
	case "balancecon":
		if level < -20 || level > 20 {
			bad = append(bad, fmt.Sprintf("diff %d is not -20 to 20", level))
		}
	case "balanceclass", "balanceclasslevel":
		if !ClassKnown(level) {
			bad = append(bad, fmt.Sprintf("class %d is not 0-14 (or a class of classdefs)", level))
		}
	}
	for _, p := range pcts {
		if p < 1 || p > 10000 || p != p {
			bad = append(bad, fmt.Sprintf("a percent of %g is not 1-10000", p))
		}
	}
	return strings.Join(bad, "; ")
}

// BalanceMSProblem is what is wrong with a time in milliseconds, "" for
// nothing: 0 (none) to a minute.
func BalanceMSProblem(col string, ms float64) string {
	if ms < 0 || ms > 60000 || ms != ms {
		return fmt.Sprintf("%s %g is not 0-60000", col, ms)
	}
	return ""
}

// BalanceChanceProblem is what is wrong with a chance in percent, "" for
// nothing: 0 to 100.
func BalanceChanceProblem(col string, p float64) string {
	if p < 0 || p > 100 || p != p {
		return fmt.Sprintf("%s %g is not 0-100", col, p)
	}
	return ""
}

// BalancePetSpecialHitsProblem is what is wrong with a pet_special_hits, ""
// for nothing: 0 (the visual alone) to 20 of a spectre's hits.
func BalancePetSpecialHitsProblem(v float64) string {
	if v < 0 || v > 20 || v != v {
		return fmt.Sprintf("pet_special_hits %g is not 0-20", v)
	}
	return ""
}

// BalanceConPctProblem is what is wrong with a con_pct, "" for nothing: it is
// 0 to 100.
func BalanceConPctProblem(p float64) string {
	if p < 0 || p > 100 || p != p {
		return fmt.Sprintf("con_pct %g is not 0-100", p)
	}
	return ""
}
