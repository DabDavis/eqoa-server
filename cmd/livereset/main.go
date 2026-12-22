// livereset starts the Live shard's players fresh on the new server (the
// owner, 2026-12-21: "for live we will have only the char names from the old
// server everything else is like starting fresh", then "level 1 chars with
// same names, only player data resets"). Every character comes back as a new
// level 1 character with the same name, on the same account, of the same
// race, class, sex and look, made by the server's own creation (the store's
// CreateNew, as the game's 0x002B and the account page make one: its home
// city, its starting items, spells and purse); every table of a character's
// play is emptied (tables.go); the world, the accounts and the history are
// left as they are.
//
// It never writes the database it reads: it copies it (VACUUM INTO) to -out,
// resets the copy and checks it (every world table's rows unchanged, the
// characters the same names, each level 1), and leaves the copy for the
// operator to put in place. A copy that fails a check is deleted. It refuses
// a database a running process has open (the old box's live one).
//
//	livereset -db eqoa.db                                         a dry run: what it would do
//	livereset -db eqoa.db -config config.yaml -out new.db -apply -i-mean-it
//
// -drop-looks leaves the skin and tattoo colours (charlook) behind: the body,
// face and hair of the character's own row stay. -close-raids starts the copy
// with every raid stage closed (database/raidstages.go), the last thing done,
// after the world is checked unchanged: a GM opens each with set_raid_stage.
package main

import (
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"flag"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/eqoa/server/internal/config"
	"github.com/eqoa/server/internal/database"
)

func main() {
	dbPath := flag.String("db", "", "the Live database to start fresh from (read only)")
	cfgPath := flag.String("config", "", "the Live shard's config.yaml (its world.start_level / start_all_spells / start_tunar); needed with -apply")
	out := flag.String("out", "", "with -apply: the fresh database to write (must not exist)")
	apply := flag.Bool("apply", false, "write -out (else a dry run)")
	meant := flag.Bool("i-mean-it", false, "with -apply: yes, every Live character starts over")
	dropLooks := flag.Bool("drop-looks", false, "with -apply: leave the skin and tattoo colours behind")
	closeRaids := flag.Bool("close-raids", false, "with -apply: every raid stage closed in the fresh database")
	flag.Parse()
	log.SetFlags(log.LstdFlags | log.LUTC)
	if *dbPath == "" {
		log.Fatal("-db is required")
	}
	abs, err := filepath.Abs(*dbPath)
	if err != nil {
		log.Fatal(err)
	}
	if held := holders(abs); len(held) > 0 {
		log.Fatalf("%s is open in a running process (%s): never reset a database a server holds; copy it first", abs, strings.Join(held, ", "))
	}
	src, err := openReadOnly(abs)
	if err != nil {
		log.Fatal(err)
	}
	plan, err := survey(src)
	src.Close()
	if err != nil {
		log.Fatal(err)
	}
	plan.print(os.Stdout)
	if len(plan.unplaced) > 0 {
		log.Fatalf("%d tables name a character or an account and are in no list (tables.go): place them first", len(plan.unplaced))
	}
	if !*apply {
		fmt.Println("dry run: nothing written (-apply -i-mean-it -config -out to write the fresh copy)")
		return
	}
	if !*meant {
		log.Fatal("-apply needs -i-mean-it")
	}
	if *cfgPath == "" || *out == "" {
		log.Fatal("-apply needs -config and -out")
	}
	cfg, err := config.Load(*cfgPath)
	if err != nil {
		log.Fatal(err)
	}
	rules := database.NewCharacterRules{Level: cfg.World.StartLevel, AllSpells: cfg.World.StartAllSpells, Tunar: cfg.World.StartingTunar()}
	res, err := reset(abs, *out, rules, options{dropLooks: *dropLooks, closeRaids: *closeRaids})
	if err != nil {
		os.Remove(*out)
		log.Fatalf("not written: %v", err)
	}
	fmt.Printf("written %s: %d characters made anew at level %d (%d tunar each), %d tables emptied (%d rows), %d world tables checked unchanged\n",
		*out, res.made, rules.Level, rules.Tunar, res.tablesCleared, res.rowsCleared, res.worldChecked)
	if *dropLooks {
		fmt.Printf("skin and tattoo colours left behind: %d characters'\n", res.looksDropped)
	}
	for _, s := range res.stages {
		fmt.Printf("  raid closed: %-10s %-40s %d creatures, %d quests, %d triggers held\n", s.Name, s.Label, s.Creatures, s.Quests, s.Triggers)
	}
}

