package gmweb

import "github.com/eqoa/server/internal/database"

// checkPokerTableRow holds a pokertables row to a table that can be played and
// a house that keeps something (database/pokertables.go).
func checkPokerTableRow(row map[string]any) error {
	num := func(k string, blank float64) float64 {
		if v, ok := row[k]; ok {
			if f, fok := asFloat(v); fok {
				return f
			}
		}
		return blank
	}
	for _, k := range []string{"open", "one_house"} {
		if v := num(k, 1); v != 0 && v != 1 {
			return badRequest("%s is 1 or 0", k)
		}
	}
	npc, _ := row["npc"].(string)
	if why := database.PokerTableProblem(database.PokerTable{NPC: npc,
		Small: int(num("small_blind", 5)), Big: int(num("big_blind", 10)), MinBuy: int(num("min_buy", 200)), MaxBuy: int(num("max_buy", 1000)),
		RakePct: num("rake_pct", 5), RakeCap: int(num("rake_cap", 30)), Seats: int(num("seats", 6)), TurnSecs: int(num("turn_secs", 30))}); why != "" {
		return badRequest("%s", why)
	}
	return nil
}
