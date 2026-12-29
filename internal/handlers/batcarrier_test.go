package handlers

import (
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/eqoa/server/internal/database"
	"github.com/eqoa/server/internal/entity"
)

// batQuest is the vampires' first quest with its hunt of five bats, given to the
// fixture's character, in a world with a bat camp.
func batQuest(t *testing.T) *questFixture {
	t.Helper()
	f := newQuestFixture(t)
	f.exec(`INSERT INTO quests (questid, name, enabled, giver) VALUES (95, 'Razeal Has Won', 1, 'Malsis')`)
	f.exec(`INSERT INTO queststeps (questid, step, kind, target, count, journal, events) VALUES (95, 1, 'kill', 'Desmodus bat', 5, 'Hunt desmodus bats.', '[{"on":"done","do":"vampire"}]')`)
	f.exec(`INSERT INTO queststeps (questid, step, kind, target, journal) VALUES (95, 2, 'talk', 'Grindal', 'Have Grindal look you over.')`)
	f.exec(`INSERT INTO quests (questid, name, enabled, giver, source) VALUES (96, 'The Brand', 1, 'Malsis', 'EQOA-Data Weres/werehunter/brand (tools/import_quests.py)')`)
	f.exec(`INSERT INTO queststeps (questid, step, kind, target, journal) VALUES (96, 1, 'talk', 'Grindal', 'Be branded.')`)
	f.exec(`INSERT INTO quests (questid, name, enabled, giver) VALUES (97, 'Pest Control', 1, 'Malsis')`)
	f.exec(`INSERT INTO queststeps (questid, step, kind, target, count, journal) VALUES (97, 1, 'kill', 'Desmodus bat', 3, 'Kill bats.')`)
	if err := f.qe.Reload(); err != nil {
		t.Fatal(err)
	}
	f.tw.w.SetBatCamps([]database.BatCamp{{Ord: 1, Name: "one", NPC: "Desmodus bat", Bats: 1, HuntMinutes: 150, UpMinutes: 40, GapMinutes: 5}})
	return f
}

func (f *questFixture) bat(carrier bool) {
	f.qe.killed(entity.KillCredit{NPCName: "Desmodus bat", NPCID: 801, Died: time.Now(), BatCamps: true, BatCarrier: carrier,
		Players: []entity.KillPlayer{{Session: f.tw.s, ServerID: f.sid, Name: "Talker"}}})
}

// Where there are camps no number of other bats infects, and the carrier alone does it,
// at once; a quest that only wants bats killed counts every one of them.
func TestOnlyTheCarrierInfects(t *testing.T) {
	f := batQuest(t)
	for _, id := range []int{95, 97} {
		if _, err := f.qe.SetCharacterQuest(f.sid, id, QuestGive, 0); err != nil {
			t.Fatal(err)
		}
	}
	for i := 0; i < 7; i++ {
		f.bat(false)
	}
	if s, n := f.progress(95); s != 1 || n != 0 || f.tw.p.Vampire {
		t.Fatalf("seven bats: step %d, %d counted, a vampire %v", s, n, f.tw.p.Vampire)
	}
	if s, _ := f.progress(97); s == 1 {
		t.Error("the other bat quest did not count its bats")
	}
	f.bat(true)
	if v, _ := f.db.IsVampire(f.sid); !v || !f.tw.p.Vampire {
		t.Error("the carrier did not infect")
	}
	if s, _ := f.progress(95); s != 2 {
		t.Errorf("after the carrier the step is %d", s)
	}
}

// The carrier infects nobody the giver did not send, nor one who has the werehunters'
// brand by then.
func TestTheCarrierInfectsOnlyTheFlaggedAndClean(t *testing.T) {
	f := batQuest(t)
	f.bat(true)
	if v, _ := f.db.IsVampire(f.sid); v || f.tw.p.Vampire {
		t.Fatal("infected without the quest")
	}
	f.finishAll(96)
	if _, err := f.qe.SetCharacterQuest(f.sid, 95, QuestGive, 0); err != nil {
		t.Fatal(err)
	}
	f.msgs()
	f.bat(true)
	if v, _ := f.db.IsVampire(f.sid); v || f.tw.p.Vampire {
		t.Error("a werehunter was infected")
	}
	if got := strings.Join(f.msgs(), "|"); !strings.Contains(got, "does not take hold") {
		t.Errorf("the werehunter was told %q", got)
	}
}

// The hunt is never marked on the map while there are camps.
func TestTheBatHuntIsNotMarked(t *testing.T) {
	f := batQuest(t)
	st := &database.QuestStep{Kind: database.StepKill, Target: "Desmodus bat", Events: []database.QuestEvent{{On: "done", Do: database.EventVampire}}}
	if !f.qe.carrierHunt(st) {
		t.Error("the hunt is no carrier's with camps")
	}
	f.tw.w.SetBatCamps(nil)
	if f.qe.carrierHunt(st) {
		t.Error("the hunt is a carrier's with no camps")
	}
}

func TestBatCampLines(t *testing.T) {
	now := time.Now()
	peak, tomb := database.BatCamp{Ord: 3, Name: "Widow's Peak NE", X: 1, Y: 2, Z: 3}, database.BatCamp{Ord: 4, Name: "Tomb"}
	got := batCampLines([]entity.BatCampStatus{
		{Chain: 1, Camp: peak, Up: true, Until: now.Add(90 * time.Second), Bats: 5, Carrier: 12, Next: tomb, NextAt: now.Add(6 * time.Minute)},
		{Chain: 2, Next: peak, NextAt: now.Add(time.Minute)}}, 41, now)
	want := []string{"#batcamp: 41 minutes hunted since the last carrier",
		"3 Widow's Peak NE, world 0 at 1, 2, 3: 5 bats, carrier 12, 1m30s left", "  next: 4 Tomb, world 0 at 0, 0, 0, in 6m0s",
		"none up", "  next: 3 Widow's Peak NE, world 0 at 1, 2, 3, in 1m0s"}
	if !slices.Equal(got, want) {
		t.Errorf("%q", got)
	}
}
