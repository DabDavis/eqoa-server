package handlers

import (
	"fmt"
	"strings"
	"testing"

	"github.com/eqoa/server/internal/entity"
)

// roomQuest is the quest fixture with the pincers quest taken and its talk
// step done: Kellina wants two pincers for a Smoldering Aura (and 430
// experience). It returns her object id.
func roomQuest(t *testing.T) (*questFixture, uint32) {
	t.Helper()
	f := newQuestFixture(t)
	malsis := f.tw.add(1, &entity.NPC{ServerID: 701, Name: "Malsis", SpawnX: 25403.5, SpawnY: 54.1, SpawnZ: 15725.5})
	kellina := f.tw.add(2, &entity.NPC{ServerID: 702, Name: "Kellina", SpawnX: 25404, SpawnY: 54.1, SpawnZ: 15726})
	f.tw.talk(malsis)
	f.tw.pick(boxID(f.msgs()), 0)
	f.msgs()
	f.tw.talk(kellina)
	f.msgs()
	if s, _ := f.progress(10010); s != 2 {
		t.Fatalf("at step %d, want 2", s)
	}
	return f, kellina
}

// fill puts records of a filler item that does not stack in the pack until
// it holds n records.
func (f *questFixture) fill(n int) int {
	f.t.Helper()
	filler := f.pattern("cracked shell", 1)
	for {
		var have int
		f.db.QueryRow(`SELECT COUNT(*) FROM charinventory WHERE serverid = ? AND location = 0`, f.sid).Scan(&have)
		if have >= n {
			return filler
		}
		f.own(filler, 1)
	}
}

// drop takes one record of an item out of the pack (the player making room).
func (f *questFixture) drop(pattern int) {
	f.t.Helper()
	f.exec(`DELETE FROM charinventory WHERE itemid = (SELECT MIN(itemid) FROM charinventory WHERE serverid = ? AND patternid = ?)`, f.sid, pattern)
	rows, err := f.inv.GetCharacterItems(f.sid)
	if err != nil {
		f.t.Fatal(err)
	}
	f.tw.s.SetInventoryList(newInvList(rows))
}

// handIn answers Kellina's question with the pincers held and returns what
// was sent.
func (f *questFixture) handIn(kellina uint32) []string {
	f.t.Helper()
	f.tw.talk(kellina)
	m := f.msgs()
	if !strings.Contains(strings.Join(m, "\n"), "I have the pincers.") {
		f.t.Fatalf("Kellina asks no hand-in: %q", m)
	}
	f.tw.pick(boxID(m), 0)
	return f.msgs()
}

// A full pack: the giver says so and nothing changes hands. Three pincers
// (the hand-in takes two, the record stays) and 39 more records leave no room
// for the aura: no pincer taken, no aura, no experience, the step to do. The
// control: one record dropped, the same answer does the step, the aura in the
// last free record.
func TestAFullPackWaitsForRoom(t *testing.T) {
	f, kellina := roomQuest(t)
	f.own(f.pincer, 3)
	filler := f.fill(40)
	m := f.handIn(kellina)
	f.want(m, "box:Kellina: Your pack is too full for the Smoldering Aura. Make room and come back to me.")
	f.not(m, "xp", "item", "take:*", "box:"+questFinished)
	if f.held(f.pincer) != 3 || f.held(f.aura) != 0 {
		t.Fatalf("refused, yet pincers %d aura %d", f.held(f.pincer), f.held(f.aura))
	}
	if s, d := f.progress(10010); s != 2 || d != 0 {
		t.Fatalf("refused, yet step %d done %d", s, d)
	}

	f.drop(filler)
	m = f.handIn(kellina)
	f.want(m, "box:"+questFinished, "box:You have received Smoldering Aura.", "xp", "item")
	if f.held(f.pincer) != 1 || f.held(f.aura) != 1 {
		t.Errorf("done: pincers %d aura %d, want 1 1", f.held(f.pincer), f.held(f.aura))
	}
	if s, d := f.progress(10010); s != 0 || d != 1 {
		t.Errorf("done: step %d done %d, want 0 1", s, d)
	}
}

