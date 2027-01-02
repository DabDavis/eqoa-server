package gmweb

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/eqoa/server/internal/database"
	"github.com/eqoa/server/internal/handlers"
)

func runOp(t *testing.T, f *fixture, a *actor, op, args string) string {
	t.Helper()
	out, err := f.s.run(a, op, json.RawMessage(args), nil)
	if err != nil {
		return "error: " + err.Error()
	}
	raw, err := json.Marshal(out)
	if err != nil {
		t.Fatal(err)
	}
	return string(raw)
}

var (
	testAdmin = &actor{AccountID: 1, Username: "boss", Level: 2, Role: roleGM, Admin: true, Scope: scopeAdmin}
	testGM    = &actor{AccountID: 2, Username: "gm", Level: 1, Role: roleGM, Scope: scopeWrite}
)

// A stage closed and opened on the running world: its creatures leave and
// come back at once, no other's do, and only an admin may.
func TestRaidStageOnTheRunningWorld(t *testing.T) {
	f := newFixture(t)
	mustExec(t, f.db, `INSERT INTO npcs (id, npc_name, world, x_coord, y_coord, z_coord, facing, modelid, size, npc_level, npc_type, race)
		VALUES (600, 'dreadnaught', 0, 24800, 50, 2500, 0, 1893243078, 1.0, 60, 0, '0'),
		       (601, 'Granavik', 4, 4318, 50, 4700, 0, 1893243078, 1.0, 62, 0, '0')`)
	runOp(t, f, testAdmin, "reload_npcs", `{}`)
	in := func() string {
		var out []string
		for _, n := range []string{"Guard Dahvel", "dreadnaught", "Granavik"} {
			for w := 0; w < 5; w++ {
				for _, s := range f.s.d.World.NPCStates(w) {
					if s.Name == n {
						out = append(out, n)
					}
				}
			}
		}
		return strings.Join(out, ",")
	}
	if got := in(); got != "Guard Dahvel,dreadnaught,Granavik" {
		t.Fatalf("before: %s", got)
	}
	if got := runOp(t, f, testGM, "set_raid_stage", `{"stage":"all","open":false}`); !strings.HasPrefix(got, "error") || in() != "Guard Dahvel,dreadnaught,Granavik" {
		t.Fatalf("a GM who is no admin closed the raids: %s", got)
	}
	if got := runOp(t, f, testAdmin, "set_raid_stage", `{"stage":"all","open":false}`); strings.HasPrefix(got, "error") || in() != "Guard Dahvel" {
		t.Fatalf("closed: %s, the world has %s", got, in())
	}
	if got := runOp(t, f, testAdmin, "set_raid_stage", `{"stage":"isle","open":true}`); strings.HasPrefix(got, "error") || in() != "Guard Dahvel,dreadnaught" {
		t.Fatalf("the isle opened: %s, the world has %s", got, in())
	}
	if got := runOp(t, f, testGM, "raid_stages", `{}`); !strings.Contains(got, `"name":"isle","label":"Isle of Dread","open":true`) || !strings.Contains(got, `"name":"sky","label":"Plane of Sky","open":false`) {
		t.Fatalf("the stages: %s", got)
	}
	if got := runOp(t, f, testAdmin, "set_raid_stage", `{"stage":"atlantis","open":true}`); !strings.HasPrefix(got, "error") {
		t.Fatalf("no such stage: %s", got)
	}
}

func TestBoxingOps(t *testing.T) {
	f := newFixture(t)
	f.s.d.Boxing = handlers.NewBoxing(f.db, f.s.d.World, nil, nil, nil)
	if got := runOp(t, f, testGM, "boxing_now", `{}`); got != `{"players":[],"unknown_connection":0}` {
		t.Errorf("nobody on: %s", got)
	}
	if got := runOp(t, f, testGM, "boxing_devices", `{}`); !strings.Contains(got, `"parties":[],"players":[]`) || !strings.Contains(got, `"no_device":0`) {
		t.Errorf("nobody on, by device: %s", got)
	}
	if got := runOp(t, f, testGM, "set_boxing_rule", `{"name":"The camp","most":2}`); !strings.HasPrefix(got, "error") {
		t.Errorf("a GM who is no admin made a rule: %s", got)
	}
	if got := runOp(t, f, testAdmin, "set_boxing_rule", `{"name":"The camp","world":0,"x":5,"z":6,"radius":80,"most":2,"crowd":4}`); !strings.Contains(got, `"action":"watch"`) || !strings.Contains(got, `"grace_seconds":120`) {
		t.Fatalf("a new rule: %s", got)
	}
	// changed: what is left out stays
	runOp(t, f, testAdmin, "set_boxing_rule", `{"id":1,"action":"home","grace_seconds":60}`)
	rules, err := f.db.BoxRules()
	want := database.BoxRule{ID: 1, Name: "The camp", X: 5, Z: 6, Radius: 80, Most: 2, Crowd: 4, Grace: 60, Action: "home", Enabled: true}
	if err != nil || len(rules) != 1 || rules[0] != want {
		t.Fatalf("changed: %+v %v", rules, err)
	}
	for _, bad := range []string{`{"id":9,"most":1}`, `{"name":"x","most":0}`, `{"name":"x","most":4,"action":"home"}`, `{"name":"x","beside":"Nobody","radius":5,"most":1}`} {
		if got := runOp(t, f, testAdmin, "set_boxing_rule", bad); !strings.HasPrefix(got, "error") {
			t.Errorf("%s: %s", bad, got)
		}
	}
	runOp(t, f, testAdmin, "set_boxing_exempt", `{"accountid":3,"exempt":true,"note":"a family"}`)
	if got := runOp(t, f, testGM, "boxing_rules", `{}`); !strings.Contains(got, `"exempt_accounts":{"3":"a family"}`) {
		t.Errorf("the exempt: %s", got)
	}
	if got := runOp(t, f, testAdmin, "set_boxing_exempt", `{"accountid":99,"exempt":true}`); !strings.HasPrefix(got, "error") {
		t.Errorf("no such account: %s", got)
	}
	runOp(t, f, testAdmin, "delete_boxing_rule", `{"id":1}`)
	if rules, _ := f.db.BoxRules(); len(rules) != 0 {
		t.Errorf("not deleted: %+v", rules)
	}
}
