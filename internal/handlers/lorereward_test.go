package handlers

import (
	"fmt"
	"testing"

	"github.com/eqoa/server/internal/database"
	"github.com/eqoa/server/internal/entity"
)

// loreRewardFixture is the city level 17 quests' kind (Live petitions 5721 and 5722, Wreckage): three
// quests of one level give the magician pieces of its set by class (Stark the tome, Verna the tome too,
// Toi the sash), a fourth (Kell) asks a choice whose option gives the circlet, and a cloak no quest gives
// is the control of the set. Every piece Lore but the plain robe Verna's step gives every class.
type loreRewardFixture struct {
	*questFixture
	stark, verna, toi, kell          uint32
	tome, sash, circlet, cloak, robe int
}

const (
	loreTomeA = 30101 + iota
	loreTomeB
	loreSash
	loreChoice
)

func newLoreRewardFixture(t *testing.T) *loreRewardFixture {
	t.Helper()
	f := &loreRewardFixture{questFixture: newQuestFixture(t)}
	at := func(slot int, id uint32, name string) uint32 {
		return f.tw.add(slot, &entity.NPC{ServerID: entity.EntityID(id), Name: name, SpawnX: 25403.5, SpawnY: 54.1, SpawnZ: 15725.5})
	}
	f.stark, f.verna, f.toi, f.kell = at(1, 801, "Stark"), at(2, 802, "Verna"), at(3, 803, "Toi"), at(4, 804, "Kell")
	lore := func(name string, slot int) int {
		id := f.gearPattern(name, slot, 10)
		f.exec(`UPDATE itempattern SET lore = 1, classuse = 1024, itemcost = 700 WHERE patternid = ?`, id)
		return id
	}
	f.tome, f.sash, f.circlet, f.cloak = lore("Chromatic Tome", 18), lore("Chromatic Sash", 9), lore("Chromatic Circlet", 1), lore("Chromatic Cloak", 4)
	f.robe = f.gearPattern("Plain Robe", 2, 5)
	quest := func(id int, name, giver, byclass, reward, choices string) {
		f.exec(`INSERT INTO quests (questid, name, enabled, giver, minlevel, maxlevel, classes, repeatable, offer, accept, decline, declined, started)
			VALUES (?, ?, 1, ?, 3, 10, '', 0, ?, 'I will.', 'Not now.', 'Then not.', 'Go on.')`, id, name, giver, "Will you do "+name+"?")
		f.exec(`INSERT INTO queststeps (questid, step, kind, target, count, journal, says, reminder, rewarditems, byclass, choices)
			VALUES (?, 1, 'talk', ?, 1, 'Talk.', 'There.', 'Not yet.', ?, ?, ?)`, id, giver, reward, byclass, choices)
	}
	by := func(id int) string { return fmt.Sprintf(`{"10": {"items": "%d"}}`, id) }
	quest(loreTomeA, "the first tome", "Stark", by(f.tome), "", "")
	quest(loreTomeB, "the second tome", "Verna", by(f.tome), fmt.Sprint(f.robe), "")
	quest(loreSash, "the sash", "Toi", by(f.sash), "", "")
	quest(loreChoice, "the circlet", "Kell", "", "",
		fmt.Sprintf(`{"ask":"Which?","options":[{"answer":"The circlet","says":"Yours.","items":"%d"}]}`, f.circlet))
	if err := f.qe.Reload(); err != nil {
		t.Fatal(err)
	}
	return f
}

// take is the quest at the NPC taken, then the NPC talked to again: what the client was told.
func (f *loreRewardFixture) take(npc uint32, question string) []string {
	f.t.Helper()
	f.msgs()
	f.tw.talk(npc)
	m := f.msgs()
	if !asks(m, question) {
		f.t.Fatalf("not offered %q: %q", question, m)
	}
	f.tw.pick(boxID(m), 0)
	f.msgs()
	f.tw.talk(npc)
	return f.msgs()
}

