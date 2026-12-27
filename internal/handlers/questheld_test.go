package handlers

import (
	"testing"

	"github.com/eqoa/server/internal/entity"
)

// Petition 7368: a groupmate's kills counted for a player standing at its bind
// point, and the next creatures rose there. Away from the fight, a wave waits;
// back at it, it comes. The control: at the fight, it comes at once.
func TestAWaveWaitsForAPlayerAwayFromTheFight(t *testing.T) {
	f, _, _ := pardonFixture(t)
	if _, err := f.qe.SetCharacterQuest(f.sid, 130, QuestSetStep, 5); err != nil {
		t.Fatal(err)
	}
	x := f.tw.p.X
	killWave := func() {
		wave := f.liveBloodletters()
		if len(wave) != 2 {
			t.Fatalf("%d bloodletters alive, want a wave of two", len(wave))
		}
		for _, b := range wave {
			if !f.tw.w.KillNPCNow(b.ServerID) {
				t.Fatal("a bloodletter could not be killed")
			}
			f.killAt("Froglok Bloodletter", b.ServerID, b.World, b.X, b.Z)
		}
	}
	killWave() // at the fight: the next comes at once
	f.tw.p.X += 5000
	killWave() // at the bind point, far off
	if n := len(f.liveBloodletters()); n != 0 {
		t.Fatalf("away from the fight, %d bloodletters came", n)
	}
	f.qe.respawnLost()
	if n := len(f.liveBloodletters()); n != 0 {
		t.Fatalf("still away, %d bloodletters came", n)
	}
	if k := f.qe.keptHeld(f.sid); len(k) != 1 || k[0].Quest != 130 || k[0].Step != 5 {
		t.Fatalf("held for a restart: %+v", k)
	}
	f.tw.p.X = x
	f.qe.respawnLost()
	if n := len(f.liveBloodletters()); n != 2 {
		t.Fatalf("back at the fight, %d bloodletters came, want a wave of two", n)
	}
	if k := f.qe.keptHeld(f.sid); len(k) != 0 {
		t.Fatalf("made, yet still held: %+v", k)
	}
}

// The same for the next step's creatures, raised by the kill that did the step
// before (the report: Lionell Redrick's step 3).
func TestTheNextStepsCreaturesWaitForAPlayerAwayFromTheFight(t *testing.T) {
	for _, away := range []bool{false, true} {
		f := newQuestFixture(t)
		f.tw.p.HP, f.tw.p.MaxHP = 100, 100
		f.exec(`INSERT INTO quests (questid, name, enabled, giver) VALUES (132, 'Siloths', 1, 'Lionell')`)
		f.exec(`INSERT INTO queststeps (questid, step, kind, target, count, journal) VALUES (132, 1, 'kill', 'a rat', 1, 'Kill it.')`)
		f.exec(`INSERT INTO queststeps (questid, step, kind, target, count, journal, events) VALUES (132, 2, 'kill', 'Siloth knight', 2, 'Kill them.',
			'[{"on":"start","do":"spawn","npc":"Siloth knight","hostile":true,"count":2}]')`)
		f.exec(`INSERT INTO queststeps (questid, step, kind, target, count, journal) VALUES (132, 3, 'talk', 'Lionell', 1, 'Back to him.')`)
		f.qe.Reload()
		f.tw.p.X, f.tw.p.Y, f.tw.p.Z = 14519, 30, 19029
		f.tw.add(1, &entity.NPC{ServerID: 110760, Name: "Siloth knight", HP: 100, MaxHP: 100,
			X: 14600, Y: 30, Z: 19100, SpawnX: 14600, SpawnY: 30, SpawnZ: 19100})
		if _, err := f.qe.SetCharacterQuest(f.sid, 132, QuestGive, 0); err != nil {
			t.Fatal(err)
		}
		copies := func() int {
			n := 0
			for _, c := range f.questCopies() {
				if !c.Dead && c.Name == "Siloth knight" {
					n++
				}
			}
			return n
		}
		x := f.tw.p.X
		if away {
			f.tw.p.X += 5000
		}
		f.killAt("a rat", 901, 0, x, f.tw.p.Z)
		if s, _ := f.progress(132); s != 2 {
			t.Fatalf("away %v: at step %d, want 2", away, s)
		}
		if !away {
			if n := copies(); n != 2 {
				t.Fatalf("at the fight, %d knights came, want 2", n)
			}
			continue
		}
		if n := copies(); n != 0 {
			t.Fatalf("away from the fight, %d knights came", n)
		}
		f.tw.p.X = x
		f.qe.respawnLost()
		if n := copies(); n != 2 {
			t.Fatalf("back at the fight, %d knights came, want 2", n)
		}
	}
}
