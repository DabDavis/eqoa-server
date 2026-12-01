package database

// subgm.go — a sub GM in the game: an account of subgm_moves. The owner,
// 2026-12-01: "lets remove all players access to the gm panel, except gms", and
// for the sub GMs: "take away everything but /fly /speed /goto /gotoplayer the
// click to teleport on map". A sub GM's in-game moves were read off the panel's
// tester table (gm_testers.subgm) until then; they are their own table now, which
// the GM panel never reads (a row here gives no panel access), and gm_testers
// gives nothing in the game.

// SubGMMovesSchema is the sub GMs' table: an account in it may use a sub GM's
// moves (handlers/devcmds.go's subGMCommands, maptravel.go), nothing more.
const SubGMMovesSchema = `CREATE TABLE IF NOT EXISTS subgm_moves (
	accountid  INTEGER PRIMARY KEY,
	granted_by TEXT NOT NULL DEFAULT '',
	granted_at TEXT NOT NULL DEFAULT '',
	note       TEXT NOT NULL DEFAULT ''
)`

// SubGM reports whether the account is a sub GM: a row of subgm_moves. Read on
// each use, as the account's level is; an error where the table is missing,
// which the game reads as no.
func (s *SQLiteAccountStore) SubGM(accountID int) (bool, error) {
	var n int
	err := s.db.QueryRow(`SELECT COUNT(*) FROM subgm_moves WHERE accountid = ?`, accountID).Scan(&n)
	if err != nil {
		return false, err
	}
	return n > 0, nil
}
