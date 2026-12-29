package gmweb

import "github.com/eqoa/server/internal/database"

// checkDiceTableRow holds a dicetables row to an NPC's name, stakes and
// guesses that read, and a house that keeps something (database/dicetables.go).
func checkDiceTableRow(row map[string]any) error {
	text := func(k string) string { s, _ := row[k].(string); return s }
	num := func(k string, blank float64) float64 {
		if v, ok := row[k]; ok {
			if f, fok := asFloat(v); fok {
				return f
			}
		}
		return blank
	}
	if open := num("open", 1); open != 0 && open != 1 {
		return badRequest("open is 1 (open) or 0 (shut)")
	}
	if num("most_win", 0) < 0 {
		return badRequest("most_win is 0 (no limit) or more")
	}
	if why := database.DiceTableProblem(text("npc"), text("stakes"), text("bets"),
		num("pot_pct", 0), int(num("pot_seed", 0)), int(num("pot_times", 0))); why != "" {
		return badRequest("%s", why)
	}
	return nil
}
