package gmweb

import (
	"math"

	"github.com/eqoa/server/internal/database"
)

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

// crapsWhole is a whole-number column of a craps row, blank where the row does
// not name it: a figure the server could not read is refused.
func crapsWhole(row map[string]any, col string, blank int) (int, error) {
	v, ok := row[col]
	if !ok {
		return blank, nil
	}
	f, ok := asFloat(v)
	if !ok || f != math.Trunc(f) || math.Abs(f) > 1e12 {
		return 0, badRequest("%s is a whole number", col)
	}
	return int(f), nil
}

// checkCrapsTableRow holds a crapstables row to an NPC's name, stakes that
// read, and a most_win no roll may pass (database/crapstables.go).
func checkCrapsTableRow(row map[string]any) error {
	text := func(k string) string { s, _ := row[k].(string); return s }
	most, err := crapsWhole(row, "most_win", 100000) // the column's own
	if err != nil {
		return err
	}
	open, err := crapsWhole(row, "open", 1)
	if err != nil {
		return err
	}
	if open != 0 && open != 1 {
		return badRequest("open is 1 (open) or 0 (shut)")
	}
	bank, err := crapsWhole(row, "bank", 250000)
	if err != nil {
		return err
	}
	if why := database.CrapsTableProblem(text("npc"), text("stakes"), most, bank); why != "" {
		return badRequest("%s", why)
	}
	return nil
}

// checkCrapsBankRow holds what a house has left to what any may lose.
func checkCrapsBankRow(row map[string]any) error {
	held, err := crapsWhole(row, "held", 0)
	if err != nil {
		return err
	}
	if held < 0 || held > database.CrapsMostBank {
		return badRequest("held is 0 to %d tunar", database.CrapsMostBank)
	}
	return nil
}

// checkCrapsRoundRow holds a waiting bet to what the server would have made.
func checkCrapsRoundRow(row map[string]any) error {
	bet, _ := row["bet"].(string)
	stake, err := crapsWhole(row, "stake", 0)
	if err != nil {
		return err
	}
	point, err := crapsWhole(row, "point", 0)
	if err != nil {
		return err
	}
	if why := database.CrapsRoundProblem(bet, stake, point); why != "" {
		return badRequest("%s", why)
	}
	return nil
}
