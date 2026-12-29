package database

import (
	"fmt"
	"math"
	"slices"
	"strconv"
	"strings"
)

// dicetables.go — the games of dice NPCs run (handlers/dice.go; the owner,
// 2026-12-29: "a small casino npc with a table that lets you roll and you have
// to guess what it will be and the less the odds the better ... the payout").
//
// dicetables is a game by the name of the NPC who runs it, a GM's to change
// (the panel's Dice tables): whether it is open, the stakes offered, the
// guesses and what each pays, the most one throw may pay, and its pot: what of
// each stake goes into it, what it starts from, how much of it one stake can
// win.
//
// dicepots is what each game's pot holds, and who won one last: the server's
// own, written as it grows. A GM's change of a pot is taken up.
//
// A guess that would pay as much as it costs, or more, over many throws is
// refused (ParseDiceBets): a slip of a figure would make the table a well of
// tunar.
const diceTablesSchema = `
	CREATE TABLE IF NOT EXISTS dicetables (
		npc       TEXT PRIMARY KEY COLLATE NOCASE,
		open      INTEGER NOT NULL DEFAULT 1,
		stakes    TEXT NOT NULL DEFAULT '',
		bets      TEXT NOT NULL DEFAULT '',
		most_win  INTEGER NOT NULL DEFAULT 120000,
		pot_pct   REAL NOT NULL DEFAULT 2,
		pot_seed  INTEGER NOT NULL DEFAULT 1000,
		pot_times INTEGER NOT NULL DEFAULT 200,
		note      TEXT NOT NULL DEFAULT '',
		source    TEXT NOT NULL DEFAULT 'gm'
	);
	CREATE TABLE IF NOT EXISTS dicepots (
		npc    TEXT PRIMARY KEY COLLATE NOCASE,
		pot    REAL NOT NULL DEFAULT 0,
		winner TEXT NOT NULL DEFAULT '',
		won    INTEGER NOT NULL DEFAULT 0,
		won_at TEXT NOT NULL DEFAULT ''
	);`

const (
	// DiceSides is what a throw runs to, from 1.
	DiceSides = 100
	// DiceStakes and DiceBets are a game's own where its row leaves them blank.
	DiceStakes = "10 50 250 1000 5000"
	DiceBets   = "<48:2 >53:2 <33:3 <20:5 <10:10 >95:19 <5:23 =77:90"
	// The most stakes and guesses a game holds: what two pages of a PS2's box show.
	diceMostStakes = 9
	diceMostBets   = 9
)

// DiceBet is a guess at a throw: Op '<' (below N), '>' (above N) or '=' (N
// itself), and what a right one pays, times the stake.
type DiceBet struct {
	Op   byte
	N    int
	Pays int
}

// Wins is whether the guess is right for a throw.
func (b DiceBet) Wins(throw int) bool {
	switch b.Op {
	case '<':
		return throw < b.N
	case '>':
		return throw > b.N
	}
	return throw == b.N
}

// Of is how many of the DiceSides throws win it.
func (b DiceBet) Of() int {
	n := 0
	for t := 1; t <= DiceSides; t++ {
		if b.Wins(t) {
			n++
		}
	}
	return n
}

// String is the guess in words: "below 33", "above 95", "exactly 77".
func (b DiceBet) String() string {
	switch b.Op {
	case '<':
		return "below " + strconv.Itoa(b.N)
	case '>':
		return "above " + strconv.Itoa(b.N)
	}
	return "exactly " + strconv.Itoa(b.N)
}

// ParseDiceBets reads "<33:3 >95:19 =77:90": below 33 pays three times the
// stake, and so on.
func ParseDiceBets(s string) ([]DiceBet, error) {
	var out []DiceBet
	for _, f := range strings.FieldsFunc(s, func(r rune) bool { return r == ' ' || r == ',' || r == ';' || r == '\n' || r == '\t' }) {
		op := f[0]
		n, pays, ok := strings.Cut(f[1:], ":")
		b := DiceBet{Op: op}
		var err1, err2 error
		b.N, err1 = strconv.Atoi(n)
		b.Pays, err2 = strconv.Atoi(pays)
		if !ok || !strings.ContainsRune("<>=", rune(op)) || err1 != nil || err2 != nil {
			return nil, fmt.Errorf("guess %q: write <33:3, >95:19 or =77:90 (below, above or exactly a number, and what it pays times the stake)", f)
		}
		of := b.Of()
		switch {
		case of < 1 || of >= DiceSides:
			return nil, fmt.Errorf("guess %q: it is right for %d of %d throws", f, of, DiceSides)
		case b.Pays < 1 || of*b.Pays >= DiceSides:
			return nil, fmt.Errorf("guess %q: right for %d of %d throws at %d times the stake, the house keeps nothing", f, of, DiceSides, b.Pays)
		}
		out = append(out, b)
	}
	if len(out) == 0 || len(out) > diceMostBets {
		return nil, fmt.Errorf("%d guesses: 1 to %d", len(out), diceMostBets)
	}
	return out, nil
}

// ParseDiceStakes reads "10 50 250": the stakes offered, the smallest first.
func ParseDiceStakes(s string) ([]int, error) {
	var out []int
	for _, f := range strings.FieldsFunc(s, func(r rune) bool { return r == ' ' || r == ',' || r == ';' || r == '\n' || r == '\t' }) {
		n, err := strconv.Atoi(f)
		if err != nil || n <= 0 {
			return nil, fmt.Errorf("stake %q: a whole number of tunar", f)
		}
		out = append(out, n)
	}
	if len(out) == 0 || len(out) > diceMostStakes {
		return nil, fmt.Errorf("%d stakes: 1 to %d", len(out), diceMostStakes)
	}
	slices.Sort(out)
	return slices.Compact(out), nil
}

