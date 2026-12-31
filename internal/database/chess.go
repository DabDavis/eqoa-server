package database

import (
	"database/sql"
	"fmt"
	"strings"
	"time"
)

// chess.go: the chess tables of Muniel's Tea Garden (handlers/chess.go; jibrish,
// 2026-12-31: "players should play against each other, put 4 tables. They can bet
// each other up to 100k for a game. Put an ELO rating system in the game with a
// leaderboard").
//
// chesstables is a table by the name of the NPC row it stands as, a GM's to change:
// whether it is open and the most a player may bet there. chessgames is every game,
// the ones being played too: while one is (result ”), it holds both bets, so that
// tunar is always in one place, a purse or a game. chessratings is each character's
// rating and record.
//
// Every move of tunar is one transaction with the game's row, as a duel's
// (duel.go).
const chessSchema = `
	CREATE TABLE IF NOT EXISTS chesstables (
		npc      TEXT PRIMARY KEY COLLATE NOCASE,
		open     INTEGER NOT NULL DEFAULT 1,
		most_bet INTEGER NOT NULL DEFAULT 100000,
		note     TEXT NOT NULL DEFAULT '',
		source   TEXT NOT NULL DEFAULT 'gm'
	);
	CREATE TABLE IF NOT EXISTS chessgames (
		id          INTEGER PRIMARY KEY AUTOINCREMENT,
		npc         TEXT NOT NULL,
		white       INTEGER NOT NULL,
		black       INTEGER NOT NULL,
		white_name  TEXT NOT NULL,
		black_name  TEXT NOT NULL,
		bet         INTEGER NOT NULL DEFAULT 0,
		rated       INTEGER NOT NULL DEFAULT 1,
		moves       TEXT NOT NULL DEFAULT '',
		white_ms    INTEGER NOT NULL,
		black_ms    INTEGER NOT NULL,
		result      TEXT NOT NULL DEFAULT '',
		reason      TEXT NOT NULL DEFAULT '',
		white_moved INTEGER NOT NULL DEFAULT 0,
		black_moved INTEGER NOT NULL DEFAULT 0,
		started     TEXT NOT NULL,
		ended       TEXT NOT NULL DEFAULT ''
	);
	CREATE INDEX IF NOT EXISTS chessgames_running ON chessgames (result) WHERE result = '';
	CREATE TABLE IF NOT EXISTS chessratings (
		serverid INTEGER PRIMARY KEY,
		rating   INTEGER NOT NULL,
		games    INTEGER NOT NULL DEFAULT 0,
		wins     INTEGER NOT NULL DEFAULT 0,
		losses   INTEGER NOT NULL DEFAULT 0,
		draws    INTEGER NOT NULL DEFAULT 0,
		last     TEXT NOT NULL DEFAULT ''
	);`

const (
	// ChessMostBet is the most any table may let a player bet.
	ChessMostBet = 100000
	// ChessRanked is how many rated games put a player on the leaderboard.
	ChessRanked = 5
)

func (db *SQLiteDB) ensureChess() error {
	if _, err := db.Exec(chessSchema); err != nil {
		return fmt.Errorf("chess: %w", err)
	}
	return nil
}

// ChessTable is a table: the NPC row's name it stands as.
type ChessTable struct {
	NPC     string
	Open    bool
	MostBet int
}

// ChessTableProblem is what is wrong with a table's row, "" for nothing.
func ChessTableProblem(npc string, mostBet int) string {
	switch {
	case strings.TrimSpace(npc) == "":
		return "it needs the name of the NPC row it stands as"
	case mostBet < 0 || mostBet > ChessMostBet:
		return fmt.Sprintf("most_bet %d: 0 to %d tunar", mostBet, ChessMostBet)
	}
	return ""
}

// ChessTables is every table whose row is right.
func (db *SQLiteDB) ChessTables() ([]ChessTable, error) {
	if !tableExists(db, "chesstables") {
		return nil, nil
	}
	rows, err := db.Query(`SELECT npc, open, most_bet FROM chesstables ORDER BY npc`)
	if err != nil {
		return nil, fmt.Errorf("chesstables: %w", err)
	}
	defer rows.Close()
	var out []ChessTable
	for rows.Next() {
		var t ChessTable
		if err := rows.Scan(&t.NPC, &t.Open, &t.MostBet); err != nil {
			return nil, fmt.Errorf("chesstables: %w", err)
		}
		if ChessTableProblem(t.NPC, t.MostBet) == "" {
			out = append(out, t)
		}
	}
	return out, rows.Err()
}

