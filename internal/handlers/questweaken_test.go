package handlers

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/eqoa/server/internal/database"
	"github.com/eqoa/server/internal/entity"
)

func corpseQuestFixture(t *testing.T) (*questFixture, *entity.NPC, int) {
	t.Helper()
	f := newQuestFixture(t)
	f.qe.Stop()
	f.tw.p.HP, f.tw.p.MaxHP = 100, 100
	potion := f.pattern("Corpse Potion", 1)
	calidux := &entity.NPC{ServerID: 121675, Name: "Calidux", HP: 100, MaxHP: 100, SpawnX: 25404, SpawnY: 54, SpawnZ: 15725}
	f.tw.add(1, calidux)
	source := &entity.NPC{ServerID: 122657, Name: "An Ancient Corpse", Level: 62, HP: 100, MaxHP: 100,
		SpawnX: 25403, SpawnY: 54, SpawnZ: 15728, X: 25403, Y: 54, Z: 15728}
	f.tw.w.NPCs[source.ServerID] = source
	f.tw.w.SpatialIndex.Insert(source.ServerID, source.X, source.Z)
	f.tw.w.SetSpawnOnly(map[string]bool{database.NPCClassKey(source.Name): true})
	f.exec(`INSERT INTO quests (questid,name,enabled,giver) VALUES (101101,'Calidux''s Betrayal',1,'Calidux')`)
	evs, err := json.Marshal([]database.QuestEvent{
		{On: database.EventStart, Do: database.EventSpawn, NPC: source.Name,
			X: source.X, Y: source.Y, Z: source.Z, Group: true, Minutes: 20, UnweakenedHPPercent: 200,
			RetryNPC: "Calidux", RetryMinutes: 30},
		{On: database.EventNear, Do: database.EventWeaken, NPC: source.Name, RequiredItem: potion,
			Text: "The potion weakens the corpse.", X: source.X, Y: source.Y, Z: source.Z, Radius: 35},
	})
	if err != nil {
		t.Fatal(err)
	}
	if problems := database.EventProblems(string(evs), true); len(problems) != 0 {
		t.Fatal(problems)
	}
	f.exec(`INSERT INTO queststeps (questid,step,kind,target,events) VALUES (101101,1,'kill',?,?)`, source.Name, string(evs))
	if err := f.qe.Reload(); err != nil {
		t.Fatal(err)
	}
	if _, err := f.qe.SetCharacterQuest(f.sid, 101101, QuestGive, 0); err != nil {
		t.Fatal(err)
	}
	f.qe.respawnLost()
	f.msgs()
	return f, calidux, potion
}

func TestCorpsePotionWeakensOnlyBeforeThePull(t *testing.T) {
	for _, engaged := range []bool{false, true} {
		name := "potion before pull"
		if engaged {
			name = "potion after pull"
		}
		t.Run(name, func(t *testing.T) {
			f, _, potion := corpseQuestFixture(t)
			spawns := f.questCopies()
			if len(spawns) != 1 || f.tw.w.NPCFighting(spawns[0].ServerID) {
				t.Fatalf("expected one idle quest spawn, got %v", spawns)
			}
			boss := spawns[0]
			unweakened := boss.MaxHP
			f.qe.checkNear(time.Now())
			if boss.MaxHP != unweakened {
				t.Fatal("approach applied the effect with an empty inventory")
			}
			f.at(25503, 15725)
			f.qe.checkNear(time.Now())
			f.at(25403, 15725)
			f.own(potion, 1)
			if engaged {
				if _, reason := f.tw.w.QuestAttack(boss.Name, f.tw.p); reason != "" {
					t.Fatal(reason)
				}
			}
			f.qe.checkNear(time.Now())
			want := unweakened / 2
			if engaged {
				want = unweakened
			}
			if boss.MaxHP != want || boss.HP != want {
				t.Fatalf("corpse has %d/%d HP, want %d/%d", boss.HP, boss.MaxHP, want, want)
			}
			msgs := f.msgs()
			popup := false
			for _, m := range msgs {
				popup = popup || strings.HasPrefix(m, "ask#") && strings.Contains(m, "The potion weakens the corpse.")
			}
			if popup == engaged {
				t.Fatalf("weaken popup = %v, already engaged = %v", popup, engaged)
			}
			if chat := hasMsg(msgs, "chat:The potion weakens the corpse."); chat != popup {
				t.Fatalf("weaken chat line = %v, popup = %v: %q", chat, popup, msgs)
			}
			if hasMsg(msgs, "chat:An Ancient Corpse is already weakened.") {
				t.Fatalf("an unweakened corpse was called weakened: %q", msgs)
			}
		})
	}
}

// TestCorpsePotionSaysWhenAlreadyWeakened: a carrier who comes near again
// after the potion took is told so in chat, and nothing more is done to the
// corpse (Heirloom, 2026-12-07: the second walk up was silent).
func TestCorpsePotionSaysWhenAlreadyWeakened(t *testing.T) {
	f, _, potion := corpseQuestFixture(t)
	boss := f.questCopies()[0]
	unweakened := boss.MaxHP
	f.own(potion, 1)
	f.at(25403, 15725)
	f.qe.checkNear(time.Now())
	if msgs := f.msgs(); boss.MaxHP != unweakened/2 || !hasMsg(msgs, "chat:The potion weakens the corpse.") {
		t.Fatalf("first approach: %d/%d HP, messages %q", boss.HP, boss.MaxHP, msgs)
	}
	f.at(25503, 15725)
	f.qe.checkNear(time.Now())
	f.at(25403, 15725)
	f.qe.checkNear(time.Now())
	msgs := f.msgs()
	if !hasMsg(msgs, "chat:An Ancient Corpse is already weakened.") {
		t.Fatalf("second approach said nothing of the weakened corpse: %q", msgs)
	}
	if strings.Contains(strings.Join(msgs, " "), "The potion weakens the corpse.") {
		t.Fatalf("second approach weakened it again: %q", msgs)
	}
	if boss.MaxHP != unweakened/2 || boss.HP != unweakened/2 {
		t.Fatalf("corpse has %d/%d HP after the second approach, want %d", boss.HP, boss.MaxHP, unweakened/2)
	}
}