// The set is the magician's pieces the level's quests give: by class (tome, sash), by a choice
// (circlet), the robe every class's (a piece too: it has a slot and the magician wears it); not
// the cloak, which no quest gives.
func TestALoreRewardsSetIsWhatTheLevelsQuestsGive(t *testing.T) {
	f := newLoreRewardFixture(t)
	var got []int
	for _, p := range f.qe.questSetLocked(10, 3) {
		got = append(got, p.PatternID)
	}
	want := map[int]bool{f.tome: true, f.sash: true, f.circlet: true, f.robe: true}
	if len(got) != len(want) {
		t.Fatalf("set %v, want tome %d sash %d circlet %d robe %d", got, f.tome, f.sash, f.circlet, f.robe)
	}
	for _, id := range got {
		if !want[id] {
			t.Errorf("set has %d (the cloak is %d)", id, f.cloak)
		}
	}
	if s := f.qe.questSetLocked(13, 3); len(s) != 1 || s[0].PatternID != f.robe {
		t.Errorf("a wizard's set: %v, want the robe alone (the pieces are the magician's)", s)
	}
}

// A path quest's options are the player's to pick one of, there: no pieces of the level's set (Live
// petition 7640, a second path weapon given for a held tunic).
func TestAPathsWeaponIsNoPieceOfTheSet(t *testing.T) {
	f := newLoreRewardFixture(t)
	kris := f.gearPattern("Skin Turned Kris", 12, 10)
	f.exec(`UPDATE itempattern SET lore = 1, classuse = 1024 WHERE patternid = ?`, kris)
	f.exec(`INSERT INTO quests (questid, name, enabled, giver, minlevel, maxlevel, classes, repeatable, offer, accept, decline, declined, started)
		VALUES (30150, 'the path', 1, 'Kell', 3, 10, '', 0, 'Will you?', 'I will.', 'Not now.', 'Then not.', 'Go on.')`)
	f.exec(`INSERT INTO queststeps (questid, step, kind, target, count, journal, says, reminder, rewarditems, byclass, choices)
		VALUES (30150, 1, 'talk', 'Kell', 1, 'Talk.', 'There.', 'Not yet.', '', '', ?)`,
		fmt.Sprintf(`{"ask":"Which?","options":[{"answer":"The wind and the kris","says":"Yours.","items":"%d","path":"Wind"},{"answer":"The guard","says":"Yours.","path":"Guard"}]}`, kris))
	if err := f.qe.Reload(); err != nil {
		t.Fatal(err)
	}
	for _, p := range f.qe.questSetLocked(10, 3) {
		if p.PatternID == kris {
			t.Fatal("the path's weapon is a piece of the set")
		}
	}
}

// Wreckage's: the tome held, the second tome quest gives an unheld piece of the set instead
// (the sash, the first by patternid not held), and says so; the robe beside it, no Lore, as ever.
func TestAHeldLoreRewardGivesAnUnheldPieceOfItsSet(t *testing.T) {
	f := newLoreRewardFixture(t)
	f.own(f.tome, 1)
	m := f.take(f.verna, "Will you do the second tome?")
	f.want(m, "box:You already have Chromatic Tome: you are given Chromatic Sash instead.", "box:You have received Chromatic Sash.",
		"box:You have received Plain Robe.")
	if f.held(f.tome) != 1 || f.held(f.sash) != 1 || f.held(f.robe) != 1 {
		t.Errorf("held: tome %d, sash %d, robe %d", f.held(f.tome), f.held(f.sash), f.held(f.robe))
	}
}

// Every piece held: the reward's value in tunar.
func TestAHeldLoreRewardWithItsWholeSetHeldGivesTunar(t *testing.T) {
	f := newLoreRewardFixture(t)
	for _, id := range []int{f.tome, f.sash, f.circlet, f.robe} {
		f.own(id, 1)
	}
	before := f.tw.p.Tunar
	m := f.take(f.verna, "Will you do the second tome?")
	f.want(m, "box:You already have Chromatic Tome and every piece of its set: you are given 700 tunar instead.",
		"box:You have received 700 tunar.")
	if f.tw.p.Tunar != before+700 || f.held(f.tome) != 1 {
		t.Errorf("tunar %d -> %d, tome %d", before, f.tw.p.Tunar, f.held(f.tome))
	}
}

// The control: a Lore reward not held is given as ever, and a reward that is not Lore is given though
// one is held.
func TestALoreRewardNotHeldOrNotLoreIsGivenAsEver(t *testing.T) {
	f := newLoreRewardFixture(t)
	f.own(f.robe, 1)
	m := f.take(f.verna, "Will you do the second tome?")
	f.want(m, "box:You have received Chromatic Tome.", "box:You have received Plain Robe.")
	if f.held(f.tome) != 1 || f.held(f.robe) != 2 {
		t.Errorf("held: tome %d, robe %d", f.held(f.tome), f.held(f.robe))
	}
	for _, line := range m {
		if len(line) > 20 && line[:20] == "box:You already have" {
			t.Errorf("a swap said: %q", line)
		}
	}
}

