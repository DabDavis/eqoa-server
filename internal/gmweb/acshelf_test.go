package gmweb

import (
	"encoding/json"
	"os"
	"strings"
	"testing"

	"github.com/eqoa/server/internal/config"
	"github.com/eqoa/server/internal/entity"
)

// world.npc_melee_ac_shelf_pct (entity/acshelf.go) is an admin's, live, kept
// and audited: 100 before; a GM may not change it; the admin's 180 is in
// force at once, shown by get_settings and written to config.yaml, which
// loads it again; 100 sets it back with nothing restarted; out of range is
// refused and changes nothing.
func TestACShelfSettingIsLive(t *testing.T) {
	f := newFixture(t)
	t.Cleanup(func() { entity.SetNPCMeleeACShelfPct(100) })
	if got := entity.NPCMeleeACShelfPct(); got != 100 {
		t.Fatalf("the control: %d", got)
	}
	gm := f.browser()
	gm.login("gm")
	if _, out := gm.op("get_settings", nil); out["live"].(map[string]any)["npc_melee_ac_shelf_pct"] != float64(100) {
		t.Errorf("get_settings before: %v", out["live"])
	}
	if code, _ := gm.op("update_settings", map[string]any{"npc_melee_ac_shelf_pct": 180}); code != 403 {
		t.Fatalf("a GM changed it: %d", code)
	}
	c := f.browser()
	c.login("boss")
	if code, out := c.op("update_settings", map[string]any{"npc_melee_ac_shelf_pct": 180}); code != 200 {
		t.Fatalf("update: %d %v", code, out)
	}
	if got := entity.NPCMeleeACShelfPct(); got != 180 {
		t.Fatalf("in force: %d", got)
	}
	if _, out := c.op("get_settings", nil); out["live"].(map[string]any)["npc_melee_ac_shelf_pct"] != float64(180) {
		t.Errorf("get_settings: %v", out["live"])
	}
	b, _ := os.ReadFile(f.cfg)
	if !strings.Contains(string(b), "npc_melee_ac_shelf_pct: 180") || !strings.Contains(string(b), "# the test server") {
		t.Errorf("config.yaml:\n%s", b)
	}
	if r, err := config.Load(f.cfg); err != nil || r.World.NPCMeleeACShelfPct != 180 {
		t.Fatalf("reload: %v %d", err, r.World.NPCMeleeACShelfPct)
	}
	_, out := c.op("audit_log", map[string]any{"limit": 5})
	if !func() bool { j, _ := json.Marshal(out); return strings.Contains(string(j), "npc_melee_ac_shelf_pct") }() {
		t.Errorf("not in the audit: %v", out)
	}
	for _, bad := range []int{0, 99, 401} {
		if code, out := c.op("update_settings", map[string]any{"npc_melee_ac_shelf_pct": bad}); code != 400 {
			t.Errorf("%d: %d %v", bad, code, out)
		}
	}
	if got := entity.NPCMeleeACShelfPct(); got != 180 {
		t.Errorf("after the refusals: %d", got)
	}
	if code, out := c.op("update_settings", map[string]any{"npc_melee_ac_shelf_pct": 100}); code != 200 || entity.NPCMeleeACShelfPct() != 100 {
		t.Fatalf("back to 100: %d %v, %d", code, out, entity.NPCMeleeACShelfPct())
	}
}
