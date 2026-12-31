package handlers

import (
	"testing"
	"time"

	"github.com/eqoa/server/internal/database"
	"github.com/eqoa/server/internal/entity"
)

// waitOver is a turn of the world once every quest attacker's wait is over
// (entity/questwait.go).
func (f *questFixture) waitOver() {
	f.tw.w.Tick(time.Now().Add(questRestartWait + time.Second))
}

// The attackers a conversation brings stand questSpawnWait, those of a kill or
// of a place reached none (Live petition 6368).
func TestOnlyAConversationsAttackersWait(t *testing.T) {
	step := func(n int, kind string) database.QuestStep { return database.QuestStep{Step: n, Kind: kind} }
	qu := &database.Quest{Steps: []database.QuestStep{step(1, database.StepTalk), step(2, database.StepKill), step(3, database.StepLoot),
		step(5, database.StepGive), step(4, database.StepReach)}}
	for _, c := range []struct {
		step int // its place in Steps
		on   string
		want time.Duration
	}{
		{0, database.EventStart, questSpawnWait}, // the quest just taken of its giver
		{0, database.EventDone, questSpawnWait},  // talked to
		{1, database.EventStart, questSpawnWait}, // the talk before it done
		{1, database.EventDone, 0},               // a kill
		{2, database.EventStart, 0},              // a kill before it
		{3, database.EventStart, 0},              // step 5's: the place reached, step 4, before it
		{3, database.EventDone, questSpawnWait},  // handed in
		{4, database.EventDone, 0},               // a place reached
	} {
		if got := talkWait(qu, &qu.Steps[c.step], c.on); got != c.want {
			t.Errorf("step %d's %s: %v, want %v", qu.Steps[c.step].Step, c.on, got, c.want)
		}
	}
}

// A place reached that says so in a window holds the next step's attackers as a
// talk does (Slagbreath ticket 8735, Goran's beasts); a say or a popup among
// the events that bring them does too.
func TestAWindowsAttackersWait(t *testing.T) {
	spawn := database.QuestEvent{On: database.EventStart, Do: database.EventSpawn}
	popup := database.QuestEvent{On: database.EventDone, Do: database.EventPopup}
	qu := &database.Quest{Steps: []database.QuestStep{
		{Step: 1, Kind: database.StepReach, Events: []database.QuestEvent{popup}},
		{Step: 2, Kind: database.StepLoot, Events: []database.QuestEvent{spawn}},
		{Step: 3, Kind: database.StepKill, Events: []database.QuestEvent{spawn}},
		{Step: 4, Kind: database.StepReach, Events: []database.QuestEvent{spawn, {On: database.EventStart, Do: database.EventSay}}},
	}}
	for _, c := range []struct {
		step int
		want time.Duration
	}{{1, questSpawnWait}, {2, 0}, {3, questSpawnWait}} {
		if got := talkWait(qu, &qu.Steps[c.step], database.EventStart); got != c.want {
			t.Errorf("step %d's start: %v, want %v", qu.Steps[c.step].Step, got, c.want)
		}
	}
}

// A wave that follows a kill comes at the player at once, in the fight he is in.
func TestAKillsNextWaveDoesNotWait(t *testing.T) {
	f := newQuestFixture(t)
	f.tw.p.HP, f.tw.p.MaxHP = 100, 100
	f.tw.add(5, &entity.NPC{ServerID: 706, Name: "Bloodletter", NPCType: 0x80, MaxHP: 100, SpawnX: 26000, SpawnY: 54.1, SpawnZ: 15000})
	f.exec(`INSERT INTO quests (questid, name, enabled, giver) VALUES (82, 'Waves', 1, 'Malsis')`)
	f.exec(`INSERT INTO queststeps (questid, step, kind, target, count, journal, events) VALUES (82, 1, 'kill', 'Bloodletter', 2, 'Kill them.',
		'[{"on":"start","do":"spawn","npc":"Bloodletter","hostile":true}]')`)
	f.exec(`INSERT INTO queststeps (questid, step, kind, target, journal) VALUES (82, 2, 'talk', 'Malsis', 'Return.')`)
	f.qe.Reload()
	if _, err := f.qe.SetCharacterQuest(f.sid, 82, QuestGive, 0); err != nil {
		t.Fatal(err)
	}
	live := func() *entity.NPC {
		for _, n := range f.tw.w.NPCs {
			if n.QuestSpawn && !n.Dead {
				return n
			}
		}
		return nil
	}
	first := live()
	if first == nil || first.CurrentEnemy != 0 {
		t.Fatalf("the first: %v, want one standing its wait", first)
	}
	first.Dead, first.DeathTime = true, time.Now()
	f.qe.mu.Lock()
	qu := f.qe.cat.byID[82]
	f.qe.nextWaveLocked(f.tw.p, f.qe.chars[f.sid], qu, qu.Step(1), first.ServerID, 1)
	f.qe.mu.Unlock()
	next := live()
	if next == nil || next.CurrentEnemy != f.tw.p.ServerID {
		t.Fatalf("the next wave: %v, want one at the player at once", next)
	}
}
