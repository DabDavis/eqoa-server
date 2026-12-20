package handlers

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/eqoa/server/internal/database"
	"github.com/eqoa/server/internal/entity"
	"github.com/eqoa/server/internal/session"
)

// A talk followed by a hunt. Exercise both places the opening spawns
// can be written, with a non-hostile copy and a pop-up in between.
func readWaveFixture(t *testing.T) (*questFixture, KeptReadWave) {
	t.Helper()
	f := newQuestFixture(t)
	f.tw.p.HP, f.tw.p.MaxHP = 100, 100
	f.tw.add(5, &entity.NPC{ServerID: 707, Name: "creation", HP: 100, MaxHP: 100, SpawnX: 25404, SpawnY: 54, SpawnZ: 15725})
	f.tw.add(6, &entity.NPC{ServerID: 708, Name: "observer", HP: 100, MaxHP: 100, SpawnX: 25405, SpawnY: 54, SpawnZ: 15725})
	f.exec(`INSERT INTO quests (questid,name,enabled,giver) VALUES(100353,'Reading',1,'Malsis')`)
	f.exec(`INSERT INTO queststeps (questid,step,kind,target,journal,says,events) VALUES
        (100353,5,'talk','Kellina','Talk.','Watch carefully.',
        '[{"on":"done","do":"spawn","npc":"creation","hostile":true,"count":2,"group":true},{"on":"done","do":"popup","text":"Look out!"},{"on":"done","do":"spawn","npc":"observer"}]'),
        (100353,6,'kill','creation','Fight.','',
        '[{"on":"start","do":"spawn","npc":"creation","hostile":true,"world":0,"x":25412,"y":54,"z":15740,"group":true}]'),
        (100353,7,'talk','Kellina','Return.','','')`)
	if err := f.qe.Reload(); err != nil {
		t.Fatal(err)
	}
	if _, err := f.qe.SetCharacterQuest(f.sid, 100353, QuestSetStep, 5); err != nil {
		t.Fatal(err)
	}
	f.msgs()
	before := time.Now()
	if !f.qe.TalkStep(f.tw.s, f.tw.p, "Kellina", 0) {
		t.Fatal("talk did not advance")
	}
	after := time.Now()
	f.want(f.msgs(), "box:Kellina: Watch carefully.")
	if step, _ := f.progress(100353); step != 6 {
		t.Fatalf("step %d, want 6 immediately", step)
	}
	waves := f.qe.keepReadWaves(f.sid)
	if len(waves) != 1 || waves[0].Due.Before(before.Add(15*time.Second)) || waves[0].Due.After(after.Add(15*time.Second)) {
		t.Fatalf("deadline %+v", waves)
	}
	if a := f.questCopies(); len(a) != 1 || a[0].Name != "observer" {
		t.Fatal("only the observer should be present while reading")
	}
	return f, waves[0]
}

func TestQuestReadWaveTimingAndCredit(t *testing.T) {
	f, w := readWaveFixture(t)
	f.qe.releaseReadWaves(w.Due.Add(-time.Nanosecond))
	if len(f.questCopies()) != 1 {
		t.Fatal("early wave")
	}
	f.qe.releaseReadWaves(w.Due)
	f.qe.releaseReadWaves(w.Due.Add(time.Minute))
	var nearby, placed int
	var id entity.EntityID
	for _, n := range f.questCopies() {
		if n.Name == "observer" {
			continue
		}
		if n.CurrentEnemy != f.tw.p.ServerID {
			t.Fatal("lost hostility")
		}
		id = n.ServerID
		if n.X == 25412 && n.Z == 15740 {
			placed++
		} else if entity.DistanceBetween(f.tw.p, n) < 10 {
			nearby++
		}
	}
	if placed != 1 || nearby != 2 || len(f.questCopies()) != 4 || len(f.qe.keepReadWaves(f.sid)) != 0 {
		t.Fatalf("nearby %d, fixed %d", nearby, placed)
	}
	f.killFor("creation", id)
	if step, _ := f.progress(100353); step != 7 {
		t.Fatalf("kill left step at %d", step)
	}
}

func TestQuestReadWaveCancelled(t *testing.T) {
	for _, action := range []string{QuestGiveUp, QuestReset, QuestComplete, QuestSetStep} {
		t.Run(action, func(t *testing.T) {
			f, w := readWaveFixture(t)
			if _, err := f.qe.SetCharacterQuest(f.sid, w.Quest, action, 7); err != nil {
				t.Fatal(err)
			}
			f.qe.releaseReadWaves(w.Due)
			if len(f.questCopies()) != 0 || len(f.qe.keepReadWaves(f.sid)) != 0 {
				t.Fatal("a cancelled wave survived")
			}
		})
	}
}

func TestQuestReadWaveRestartAndDeath(t *testing.T) {
	f, w := readWaveFixture(t)
	b, err := json.Marshal(f.qe.keepReadWaves(f.sid))
	if err != nil {
		t.Fatal(err)
	}
	var kept []KeptReadWave
	if err := json.Unmarshal(b, &kept); err != nil {
		t.Fatal(err)
	}
	f.qe.mu.Lock()
	f.qe.readWaves = nil
	f.qe.mu.Unlock()
	f.qe.restoreReadWaves(f.sid, kept)
	f.qe.releaseReadWaves(w.Due.Add(-time.Millisecond))
	f.tw.p.HP = 0
	f.qe.releaseReadWaves(w.Due)
	if len(f.questCopies()) != 1 {
		t.Fatal("early wave or spawn on dead player")
	}
	f.tw.p.HP = 100
	f.qe.releaseReadWaves(w.Due.Add(time.Second))
	if len(f.questCopies()) != 4 {
		t.Fatal("missed wave on return")
	}
}