// holders names the processes that have path (or its journal) open: a
// running server's database is never reset.
func holders(path string) []string {
	var out []string
	procs, _ := filepath.Glob("/proc/[0-9]*/fd/*")
	seen := map[string]bool{}
	for _, fd := range procs {
		target, err := os.Readlink(fd)
		if err != nil {
			continue
		}
		if target == path || target == path+"-journal" || target == path+"-wal" {
			pid := strings.Split(fd, "/")[2]
			if !seen[pid] {
				seen[pid] = true
				comm, _ := os.ReadFile("/proc/" + pid + "/comm")
				out = append(out, pid+" "+strings.TrimSpace(string(comm)))
			}
		}
	}
	return out
}

func openReadOnly(path string) (*sql.DB, error) {
	if _, err := os.Stat(path); err != nil {
		return nil, err
	}
	return sql.Open("sqlite", "file:"+path+"?mode=ro&_pragma=busy_timeout(5000)")
}

// tableInfo is a table's place and its rows.
type tableInfo struct {
	name  string
	place string
	rows  int64
	spare int64 // of them, the world's own (spared): kept
	cols  []string
}

// plan is what a reset would do.
type plan struct {
	tables     []tableInfo
	unplaced   []tableInfo
	characters int
	accounts   int
	dupNames   []string
}

func survey(db *sql.DB) (*plan, error) {
	names, err := tableNames(db)
	if err != nil {
		return nil, err
	}
	p := &plan{}
	for _, n := range names {
		cols, err := columns(db, n)
		if err != nil {
			return nil, err
		}
		var rows int64
		if err := db.QueryRow(`SELECT COUNT(*) FROM "` + n + `"`).Scan(&rows); err != nil {
			return nil, err
		}
		ti := tableInfo{name: n, place: place(n, cols), rows: rows, cols: cols}
		if spare := spared[n]; spare != "" {
			// a database from before the column has none
			_ = db.QueryRow(`SELECT COUNT(*) FROM "` + n + `" WHERE ` + spare).Scan(&ti.spare)
		}
		p.tables = append(p.tables, ti)
		if ti.place == "" {
			p.unplaced = append(p.unplaced, ti)
		}
	}
	if err := db.QueryRow(`SELECT COUNT(*), COUNT(DISTINCT accountid) FROM characters`).Scan(&p.characters, &p.accounts); err != nil {
		return nil, err
	}
	rows, err := db.Query(`SELECT LOWER(charName) FROM characters GROUP BY LOWER(charName) HAVING COUNT(*) > 1`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var n string
		rows.Scan(&n)
		p.dupNames = append(p.dupNames, n)
	}
	return p, rows.Err()
}

func (p *plan) print(w *os.File) {
	fmt.Fprintf(w, "characters to make anew at level 1: %d (on %d accounts)\n", p.characters, p.accounts)
	if len(p.dupNames) > 0 {
		fmt.Fprintf(w, "names held twice (case aside): %s\n", strings.Join(p.dupNames, ", "))
	} else {
		fmt.Fprintln(w, "names held twice: none")
	}
	var rows int64
	n := 0
	for _, t := range p.tables {
		if t.place == "cleared" || t.place == "rebuilt" {
			kept := ""
			if t.spare > 0 {
				kept = fmt.Sprintf(" (%d the world's own, kept)", t.spare)
			}
			fmt.Fprintf(w, "  %-8s %-28s %d rows%s\n", t.place, t.name, t.rows-t.spare, kept)
			if t.place == "cleared" {
				rows += t.rows - t.spare
				n++
			}
		}
	}
	fmt.Fprintf(w, "tables emptied: %d (%d rows)\n", n, rows)
	for _, t := range p.unplaced {
		fmt.Fprintf(w, "  UNPLACED %-28s %d rows (columns %s)\n", t.name, t.rows, strings.Join(t.cols, ","))
	}
}

func tableNames(db *sql.DB) ([]string, error) {
	rows, err := db.Query(`SELECT name FROM sqlite_master WHERE type = 'table' ORDER BY name`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var n string
		if err := rows.Scan(&n); err != nil {
			return nil, err
		}
		out = append(out, n)
	}
	return out, rows.Err()
}

func columns(db interface {
	Query(string, ...any) (*sql.Rows, error)
}, table string) ([]string, error) {
	rows, err := db.Query(`SELECT name FROM pragma_table_info(?)`, table)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var n string
		if err := rows.Scan(&n); err != nil {
			return nil, err
		}
		out = append(out, n)
	}
	return out, rows.Err()
}

// result is what a reset did.
type result struct {
	made, tablesCleared, worldChecked int
	rowsCleared                       int64
	looksDropped                      int
	stages                            []database.RaidStageState
}

