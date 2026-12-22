package gmweb

import (
	"strings"
	"testing"
	"time"

	"github.com/eqoa/server/internal/config"
	"github.com/eqoa/server/internal/database"
)

func TestAFKXPOp(t *testing.T) {
	f := newFixture(t)
	now := time.Now()
	row := func(char, account int, name string, pet int64) database.AFKXPRow {
		return database.AFKXPRow{Character: char, Account: account, Name: name, Class: 1, Level: 50, Since: now.Add(-time.Hour), Last: now,
			Kills: 3, PetKills: 2, XP: pet + 5, PetXP: pet, Group: 4, GroupAway: 4}
	}
	if err := f.db.SaveAFKXP([]database.AFKXPRow{row(1, 1, "Little", 10), row(2, 1, "Lots", 900), row(3, 3, "Exempt", 5000)}, now); err != nil {
		t.Fatal(err)
	}
	if err := f.db.SetAutomationExempt(3, []string{"afk_loot"}, true, "", "boss", now); err != nil {
		t.Fatal(err)
	}
	got := runOp(t, f, testGM, "afk_xp", `{}`)
	if i, j := strings.Index(got, "Lots"), strings.Index(got, "Little"); i < 0 || j < i || strings.Contains(got, "Exempt") || !strings.Contains(got, `"minutes":60`) {
		t.Fatalf("the list: %s", got)
	}
	if got := runOp(t, f, testGM, "afk_xp", `{"least":61}`); strings.Contains(got, "Lots") {
		t.Errorf("least 61: %s", got)
	}
	if got := runOp(t, f, testGM, "afk_xp", `{"limit":1}`); strings.Contains(got, "Little") || !strings.Contains(got, `"more":true`) {
		t.Errorf("limit 1: %s", got)
	}
}

// The rule is an admin's, in force at once and kept in config.yaml.
func TestAFKSettingsAreLive(t *testing.T) {
	f := newFixture(t)
	c, gm := f.browser(), f.browser()
	c.login("boss")
	gm.login("gm")
	if code, _ := gm.op("update_settings", map[string]any{"afk_loot_block": true}); code != 403 {
		t.Fatalf("a GM changed it: %d", code)
	}
	if code, out := c.op("update_settings", map[string]any{"afk_minutes": 15, "afk_loot_block": true}); code != 200 {
		t.Fatalf("update: %d %v", code, out)
	}
	_, out := c.op("get_settings", nil)
	if live := out["live"].(map[string]any); live["afk_minutes"] != float64(15) || live["afk_loot_block"] != true {
		t.Errorf("live: %v", live)
	}
	r, err := config.Load(f.cfg)
	if err != nil || r.World.AFKMinutes == nil || *r.World.AFKMinutes != 15 || !r.World.AFKLootBlock {
		t.Fatalf("reload: %v", err)
	}
	if code, _ := c.op("update_settings", map[string]any{"afk_minutes": 241}); code != 400 {
		t.Errorf("241 taken: %d", code)
	}
	// 0 turns it off and stays off after a restart, unlike unset
	c.op("update_settings", map[string]any{"afk_minutes": 0})
	if r, _ := config.Load(f.cfg); r.World.AFKMinutes == nil || *r.World.AFKMinutes != 0 {
		t.Error("0 was not kept")
	}
}
