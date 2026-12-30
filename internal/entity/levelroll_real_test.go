package entity

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/eqoa/server/internal/database"
)

// The level draw over a real server's rows (EQOA_REAL_DB names its database; a copy is opened):
// no town's guard, raid boss, named creature, NPC one talks to or row of the first yards leaves
// its row's level, tens of thousands of camps' creatures vary, and it says how long the start's
// draw takes. Skipped without a database: none is in this repository.
func TestTheLevelDrawOverARealWorld(t *testing.T) {
	if os.Getenv("EQOA_REAL_DB") == "" {
		t.Skip("EQOA_REAL_DB names a server database")
	}
	w := realWorld(t)
	data, err := os.ReadFile(os.Getenv("EQOA_REAL_DB"))
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "rules.db")
	if err := os.WriteFile(path, data, 0o600); err != nil {
		t.Fatal(err)
	}
	db, err := database.NewSQLite(path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := w.LoadSocialRules(db); err != nil {
		t.Fatal(err)
	}
	if err := w.LoadRaidBossCombat(db); err != nil {
		t.Fatal(err)
	}
	if _, _, err := w.LoadSpawnOnly(db); err != nil {
		t.Fatal(err)
	}
	if _, err := w.LoadClassTemplates(db); err != nil {
		t.Fatal(err)
	}
	w.SetLevelSpread(1)
	if _, err := w.LoadLevelRanges(db); err != nil {
		t.Fatal(err)
	}
	began := time.Now()
	c := w.RollLevels()
	t.Logf("%d of %d vary, %d under and %d over, in %v", c.Vary, c.Of, c.Under, c.Above, time.Since(began).Round(time.Microsecond))
	if c.Vary < 20000 {
		t.Errorf("%d vary, want tens of thousands", c.Vary)
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	guards, first, bosses := 0, 0, 0
	for _, npc := range w.NPCs {
		if low, _ := npc.huntRhinoBand(); low != 0 {
			continue // its own band (huntrhino.go)
		}
		guard, boss, yard := w.townGuardLocked(npc), npc.raidBossCombat(), npc.ownLevel() < levelRollFrom
		if guard {
			guards++
		}
		if boss {
			bosses++
		}
		if yard {
			first++
		}
		if d := npc.Level - npc.ownLevel(); d < -1 || d > 1 || d != 0 && (guard || boss || yard || npc.NPCType&0x80 != 0 || npc.SpawnOnly || npc.World > rollLands) {
			t.Errorf("%q (row %d, world %d) at %d, its row's %d: guard %v, boss %v", npc.Name, npc.ServerID, npc.World, npc.Level, npc.ownLevel(), guard, boss)
		}
	}
	t.Logf("%d guards, %d raid bosses, %d rows under level %d, all at their rows' levels", guards, bosses, first, levelRollFrom)
	if guards == 0 || bosses == 0 {
		t.Errorf("no guard or no boss read (%d, %d): nothing was checked", guards, bosses)
	}
	// the drawing of a life's level at a return, thousands a minute at most
	began = time.Now()
	n := 0
	for _, npc := range w.NPCs {
		if n++; n > 20000 {
			break
		}
		w.rollLevelLocked(npc)
	}
	t.Logf("a return's draw: %v each", time.Since(began)/20000)
}
