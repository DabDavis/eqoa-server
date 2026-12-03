package entity

import (
	"os"
	"testing"
	"time"

	"github.com/eqoa/server/internal/database"
)

// The event's Turkey King keeps his hurt while he is up (thanksgiving.go's
// turkeyKeepsHurt): out of a fight he heals nothing, and home from a fight he gave
// up he is not made whole. The controls: the court King at Blackwater (his row,
// no trigger's copy) and another creature's copy heal and refill as before.

// eventKing is a trigger's copy of the King, as SpawnEventNPCFacing makes him.
func eventKing(n *NPC) *NPC {
	n.Name, n.Temporary, n.CopyOf = "Turkey King", true, turkeyKingRow
	return n
}

func TestTheKingHealsNothingOutOfHisFight(t *testing.T) {
	for _, c := range []struct {
		name  string
		make  func(f *aggroFix) *NPC
		keeps bool
	}{
		{"the event's King", func(f *aggroFix) *NPC { return eventKing(f.npc(9800, "", 64, bearBody, 1100, 1000)) }, true},
		{"the court King", func(f *aggroFix) *NPC { return f.npc(turkeyKingRow, "Turkey King", 64, bearBody, 1100, 1000) }, false},
		{"another creature's copy", func(f *aggroFix) *NPC {
			n := f.npc(9801, "quintessence of Veeshan", 64, bearBody, 1100, 1000)
			n.Temporary, n.CopyOf = true, 119599
			return n
		}, false},
	} {
		t.Run(c.name, func(t *testing.T) {
			f := newAggroFix(t, 60)
			f.w.balance = SeedBalance()
			n := c.make(f)
			n.HP, n.MaxHP = 654777, 2000000
			f.inFight(n)
			f.regenFor(n, 3*time.Second)
			f.endFight(n) // the raid wiped
			at, hp := f.regenFor(n, 2*time.Minute)
			if c.keeps {
				if len(at) != 0 || n.HP != 654777 {
					t.Fatalf("healed at %v to %v (now %d); want 654777 kept", at, hp, n.HP)
				}
				return
			}
			if len(at) == 0 || !onTime(at[0], npcCalmFirst) || n.HP != n.MaxHP {
				t.Fatalf("the control heals at %v to %v (now %d); want its first at 10 s and whole", at, hp, n.HP)
			}
		})
	}
}

func TestTheKingIsNotMadeWholeByALeash(t *testing.T) {
	home := func(t *testing.T, king, moved bool) *NPC {
		w := roamWorld(t)
		npc := addNPC(w, 100, "Turkey King", 0, 0, creatureModel, 40)
		if king {
			eventKing(npc)
		} else {
			npc.Name = "phantom"
		}
		npc.MaxHP, npc.HP = 2000000, 654777
		w.mu.Lock()
		defer w.mu.Unlock()
		npc.CurrentEnemy = 1
		if !moved {
			w.giveUpLocked(npc) // gave up where it stood: home already
			return npc
		}
		npc.chase = chaseState{on: true, fromX: 20, fromY: npc.Y, fromZ: 0}
		w.giveUpLocked(npc)
		now := time.Unix(1_800_000_000, 0)
		for i := 0; i < 200 && npc.chase.returning; i++ {
			now = now.Add(100 * time.Millisecond)
			npc.chase.last = now.Add(-100 * time.Millisecond)
			w.homeSystem(now)
		}
		if npc.chase.returning || distXZ(npc.X, npc.Z, 20, 0) > 0.5 {
			t.Fatalf("never home: at (%.2f, %.2f)", npc.X, npc.Z)
		}
		return npc
	}
	for _, moved := range []bool{true, false} {
		if n := home(t, true, moved); n.HP != 654777 {
			t.Errorf("the King home from a leash (moved %v) at %d; want 654777 kept", moved, n.HP)
		}
		if n := home(t, false, moved); n.HP != n.MaxHP {
			t.Errorf("the control home from a leash (moved %v) at %d of %d; want whole", moved, n.HP, n.MaxHP)
		}
	}
}

// With the event's own data: the Leftovers waves he called before a wipe stay
// called, so the raid back on him at 65% meets the 60% wave next, not the three
// above it again at once; his hit points are as the raid left them.
func TestTheKingsWavesStayCalledAcrossAWipe(t *testing.T) {
	file := os.Getenv("EQOA_EVENT_SQL")
	if file == "" {
		t.Skip("requires the selected Heirloom content fixture")
	}
	raw, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	db, err := database.NewSQLite(t.TempDir() + "/raid.db")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err = db.Exec(string(raw)); err != nil {
		t.Fatal(err)
	}
	f := newAggroFix(t, 60)
	w := f.w
	w.LoadNPCs(database.NewNPCStore(db))
	if _, _, err = w.LoadBalance(db); err != nil {
		t.Fatal(err)
	}
	if _, err = w.LoadClassTemplates(db); err != nil {
		t.Fatal(err)
	}
	if _, _, err = w.LoadSpawnOnly(db); err != nil {
		t.Fatal(err)
	}
	id, _, ok := w.SpawnEventNPCFacing("Turkey King", 0, 1000, 10, 1000, 1002, 1000, 0, true)
	if !ok {
		t.Fatal("could not spawn the King")
	}
	king := w.NPCs[id]
	if !king.turkeyKeepsHurt() || king.MaxHP != 2000000 || len(king.tmpl.summons) != 9 {
		t.Fatalf("not the event's King: keeps %v, %d HP, %d summons", king.turkeyKeepsHurt(), king.MaxHP, len(king.tmpl.summons))
	}
	hurt := func(n int) { king.HP -= w.npcTakesLocked(king, n, f.now) }

	f.hit(king, 5)
	hurt(700000) // past 90, 80 and 70%
	if len(w.adds) != 15 || king.HP != 1300000 {
		t.Fatalf("%d adds at %d HP; want 15 at 1300000", len(w.adds), king.HP)
	}

	// the raid wipes: off his list, his fight over, his adds gone with it
	f.endFight(king)
	w.mu.Lock()
	w.aiSystem(f.now)
	w.addsSystem(f.now)
	w.mu.Unlock()
	if king.tfight != nil || len(w.adds) != 0 || king.turkeyWaves != 0b111 {
		t.Fatalf("fight %v, %d adds, waves %b; want over, none, the first three kept", king.tfight != nil, len(w.adds), king.turkeyWaves)
	}
	if at, _ := f.regenFor(king, 2*time.Minute); len(at) != 0 || king.HP != 1300000 {
		t.Fatalf("healed out of his fight at %v to %d; want 1300000 kept", at, king.HP)
	}

	// the raid comes back
	f.hit(king, 5)
	w.mu.Lock()
	w.templatePhasesLocked(king, f.now)
	w.mu.Unlock()
	hurt(1)
	if len(w.adds) != 0 {
		t.Fatalf("back at 65%%: %d adds; want none (90, 80 and 70%% were called)", len(w.adds))
	}
	hurt(99999) // to 60%
	if len(w.adds) != 5 {
		t.Fatalf("at 60%%: %d adds; want the 60%% wave's 5", len(w.adds))
	}
}