// oldChar is what a character keeps: who it is and how it looks.
type oldChar struct {
	rec   *database.CharacterRecord
	looks []database.CharLook
}

// options are what a reset may do besides.
type options struct {
	dropLooks  bool // no charlook rows
	closeRaids bool // every raid stage closed
}

// reset writes the fresh copy of src to out (see the file's comment).
func reset(src, out string, rules database.NewCharacterRules, opt options) (*result, error) {
	if _, err := os.Stat(out); err == nil {
		return nil, fmt.Errorf("%s exists: name a new file", out)
	}
	ro, err := openReadOnly(src)
	if err != nil {
		return nil, err
	}
	_, err = ro.Exec(`VACUUM INTO ?`, out)
	ro.Close()
	if err != nil {
		return nil, fmt.Errorf("copy: %w", err)
	}
	// accounts are in it: its owner's alone, as any database the server makes
	if err := os.Chmod(out, 0o600); err != nil {
		return nil, err
	}
	// the copy opened as the server opens it (its schema made up to date
	// first, so the world's rows are compared after that, not across it)
	db, err := database.NewSQLite(out)
	if err != nil {
		return nil, err
	}
	defer db.Close()
	store := database.NewSQLiteCharacterStore(db)
	store.SetNewCharacterRules(rules)

	p, err := survey(db.DB)
	if err != nil {
		return nil, err
	}
	if len(p.unplaced) > 0 {
		return nil, fmt.Errorf("%d unplaced tables", len(p.unplaced))
	}
	if len(p.dupNames) > 0 {
		return nil, fmt.Errorf("names held twice: %s", strings.Join(p.dupNames, ", "))
	}
	before, err := worldSums(db.DB, p)
	if err != nil {
		return nil, err
	}
	for name, spare := range spared {
		if before["spared rows of "+name], err = tableSum(db.DB, name, spare); err != nil {
			return nil, err
		}
	}

	all, err := store.GetAll()
	if err != nil {
		return nil, err
	}
	sort.Slice(all, func(i, j int) bool { return all[i].ServerID < all[j].ServerID })
	olds := make([]oldChar, 0, len(all))
	for _, c := range all {
		looks, err := db.CharLooks(c.ServerID)
		if err != nil {
			return nil, err
		}
		olds = append(olds, oldChar{rec: c, looks: looks})
	}

	res := &result{}
	// every table of play emptied, in one transaction
	tx, err := db.Begin()
	if err != nil {
		return nil, err
	}
	for _, t := range p.tables {
		if t.place != "cleared" && t.place != "rebuilt" {
			continue
		}
		q := `DELETE FROM "` + t.name + `"`
		if spare := spared[t.name]; spare != "" {
			q += ` WHERE NOT COALESCE(` + spare + `, 0)`
		}
		r, err := tx.Exec(q)
		if err != nil {
			tx.Rollback()
			return nil, fmt.Errorf("empty %s: %w", t.name, err)
		}
		if t.place == "cleared" {
			n, _ := r.RowsAffected()
			res.rowsCleared += n
			res.tablesCleared++
		}
	}
	if _, err := tx.Exec(`CREATE TABLE IF NOT EXISTS livereset_map (
		old_serverid INTEGER PRIMARY KEY, new_serverid INTEGER NOT NULL UNIQUE,
		charname TEXT NOT NULL, accountid INTEGER NOT NULL, old_level INTEGER NOT NULL, at TEXT NOT NULL DEFAULT (datetime('now')))`); err != nil {
		tx.Rollback()
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}

	// each character made anew, as the game makes one
	for _, o := range olds {
		c := fresh(o.rec)
		if _, err := store.CreateNew(c); err != nil {
			return nil, fmt.Errorf("make %q: %w", o.rec.CharName, err)
		}
		if len(o.looks) > 0 && opt.dropLooks {
			res.looksDropped++
		} else if len(o.looks) > 0 {
			if err := db.SetCharLooks(c.ServerID, o.looks); err != nil {
				return nil, fmt.Errorf("%q's look: %w", o.rec.CharName, err)
			}
		}
		if _, err := db.Exec(`INSERT INTO livereset_map (old_serverid, new_serverid, charname, accountid, old_level) VALUES (?, ?, ?, ?, ?)`,
			o.rec.ServerID, c.ServerID, c.CharName, c.AccountID, o.rec.Level); err != nil {
			return nil, err
		}
		res.made++
	}

	// the checks: every world table as it was, the same names, each new
	after, err := worldSums(db.DB, p)
	if err != nil {
		return nil, err
	}
	for name := range spared {
		if after["spared rows of "+name], err = tableSum(db.DB, name, ""); err != nil {
			return nil, err
		}
	}
	for name, sum := range before {
		if after[name] != sum {
			return nil, fmt.Errorf("world table %s changed", name)
		}
		res.worldChecked++
	}
	if err := checkCharacters(db.DB, olds, rules); err != nil {
		return nil, err
	}
	if opt.closeRaids {
		if err := db.SetRaidStage("all", false, "livereset", time.Now()); err != nil {
			return nil, err
		}
		if res.stages, err = db.RaidStageStates(); err != nil {
			return nil, err
		}
		for _, s := range res.stages {
			if s.Open {
				return nil, fmt.Errorf("raid stage %s is open", s.Name)
			}
		}
	}
	return res, nil
}

