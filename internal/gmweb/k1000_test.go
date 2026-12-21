package gmweb

import (
	"testing"

	"github.com/eqoa/server/internal/config"
	"github.com/eqoa/server/internal/entity"
)

// world.npc_melee_mitigation (entity/k1000.go) is an admin's, live, kept over
// a restart, and set back the same way.
func TestMeleeMitigationSettingIsLive(t *testing.T) {
	f := newFixture(t)
	t.Cleanup(func() { entity.SetNPCMeleeMitigation("builtin") })
	set := func(b *client, name string) int {
		code, _ := b.op("update_settings", map[string]any{"npc_melee_mitigation": name})
		return code
	}
	gm, c := f.browser(), f.browser()
	gm.login("gm")
	c.login("boss")
	if set(gm, "k1000") != 403 || entity.NPCMeleeMitigation() != "builtin" {
		t.Fatal("a GM changed it")
	}
	if set(c, "K1000") != 400 || entity.NPCMeleeMitigation() != "builtin" {
		t.Fatal("an unknown name was taken")
	}
	for _, name := range []string{"k1000", "builtin"} {
		if code := set(c, name); code != 200 || entity.NPCMeleeMitigation() != name {
			t.Fatalf("%s: %d, in force %s", name, code, entity.NPCMeleeMitigation())
		}
		if _, out := c.op("get_settings", nil); out["live"].(map[string]any)["npc_melee_mitigation"] != name {
			t.Errorf("get_settings: %v", out["live"])
		}
		if r, err := config.Load(f.cfg); err != nil || r.World.NPCMeleeMitigation != name {
			t.Fatalf("reload: %v", err)
		}
	}
}
