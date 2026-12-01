package handlers

import (
	"fmt"
	"testing"
	"time"

	"github.com/eqoa/server/internal/database"
	"github.com/eqoa/server/internal/entity"
)

// The third isle of rain's cave (the owner's board answer of 2026-12-01): its
// boss's death opens the cave's way out at once, an essence of rain at the
// cavern's edge for fifteen minutes, and brings its guardian behind the pillar
// for thirty, each under a lock, so a second death while either stands adds no
// second one; the guardian's own death opens nothing any more. The names here
// are made up; the steps are the data's, with a made-up row and words.

const (
	r3Boss     = "cave wurm"
	r3Guardian = "pillar brute"
	r3ExitRow  = entity.EntityID(9300)
)

// r3Steps are the two triggers' steps as the data writes them (the exit a copy
// of its own spawn-only row, by its row key, at the cavern's edge).
var r3Steps = map[string]string{
	"Pillar Brute": `[{"do":"lock","lock":"pillar brute"},{"do":"spawn","npc":"Pillar Brute","hostile":true,"spread":1.0,"minutes":30}]`,
	"Cave Exit Opens": fmt.Sprintf(`[{"do":"lock","lock":"cave exit"},{"do":"spawn","npc":"#%d","spread":0.01,"minutes":15,"world":4,"x":4265.7,"y":-67.5,"z":4707.0},`+
		`{"do":"broadcast","text":"As the wurm falls, an essence of rain wakes at the cavern's edge."}]`, r3ExitRow),
}

func r3World(t *testing.T) (*trigWorld, *entity.NPC, *entity.NPC) {
	t.Helper()
	w := newTrigWorld(t)
	slot := 900
	for _, name := range []string{"Pillar Brute", "Cave Exit Opens"} {
		g := database.GMTrigger{Slot: slot, Name: name, Scope: "near", World: 4, Steps: r3Steps[name]}
		if probs := database.TriggerProblems(g); len(probs) > 0 {
			t.Fatalf("%s: %v", name, probs)
		}
		radius := float32(60)
		if name == "Cave Exit Opens" {
			radius = 100
		}
		w.setAt(slot, name, "near", radius, 4, 4318, -69, 4700, r3Steps[name], true)
		slot++
	}
	for _, trig := range []string{"Pillar Brute", "Cave Exit Opens"} {
		if _, err := w.db.Exec(`INSERT INTO npcdeath (name, trigger, chance) VALUES (?, ?, 100)`, database.NPCClassKey(r3Boss), trig); err != nil {
			t.Fatal(err)
		}
	}
	if err := w.e.Reload(); err != nil {
		t.Fatal(err)
	}
	// the templates: the guardian's spawn-only row behind the pillar, the
	// exit's spawn-only row (renamed an essence of rain), another essence of
	// rain elsewhere on the isle that must not be the one copied
	w.gw.NPCs[9299] = &entity.NPC{ServerID: 9299, Name: "Pillar Brute", HP: 1000, MaxHP: 1000, Level: 62,
		X: 4318, Y: -69, Z: 4700, SpawnX: 4318, SpawnY: -69, SpawnZ: 4700, World: 4, SpawnOnly: true}
	w.gw.NPCs[r3ExitRow] = &entity.NPC{ServerID: r3ExitRow, Name: "essence of rain", HP: 100, MaxHP: 100, Level: 60, NPCType: 128,
		X: 4265.7, Y: -67.5, Z: 4707.0, SpawnX: 4265.7, SpawnY: -67.5, SpawnZ: 4707.0, World: 4, SpawnOnly: true}
	w.gw.NPCs[9290] = &entity.NPC{ServerID: 9290, Name: "essence of rain", HP: 100, MaxHP: 100, Level: 60, NPCType: 128,
		X: 4638.6, Y: 119.7, Z: 4655.2, SpawnX: 4638.6, SpawnY: 119.7, SpawnZ: 4655.2, World: 4}
	boss := &entity.NPC{ServerID: 9301, Name: r3Boss, HP: 1000, MaxHP: 1000, Level: 60,
		X: 4303.1, Y: -68.8, Z: 4706.5, SpawnX: 4303.1, SpawnY: -68.8, SpawnZ: 4706.5, World: 4}
	w.gw.NPCs[boss.ServerID] = boss
	return w, boss, w.gw.NPCs[9299]
}