func TestQuestReadWaveGroupRecheck(t *testing.T) {
	f, w := readWaveFixture(t)
	mate := &entity.Player{ServerID: 2009, CharServerID: f.sid + 1000, Name: "Mate"}
	id, _, ok := f.tw.w.SpawnNPCCopy("creation", 25416, 54, 15742, 0, 0)
	if !ok {
		t.Fatal("no mate copy")
	}
	f.qe.mu.Lock()
	f.qe.mates = func(*entity.Player) []*entity.Player { return []*entity.Player{f.tw.p, mate} }
	f.qe.spawns[mate.CharServerID] = []questSpawn{{id: id, quest: w.Quest, step: w.Step, group: true, npc: "creation", until: time.Now().Add(time.Minute)}}
	f.qe.mu.Unlock()
	f.qe.releaseReadWaves(w.Due)
	if len(f.questCopies()) != 1 {
		t.Fatal("created a second wave despite mate's spawn")
	}
}

func TestQuestReadWaveLogout(t *testing.T) {
	f, w := readWaveFixture(t)
	q := f.qe
	q.mu.Lock()
	q.sessionOf = func(uint32) *session.Session { return nil }
	q.mu.Unlock()
	q.releaseReadWaves(w.Due)
	q.expireSpawns()
	if len(f.questCopies()) != 0 || len(q.keepReadWaves(f.sid)) != 0 {
		t.Fatal("left a wave or timer behind after logout")
	}
}

func TestQuestReadWaveMateRecovery(t *testing.T) {
	f, _ := siliskorFixture(t)
	q := f.qe
	mate := &entity.Player{ServerID: 2009, CharServerID: f.sid + 1000, Name: "Mate"}
	q.mu.Lock()
	q.mates = func(*entity.Player) []*entity.Player { return []*entity.Player{f.tw.p, mate} }
	q.chars[f.sid].quests[130].Step = 2
	q.queueReadWaveLocked(mate.CharServerID, 130, 2, 2)
	q.mu.Unlock()
	f.tw.p.X, f.tw.p.Z = 25418, 15738
	q.respawnLost()
	if liveSiliskors(f) != 0 {
		t.Fatal("recovery bypassed mate's reading time")
	}
	q.mu.Lock()
	q.clearSpawnsLocked(mate.CharServerID, 130, 0)
	q.mu.Unlock()
	q.respawnLost()
	if liveSiliskors(f) != 1 {
		t.Fatal("recovery did not resume after cancellation")
	}
}

func TestQuestReadWaveRecoveryAndSurvival(t *testing.T) {
	for _, kind := range []string{"kill", "survive"} {
		t.Run(kind, func(t *testing.T) {
			f := newQuestFixture(t)
			f.tw.p.HP, f.tw.p.MaxHP = 100, 100
			n := &entity.NPC{ServerID: 707, Name: "trial creature", HP: 100, MaxHP: 100, SpawnX: 25404, SpawnY: 54, SpawnZ: 15725, X: 25404, Y: 54, Z: 15725}
			f.tw.add(5, n)
			f.tw.w.SetSpawnOnly(map[string]bool{database.NPCClassKey(n.Name): true})
			f.exec(`INSERT INTO quests (questid,name,enabled,giver) VALUES(101312,'Trial',1,'Malsis')`)
			f.exec(`INSERT INTO queststeps (questid,step,kind,target,count,journal,events) VALUES
             (101312,2,?,'trial creature',30,'Hold out.',
             '[{"on":"start","do":"popup","text":"Read this."},{"on":"start","do":"spawn","npc":"trial creature","hostile":true,"count":6,"keep":true}]')`, kind)
			if err := f.qe.Reload(); err != nil {
				t.Fatal(err)
			}
			if _, err := f.qe.SetCharacterQuest(f.sid, 101312, QuestGive, 2); err != nil {
				t.Fatal(err)
			}
			f.qe.respawnLost()
			f.qe.checkSurvive()
			progress := func() int {
				f.qe.mu.Lock()
				defer f.qe.mu.Unlock()
				return f.qe.chars[f.sid].quests[101312].Count
			}
			if progress() != 0 || len(f.questCopies()) != 0 {
				t.Fatal("early recovery or shortened trial")
			}
			waves := f.qe.keepReadWaves(f.sid)
			if len(waves) != 1 {
				t.Fatal("missing wave")
			}
			f.qe.releaseReadWaves(waves[0].Due)
			f.qe.respawnLost()
			f.qe.checkSurvive()
			if len(f.questCopies()) != 6 {
				t.Fatalf("got %d copies", len(f.questCopies()))
			}
			if count := progress(); kind == "survive" && count != 1 {
				t.Fatalf("trial count %d", count)
			}
		})
	}
}
