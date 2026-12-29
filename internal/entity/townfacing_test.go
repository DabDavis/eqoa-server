package entity

import (
	"testing"
	"time"

	"github.com/eqoa/server/internal/session"
)

// townfacing_test.go: those players talk to face as their rows say (Live
// petition 8014: a spiritmaster stood facing the wall behind them).

// TestABindLeavesTheSpiritmasterFacingAsTheyStand: the bind's cast goes out to
// who sees it and turns nobody.
func TestABindLeavesTheSpiritmasterFacingAsTheyStand(t *testing.T) {
	w := NewWorld()
	w.SessionManager = session.NewManager()
	npc := &NPC{ServerID: 9001, Name: "Spiritmaster Test", NPCType: 0x80, X: 2000, Y: 10, Z: 2000, Facing: 1.5, HP: 1, MaxHP: 1}
	p := &Player{ServerID: 1, Name: "Bound", X: 1990, Y: 10, Z: 1995, Level: 5, HP: 100, MaxHP: 100}
	w.mu.Lock()
	w.putNPCLocked(npc)
	w.Players[p.ServerID] = p
	w.mu.Unlock()
	if !w.NPCVisual(npc.ServerID, p.ServerID, 3*time.Second, 0x08F3B955) {
		t.Fatal("no such spiritmaster")
	}
	if npc.Facing != 1.5 {
		t.Errorf("the bind turned them: facing %v, stood at 1.5", npc.Facing)
	}
	if w.NPCVisual(9999, p.ServerID, time.Second, 1) {
		t.Error("a cast of nobody")
	}
}

// TestARestartFacesTheTownsfolkAsTheirRowsSay: one players talk to that stands
// on its spot comes through a restart facing as its row says; a creature, one
// moved off its spot and one that walks a path keep the way they faced.
func TestARestartFacesTheTownsfolkAsTheirRowsSay(t *testing.T) {
	const turned = float32(2.5)
	cases := []struct {
		name    string
		npcType int
		dx, dz  float32
		path    bool
		back    bool // to the row's facing
	}{
		{"on its spot", 0x80, 0, 0, false, true},
		{"a merchant on its spot", 0x81, 0, 0, false, true},
		{"a creature", 0, 0, 0, false, false},
		{"moved east", 0x80, 3, 0, false, false},
		{"moved south", 0x80, 0, 3, false, false},
		{"on a path", 0x80, 0, 0, true, false},
	}
	for _, c := range cases {
		db := keepNPCDB(t)
		if _, err := db.Exec(`UPDATE npcs SET npc_type = ? WHERE id = ?`, c.npcType, keepGuard); err != nil {
			t.Fatal(err)
		}
		if c.path {
			if _, err := db.Exec(`INSERT INTO npcpaths (npcid, points) VALUES (?, '[{"x":2100,"y":10,"z":2000},{"x":2110,"y":10,"z":2000}]')`, keepGuard); err != nil {
				t.Fatal(err)
			}
		}
		old := keepNPCProcess(t, db)
		npc := old.NPCs[keepGuard]
		row := npc.SpawnFacing
		if row == turned || row != npc.Facing {
			t.Fatalf("%s: the row faces %v, it stands at %v", c.name, row, npc.Facing)
		}
		moveNPC(old, npc, npc.X+c.dx, npc.Y, npc.Z+c.dz, turned)
		kept := keptOf(keepFile(t, old.KeepNPCs()), keepGuard)
		if len(kept) != 1 {
			t.Fatalf("%s: not kept", c.name)
		}
		now := keepNPCProcess(t, db)
		now.RestoreNPCs(kept)
		got, want := now.NPCs[keepGuard], turned
		if c.back {
			want = row
		}
		if got.Facing != want {
			t.Errorf("%s: faces %v after the restart, want %v", c.name, got.Facing, want)
		}
		if got.X != npc.X || got.Z != npc.Z {
			t.Errorf("%s: at (%v, %v), stood at (%v, %v)", c.name, got.X, got.Z, npc.X, npc.Z)
		}
	}
}
