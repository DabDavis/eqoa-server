package gmweb

import "github.com/eqoa/server/internal/database"

// checkChessTableRow holds a chesstables row to a name and a bet within the most any
// table lets a player make (database/chess.go).
func checkChessTableRow(row map[string]any) error {
	num := func(k string, blank int) int {
		if f, ok := asFloat(row[k]); ok {
			return int(f)
		}
		return blank
	}
	if open := num("open", 1); open != 0 && open != 1 {
		return badRequest("open is 1 (open) or 0 (shut)")
	}
	name, _ := row["npc"].(string)
	if why := database.ChessTableProblem(name, num("most_bet", database.ChessMostBet)); why != "" {
		return badRequest("%s", why)
	}
	return nil
}
