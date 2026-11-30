package gmweb

import (
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/eqoa/server/internal/config"
	"github.com/eqoa/server/internal/tauntadd"
)

// The taunt setting (world.player_taunt_add_pct) is an admin's, live and kept: unset it is 0; a GM
// may not change it; out of range (99, 301, a fraction) is refused with nothing changed; the
// admin's change is the world's at once, shown by get_settings, written to config.yaml (which loads
// it again), audited and told to the GMs in the game; 0 sets it back. The OpenAPI description
// carries it.
func TestTauntAddSettingIsLive(t *testing.T) {
	f := newFixture(t)
	ctl, err := tauntadd.New(f.world, f.db, f.s.d.Config, "", "Alpha")
	if err != nil {
		t.Fatal(err)
	}
	var told []string
	ctl.SetTell(func(line string) { told = append(told, line) })
	f.s.d.TauntAdd = ctl

	gm := f.browser()
	gm.login("gm")
	_, out := gm.op("get_settings", nil)
	if live, _ := out["live"].(map[string]any); live["player_taunt_add_pct"] != float64(0) {
		t.Errorf("get_settings before: %v", live)
	}
	if code, _ := gm.op("update_settings", map[string]any{"player_taunt_add_pct": 150}); code != 403 || f.world.PlayerTauntAddPct() != 0 {
		t.Fatalf("a GM changed it: %d", code)
	}
	c := f.browser()
	c.login("boss")
	for _, bad := range []any{99, 301, -1, 150.5, "150"} {
		if code, out := c.op("update_settings", map[string]any{"player_taunt_add_pct": bad}); code != 400 {
			t.Errorf("%v: %d %v, want refused", bad, code, out)
		}
	}
	if f.world.PlayerTauntAddPct() != 0 || len(told) != 0 {
		t.Fatalf("a refusal changed it: %d, %v", f.world.PlayerTauntAddPct(), told)
	}
	if code, out := c.op("update_settings", map[string]any{"player_taunt_add_pct": 175}); code != 200 {
		t.Fatalf("update: %d %v", code, out)
	}
	if f.world.PlayerTauntAddPct() != 175 || len(told) != 1 || !strings.Contains(told[0], "Alpha") {
		t.Errorf("after the change: %d, told %v", f.world.PlayerTauntAddPct(), told)
	}
	_, out = c.op("get_settings", nil)
	if live, _ := out["live"].(map[string]any); live["player_taunt_add_pct"] != float64(175) {
		t.Errorf("get_settings after: %v", live)
	}
	if reloaded, err := config.Load(f.cfg); err != nil || reloaded.World.PlayerTauntAddPct != 175 {
		t.Fatalf("reload: %v %d", err, reloaded.World.PlayerTauntAddPct)
	}
	var after string
	f.db.QueryRow(`SELECT COALESCE(after, '') FROM gm_audit WHERE action = 'settings' ORDER BY id DESC LIMIT 1`).Scan(&after)
	if !strings.Contains(after, `"player_taunt_add_pct":175`) {
		t.Errorf("the audit's after: %s", after)
	}
	// another setting saved with the same value tells no one again
	if code, _ := c.op("update_settings", map[string]any{"boon_xp_pct": 300, "player_taunt_add_pct": 175}); code != 200 || len(told) != 1 {
		t.Errorf("an unchanged value told the GMs again: %v", told)
	}
	if code, _ := c.op("update_settings", map[string]any{"player_taunt_add_pct": 0}); code != 200 || f.world.PlayerTauntAddPct() != 0 {
		t.Errorf("back to 0: %d, %d", code, f.world.PlayerTauntAddPct())
	}

	resp, err := http.Get(f.ts.URL + "/api/openapi.json")
	if err != nil {
		t.Fatal(err)
	}
	spec, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if !strings.Contains(string(spec), "player_taunt_add_pct") {
		t.Error("the OpenAPI description lacks player_taunt_add_pct")
	}
}