// fresh is a character as the game's creation makes it (handlers'
// HandleCreateCharacter's record): its name, account, race, class, sex, body
// and looks; its training points all unspent; the rest CreateNew's.
func fresh(o *database.CharacterRecord) *database.CharacterRecord {
	return &database.CharacterRecord{
		AccountID:    o.AccountID,
		CharName:     o.CharName,
		Race:         o.Race,
		TClass:       o.TClass,
		Sex:          o.Sex,
		HairColor:    o.HairColor,
		HairLength:   o.HairLength,
		HairStyle:    o.HairStyle,
		FaceOption:   o.FaceOption,
		HumType:      o.HumType,
		ModelID:      o.ModelID,
		CurrentHP:    100,
		CurrentPower: 100,
		Breath:       255,
		Speed:        8.0,
		UnusedTP:     20,
		TotalTP:      20,
	}
}

// worldSums is a digest of every row of every table the reset keeps.
func worldSums(db *sql.DB, p *plan) (map[string]string, error) {
	out := map[string]string{}
	for _, t := range p.tables {
		if t.place == "cleared" || t.place == "rebuilt" || t.name == "sqlite_sequence" || t.name == "livereset_map" {
			continue
		}
		sum, err := tableSum(db, t.name, "")
		if err != nil {
			return nil, fmt.Errorf("%s: %w", t.name, err)
		}
		out[t.name] = sum
	}
	return out, nil
}

// tableSum is a digest of a table's rows, or of those where holds.
func tableSum(db *sql.DB, table, where string) (string, error) {
	q := `SELECT * FROM "` + table + `"`
	if where != "" {
		q += ` WHERE ` + where
	}
	rows, err := db.Query(q)
	if err != nil {
		return "", err
	}
	defer rows.Close()
	cols, _ := rows.Columns()
	vals := make([]any, len(cols))
	ptrs := make([]any, len(cols))
	for i := range vals {
		ptrs[i] = &vals[i]
	}
	var lines []string
	for rows.Next() {
		if err := rows.Scan(ptrs...); err != nil {
			return "", err
		}
		var b strings.Builder
		for _, v := range vals {
			switch x := v.(type) {
			case []byte:
				b.WriteString(hex.EncodeToString(x))
			default:
				fmt.Fprintf(&b, "%T:%v", x, x)
			}
			b.WriteByte('\x1f')
		}
		lines = append(lines, b.String())
	}
	if err := rows.Err(); err != nil {
		return "", err
	}
	sort.Strings(lines) // a table's rows as a set
	h := sha256.New()
	for _, l := range lines {
		h.Write([]byte(l))
		h.Write([]byte{'\n'})
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

// checkCharacters: the same names on the same accounts, each at the start
// level, nothing else in characters.
func checkCharacters(db *sql.DB, olds []oldChar, rules database.NewCharacterRules) error {
	level := max(1, min(60, rules.Level))
	want := map[string]int{}
	for _, o := range olds {
		want[strings.ToLower(o.rec.CharName)] = o.rec.AccountID
	}
	rows, err := db.Query(`SELECT charName, accountid, level FROM characters`)
	if err != nil {
		return err
	}
	defer rows.Close()
	n := 0
	for rows.Next() {
		var name string
		var acct, lv int
		if err := rows.Scan(&name, &acct, &lv); err != nil {
			return err
		}
		a, ok := want[strings.ToLower(name)]
		if !ok || a != acct {
			return fmt.Errorf("character %q (account %d) was not one of the old ones", name, acct)
		}
		if lv != level {
			return fmt.Errorf("character %q is level %d, not %d", name, lv, level)
		}
		n++
	}
	if n != len(olds) {
		return fmt.Errorf("%d characters made of %d", n, len(olds))
	}
	return rows.Err()
}
