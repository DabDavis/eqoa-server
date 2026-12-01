package gmweb

import (
	"testing"

	"github.com/eqoa/server/internal/database"
	"github.com/eqoa/server/internal/entity"
)

// npcaggroplace's see_invis through the row editor: adding, changing and
// deleting a place row each reach the running world at once, and the setting
// is the same after a restart (a new world loading the table). The catalog
// shows both settings.
func TestAggroPlaceSeeInvisIsLive(t *testing.T) {
	f := newFixture(t)
	c := f.browser()
	c.login("gm")
	npc := f.world.NPCByID(entity.EntityID(502))
	if npc == nil {
		t.Fatal("no NPC 502 in the world")
	}
	if f.world.SeesInvisible(npc) {
		t.Fatal("it sees invisible players before any row")
	}
	code, out := c.op("insert_row", map[string]any{"table": "npcaggroplace",
		"values": map[string]any{"npc_name": npc.Name, "world": 0, "x": 20000, "z": 12000, "radius": 50,
			"aggressive": -1, "see_invis": 1, "note": "the test's"}})
	if code != 200 {
		t.Fatalf("insert: %d %v", code, out)
	}
	if !f.world.SeesInvisible(npc) {
		t.Error("after the insert it doesn't see invisible players")
	}
	var id int64
	if err := f.db.QueryRow(`SELECT id FROM npcaggroplace`).Scan(&id); err != nil {
		t.Fatal(err)
	}
	restart := func() bool {
		w := entity.NewWorld()
		w.LoadNPCs(database.NewNPCStore(f.db))
		if _, err := w.LoadAggroRules(f.db); err != nil {
			t.Fatal(err)
		}
		return w.SeesInvisible(w.NPCByID(entity.EntityID(502)))
	}
	if !restart() {
		t.Error("after a restart the insert's see_invis is lost")
	}
	code, out = c.op("update_row", map[string]any{"table": "npcaggroplace", "key": map[string]any{"id": id},
		"values": map[string]any{"see_invis": 0}})
	if code != 200 {
		t.Fatalf("update: %d %v", code, out)
	}
	if f.world.SeesInvisible(npc) || restart() {
		t.Error("after see_invis 0 it still sees invisible players")
	}
	c.op("update_row", map[string]any{"table": "npcaggroplace", "key": map[string]any{"id": id},
		"values": map[string]any{"see_invis": 1}})
	if !f.world.SeesInvisible(npc) {
		t.Error("back to 1, it doesn't see")
	}
	code, out = c.op("delete_row", map[string]any{"table": "npcaggroplace", "key": map[string]any{"id": id}})
	if code != 200 {
		t.Fatalf("delete: %d %v", code, out)
	}
	if f.world.SeesInvisible(npc) || restart() {
		t.Error("after the delete it still sees invisible players")
	}
	n := catalog["npcaggroplace"]
	if n.Cols["see_invis"].Label == "" || n.Cols["aggressive"].Label == "" {
		t.Errorf("the catalog's npcaggroplace columns: %+v", n.Cols)
	}
}