// ChessPlayer is one side of a game.
type ChessPlayer struct {
	ServerID uint32
	Name     string
	MS       int64 // what is left on its clock
}

// ChessGame is a game's row while it is played.
type ChessGame struct {
	ID    int64
	NPC   string
	Sides [2]ChessPlayer // White, Black
	Bet   int            // each side's
	Rated bool
	Moves string
}

// ChessPurse is what a transaction does to a purse: for a character whose purse the
// game holds, the purse as it is now (Held); for any other, Add onto its row.
type ChessPurse struct {
	ServerID uint32
	Add      int
	Held     bool
	Now      int
}

func chessPurses(tx *sql.Tx, purses []ChessPurse) error {
	for _, p := range purses {
		var err error
		switch {
		case p.Held && p.Now < 0:
			err = fmt.Errorf("purse %d", p.Now)
		case p.Held:
			err = execOneDuel(tx, `UPDATE characters SET tunar = ? WHERE serverid = ?`, p.Now, p.ServerID)
		case p.Add != 0:
			// no row: a character deleted since has no purse to be paid into
			_, err = tx.Exec(`UPDATE characters SET tunar = COALESCE(tunar, 0) + ? WHERE serverid = ?`, p.Add, p.ServerID)
		}
		if err != nil {
			return fmt.Errorf("purse of %d: %w", p.ServerID, err)
		}
	}
	return nil
}

// ChessBegin keeps a game begun, its bets out of the purses given, and is its id.
func (db *SQLiteDB) ChessBegin(g ChessGame, purses []ChessPurse, now time.Time) (int64, error) {
	var id int64
	err := db.duelTx(func(tx *sql.Tx) error {
		if err := chessPurses(tx, purses); err != nil {
			return err
		}
		w, b := g.Sides[0], g.Sides[1]
		res, err := tx.Exec(`INSERT INTO chessgames (npc, white, black, white_name, black_name, bet, rated, white_ms, black_ms, started)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`, g.NPC, w.ServerID, b.ServerID, w.Name, b.Name, g.Bet, g.Rated, w.MS, b.MS, now.UTC().Format(time.RFC3339))
		if err != nil {
			return err
		}
		id, err = res.LastInsertId()
		return err
	})
	return id, err
}

// ChessMoved keeps a game's moves and clocks.
func (db *SQLiteDB) ChessMoved(id int64, moves string, whiteMS, blackMS int64) error {
	_, err := db.Exec(`UPDATE chessgames SET moves = ?, white_ms = ?, black_ms = ? WHERE id = ? AND result = ''`, moves, whiteMS, blackMS, id)
	return err
}