func TestTheCaveBossesDeathOpensTheWayOutAndBringsTheGuardian(t *testing.T) {
	w, boss, _ := r3World(t)
	w.e.Killed(entity.KillCredit{NPCName: boss.Name, NPCID: boss.ServerID})
	w.at(time.Second)
	if n := w.alive("Pillar Brute"); n != 1 {
		t.Fatalf("her death brought %d guardians, want 1", n)
	}
	g := w.first("Pillar Brute")
	if dist2(g.X, g.Z, 4318, 4700) > 4 {
		t.Errorf("the guardian stands at (%.1f, %.1f), want behind the pillar (4318, 4700)", g.X, g.Z)
	}
	exits := w.alive("essence of rain")
	ex := w.first("essence of rain")
	if exits != 1 || ex == nil {
		t.Fatalf("her death opened %d ways out, want 1", exits)
	}
	if ex.World != 4 || dist2(ex.SpawnX, ex.SpawnZ, 4265.7, 4707.0) > 0.25 {
		t.Errorf("the way out stands at (%.2f, %.2f) world %d, want (4265.7, 4707.0)", ex.SpawnX, ex.SpawnZ, ex.World)
	}
	if pass, _ := skyPassOf(ex); pass == nil || pass.To != "the fourth isle of rain" || pass.Back != skyRain3Arrival {
		t.Errorf("the way out is not the cave's passage: %+v", pass)
	}

	// she rises and falls again inside the fifteen minutes: one of each still
	w.e.Killed(entity.KillCredit{NPCName: boss.Name, NPCID: boss.ServerID})
	w.at(5 * time.Minute)
	if w.alive("Pillar Brute") != 1 || w.alive("essence of rain") != 1 {
		t.Fatalf("a second death: %d guardians, %d ways out", w.alive("Pillar Brute"), w.alive("essence of rain"))
	}
	w.at(14 * time.Minute)
	if w.alive("essence of rain") != 1 {
		t.Fatal("the way out went inside its fifteen minutes")
	}
	w.at(15*time.Minute + 2*time.Second)
	if w.alive("essence of rain") != 0 {
		t.Fatal("the way out outlived its fifteen minutes")
	}
	if w.alive("Pillar Brute") != 1 {
		t.Fatal("the guardian went with the way out")
	}
	// a death after the way out closed, the guardian still up: the way out again, no second guardian
	w.e.Killed(entity.KillCredit{NPCName: boss.Name, NPCID: boss.ServerID})
	w.at(16 * time.Minute)
	if w.alive("essence of rain") != 1 || w.alive("Pillar Brute") != 1 {
		t.Fatalf("after the way out closed: %d ways out, %d guardians", w.alive("essence of rain"), w.alive("Pillar Brute"))
	}
	w.at(30*time.Minute + 2*time.Second)
	if w.alive("Pillar Brute") != 0 {
		t.Fatal("the guardian outlived his thirty minutes")
	}
}

// The guardian's own death opens no way out any more (its death row is gone);
// its keys are on its corpse, as ever (loot, not a trigger).
func TestTheCaveGuardiansDeathOpensNothing(t *testing.T) {
	w, boss, _ := r3World(t)
	w.e.Killed(entity.KillCredit{NPCName: boss.Name, NPCID: boss.ServerID})
	w.at(time.Second)
	g := w.first("Pillar Brute")
	w.at(16 * time.Minute) // the boss's way out closed
	if w.alive("essence of rain") != 0 {
		t.Fatal("the way out still stands")
	}
	w.e.Killed(entity.KillCredit{NPCName: g.Name, NPCID: g.ServerID})
	w.at(17 * time.Minute)
	if n := w.alive("essence of rain"); n != 0 {
		t.Fatalf("the guardian's death opened %d ways out", n)
	}
}

// The cave's essence of rain: until the black gem is turned in (step 4 of
// the chain), it takes the player, key or none, out to the isle's arrival,
// the group by it along, no key taken and no step done; with the gem turned
// in, a Key of Torrents (or its old name) takes the player on to the fourth
// isle and does the essence's step; one who finished the chain needs the key.
func TestTheCavesEssenceTakesThePlayerOutUntilTheGemIsTurnedIn(t *testing.T) {
	r := newSkyRig(t)
	r.essence("cave", "essence of rain", 4265.7, -67.5, 4707.0)
	r.group()
	r.on(r.pa, 101303, 4)
	r.own(r.pa, "Rain Key 3", 20)
	r.by("cave")
	r.talk(r.anna, r.npcs["cave"])
	got := r.msgs(r.anna)
	if !hasMsg(got, `chat:essence of rain: the light takes you back to the third isle of rain: "The Necrologist of Rain" is not done there yet. Your key stays with you.`) ||
		!hasMsg(got, "teleport") {
		t.Fatalf("the way out at step 4: %q", got)
	}
	if r.pa.X != 4397.54 || r.pa.Y != 110.80 || r.pa.Z != 4559.93 {
		t.Errorf("Anna landed at (%.2f, %.2f, %.2f), want the isle's arrival", r.pa.X, r.pa.Y, r.pa.Z)
	}
	if n := r.held(r.pa, "Rain Key 3"); n != 20 {
		t.Errorf("Anna holds %d keys, want all 20", n)
	}
	if s, _ := r.step(r.pa, 101303); s != 4 {
		t.Errorf("Anna's step: %d, want 4 still", s)
	}
	if cora := r.msgs(r.cora); !hasMsg(cora, "chat:essence of rain takes the group to the third isle of rain.") || r.pc.Z != r.pa.Z {
		t.Errorf("Cora was not taken along: %q", cora)
	}

	// someone not on the chain, no key: out to the arrival too, not left in the cave
	r.by("cave")
	r.talk(r.cora, r.npcs["cave"])
	if got := r.msgs(r.cora); !hasMsg(got, `chat:essence of rain: the light takes you back to the third isle of rain: "The Necrologist of Rain" is not done there yet.`) ||
		!hasMsg(got, "teleport") || r.pc.X != 4397.54 {
		t.Errorf("a keyless helper: %q at (%.1f, %.1f)", got, r.pc.X, r.pc.Z)
	}

	// the gem turned in: on to the fourth isle, the key kept, the step done
	r.on(r.pa, 101303, 5)
	forgetQuestChar(r.pa)
	r.by("cave")
	r.talk(r.anna, r.npcs["cave"])
	if got := r.msgs(r.anna); !hasMsg(got, "teleport") || r.pa.X != 4242.0 || r.pa.Z != 4305.3 || r.held(r.pa, "Rain Key 3") != 20 {
		t.Errorf("at step 5: %q at (%.1f, %.1f), %d keys", got, r.pa.X, r.pa.Z, r.held(r.pa, "Rain Key 3"))
	}
	if s, _ := r.step(r.pa, 101303); s != 6 {
		t.Errorf("the essence's step: %d, want 6", s)
	}

	// finished the chain once, no key: it wants the key, as every essence does
	if _, err := r.db.Exec(`UPDATE charquests SET step = 0, done = 1 WHERE serverid = ? AND questid = 101303`, r.pc.CharServerID); err != nil {
		t.Fatal(err)
	}
	if _, err := r.db.Exec(`INSERT OR IGNORE INTO charquests (serverid, questid, step, done, slot) VALUES (?, 101303, 0, 1, 3)`, r.pc.CharServerID); err != nil {
		t.Fatal(err)
	}
	if err := Quests().Reload(); err != nil {
		t.Fatal(err)
	}
	forgetQuestChar(r.pc)
	r.by("cave")
	r.talk(r.cora, r.npcs["cave"])
	if got := r.msgs(r.cora); !hasMsg(got, "box:The essence of rain wants a Key of Torrents before it will take you on.") || hasMsg(got, "teleport") {
		t.Errorf("a finished chain without the key: %q", got)
	}
}

