package handlers

import (
	"strings"
	"testing"

	"github.com/eqoa/pkg/pkg/buffer"
	"github.com/eqoa/server/internal/database"
	"github.com/eqoa/server/internal/entity"
	"github.com/eqoa/server/internal/protocol"
)

// setFixture is The Great Crystal's shape: three tests, each a talk at
// Thalnix, in any order, then the crystal, his too.
func setFixture(t *testing.T) (*questFixture, uint32) {
	f := newQuestFixture(t)
	f.qe.Stop()
	questEngine.Store(f.qe)
	t.Cleanup(func() { questEngine.CompareAndSwap(f.qe, nil) })
	for id, name := range map[int]string{20101: "The Test of Fear", 20102: "The Test of Station", 20103: "The Test of Greed"} {
		f.exec(`INSERT INTO quests (questid, name, enabled, giver, minlevel) VALUES (?, ?, 1, 'Thalnix', 1)`, id, name)
		f.exec(`INSERT INTO queststeps (questid, step, kind, target, journal) VALUES (?, 1, 'talk', 'Thalnix', ?)`, id, name+" is under way.")
	}
	f.exec(`INSERT INTO quests (questid, name, enabled, giver, minlevel, requires, offer, accept, decline)
		VALUES (20104, 'The Great Crystal', 1, 'Thalnix', 1, '20101, 20102, 20103', 'You have the shards?', 'Here they are.', 'Not now.')`)
	f.exec(`INSERT INTO queststeps (questid, step, kind, target, journal) VALUES (20104, 1, 'talk', 'Thalnix', 'Give the shards.')`)
	f.reloadSets()
	return f, f.tw.add(1, &entity.NPC{ServerID: 811, Name: "Thalnix", SpawnX: 25403.5, SpawnY: 54.1, SpawnZ: 15725.5})
}

func (f *questFixture) reloadSets() {
	f.t.Helper()
	if err := f.qe.Reload(); err != nil {
		f.t.Fatal(err)
	}
}

// setQuests makes the character's quests: done, or under way at step 1.
func (f *questFixture) setQuests(done []int, active ...int) {
	f.t.Helper()
	f.exec(`DELETE FROM charquests WHERE serverid = ?`, f.sid)
	for _, id := range done {
		f.exec(`INSERT INTO charquests (serverid, questid, step, done, updated) VALUES (?, ?, 0, 1, '2026-12-28')`, f.sid, id)
	}
	for i, id := range active {
		f.exec(`INSERT INTO charquests (serverid, questid, step, done, slot, updated) VALUES (?, ?, 1, 0, ?, '2026-12-28')`, f.sid, id, i+1)
	}
	f.qe.ReloadCharacter(f.sid)
	f.msgs()
}

func (f *questFixture) lines() []string {
	_, l := f.qe.JournalFor(f.tw.s, f.tw.p)
	return l
}

// The player's case: tests finished leave the journal, and a line there says
// what the crystal still needs, down to the crystal itself.
func TestASetSaysWhatIsLeft(t *testing.T) {
	f, thalnix := setFixture(t)
	want := func(when string, w ...string) {
		t.Helper()
		if got := f.lines(); !sameLines(got, w) {
			t.Errorf("%s: the journal %q, want %q", when, got, w)
		}
	}
	f.setQuests(nil, 20101)
	want("none finished", "The Test of Fear is under way.")
	f.setQuests([]int{20101})
	want("one finished", "The Great Crystal: still needs The Test of Station and The Test of Greed")
	f.setQuests([]int{20101, 20102}, 20103)
	want("the last under way", "The Test of Greed is under way.", "The Great Crystal: still needs The Test of Greed")

	// finishing one says what is left, in the game
	f.setQuests([]int{20101}, 20102, 20103)
	f.tw.talk(thalnix)
	if m := strings.Join(f.msgs(), "\n"); !strings.Contains(m, "The Great Crystal: still needs The Test of Greed.") {
		t.Errorf("finishing a test did not say what is left: %q", m)
	}
	// finishing the last says nothing of what is left, and the crystal is offered
	f.tw.talk(thalnix)
	m := f.msgs()
	if s := strings.Join(m, "\n"); strings.Contains(s, "still needs") || boxID(m) == 0 {
		t.Errorf("the last test finished: %q", m)
	}
	// refused: the journal still points to it, at the same giver
	f.tw.pick(boxID(m), 1)
	f.msgs()
	if got := f.lines(); len(got) != 1 || !strings.HasPrefix(got[0], "The Great Crystal: find Thalnix") {
		t.Errorf("all finished, the crystal refused: %q", got)
	}
	f.setQuests([]int{20101, 20102, 20103, 20104})
	want("the crystal finished")
}