// What the hand-in takes counts: two pincers in one record, taken whole,
// leave the record the aura needs in a pack of 40. The control is
// TestAFullPackWaitsForRoom's three pincers, whose record stays.
func TestAHandInMakesItsOwnRoom(t *testing.T) {
	f, kellina := roomQuest(t)
	f.own(f.pincer, 2)
	f.fill(40)
	m := f.handIn(kellina)
	f.want(m, "box:"+questFinished, "item")
	if f.held(f.pincer) != 0 || f.held(f.aura) != 1 {
		t.Errorf("pincers %d aura %d, want 0 1", f.held(f.pincer), f.held(f.aura))
	}
}

// A reward that stacks goes onto the first record of its item, as CLIENT's
// AddItem files it: with Kellina giving three bone chips, a full pack whose
// bone chips stand at 5 of 20 takes them; the control: at 18 of 20 the three
// do not go in whole, and the step waits.
func TestAStackingRewardFitsItsStack(t *testing.T) {
	for _, tc := range []struct {
		have int
		done bool
	}{{5, true}, {18, false}} {
		t.Run(fmt.Sprint(tc.have), func(t *testing.T) {
			f, kellina := roomQuest(t)
			f.exec(`UPDATE queststeps SET rewarditems = ? WHERE questid = 10010 AND step = 2`, fmt.Sprintf("%d*3", f.bone))
			f.qe.ReloadQuests()
			f.own(f.bone, tc.have)
			f.own(f.pincer, 3)
			f.fill(40)
			m := f.handIn(kellina)
			if got := f.held(f.bone); tc.done && (got != tc.have+3 || !hasMsg(m, "box:"+questFinished)) {
				t.Errorf("bone chips %d, want %d, done (%q)", got, tc.have+3, m)
			} else if !tc.done && (got != tc.have || !hasMsg(m, "box:Kellina: Your pack is too full for 3 bone chips. Make room and come back to me.")) {
				t.Errorf("bone chips %d, want %d, refused (%q)", got, tc.have, m)
			}
		})
	}
}

// A choice's pick counts: with a full pack, picking the option that gives an
// item waits; the control: the option that gives none goes through.
func TestAPickedItemNeedsRoom(t *testing.T) {
	f, kellina := roomQuest(t)
	f.exec(`UPDATE queststeps SET answer = '', choices = ? WHERE questid = 10010 AND step = 2`,
		fmt.Sprintf(`{"ask":"Which?","options":[{"answer":"The aura","items":"%d"},{"answer":"Nothing more","xp":5}]}`, f.aura))
	f.exec(`UPDATE queststeps SET rewarditems = '' WHERE questid = 10010 AND step = 2`)
	f.qe.ReloadQuests()
	f.own(f.pincer, 3)
	f.fill(40)
	f.tw.talk(kellina)
	f.tw.pick(boxID(f.msgs()), 0)
	m := f.msgs()
	f.want(m, "box:Kellina: Your pack is too full for the Smoldering Aura. Make room and come back to me.")
	if s, _ := f.progress(10010); s != 2 || f.held(f.pincer) != 3 {
		t.Fatalf("refused, yet step %d pincers %d", s, f.held(f.pincer))
	}
	f.tw.talk(kellina)
	f.tw.pick(boxID(f.msgs()), 1)
	f.want(f.msgs(), "box:"+questFinished)
	if s, d := f.progress(10010); s != 0 || d != 1 || f.held(f.aura) != 0 {
		t.Errorf("the other pick: step %d done %d aura %d", s, d, f.held(f.aura))
	}
}

