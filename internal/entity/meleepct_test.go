package entity

import (
	"testing"
	"time"
)

// a_melee_pct: a formula that takes the built-in's place can follow the
// template's melee_pct. The formulas here are made up.

// The input is the creature's template's; 100 for whatever has none.
func TestMeleePctInput(t *testing.T) {
	w := NewWorld()
	writeFormulas(t, w, "formulas:\n  npc_melee: a_melee_pct\n  player_melee: a_melee_pct\n  merc_melee: a_melee_pct\n")
	boss := &ClassTemplate{}
	boss.Name, boss.MeleePct = "toy boss", 700
	p := &Player{Name: "Hero", Level: 30}
	for _, c := range []struct {
		name string
		in   dmgIn
		want int
	}{
		{"a creature of a template", dmgIn{src: srcNPC, an: &NPC{Name: "Toy Golem", tmpl: boss}, dp: p}, 700},
		{"a creature of none", dmgIn{src: srcNPC, an: &NPC{Name: "Toy Golem"}, dp: p}, 100},
		{"a player on it", dmgIn{src: srcPlayer, ap: p, dn: &NPC{Name: "Toy Golem", tmpl: boss}}, 100},
		{"a merc on it", dmgIn{src: srcMerc, ap: p, an: &NPC{Name: "Merc", tmpl: boss}, dn: &NPC{Name: "Toy Golem"}}, 100},
		{"a charmed one", dmgIn{src: srcNPC, an: &NPC{Name: "Toy Golem", tmpl: boss}, dn: &NPC{Name: "Toy Rat"}, owner: p}, 700},
	} {
		c.in.kind = dkMelee
		if got := w.formulaDamage(5, c.in); got != c.want {
			t.Errorf("%s: %d, want %d", c.name, got, c.want)
		}
	}
}

// An edit of the template's column reaches the next hit, once: through a
// formula that reads the column, through one on the built-in figure, and not
// at all through one that reads neither. Shadow leaves the built-in's.
func TestMeleePctReachesTheHit(t *testing.T) {
	r := newTemplateRig(t)
	guard := r.npc("Gnoll Guard")
	p, _ := r.rampagePlayer("Tank", guard.X+1, guard.Z)
	r.godTemplate("toy boss", ", melee_pct", ", 100", "[]", "gnoll guard")
	fixDice(t)
	hit := func(pct, ramp int) int {
		if _, err := r.db.Exec(`UPDATE classtemplates SET melee_pct = ? WHERE name = 'toy boss'`, pct); err != nil {
			t.Fatal(err)
		}
		if _, err := r.w.LoadClassTemplates(r.db); err != nil {
			t.Fatal(err)
		}
		if guard.tmpl == nil || guard.tmpl.MeleePct != pct {
			t.Fatalf("the guard does not fight by the edited template at %d", pct)
		}
		p.HP, p.MaxHP = 10_000_000, 10_000_000
		r.w.mu.Lock()
		defer r.w.mu.Unlock()
		r.w.npcMeleeOnPlayerLocked(guard, p, ramp, ramp != 100, time.Now())
		return 10_000_000 - p.HP
	}
	r.w.SetDamageFormulaMode(FormulaOff)
	built := map[int]int{}
	for _, pct := range []int{10, 100, 500, 1000} {
		built[pct] = hit(pct, 100)
	}
	for _, c := range []struct {
		name, f string
		want    func(pct int) int
	}{
		{"reads the column", "200 * a_melee_pct / 100", func(pct int) int { return 2 * pct }},
		{"on the built-in", "base", func(pct int) int { return built[pct] }},
		{"reads neither", "200", func(int) int { return 200 }},
	} {
		writeFormulas(t, r.w, "formulas:\n  npc_melee: '"+c.f+"'\n")
		r.w.SetDamageFormulaMode(FormulaLive)
		for pct := range built {
			if got := hit(pct, 100); got != c.want(pct) {
				t.Errorf("%s, melee_pct %d: %d, want %d", c.name, pct, got, c.want(pct))
			}
			if got := hit(pct, 300); got != 3*c.want(pct) {
				t.Errorf("%s, melee_pct %d: a 300%% rampage hit %d, want %d", c.name, pct, got, 3*c.want(pct))
			}
		}
	}
	writeFormulas(t, r.w, "formulas:\n  npc_melee: '200 * a_melee_pct / 100'\n")
	r.w.SetDamageFormulaMode(FormulaShadow)
	for pct, want := range built {
		if got := hit(pct, 100); got != want {
			t.Errorf("shadow, melee_pct %d: %d, want the built-in's %d", pct, got, want)
		}
	}
}
