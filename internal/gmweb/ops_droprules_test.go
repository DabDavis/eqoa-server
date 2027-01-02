package gmweb

import (
	"strings"
	"testing"
)

// An admin turns the hunt and gathers' rule on and adjusts it; what is left out stays; a GM below reads alone.
func TestDropRuleOps(t *testing.T) {
	f := newFixture(t)
	if got := runOp(t, f, testGM, "drop_rules", `{}`); !strings.Contains(got, `"kind":"hunt_gather"`) || !strings.Contains(got, `"enabled":false`) || !strings.Contains(got, `"solo":79.2`) {
		t.Fatalf("the rules: %s", got)
	}
	if got := runOp(t, f, testGM, "set_drop_rule", `{"id":1,"enabled":true}`); !strings.HasPrefix(got, "error") {
		t.Fatalf("a GM who is no admin set a rule: %s", got)
	}
	if got := runOp(t, f, testAdmin, "set_drop_rule", `{"id":1,"enabled":true,"duo":1.5}`); !strings.Contains(got, `"enabled":true`) || !strings.Contains(got, `"duo":1.5`) || !strings.Contains(got, `"solo":2.4`) {
		t.Fatalf("turned on: %s", got)
	}
	for _, bad := range []string{`{"id":9,"enabled":true}`, `{"id":1,"solo":0.5}`, `{"name":"x","kind":"item"}`, `{"id":1,"most":500}`} {
		if got := runOp(t, f, testAdmin, "set_drop_rule", bad); !strings.HasPrefix(got, "error") {
			t.Errorf("%s was taken: %s", bad, got)
		}
	}
	if got := runOp(t, f, testAdmin, "set_drop_rule", `{"name":"ore","kind":"item","refs":"1310","unit":"percent","solo":10}`); !strings.Contains(got, `"id":2`) || !strings.Contains(got, `"enabled":false`) {
		t.Fatalf("a new rule: %s", got)
	}
	if got := runOp(t, f, testAdmin, "delete_drop_rule", `{"id":2}`); strings.HasPrefix(got, "error") {
		t.Fatal(got)
	}
	var n int
	if err := f.db.QueryRow(`SELECT COUNT(*) FROM gm_audit WHERE detail LIKE 'drop rule %'`).Scan(&n); err != nil || n != 3 {
		t.Errorf("%d audit lines (%v), want 3", n, err)
	}
}