// A kill step's last kill with no room: the step waits at its count, the
// player told once; room made, the next look round does it. The control: no
// room, the look round leaves it.
func TestAKillStepWaitsForRoom(t *testing.T) {
	f := newQuestFixture(t)
	f.exec(`INSERT INTO quests (questid, name, enabled, giver, minlevel, maxlevel) VALUES (10020, 'Rats', 1, 'Malsis', 1, 10)`)
	f.exec(`INSERT INTO queststeps (questid, step, kind, target, count, journal, rewarditems) VALUES (10020, 1, 'kill', 'a rat', 2, 'Kill two rats.', ?)`,
		fmt.Sprint(f.aura))
	f.qe.ReloadQuests()
	if msg, err := f.qe.SetCharacterQuest(f.sid, 10020, QuestGive, 0); err != nil {
		t.Fatalf("%s %v", msg, err)
	}
	filler := f.fill(40)
	f.msgs()
	kill := entity.KillCredit{NPCName: "a rat", Players: []entity.KillPlayer{{ServerID: f.sid, Name: "Talker", Session: f.tw.s}}}
	f.qe.killed(kill)
	f.qe.killed(kill)
	m := f.msgs()
	f.want(m, `box:Your pack is too full for the Smoldering Aura. Make room to finish "Rats".`)
	if s, _ := f.progress(10020); s != 1 || f.held(f.aura) != 0 {
		t.Fatalf("no room, yet step %d aura %d", s, f.held(f.aura))
	}
	f.qe.checkWaiting()
	if s, _ := f.progress(10020); s != 1 || len(f.msgs()) != 0 {
		t.Fatal("the control: with no room the look round did the step or said it again")
	}
	f.drop(filler)
	f.qe.checkWaiting()
	f.want(f.msgs(), "box:"+questFinished, "item")
	if s, d := f.progress(10020); s != 0 || d != 1 || f.held(f.aura) != 1 {
		t.Errorf("room made: step %d done %d aura %d", s, d, f.held(f.aura))
	}
}

// Taking a quest whose acceptance hands over an item waits for room too: not
// taken with a full pack; the control: taken once there is a free record.
func TestTakingAQuestThatGivesNeedsRoom(t *testing.T) {
	f := newQuestFixture(t)
	malsis := f.tw.add(1, &entity.NPC{ServerID: 701, Name: "Malsis", SpawnX: 25403.5, SpawnY: 54.1, SpawnZ: 15725.5})
	f.exec(`UPDATE quests SET events = ? WHERE questid = 10010`, fmt.Sprintf(`[{"on":"accept","do":"give","items":"%d"}]`, f.aura))
	f.qe.ReloadQuests()
	filler := f.fill(40)
	f.tw.talk(malsis)
	f.tw.pick(boxID(f.msgs()), 0)
	m := f.msgs()
	f.want(m, "box:Malsis: Your pack is too full for the Smoldering Aura. Make room and come back to me.")
	if s, _ := f.progress(10010); s != -1 {
		t.Fatalf("taken with a full pack: step %d", s)
	}
	f.drop(filler)
	f.tw.talk(malsis)
	f.tw.pick(boxID(f.msgs()), 0)
	f.want(f.msgs(), "box:"+questReceived, "item")
	if s, _ := f.progress(10010); s != 1 || f.held(f.aura) != 1 {
		t.Errorf("room made: step %d aura %d", s, f.held(f.aura))
	}
}

// A kit given with unless_held tops up what the player lacks (board #204: giving up a
// tradeskill tutorial and taking it again left a character 4 hammers and 4 recipes, while an
// emblem no merchant sells must still come back). The control: a give without it gives all.
func TestAKitGivesOnlyWhatIsNotHeld(t *testing.T) {
	for _, c := range []struct {
		held       bool
		wantAura   int
		wantBone   int
		unlessHeld bool
	}{
		{true, 1, 2, true},  // holds the aura and one bone: tops up the second bone
		{false, 1, 2, true}, // holds neither: the whole kit
		{true, 2, 3, false}, // the control
	} {
		f := newQuestFixture(t)
		malsis := f.tw.add(1, &entity.NPC{ServerID: 701, Name: "Malsis", SpawnX: 25403.5, SpawnY: 54.1, SpawnZ: 15725.5})
		ev := fmt.Sprintf(`[{"on":"accept","do":"give","items":"%d, %d*2"}]`, f.aura, f.bone)
		if c.unlessHeld {
			ev = fmt.Sprintf(`[{"on":"accept","do":"give","items":"%d, %d*2","unless_held":true}]`, f.aura, f.bone)
		}
		f.exec(`UPDATE quests SET events = ? WHERE questid = 10010`, ev)
		f.qe.ReloadQuests()
		if c.held {
			f.own(f.aura, 1)
			f.own(f.bone, 1)
		}
		f.tw.talk(malsis)
		f.tw.pick(boxID(f.msgs()), 0)
		f.msgs()
		if a, b := f.held(f.aura), f.held(f.bone); a != c.wantAura || b != c.wantBone {
			t.Errorf("%+v: holds %d auras and %d bones", c, a, b)
		}
	}
}

