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

// batMarks is the hunt marks of the fixture's player, as the client reads them.
func (f *questFixture) batMarks(t *testing.T) (bats, others []questMark) {
	t.Helper()
	f.qe.mu.Lock()
	defer f.qe.mu.Unlock()
	marks, ok := f.qe.marksLocked(f.qe.lookAt(f.tw.s), f.tw.p, f.qe.namedLocked(f.sid, "Talker"), time.Now())
	if !ok {
		t.Fatal("the player is not in the world")
	}
	for _, m := range decodeMarks(t, encodeQuestMarks(marks)) {
		if m.kind == markHunt {
			bats = append(bats, m)
		} else {
			others = append(others, m)
		}
	}
	return bats, others
}

// A player on the hunt has a mark at every place the bats may be at, up or not,
// each saying it is a rotation; one not on it, or past it, has none, and none of
// the other marks is left out for them.
func TestTheBatHuntMarksEveryPlace(t *testing.T) {
	f := batQuest(t)
	f.tw.p.HP, f.tw.p.MaxHP = 100, 100
	f.tw.add(2, &entity.NPC{ServerID: 702, Name: "Dockmaster Yarnning", SpawnX: 25500, SpawnY: 54.1, SpawnZ: 15700})
	f.tw.add(3, &entity.NPC{ServerID: 703, Name: "Dockmaster Killeron", SpawnX: 5000, SpawnY: 54.1, SpawnZ: 5000})
	f.tw.w.NPCs[703].World = 2
	if err := f.qe.Reload(); err != nil {
		t.Fatal(err)
	}
	var camps []database.BatCamp
	for i := 1; i <= 21; i++ {
		camps = append(camps, database.BatCamp{Ord: i, Chain: 1 + i%3, Name: "camp", NPC: "Desmodus bat", X: float32(1000 * i), Z: 5000, Bats: 1, HuntMinutes: 150, UpMinutes: 40, GapMinutes: 5})
	}
	f.tw.w.SetBatCamps(camps)
	bats, before := f.batMarks(t)
	if len(bats) != 0 {
		t.Fatalf("%d marks without the quest", len(bats))
	}
	if _, err := f.qe.SetCharacterQuest(f.sid, 95, QuestGive, 0); err != nil {
		t.Fatal(err)
	}
	bats, others := f.batMarks(t)
	at := map[float32]bool{}
	for _, m := range bats {
		at[m.x] = true
		if len(m.quests) != 1 || m.npc != "Desmodus bat (ROTATION)" || m.quests[0].line != batCampLine || m.quests[0].detail != "1 of 21 possible spawns" {
			t.Fatalf("a mark says %+v", m)
		}
	}
	if len(at) != 21 {
		t.Fatalf("%d places marked of 21", len(at))
	}
	if len(others) < len(before)-1 { // the quest taken is no longer offered
		t.Errorf("%d other marks, %d before", len(others), len(before))
	}
	// from another continent: the places still, and who travels to theirs
	f.tw.p.World, f.tw.p.X, f.tw.p.Z = 2, 5000, 5000
	bats, others = f.batMarks(t)
	way := slices.ContainsFunc(others, func(m questMark) bool { return m.kind == markWay && m.npc == "Dockmaster Killeron" })
	if len(bats) != 21 || !way {
		t.Errorf("from another continent: %d places, a way %v: %+v", len(bats), way, others)
	}
	f.bat(true)
	if bats, _ := f.batMarks(t); len(bats) != 0 {
		t.Errorf("%d marks once infected", len(bats))
	}
}

// The bats' places are past the set's bounds: they push no other mark out.
func TestTheBatsPlacesPushNoMarkOut(t *testing.T) {
	long := strings.Repeat("a", maxMarkText)
	var plain, bats []questMark
	for i := 0; i < 40; i++ {
		plain = append(plain, questMark{kind: markTake, npc: long, quests: []markQuest{{name: long, line: long, detail: long}}})
	}
	for i := 0; i < 21; i++ {
		bats = append(bats, questMark{kind: markHunt, turns: true, npc: "Desmodus bat (ROTATION)", quests: []markQuest{{name: "q", line: batCampLine, detail: batCampNote(21)}}})
	}
	alone := len(decodeMarks(t, encodeQuestMarks(plain)))
	if got := len(decodeMarks(t, encodeQuestMarks(append(bats, plain...)))); got != alone+21 {
		t.Errorf("%d marks with the bats, %d without", got, alone)
	}
}

// The hunt is a carrier's only while there are camps.
func TestTheBatHuntIsACarriers(t *testing.T) {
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
