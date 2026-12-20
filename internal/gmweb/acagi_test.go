package gmweb

import (
	"encoding/json"
	"os"
	"strings"
	"testing"

	"github.com/eqoa/server/internal/config"
	"github.com/eqoa/server/internal/entity"
)

// world.npc_ac_shelf_pct and world.npc_agi_effectiveness_pct
// (entity/acagi.go) are an admin's, live, kept and audited: 100/100 before;
// a GM may not change them; the admin's 140/60 are in force at once, shown
// by get_settings and written to config.yaml, which loads them again;
// 100/100 sets them back with nothing restarted; out of range is refused
// and changes nothing.
func TestACAgiSettingsAreLive(t *testing.T) {
	f := newFixture(t)
	t.Cleanup(func() { entity.SetNPCACShelfPct(100); entity.SetNPCAgiEffPct(100) })
	if entity.NPCACShelfPct() != 100 || entity.NPCAgiEffPct() != 100 {
		t.Fatalf("the control: %d/%d", entity.NPCACShelfPct(), entity.NPCAgiEffPct())
	}
	live := func(out map[string]any, k string) any { return out["live"].(map[string]any)[k] }
	gm := f.browser()
	gm.login("gm")
	if _, out := gm.op("get_settings", nil); live(out, "npc_ac_shelf_pct") != float64(100) || live(out, "npc_agi_effectiveness_pct") != float64(100) {
		t.Errorf("get_settings before: %v", out["live"])
	}
	if code, _ := gm.op("update_settings", map[string]any{"npc_ac_shelf_pct": 140}); code != 403 {
		t.Fatalf("a GM changed it: %d", code)
	}
	c := f.browser()
	c.login("boss")
	if code, out := c.op("update_settings", map[string]any{"npc_ac_shelf_pct": 140, "npc_agi_effectiveness_pct": 60}); code != 200 {
		t.Fatalf("update: %d %v", code, out)
	}
	if entity.NPCACShelfPct() != 140 || entity.NPCAgiEffPct() != 60 {
		t.Fatalf("in force: %d/%d", entity.NPCACShelfPct(), entity.NPCAgiEffPct())
	}
	if _, out := c.op("get_settings", nil); live(out, "npc_ac_shelf_pct") != float64(140) || live(out, "npc_agi_effectiveness_pct") != float64(60) {
		t.Errorf("get_settings: %v", out["live"])
	}
	b, _ := os.ReadFile(f.cfg)
	if !strings.Contains(string(b), "npc_ac_shelf_pct: 140") || !strings.Contains(string(b), "npc_agi_effectiveness_pct: 60") {
		t.Errorf("config.yaml:\n%s", b)
	}
	if r, err := config.Load(f.cfg); err != nil || r.World.NPCACShelfPct != 140 || r.World.NPCAgiEffPct != 60 {
		t.Fatalf("reload: %v %+v", err, r.World)
	}
	_, out := c.op("audit_log", map[string]any{"limit": 5})
	if j, _ := json.Marshal(out); !strings.Contains(string(j), "npc_agi_effectiveness_pct") {
		t.Errorf("not in the audit: %v", out)
	}
	for _, bad := range []map[string]any{{"npc_ac_shelf_pct": 99}, {"npc_ac_shelf_pct": 401}, {"npc_agi_effectiveness_pct": 9}, {"npc_agi_effectiveness_pct": 201}} {
		if code, out := c.op("update_settings", bad); code != 400 {
			t.Errorf("%v: %d %v", bad, code, out)
		}
	}
	if entity.NPCACShelfPct() != 140 || entity.NPCAgiEffPct() != 60 {
		t.Errorf("after the refusals: %d/%d", entity.NPCACShelfPct(), entity.NPCAgiEffPct())
	}
	if code, out := c.op("update_settings", map[string]any{"npc_ac_shelf_pct": 100, "npc_agi_effectiveness_pct": 100}); code != 200 ||
		entity.NPCACShelfPct() != 100 || entity.NPCAgiEffPct() != 100 {
		t.Fatalf("back to 100/100: %d %v", code, out)
	}
}