// A loot step's last item taken with no room for its reward: the step waits
// at its count; room made, the next look round does it. The control is
// TestALootStepCountsWhatIsTakenOnIt, whose last item does the step at once.
func TestALootStepWaitsForRoom(t *testing.T) {
	f := newQuestFixture(t)
	belt := f.pattern("slashed belt", 20)
	lootQuest(f, belt)
	f.exec(`UPDATE queststeps SET rewarditems = ? WHERE questid = 60 AND step = 1`, fmt.Sprint(f.aura))
	f.qe.Reload()
	if _, err := f.qe.SetCharacterQuest(f.sid, 60, QuestGive, 0); err != nil {
		t.Fatal(err)
	}
	filler := f.fill(40)
	f.msgs()
	f.qe.Looted(f.tw.s, f.tw.p, belt, 2)
	f.want(f.msgs(), `box:Your pack is too full for the Smoldering Aura. Make room to finish "Belts".`)
	if s, _ := f.progress(60); s != 1 || f.held(f.aura) != 0 {
		t.Fatalf("no room, yet step %d aura %d", s, f.held(f.aura))
	}
	f.drop(filler)
	f.qe.checkWaiting()
	if s, _ := f.progress(60); s != 2 || f.held(f.aura) != 1 {
		t.Errorf("room made: step %d aura %d, want 2 1", s, f.held(f.aura))
	}
}

// A reach step's arrival with no room for its reward: the step waits while
// the player stands there, told once (not again within two minutes); room
// made, the next look round does it. The control: the look round with no
// room leaves it.
func TestAReachStepWaitsForRoom(t *testing.T) {
	f := newQuestFixture(t)
	f.tw.p.HP, f.tw.p.MaxHP = 100, 100 // a dead player stands nowhere
	f.exec(`INSERT INTO quests (questid, name, enabled, giver) VALUES (86, 'The Mine', 1, 'Malsis')`)
	f.exec(`INSERT INTO queststeps (questid, step, kind, world, x, z, radius, journal, rewarditems)
		VALUES (86, 1, 'reach', 0, 25403, 15725, 12, 'Find the mine.', ?)`, fmt.Sprint(f.aura))
	f.qe.Reload()
	// the pack full before the quest is given: the engine's own once-a-second
	// look (Start) may run between the two, and with room it would finish the
	// step at once (the quest gives nothing at its accept)
	filler := f.fill(40)
	if _, err := f.qe.SetCharacterQuest(f.sid, 86, QuestGive, 0); err != nil {
		t.Fatal(err)
	}
	f.msgs()
	f.qe.checkReach() // standing at the mine
	f.want(f.msgs(), `box:Your pack is too full for the Smoldering Aura. Make room to finish "The Mine".`)
	f.qe.checkReach()
	if s, _ := f.progress(86); s != 1 || len(f.msgs()) != 0 {
		t.Fatalf("no room: step %d, or it was said again", s)
	}
	f.drop(filler)
	f.qe.checkReach()
	if s, d := f.progress(86); s != 0 || d != 1 || f.held(f.aura) != 1 {
		t.Errorf("room made: step %d done %d aura %d", s, d, f.held(f.aura))
	}
}

// A kit's item put away in the bank is held too: the kit does not give it again.
func TestAKitCountsWhatIsBanked(t *testing.T) {
	f := newQuestFixture(t)
	malsis := f.tw.add(1, &entity.NPC{ServerID: 701, Name: "Malsis", SpawnX: 25403.5, SpawnY: 54.1, SpawnZ: 15725.5})
	f.exec(`UPDATE quests SET events = ? WHERE questid = 10010`, fmt.Sprintf(`[{"on":"accept","do":"give","items":"%d, %d*2","unless_held":true}]`, f.aura, f.bone))
	f.qe.ReloadQuests()
	f.own(f.aura, 1)
	f.exec(`UPDATE charinventory SET location = 1 WHERE patternid = ?`, f.aura)
	f.tw.talk(malsis)
	f.tw.pick(boxID(f.msgs()), 0)
	f.msgs()
	if a, b := f.held(f.aura), f.held(f.bone); a != 1 || b != 2 {
		t.Errorf("an aura in the bank: owns %d auras and %d bones, want 1 and 2", a, b)
	}
}