// The giver with nothing to do or offer says what is left, and brings back the
// line the player deleted.
func TestASetsGiverSaysWhatIsLeft(t *testing.T) {
	f, thalnix := setFixture(t)
	f.exec(`UPDATE queststeps SET target = 'Windle' WHERE questid = 20103`)
	f.reloadSets()
	f.setQuests([]int{20101, 20102}, 20103)
	token, lines := f.qe.JournalFor(f.tw.s, f.tw.p)
	if len(lines) != 2 {
		t.Fatalf("the journal: %q", lines)
	}
	msg := protocol.NewMessage(protocol.MessageTypeReliable, protocol.OpcodeDeleteQuest)
	msg.SetData(build(protocol.OpcodeDeleteQuest, 16, func(w *buffer.Writer) {
		w.WriteUint32(token)
		w.Write7BitEncodedInt64(1)
	})[2:])
	if err := f.qe.HandleDrop(f.tw.s, msg); err != nil {
		t.Fatal(err)
	}
	if got := f.lines(); len(got) != 1 {
		t.Fatalf("the deleted line is there: %q", got)
	}
	f.msgs()
	f.tw.talk(thalnix)
	f.want(f.msgs(), `box:Thalnix: For "The Great Crystal" you have still to finish The Test of Greed.`)
	if got := f.lines(); len(got) != 2 {
		t.Errorf("told of it, the line is still gone: %q", got)
	}
}

// No line for a set another class's or level's, one switched off, a chain, or
// with the pointers off; an alternative finished meets its requirement.
func TestWhatIsNoSet(t *testing.T) {
	f, _ := setFixture(t)
	none := func(when string) {
		t.Helper()
		f.reloadSets()
		if got := f.lines(); len(got) != 0 {
			t.Errorf("%s: %q", when, got)
		}
	}
	f.setQuests([]int{20101, 20102})
	if len(f.lines()) != 1 {
		t.Fatal("the control: no line")
	}
	SetNextGiverPointer(false)
	none("the pointers off")
	SetNextGiverPointer(true)
	f.exec(`UPDATE quests SET classes = '3' WHERE questid = 20104`)
	none("another class's")
	f.exec(`UPDATE quests SET classes = '', minlevel = 60 WHERE questid = 20104`)
	none("a later level's")
	f.exec(`UPDATE quests SET minlevel = 1, enabled = 0 WHERE questid = 20104`)
	none("switched off")
	f.exec(`UPDATE quests SET enabled = 1 WHERE questid = 20104`)
	f.exec(`UPDATE quests SET minlevel = 60, requires = '20102' WHERE questid = 20103`)
	none("a chain")
	f.exec(`UPDATE quests SET minlevel = 1, requires = '' WHERE questid = 20103`)
	f.exec(`UPDATE quests SET requires = '20101, 20102|20103' WHERE questid = 20104`)
	f.reloadSets()
	if got := f.lines(); len(got) != 1 || strings.Contains(got[0], "still needs") {
		t.Errorf("an alternative finished: %q", got)
	}
}

func TestSetLineFits(t *testing.T) {
	s := &database.Quest{Name: "The Great Crystal"}
	var left []*database.Quest
	for i := 0; i < 6; i++ {
		left = append(left, &database.Quest{Name: "A Quest With Quite A Long Name"})
	}
	line := setLine(s, left, questLineChars)
	if len(line) > questLineChars || !strings.HasSuffix(line, "and 4 more") {
		t.Errorf("%d characters: %q", len(line), line)
	}
}
