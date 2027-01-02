package database

import (
	"math"
	"path/filepath"
	"testing"
)

// The table comes with the hunt and gathers' rule, off; one a GM deletes stays gone at the next start.
func TestDropRulesTable(t *testing.T) {
	path := filepath.Join(t.TempDir(), "g.db")
	db, err := NewSQLite(path)
	if err != nil {
		t.Fatal(err)
	}
	rs, err := db.DropRules()
	if err != nil || len(rs) != 1 || rs[0].Enabled || rs[0].Kind != DropHuntGather || rs[0].Check() != nil {
		t.Fatalf("a new table holds %+v (%v)", rs, err)
	}
	for n, want := range []float64{0.33, 0.792, 0.594, 0.396, 0.33, 0.33} {
		if got := rs[0].Chance(0.33, n); math.Abs(got-want) > 1e-9 {
			t.Errorf("33%% for %d: %v, want %v", n, got, want)
		}
	}
	if got := rs[0].Chance(0.95, 1); got != 0.95 {
		t.Errorf("a chance above the cap became %v", got)
	}
	rs[0].Enabled = true
	if _, err := db.SaveDropRule(rs[0]); err != nil {
		t.Fatal(err)
	}
	id, err := db.SaveDropRule(DropRule{Name: "x", Kind: DropItem, Refs: "5, 6", Unit: DropPercent, Solo: 50, Most: 100})
	if err != nil {
		t.Fatal(err)
	}
	if err := db.DeleteDropRule(rs[0].ID); err != nil {
		t.Fatal(err)
	}
	db.Close()
	if db, err = NewSQLite(path); err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if rs, _ = db.DropRules(); len(rs) != 1 || rs[0].ID != id || !rs[0].For(6) || rs[0].For(7) {
		t.Errorf("after a restart: %+v", rs)
	}
}

func TestDropRuleCheck(t *testing.T) {
	ok := DropRule{Name: "x", Kind: DropItem, Refs: "5", Unit: DropTimes, Solo: 2, Most: 80}
	if err := ok.Check(); err != nil {
		t.Fatal(err)
	}
	for name, edit := range map[string]func(*DropRule){
		"no name": func(r *DropRule) { r.Name = " " }, "no refs": func(r *DropRule) { r.Refs = "" },
		"bad ref": func(r *DropRule) { r.Refs = "5,x" }, "bad kind": func(r *DropRule) { r.Kind = "all" },
		"hunt with refs": func(r *DropRule) { r.Kind = DropHuntGather }, "bad unit": func(r *DropRule) { r.Unit = "" },
		"no cap": func(r *DropRule) { r.Most = 0 }, "cap over": func(r *DropRule) { r.Most = 101 },
		"lowers": func(r *DropRule) { r.Duo = 0.5 }, "negative": func(r *DropRule) { r.Trio = -1 },
		"NaN": func(r *DropRule) { r.Quad = math.NaN() },
	} {
		r := ok
		edit(&r)
		if r.Check() == nil {
			t.Errorf("%s: taken", name)
		}
	}
}
