package database

import "testing"

// The mind resist (entity.StatMind, ours) in a template: MIND in resist_kind,
// with its own percent or not, in taken_resist, as a shield's, a proc's and an
// ability's resist; any case. A misspelling is still refused.
func TestATemplateNamesTheMindResist(t *testing.T) {
	if k, pct, ok := ResistKindPct(" mind:75 "); !ok || k != "MIND" || pct != 75 {
		t.Errorf("mind:75 reads %q %d %v", k, pct, ok)
	}
	if k, pct, ok := ResistKindPct("MIND"); !ok || k != "MIND" || pct != 0 {
		t.Errorf("MIND reads %q %d %v", k, pct, ok)
	}
	if k, pct, ok := TakenResistPct("Mind:115"); !ok || k != "MIND" || pct != 115 {
		t.Errorf("Mind:115 reads %q %d %v", k, pct, ok)
	}
	for _, bad := range []string{"MND", "MIND:0", "MINDS", "PSYCHIC"} {
		if _, _, ok := ResistKindPct(bad); ok {
			t.Errorf("%q read as a resist_kind", bad)
		}
	}
	if len(SeedClassTemplates) == 0 {
		t.Fatal("no seed template to build on")
	}
	tm := SeedClassTemplates[0]
	tm.ResistKind, tm.ResistPct, tm.TakenResist, tm.ShieldResist, tm.ProcResist = "FR,MIND:60", 50, "MIND:120", "mind", "MIND"
	if err := CheckClassTemplate(tm); err != nil {
		t.Errorf("a template strong in mind refused: %v", err)
	}
	tm.ResistKind = "FR,MND"
	if err := CheckClassTemplate(tm); err == nil {
		t.Errorf("resist_kind FR,MND read, want refused")
	}
	tm.ResistKind = "FR,MIND:60"
	abilities, err := ParseTemplateAbilities(`[{"kind": "nuke", "every": 10, "damage": 200, "resist": "mind"}]`)
	if err != nil {
		t.Fatalf("a mind nuke ability refused: %v", err)
	}
	tm.Abilities = abilities
	if err := CheckClassTemplate(tm); err != nil {
		t.Errorf("a template with a mind nuke refused: %v", err)
	}
	if bad, err := ParseTemplateAbilities(`[{"kind": "nuke", "every": 10, "damage": 200, "resist": "mnd"}]`); err == nil {
		tm.Abilities = bad
		if err := CheckClassTemplate(tm); err == nil {
			t.Errorf("a nuke resisted by \"mnd\" read, want refused")
		}
	}
}
