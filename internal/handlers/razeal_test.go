package handlers

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/eqoa/server/internal/database"
	"github.com/eqoa/server/internal/entity"
)

func TestRazealRaidClocksAndCleanup(t *testing.T) {
	for _, victory := range []bool{true, false} {
		name := "timeout"
		if victory {
			name = "late victory"
		}
		t.Run(name, func(t *testing.T) {
			w := newTrigWorld(t)
			zpSet(w, "razeal")
			roof := w.standing("Razeal Moloch")
			roof.X, roof.Y, roof.Z = 4931, 193.9, 6981
			roof.SpawnX, roof.SpawnY, roof.SpawnZ = roof.X, roof.Y, roof.Z
			for i, name := range []string{"Mist of Razeal", "Spawning Mist", "Death Mist"} {
				id := entity.EntityID(9900 + i)
				w.gw.NPCs[id] = &entity.NPC{ServerID: id, Name: name, HP: 1000, MaxHP: 1000, Level: 68,
					World: 5, X: 5335, Y: 336.3, Z: 7495, SpawnOnly: true}
			}
			gs, guide := w.join(10, "Summoner", 5000, 6800, 5)
			if _, err := w.e.FireNamed(roof.Name, TriggerFirer{Name: guide.Name, Player: guide, Sess: gs, Quiet: true}); err != nil {
				t.Fatal(err)
			}
			if roof.HiddenUntil.IsZero() {
				t.Fatal("the castle contact is still visible")
			}
			guide.Class = 9
			if !w.e.Talk(gs, guide, w.first("Grave of the Tank")) || w.alive("Grave of the Healer") != 0 {
				t.Fatal("a healer advanced the tank's grave")
			}
			for _, grave := range []struct {
				name  string
				class int
			}{
				{"Grave of the Tank", 0}, {"Grave of the Healer", 9},
				{"Grave of the Caster", 13}, {"Grave of the Melee", 5},
			} {
				guide.Class = grave.class
				npc := w.first(grave.name)
				if npc == nil || !w.e.Talk(gs, guide, npc) {
					t.Fatalf("%s did not answer class %d", grave.name, grave.class)
				}
			}
			if post := w.first("Summoning Post"); post == nil || !w.e.Talk(gs, guide, post) {
				t.Fatal("the fourth grave did not open the post")
			}
			rs, raider := w.join(11, "Raider", 5335, 7495, 5)
			raider.Y = 336.3
			if w.alive("Mist of Razeal") != 8 || w.alive("Razeal Raid Teleporter") != 1 {
				t.Fatal("the post did not open the raid")
			}
			dormant := w.first("Razeal Moloch")
			if dormant == nil || dormant.NPCType&0x80 == 0 || !w.e.Talk(rs, raider, dormant) {
				t.Fatal("the island's Razeal is not a hail to start the fight")
			}
			w.at(8 * time.Second)
			boss := w.first("Razeal Moloch")
			if boss == nil || boss == dormant || !boss.EventAggro || w.alive("Spawning Mist") != 6 {
				t.Fatal("the island's hail did not activate the boss and his combat mists")
			}

			fightDeadline := 20 * time.Minute
			cleanup := fightDeadline
			w.at(fightDeadline - time.Second)
			mist := w.first("Spawning Mist")
			if mist == nil {
				t.Fatal("combat mists vanished before the fight deadline")
			}
			w.kill(mist)
			w.e.Killed(entity.KillCredit{NPCName: mist.Name, NPCID: mist.ServerID, World: mist.World, X: mist.X, Z: mist.Z})
			if w.alive(mist.Name) != 7 {
				t.Fatal("a combat mist's death did not create two replacement mists")
			}
			if victory {
				w.kill(boss)
				w.at(fightDeadline - time.Second)
				cleanup = fightDeadline - time.Second + 10*time.Minute
				if got := strings.Join(yellow(t, rs), "\n"); !strings.Contains(got, "ten minutes") {
					t.Fatalf("victory had no loot warning: %q", got)
				}
				w.at(cleanup - time.Second)
				if w.alive("Razeal Raid Teleporter") != 1 || w.alive("Death Mist") != 0 || w.gw.NPCs[boss.ServerID] == nil {
					t.Fatal("a late kill lost its portal or corpse before the full victory window")
				}
			}
			w.at(cleanup)
			if w.alive("Death Mist") != 8 || w.alive("Razeal Raid Teleporter") != 0 || w.alive(mist.Name) != 0 {
				t.Fatal("the clock ended without clearing the portal and combat mists")
			}
			w.at(cleanup + 2*time.Minute)
			if w.alive("Death Mist") != 0 || w.e.BusyNamed(roof.Name) || !roof.HiddenUntil.IsZero() {
				t.Fatal("the island did not reset for another run")
			}
			if raider.X != 4899 || raider.Z != 7049 {
				t.Fatalf("the island was not evacuated: %.1f, %.1f", raider.X, raider.Z)
			}
		})
	}
}

