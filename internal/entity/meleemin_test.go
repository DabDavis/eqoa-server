package entity

import (
	"strings"
	"testing"
	"time"

	"github.com/eqoa/server/internal/database"
)

// A template's melee_min: with melee_fixed, that figure is a player's hit before the formula and the
// mitigation, and the hit lands for at least melee_min after both; a pet's hit stays melee_fixed. Without
// melee_min a fixed hit lands whole, whatever the formula and the mitigation say. Toy figures.
func TestMeleeMin(t *testing.T) {
	r := newTemplateRig(t)
	if _, err := r.db.Exec(`INSERT INTO classtemplates (name, class, melee_fixed, melee_min) VALUES ('least', 0, 100, 40)`); err != nil {
		t.Fatal(err)
	}
	r.assign("gnoll guard", "least")
	guard := r.npc("Gnoll Guard")
	if guard.tmpl == nil || guard.tmpl.MeleeMin != 40 {
		t.Fatalf("the guard's template %+v, want melee_min 40", guard.tmpl)
	}
	p, _ := r.player("Hero", guard.X+1, guard.Z)
	swing := func(formula string, mode FormulaMode, mitigate int) int {
		if formula == "" {
			r.w.SetDamageFormulaMode(FormulaOff)
		} else {
			writeFormulas(t, r.w, "formulas:\n  npc_melee: '"+formula+"'\n")
			r.w.SetDamageFormulaMode(mode)
		}
		p.HP, p.MaxHP, p.Effects = 100_000, 100_000, nil
		if mitigate > 0 {
			p.Effects = []*ActiveEffect{{SpellID: 9902, Name: "Toy Ward", Until: time.Now().Add(time.Hour),
				Rules: EffectRules{MitigatePct: mitigate}}}
		}
		r.w.mu.Lock()
		defer r.w.mu.Unlock()
		r.w.npcAttackPlayer(guard, p.ServerID, time.Now())
		return 100_000 - p.HP
	}
	for _, c := range []struct {
		name, formula string
		mode          FormulaMode
		mitigate      int
		want, unset   int // unset: with melee_min 0
	}{
		{"no formula", "", FormulaOff, 0, 100, 100},
		{"no formula, mitigated", "", FormulaOff, 50, 50, 100},
		{"a formula's base", "base", FormulaLive, 0, 100, 100},
		{"a formula's higher figure", "base * 3", FormulaLive, 0, 300, 100},
		{"a formula's lower figure", "base - 45", FormulaLive, 0, 55, 100},
		{"a formula's figure, mitigated", "base * 3", FormulaLive, 50, 150, 100},
		{"below the least", "7", FormulaLive, 0, 40, 100},
		{"mitigated below the least", "base - 45", FormulaLive, 50, 40, 100},
		{"invulnerable", "base", FormulaLive, 100, 40, 100},
		{"a failed formula", "0 - 5", FormulaLive, 0, 100, 100},
		{"shadow", "base * 3", FormulaShadow, 0, 100, 100},
	} {
		guard.tmpl.MeleeMin = 40
		if got := swing(c.formula, c.mode, c.mitigate); got != c.want {
			t.Errorf("%s: landed %d, want %d", c.name, got, c.want)
		}
		guard.tmpl.MeleeMin = 0
		if got := swing(c.formula, c.mode, c.mitigate); got != c.unset {
			t.Errorf("%s, no melee_min: landed %d, want %d", c.name, got, c.unset)
		}
	}

	guard.tmpl.MeleeMin = 40
	writeFormulas(t, r.w, "formulas:\n  npc_melee: '7'\n")
	r.w.SetDamageFormulaMode(FormulaLive)
	for _, merc := range []bool{false, true} {
		pet := &NPC{ServerID: 990001, Name: "Toy Pet", Level: 60, HP: 10_000, MaxHP: 10_000, World: guard.World, X: guard.X, Z: guard.Z}
		if merc {
			pet.merc = &mercState{owner: p, npc: pet, body: &Player{ServerID: pet.ServerID, Name: pet.Name, Level: 60, HP: 10_000, MaxHP: 10_000}}
		}
		r.w.mu.Lock()
		r.w.NPCs[pet.ServerID] = pet
		r.w.npcMeleeOnPetLocked(guard, pet, 100, false, time.Now())
		delete(r.w.NPCs, pet.ServerID)
		r.w.mu.Unlock()
		if got := 10_000 - pet.HP; got != 100 {
			t.Errorf("merc %v: landed %d, want the fixed 100", merc, got)
		}
	}
	r.w.mu.RLock()
	line := r.w.templateLineLocked(guard, time.Now())
	r.w.mu.RUnlock()
	if !strings.Contains(line, "at least 40 (melee_min)") {
		t.Errorf("#stats %q does not tell melee_min", line)
	}
}

// melee_min is bounded as melee_fixed is, and is no more than it.
func TestMeleeMinValidate(t *testing.T) {
	for _, c := range []struct {
		fixed, least int
		ok           bool
	}{{0, 0, true}, {0, 40, true}, {100, 40, true}, {100, 100, true}, {100, 101, false}, {0, -1, false}, {0, database.MaxTemplateShield + 1, false}} {
		ct := database.ClassTemplate{Name: "x", Class: -1, HPPct: 100, TakenPct: 100, MeleePct: 100, MeleeFixed: c.fixed, MeleeMin: c.least}
		if err := database.CheckClassTemplate(ct); (err == nil) != c.ok {
			t.Errorf("melee_fixed %d, melee_min %d: %v, want ok %v", c.fixed, c.least, err, c.ok)
		}
	}
}