// The other essences of rain are as they were: the second isle's still takes
// its key to the third isle's arrival (the spot the cave's essence now sends a
// player back to), and an essence of the name a passage does not place is dim.
func TestTheOtherEssencesOfRainAreAsTheyWere(t *testing.T) {
	r := newSkyRig(t)
	r.essence("cave", "essence of rain", 4265.7, -67.5, 4707.0)
	r.essence("nowhere", "essence of rain", 4000, 100, 4400)
	r.on(r.pa, 101302, 5)
	r.own(r.pa, "Rain Key 2", 1)
	if _, err := r.db.Exec(`INSERT OR REPLACE INTO charquests (serverid, questid, step, slot) VALUES (?, 101302, 5, 2)`, r.pa.CharServerID); err != nil {
		t.Fatal(err)
	}
	pass, _ := skyPassOf(r.npcs["rain2"])
	if pass == nil || pass.To != "the third isle of rain" || pass.At.X != skyRain3Arrival.At.X || pass.At.Z != skyRain3Arrival.At.Z {
		t.Fatalf("the second isle's passage: %+v", pass)
	}
	if p, named := skyPassOf(r.npcs["nowhere"]); p != nil || !named {
		t.Errorf("an essence of rain no passage places: %+v, %v", p, named)
	}
	if p, _ := skyPassOf(r.npcs["cave"]); p == nil || p.Back == nil || p.Steps[0] != [2]int{101303, 5} {
		t.Errorf("the cave's essence: %+v", p)
	}
	if p, _ := skyPassOf(r.npcs["portal"]); p == nil || p.Back != skyRain3Arrival {
		t.Errorf("the old portal's name (carried over a restart): %+v", p)
	}
}

// The hut's step 4 now gives one Key of Torrents for the gem (data: its
// rewarditems). A player who already holds one gets a second on the stack;
// one with a full pack still hands the gem in, its record making the room.
func TestTheGemsHandInGivesTheKeyEvenWithAFullPackOrOneHeld(t *testing.T) {
	for _, tc := range []struct {
		name    string
		keyHeld int
	}{{"full pack", 0}, {"one held, full pack", 1}} {
		t.Run(tc.name, func(t *testing.T) {
			f, kellina := roomQuest(t)
			gem := f.pattern("black gem", 1)
			key := f.pattern("Key of Torrents", 999)
			f.exec(`UPDATE queststeps SET items = ?, rewarditems = ? WHERE questid = 10010 AND step = 2`, fmt.Sprintf("%d*1", gem), fmt.Sprintf("%d*1", key))
			f.qe.ReloadQuests()
			if tc.keyHeld > 0 {
				f.own(key, tc.keyHeld)
			}
			f.own(gem, 1)
			f.fill(40)
			m := f.handIn(kellina)
			if !hasMsg(m, "box:"+questFinished) {
				t.Fatalf("the hand-in waited: %q", m)
			}
			if f.held(gem) != 0 || f.held(key) != tc.keyHeld+1 {
				t.Errorf("gem %d key %d, want 0 %d", f.held(gem), f.held(key), tc.keyHeld+1)
			}
		})
	}
}