// DiceTable is one game.
type DiceTable struct {
	NPC    string
	Open   bool
	Stakes []int
	Bets   []DiceBet
	// MostWin is the most a guess pays: one that would pay more at a stake is
	// not offered at it. 0: no limit.
	MostWin int
	// PotPct is what of each stake goes into the pot, in percent; PotSeed what
	// a pot starts from; PotTimes the most of it one stake wins, times the stake.
	PotPct   float64
	PotSeed  int
	PotTimes int
}

// DicePot is what a game's pot holds, in tunar, and who won the last one.
type DicePot struct {
	Pot    float64
	Winner string
	Won    int
	WonAt  string
}

// ensureDiceTables makes tables dicetables and dicepots (initSchema).
func (db *SQLiteDB) ensureDiceTables() error {
	if _, err := db.Exec(diceTablesSchema); err != nil {
		return fmt.Errorf("dicetables: %w", err)
	}
	return nil
}

// DiceTables is every game, and what is wrong with the rows left out.
func (db *SQLiteDB) DiceTables() (games []DiceTable, wrong []string, err error) {
	if !tableExists(db, "dicetables") {
		return nil, nil, nil
	}
	rows, err := db.Query(`SELECT npc, open, stakes, bets, most_win, pot_pct, pot_seed, pot_times FROM dicetables ORDER BY npc`)
	if err != nil {
		return nil, nil, fmt.Errorf("dicetables: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var t DiceTable
		var stakes, bets string
		if err := rows.Scan(&t.NPC, &t.Open, &stakes, &bets, &t.MostWin, &t.PotPct, &t.PotSeed, &t.PotTimes); err != nil {
			return nil, nil, fmt.Errorf("dicetables: %w", err)
		}
		t.NPC = strings.TrimSpace(t.NPC)
		if why := DiceTableProblem(t.NPC, stakes, bets, t.PotPct, t.PotSeed, t.PotTimes); why != "" {
			wrong = append(wrong, fmt.Sprintf("%s: %s", t.NPC, why))
			continue
		}
		t.Stakes, _ = ParseDiceStakes(orElse(stakes, DiceStakes))
		t.Bets, _ = ParseDiceBets(orElse(bets, DiceBets))
		games = append(games, t)
	}
	return games, wrong, rows.Err()
}

// DiceTableProblem is what is wrong with a game's row, "" for nothing: the
// panel refuses an edit for it, and the server leaves the row out.
func DiceTableProblem(npc, stakes, bets string, potPct float64, potSeed, potTimes int) string {
	if strings.TrimSpace(npc) == "" {
		return "it needs the name of the NPC who runs it"
	}
	if _, err := ParseDiceStakes(orElse(stakes, DiceStakes)); err != nil {
		return err.Error()
	}
	guesses, err := ParseDiceBets(orElse(bets, DiceBets))
	if err != nil {
		return err.Error()
	}
	switch {
	case math.IsNaN(potPct) || potPct < 0 || potPct > 10:
		return fmt.Sprintf("pot_pct %.2f: 0 to 10 percent of each stake", potPct)
	case potSeed < 0 || potTimes < 0:
		return "pot_seed and pot_times are 0 or more"
	}
	// what a throw pays back of its stake with the best guess, the pot full
	// enough for the most a stake wins of it: in hundredths of a percent
	best := 0
	for _, g := range guesses {
		best = max(best, g.Of()*g.Pays)
	}
	if best*DiceSides+potTimes >= DiceSides*DiceSides {
		return fmt.Sprintf("pot_times %d: the best guess pays back %d of every 100 staked, so with a full pot the house keeps nothing (below %d)",
			potTimes, best, (DiceSides-best)*DiceSides)
	}
	return ""
}

func orElse(s, d string) string {
	if strings.TrimSpace(s) == "" {
		return d
	}
	return s
}

// DicePots is what each game's pot holds, by the game's NPC's name, lower case.
func (db *SQLiteDB) DicePots() (map[string]DicePot, error) {
	out := map[string]DicePot{}
	if !tableExists(db, "dicepots") {
		return out, nil
	}
	rows, err := db.Query(`SELECT npc, pot, winner, won, won_at FROM dicepots`)
	if err != nil {
		return nil, fmt.Errorf("dicepots: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var npc string
		var p DicePot
		if err := rows.Scan(&npc, &p.Pot, &p.Winner, &p.Won, &p.WonAt); err != nil {
			return nil, fmt.Errorf("dicepots: %w", err)
		}
		out[strings.ToLower(strings.TrimSpace(npc))] = p
	}
	return out, rows.Err()
}

// SaveDicePot keeps what a game's pot holds; with a winner, who won it and what.
func (db *SQLiteDB) SaveDicePot(npc string, p DicePot) error {
	tx, err := db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.Exec(`INSERT INTO dicepots (npc, pot) VALUES (?, ?) ON CONFLICT(npc) DO UPDATE SET pot = excluded.pot`, npc, p.Pot); err != nil {
		return err
	}
	if p.Winner != "" {
		if _, err := tx.Exec(`UPDATE dicepots SET winner = ?, won = ?, won_at = ? WHERE npc = ?`, p.Winner, p.Won, p.WonAt, npc); err != nil {
			return err
		}
	}
	return tx.Commit()
}
