package handlers

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/eqoa/server/internal/config"
	"github.com/eqoa/server/internal/database"
	"github.com/eqoa/server/internal/tauntadd"
)

// /tauntadd: any GM sees the value; a change is an admin's (a GM below is refused and nothing
// changes); a value out of range is refused; an admin's change applies at once and is written to
// the config; a player is answered as an unknown command.
func TestTauntAddCommand(t *testing.T) {
	c, gs, _, ps, _ := gmWorld(t)
	c.h.SetAccessLevels(levels{1: 2, 2: 0, 3: 1})
	dir := t.TempDir()
	db, err := database.NewSQLite(filepath.Join(dir, "game.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	db.Exec(`INSERT OR IGNORE INTO accountinfo (accountid, username) VALUES (1, 'testadmin'), (3, 'testgm')`)
	path := filepath.Join(dir, "config.yaml")
	os.WriteFile(path, []byte("world:\n  start_level: 1\n"), 0o600)
	cfg, _ := config.LoadOrDefault(path)
	ctl, err := tauntadd.New(c.gw, db, cfg, path, "Alpha")
	if err != nil {
		t.Fatal(err)
	}
	SetTauntAddControl(ctl, 2)
	t.Cleanup(func() { SetTauntAddControl(nil, 0) })

	c.say(gs, "/tauntadd")
	saysFly(t, gs, "Taunts on Alpha: 0")
	gs.Queue().GetPending()

	os3, _ := c.join(3, "OtherGm", 25020, 15020, 0)
	os3.SetAccountID(3)
	c.say(os3, "#tauntadd 150")
	saysFly(t, os3, "a change is an admin's")
	if c.gw.PlayerTauntAddPct() != 0 {
		t.Fatal("a GM below admin changed it")
	}

	for _, bad := range []string{"99", "301", "1.5", "x"} {
		c.say(gs, "/tauntadd "+bad)
		gs.Queue().GetPending()
		if c.gw.PlayerTauntAddPct() != 0 {
			t.Fatalf("/tauntadd %s changed it to %d", bad, c.gw.PlayerTauntAddPct())
		}
	}

	c.say(gs, "#tauntadd 175")
	saysFly(t, gs, "Taunts on Alpha are now 175")
	if c.gw.PlayerTauntAddPct() != 175 {
		t.Fatalf("value %d, want 175", c.gw.PlayerTauntAddPct())
	}
	if cfg2, err := config.Load(path); err != nil || cfg2.World.PlayerTauntAddPct != 175 {
		t.Errorf("the config file holds %v (%v), want 175", cfg2.World.PlayerTauntAddPct, err)
	}
	gs.Queue().GetPending()
	c.say(gs, "/tauntadd 0")
	if c.gw.PlayerTauntAddPct() != 0 {
		t.Errorf("/tauntadd 0 left %d", c.gw.PlayerTauntAddPct())
	}

	c.say(ps, "/tauntadd 150")
	saysFly(t, ps, "Unrecognized command")
	if c.gw.PlayerTauntAddPct() != 0 {
		t.Error("a player changed it")
	}
}