// ChessRunning is every game not ended: those a stopped server was playing.
func (db *SQLiteDB) ChessRunning() ([]ChessGame, error) {
	rows, err := db.Query(`SELECT id, npc, white, white_name, white_ms, black, black_name, black_ms, bet, rated, moves FROM chessgames WHERE result = '' ORDER BY id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []ChessGame
	for rows.Next() {
		var g ChessGame
		w, b := &g.Sides[0], &g.Sides[1]
		if err := rows.Scan(&g.ID, &g.NPC, &w.ServerID, &w.Name, &w.MS, &b.ServerID, &b.Name, &b.MS, &g.Bet, &g.Rated, &g.Moves); err != nil {
			return nil, err
		}
		out = append(out, g)
	}
	return out, rows.Err()
}

// ChessRating is a character's rating and record; Rank its place on the leaderboard,
// 0 for none yet.
type ChessRating struct {
	ServerID                           uint32
	Name                               string
	Rank                               int
	Rating, Games, Wins, Losses, Draws int
}

// ChessEnd is how a game ended.
type ChessEnd struct {
	Result string // white, black, draw, or void (called off: no rating)
	Reason string
	Moves  string
	MS     [2]int64
	Purses []ChessPurse
	// Rate is both new ratings from the old ones and the games behind each; nil
	// leaves them
	Rate func(white, black, whiteGames, blackGames int) (int, int)
	New  int // the rating of one who never played
}

// ChessFinish ends a game, once: the bets it holds paid out, and the ratings; how
// much each side's rating moved, and false with nothing changed when it had ended.
func (db *SQLiteDB) ChessFinish(id int64, e ChessEnd, now time.Time) (moved [2]int, ok bool, err error) {
	at := now.UTC().Format(time.RFC3339)
	err = db.duelTx(func(tx *sql.Tx) error {
		var ids [2]uint32
		var bet int
		err := tx.QueryRow(`SELECT white, black, bet FROM chessgames WHERE id = ? AND result = ''`, id).Scan(&ids[0], &ids[1], &bet)
		if err == sql.ErrNoRows {
			return nil
		}
		if err != nil {
			return err
		}
		paid := 0
		for _, p := range e.Purses {
			paid += p.Add
		}
		if paid != 2*bet {
			return fmt.Errorf("chess game %d holds %d, pays %d", id, 2*bet, paid)
		}
		if err := chessPurses(tx, e.Purses); err != nil {
			return err
		}
		if e.Rate != nil {
			var was, games [2]int
			for i, c := range ids {
				was[i] = e.New
				if err := tx.QueryRow(`SELECT rating, games FROM chessratings WHERE serverid = ?`, c).Scan(&was[i], &games[i]); err != nil && err != sql.ErrNoRows {
					return err
				}
			}
			var next [2]int
			next[0], next[1] = e.Rate(was[0], was[1], games[0], games[1])
			for i, c := range ids {
				won, lost, drew := 0, 0, 0
				switch e.Result {
				case "draw":
					drew = 1
				case [2]string{"white", "black"}[i]:
					won = 1
				default:
					lost = 1
				}
				moved[i] = next[i] - was[i]
				if _, err := tx.Exec(`INSERT INTO chessratings (serverid, rating, games, wins, losses, draws, last) VALUES (?, ?, 1, ?, ?, ?, ?)
					ON CONFLICT(serverid) DO UPDATE SET rating = excluded.rating, games = games + 1, wins = wins + excluded.wins,
						losses = losses + excluded.losses, draws = draws + excluded.draws, last = excluded.last`, c, next[i], won, lost, drew, at); err != nil {
					return err
				}
			}
		}
		ok = true
		return execOneDuel(tx, `UPDATE chessgames SET result = ?, reason = ?, moves = ?, white_ms = ?, black_ms = ?, white_moved = ?, black_moved = ?, ended = ?
			WHERE id = ?`, e.Result, e.Reason, e.Moves, e.MS[0], e.MS[1], moved[0], moved[1], at, id)
	})
	if err != nil {
		return [2]int{}, false, err
	}
	return moved, ok, nil
}

// ChessRatingOf is a character's rating and record, start for one who never played.
func (db *SQLiteDB) ChessRatingOf(serverID uint32, start int) (ChessRating, error) {
	r := ChessRating{ServerID: serverID, Rating: start}
	err := db.QueryRow(`SELECT rating, games, wins, losses, draws FROM chessratings WHERE serverid = ?`, serverID).
		Scan(&r.Rating, &r.Games, &r.Wins, &r.Losses, &r.Draws)
	if err == sql.ErrNoRows {
		return r, nil
	}
	if err != nil || r.Games < ChessRanked {
		return r, err
	}
	err = db.QueryRow(`SELECT 1 + COUNT(*) FROM chessratings r JOIN characters c ON c.serverid = r.serverid
		WHERE r.games >= ? AND (r.rating > ? OR r.rating = ? AND (r.games > ? OR r.games = ? AND r.serverid < ?))`,
		ChessRanked, r.Rating, r.Rating, r.Games, r.Games, serverID).Scan(&r.Rank)
	return r, err
}

// ChessLeaders is the leaderboard's first most: the best rating first, of those with
// ChessRanked games or more whose character is still there.
func (db *SQLiteDB) ChessLeaders(most int) ([]ChessRating, error) {
	rows, err := db.Query(`SELECT r.serverid, c.charName, r.rating, r.games, r.wins, r.losses, r.draws
		FROM chessratings r JOIN characters c ON c.serverid = r.serverid
		WHERE r.games >= ? ORDER BY r.rating DESC, r.games DESC, r.serverid LIMIT ?`, ChessRanked, most)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []ChessRating
	for rows.Next() {
		r := ChessRating{Rank: len(out) + 1}
		if err := rows.Scan(&r.ServerID, &r.Name, &r.Rating, &r.Games, &r.Wins, &r.Losses, &r.Draws); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}