func TestRazealKillQuestRetriesFromRoof(t *testing.T) {
	f := newQuestFixture(t)
	f.qe.Stop()
	e := NewTriggerEngine(f.db, f.tw.w, f.tw.mgr, f.inv)
	triggerEngine.Store(e)
	t.Cleanup(func() { triggerEngine.CompareAndSwap(e, nil) })
	f.exec(`INSERT INTO gmtriggers (slot, name, world, x, y, z, steps) VALUES
		(120, 'Razeal Moloch', 5, 4931, 193.9, 6981, '[{"do":"lock","lock":"razeal"},{"do":"wait","seconds":1200}]')`)
	if err := e.Reload(); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(filepath.Join("..", "..", "tools", "quests", "data", "razeal.json"))
	if err != nil {
		t.Fatal(err)
	}
	var seed struct {
		Quests []struct {
			Steps []database.QuestStep
		}
	}
	if err := json.Unmarshal(data, &seed); err != nil {
		t.Fatal(err)
	}
	st := seed.Quests[1].Steps[0]
	events, err := json.Marshal(st.Events)
	if err != nil {
		t.Fatal(err)
	}
	f.exec(`INSERT INTO quests (questid, name, enabled, giver, repeatable) VALUES (101443, 'Destroy Razeal', 1, 'Razeal Moloch', 1)`)
	f.exec(`INSERT INTO queststeps (questid, step, kind, target, journal, world, x, y, z, radius, height, events)
		VALUES (101443, 1, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`, st.Kind, st.Target, st.Journal, st.World, st.X, st.Y, st.Z, st.Radius, st.Height, string(events))
	if err := f.qe.Reload(); err != nil {
		t.Fatal(err)
	}
	f.tw.p.World, f.tw.p.HP, f.tw.p.MaxHP = 5, 100, 100
	f.at(st.X, st.Z)
	f.tw.p.Y = st.Y
	f.qe.checkNear(time.Now())
	if e.BusyNamed("Razeal Moloch") {
		t.Fatal("a player with no Razeal quest woke the raid")
	}
	if _, err := f.qe.SetCharacterQuest(f.sid, 101443, QuestGive, 0); err != nil {
		t.Fatal(err)
	}
	f.tw.p.Y = st.Y - 20
	f.qe.checkNear(time.Now())
	if e.BusyNamed("Razeal Moloch") {
		t.Fatal("the floor below Razeal woke the raid")
	}
	f.tw.p.Y = st.Y
	f.qe.checkNear(time.Now())
	if !e.BusyNamed("Razeal Moloch") {
		t.Fatal("the active objective did not wake the raid from the roof")
	}
	e.StopRuns(120)
	f.qe.checkNear(time.Now())
	if e.BusyNamed("Razeal Moloch") {
		t.Fatal("a character who stayed on the roof immediately woke a second run")
	}
	f.at(5335, 7495)
	f.qe.checkNear(time.Now())
	f.at(st.X, st.Z)
	f.qe.checkNear(time.Now())
	if !e.BusyNamed("Razeal Moloch") {
		t.Fatal("returning to the roof with the original objective did not restart the raid")
	}
	f.killAt("Razeal Moloch", 9876, 5, 5335, 7495)
	if _, done := f.progress(101443); done != 1 {
		t.Fatal("the arena kill did not complete the active objective")
	}
}