// A choice's reward is swapped as a step's: the circlet held, the option gives the tome (unheld, the
// first piece by patternid not held).
func TestAChoicesHeldLoreRewardIsSwapped(t *testing.T) {
	f := newLoreRewardFixture(t)
	f.own(f.circlet, 1)
	var rw database.ClassReward
	rw.Items = []database.ItemCount{{PatternID: f.circlet, Count: 1}}
	qu := f.qe.cat.byID[loreChoice]
	out, lines := f.qe.swapHeldLoreLocked(f.tw.s, 10, qu, rw, "Tester")
	if len(out.Items) != 1 || out.Items[0].PatternID != f.tome || len(lines) != 1 {
		t.Fatalf("swapped to %v, lines %q; want the tome (%d)", out.Items, lines, f.tome)
	}
}

// A repeatable quest's held Lore reward is given as ever (none: the Lore rule), never a piece or
// tunar a round: a round again would pay each time.
func TestARepeatableQuestsHeldLoreRewardIsNotSwapped(t *testing.T) {
	f := newLoreRewardFixture(t)
	f.own(f.tome, 1)
	qu := *f.qe.cat.byID[loreTomeB]
	qu.Repeatable = true
	rw := database.ClassReward{Items: []database.ItemCount{{PatternID: f.tome, Count: 1}}}
	out, lines := f.qe.swapHeldLoreLocked(f.tw.s, 10, &qu, rw, "Tester")
	if len(out.Items) != 1 || out.Items[0].PatternID != f.tome || out.Tunar != 0 || len(lines) != 0 {
		t.Errorf("a repeatable quest swapped: %v, %d tunar, %q", out.Items, out.Tunar, lines)
	}
}

// Board entry 3697: a quest marked swapheld swaps a held piece that is not Lore too; one not marked
// gives it again, as ever.
func TestAQuestMarkedSwapHeldSwapsAPieceThatIsNotLore(t *testing.T) {
	for _, marked := range []bool{false, true} {
		f := newLoreRewardFixture(t)
		f.exec(`UPDATE itempattern SET lore = 0 WHERE patternid IN (?, ?, ?)`, f.tome, f.sash, f.circlet)
		if marked {
			f.exec(`UPDATE quests SET swapheld = 1 WHERE questid = ?`, loreTomeB)
		}
		if err := f.qe.Reload(); err != nil {
			t.Fatal(err)
		}
		f.own(f.tome, 1)
		m := f.take(f.verna, "Will you do the second tome?")
		tome, sash := 2, 0
		if marked {
			tome, sash = 1, 1
			f.want(m, "box:You already have Chromatic Tome: you are given Chromatic Sash instead.")
		}
		if f.held(f.tome) != tome || f.held(f.sash) != sash || f.held(f.robe) != 1 {
			t.Errorf("marked %v: tome %d (want %d), sash %d (want %d), robe %d, told %q",
				marked, f.held(f.tome), tome, f.held(f.sash), sash, f.held(f.robe), m)
		}
	}
}

// With every piece held, a marked quest's reward that is not Lore is given as ever: no tunar.
func TestASwapHeldQuestWithItsWholeSetHeldGivesThePieceAgain(t *testing.T) {
	f := newLoreRewardFixture(t)
	f.exec(`UPDATE itempattern SET lore = 0 WHERE patternid IN (?, ?, ?)`, f.tome, f.sash, f.circlet)
	f.exec(`UPDATE quests SET swapheld = 1 WHERE questid = ?`, loreTomeB)
	if err := f.qe.Reload(); err != nil {
		t.Fatal(err)
	}
	for _, id := range []int{f.tome, f.sash, f.circlet, f.robe} {
		f.own(id, 1)
	}
	before := f.tw.p.Tunar
	m := f.take(f.verna, "Will you do the second tome?")
	f.want(m, "box:You have received Chromatic Tome.")
	if f.held(f.tome) != 2 || f.tw.p.Tunar != before {
		t.Errorf("tome %d, tunar %d -> %d, told %q", f.held(f.tome), before, f.tw.p.Tunar, m)
	}
}
