package gmweb

import (
	"fmt"
	"math"
	"strings"

	"github.com/eqoa/server/internal/database"
)

// The rehabilitators in the panel (handlers/rehab.go): their old prices and
// free resets (table rehabsettings, a row a setting), which nothing reads
// since every such reset is free (2026-11-06), but a level 60 epic's
// ability's (free_epic, price_epic), read at each question, and each
// character's counts (charresets, a row a kind), a record of its resets but
// for the kind epic, which decides what a swap costs; a GM sees and edits
// them as any row, audited and revertible, and nothing needs doing to the
// running world.

// rehabSettingHelp is rehabsettings.setting's help: every setting, its
// default and what it is.
func rehabSettingHelp() string {
	parts := make([]string, len(database.RehabSettingRows))
	for i, r := range database.RehabSettingRows {
		parts[i] = fmt.Sprintf("%s (default %d): %s", r.Name, r.Default, r.Note)
	}
	return "one of: " + strings.Join(parts, "; ")
}

// wholeAtLeast0 is a column's value as a whole number from 0 to most, or why
// it is not one; a column the row leaves out is fine.
func wholeAtLeast0(row map[string]any, col string, most float64) error {
	v, present := row[col]
	if !present || v == nil {
		return nil
	}
	n, ok := asFloat(v)
	if !ok || n != math.Trunc(n) || n < 0 || n > most {
		return badRequest("%s is a whole number from 0 to %.0f", col, most)
	}
	return nil
}

// checkCharResetRow holds a charresets row to a character, a kind the game
// counts (database.ResetKinds, as spelled) and counts of 0 or more.
func checkCharResetRow(row map[string]any) error {
	id, ok := asFloat(row["serverid"])
	if !ok || id != math.Trunc(id) || id <= 0 {
		return badRequest("serverid is the character's (characters.serverid)")
	}
	kind, _ := row["kind"].(string)
	known := false
	for _, k := range database.ResetKinds {
		known = known || k == kind
	}
	if !known {
		return badRequest("kind %q is none the game counts: one of %s", kind, strings.Join(database.ResetKinds, ", "))
	}
	for _, col := range []string{"used", "paid", "bonus"} {
		if err := wholeAtLeast0(row, col, database.MaxRehabValue); err != nil {
			return err
		}
	}
	return nil
}

// checkRehabSettingRow holds a rehabsettings row to a setting the game reads,
// spelled as it is, and a value a purse can pay.
func checkRehabSettingRow(row map[string]any) error {
	name, _ := row["setting"].(string)
	known := false
	for _, n := range database.RehabSettingNames() {
		if n == name {
			known = true
		} else if strings.EqualFold(strings.TrimSpace(name), n) {
			return badRequest("setting %q is spelled %q", name, n)
		}
	}
	if !known {
		return badRequest("setting %q is none the game reads: one of %s", name, strings.Join(database.RehabSettingNames(), ", "))
	}
	if v, present := row["value"]; present && v == nil {
		return badRequest("value is a number")
	}
	return wholeAtLeast0(row, "value", database.MaxRehabValue)
}

// checkRehabTemplateRow holds a rehabtemplates row to a character, a slot the
// rehabilitators offer (1 or 2), whole training points of 0 or more and a cms
// column the game reads every entry of (database.CheckTemplateCMs: "id:cost",
// comma separated), so a GM's typo is refused rather than a rank dropped.
func checkRehabTemplateRow(row map[string]any) error {
	id, ok := asFloat(row["serverid"])
	if !ok || id != math.Trunc(id) || id <= 0 {
		return badRequest("serverid is the character's (characters.serverid)")
	}
	slot, ok := asFloat(row["slot"])
	if !ok || slot != math.Trunc(slot) || slot < 1 || slot > database.RehabTemplateSlots {
		return badRequest("slot is 1 or %d", database.RehabTemplateSlots)
	}
	for _, col := range []string{"level", "tpstrength", "tpstamina", "tpagility", "tpdexterity", "tpwisdom", "tpintel", "tpcharisma"} {
		if err := wholeAtLeast0(row, col, 100000); err != nil {
			return err
		}
	}
	if v, present := row["cms"]; present && v != nil {
		s, ok := v.(string)
		if !ok {
			return badRequest("cms is text: cmcatalog id:cost, comma separated")
		}
		if err := database.CheckTemplateCMs(s); err != nil {
			return badRequest("cms: %v", err)
		}
	}
	return nil
}
