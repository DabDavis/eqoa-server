package gmweb

import (
	"testing"

	"github.com/eqoa/server/internal/config"
	"github.com/eqoa/server/internal/entity"
)

// world.npc_melee_variance_pct (entity/meleevary.go) is an admin's, live and
// kept: none before, a GM may not change it, the admin's 5 is in force at
// once and loaded again from config.yaml, out of range is refused, 0 sets it
// back.
func TestMeleeVarianceSettingIsLive(t *testing.T) {
	f := newFixture(t)
	t.Cleanup(func() { entity.SetNPCMeleeVariancePct(0) })
	live := func(out map[string]any) any { return out["live"].(map[string]any)["npc_melee_variance_pct"] }
	gm := f.browser()
	gm.login("gm")
	if _, out := gm.op("get_settings", nil); live(out) != float64(0) {
		t.Errorf("before: %v", out["live"])
	}
	if code, _ := gm.op("update_settings", map[string]any{"npc_melee_variance_pct": 5}); code != 403 || entity.NPCMeleeVariancePct() != 0 {
		t.Fatalf("a GM changed it: %d", code)
	}
	c := f.browser()
	c.login("boss")
	if code, out := c.op("update_settings", map[string]any{"npc_melee_variance_pct": 5}); code != 200 || entity.NPCMeleeVariancePct() != 5 {
		t.Fatalf("update: %d %v", code, out)
	}
	if _, out := c.op("get_settings", nil); live(out) != float64(5) {
		t.Errorf("get_settings: %v", out["live"])
	}
	if r, err := config.Load(f.cfg); err != nil || r.World.NPCMeleeVariancePct != 5 {
		t.Fatalf("reload: %v", err)
	}
	for _, bad := range []int{-1, 26} {
		if code, _ := c.op("update_settings", map[string]any{"npc_melee_variance_pct": bad}); code != 400 || entity.NPCMeleeVariancePct() != 5 {
			t.Errorf("%d: %d, in force %d", bad, code, entity.NPCMeleeVariancePct())
		}
	}
	if code, out := c.op("update_settings", map[string]any{"npc_melee_variance_pct": 0}); code != 200 || entity.NPCMeleeVariancePct() != 0 {
		t.Fatalf("back to none: %d %v", code, out)
	}
}