func TestCorpseRetryNeedsCaliduxAndWaits(t *testing.T) {
	f, calidux, _ := corpseQuestFixture(t)
	f.qe.spawns[f.sid][0].until = time.Now().Add(-time.Second)
	f.qe.expireSpawns()
	f.qe.respawnLost()
	if f.liveCopies() != 0 {
		t.Fatal("expired encounter came back before the report")
	}
	if !f.qe.Talk(f.tw.s, f.tw.p, calidux) {
		t.Fatal("Calidux did not take the report")
	}
	saved := f.qe.keepSpawnRetries(f.sid)
	if len(saved) != 1 || time.Until(saved[0].At) < 29*time.Minute {
		t.Fatalf("expected a 30-minute wait, got %v", saved)
	}
	delete(f.qe.spawns, f.sid)
	f.qe.restoreSpawnRetries(f.sid, saved)
	f.qe.respawnLost()
	if f.liveCopies() != 0 {
		t.Fatal("spawn returned while its delay was still running")
	}
	f.qe.spawns[f.sid][0].retryAt = time.Now().Add(-time.Second)
	f.qe.respawnLost()
	if f.liveCopies() != 1 || len(f.qe.keepSpawnRetries(f.sid)) != 0 {
		t.Fatal("ready retry did not produce exactly one fresh encounter")
	}
}

func TestCorpsePotionOnlyWeakensThePartysEncounter(t *testing.T) {
	f, _, potion := corpseQuestFixture(t)
	f.own(potion, 1)
	spawn := f.qe.spawns[f.sid]
	boss := f.tw.w.NPCByID(spawn[0].id)
	unweakened := boss.MaxHP
	mate := &entity.Player{CharServerID: f.sid + 1000, Name: "The other route"}
	spawn[0].quest = 101038
	f.qe.spawns[mate.CharServerID] = spawn
	delete(f.qe.spawns, f.sid)
	f.qe.checkNear(time.Now())
	if boss.MaxHP != unweakened {
		t.Fatal("an unrelated questor weakened someone else's boss")
	}
	f.at(25503, 15725)
	f.qe.checkNear(time.Now())
	f.at(25403, 15725)
	f.qe.mates = func(*entity.Player) []*entity.Player { return []*entity.Player{f.tw.p, mate} }
	f.qe.checkNear(time.Now())
	if boss.MaxHP != unweakened/2 {
		t.Fatal("a party member on the other route could not weaken the shared boss")
	}
}

func TestCaliduxAttacksAfterSoulHandIn(t *testing.T) {
	f, calidux, _ := corpseQuestFixture(t)
	soul := f.pattern("Ancient Corpse's Soul", 1)
	f.exec(`INSERT INTO queststeps (questid,step,kind,target,items,events)
		VALUES (101101,2,'give','Calidux',?,'[{"on":"done","do":"attack","npc":"Calidux"}]'),
		       (101101,3,'kill','Calidux','','')`, soul)
	if err := f.qe.Reload(); err != nil {
		t.Fatal(err)
	}
	if _, err := f.qe.SetCharacterQuest(f.sid, 101101, QuestSetStep, 2); err != nil {
		t.Fatal(err)
	}
	f.qe.Talk(f.tw.s, f.tw.p, calidux)
	if f.tw.w.NPCFighting(calidux.ServerID) {
		t.Fatal("Calidux attacked without a soul")
	}
	f.own(soul, 1)
	taken := f.qe.Talk(f.tw.s, f.tw.p, calidux)
	f.waitOver()
	if !taken || !f.tw.w.NPCFighting(calidux.ServerID) || f.held(soul) != 0 {
		t.Fatal("the soul hand-in did not consume the soul and start the fight")
	}
}

func TestCorpsePotionCreditsTheOldMandatoryGlandHandIn(t *testing.T) {
	f, _, potion := corpseQuestFixture(t)
	q := f.qe
	boss := f.questCopies()[0]
	unweakened := boss.MaxHP
	q.mu.Lock()
	defer q.mu.Unlock()
	c := q.chars[f.sid]
	cq := c.quests[101101]
	cq.Step = 3
	s := &q.spawns[f.sid][0]
	s.step = cq.Step
	event := database.QuestEvent{NPC: boss.Name, RequiredItem: potion, LegacyHandInStep: 1, Text: "Weakened"}
	cq.Picks = "1:0" // chose to fight without a potion after the update
	q.weakenSpawnLocked(f.tw.s, f.tw.p, c, cq.QuestID, cq.Step, event)
	if boss.MaxHP != unweakened {
		t.Fatal("a new questor without the potion was credited with an old hand-in")
	}
	cq.Picks = "" // paid the previously mandatory gland
	q.weakenSpawnLocked(f.tw.s, f.tw.p, c, cq.QuestID, cq.Step, event)
	if boss.MaxHP != unweakened/2 {
		t.Fatal("the old gland hand-in failed to preserve credit for a potion")
	}
}
