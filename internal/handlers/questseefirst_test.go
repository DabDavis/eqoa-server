package handlers

import (
	"strings"
	"testing"

	"github.com/eqoa/pkg/pkg/buffer"
	"github.com/eqoa/server/internal/entity"
	"github.com/eqoa/server/internal/protocol"
)

// seeFirstFixture is the shape of Live petitions 8163 and 8164. Crikston gives
// 20102, whose first step shows Finnus his note; 20102 requires 20101, given by
// Torenia, whose last step is Crikston's too, and 20101 requires 20100, Old
// Rho's. Finnus gives 20103 once 20102 is done. The engine's worker is
// stopped, so the journal is synced when the test says (syncPointers).
func seeFirstFixture(t *testing.T) (f *questFixture, finnus, crikston uint32) {
	f = newQuestFixture(t)
	f.qe.Stop()
	questEngine.Store(f.qe) // the running engine still, its worker stopped
	t.Cleanup(func() { questEngine.CompareAndSwap(f.qe, nil) })
	note := f.pattern("Crikston's note", 1)
	f.exec(`INSERT INTO quests (questid, name, enabled, giver, minlevel) VALUES
		(20100, 'Old Debts', 1, 'Old Rho', 1), (20101, 'A New Trainer', 1, 'Torenia Eaglesong', 20)`)
	f.exec(`UPDATE quests SET requires = '20100' WHERE questid = 20101`)
	f.exec(`INSERT INTO quests (questid, name, enabled, giver, minlevel, requires) VALUES
		(20102, 'The Runed Bronze Tablet', 1, 'Crikston Gundlefop', 30, '20101'), (20103, 'Skarr', 1, 'Finnus Sodwin', 30, '20102')`)
	f.exec(`INSERT INTO queststeps (questid, step, kind, target, journal) VALUES
		(20100, 1, 'talk', 'Old Rho', 'Hear Rho out.'), (20100, 2, 'kill', 'a rat', 'Kill a rat.'),
		(20101, 1, 'talk', 'Crikston Gundlefop', 'Speak with Crikston.'),
		(20103, 1, 'kill', 'Skarr', 'Kill Skarr.')`)
	f.exec(`INSERT INTO queststeps (questid, step, kind, target, items, journal, notyet) VALUES
		(20102, 1, 'show', 'Finnus Sodwin', ?, 'Show Crikston''s note to Finnus.', 'I talk to Crikston''s people. Are you one?')`, note)
	f.exec(`INSERT INTO queststeps (questid, step, kind, target, journal) VALUES (20102, 2, 'kill', 'Skarr', 'Kill Skarr.')`)
	if err := f.qe.Reload(); err != nil {
		t.Fatal(err)
	}
	f.tw.add(5, &entity.NPC{ServerID: 810, Name: "Old Rho", SpawnX: 4213, SpawnY: 62, SpawnZ: 17080}) // far from Qeynos's coach
	f.tw.add(6, &entity.NPC{ServerID: 811, Name: "Torenia Eaglesong", SpawnX: 25406, SpawnY: 54.1, SpawnZ: 15727})
	finnus = f.tw.add(1, &entity.NPC{ServerID: 801, Name: "Finnus Sodwin", SpawnX: 25403.5, SpawnY: 54.1, SpawnZ: 15725.5})
	crikston = f.tw.add(2, &entity.NPC{ServerID: 802, Name: "Crikston Gundlefop", SpawnX: 25404, SpawnY: 54.1, SpawnZ: 15726})
	f.tw.p.Level = 30
	f.msgs()
	return f, finnus, crikston
}

func (f *questFixture) did(quests ...int) {
	f.t.Helper()
	for _, id := range quests {
		f.exec(`INSERT INTO charquests (serverid, questid, step, done, updated) VALUES (?, ?, 0, 1, '2026-12-29')`, f.sid, id)
	}
	f.qe.ReloadCharacter(f.sid)
	f.msgs()
}

const tabletFirst = `box:Finnus Sodwin: I talk to Crikston's people. Are you one? Take "The Runed Bronze Tablet" from Crikston Gundlefop near Freeport first.`

// A player's case end to end: Finnus names the errand and who gives it, the
// journal points to it though it starts where the last quest ended, taking it
// turns the pointer into the quest's own line, and Finnus does its step.
func TestAnNPCSaysWhomToSeeFirst(t *testing.T) {
	f, finnus, crikston := seeFirstFixture(t)
	f.did(20100, 20101)
	f.qe.syncPointers()
	f.not(f.msgs(), "add:*") // Crikston was where the last quest ended: no pointer by itself
	f.tw.talk(finnus)
	f.want(f.msgs(), tabletFirst)
	f.qe.syncPointers()
	const line = "add:The Runed Bronze Tablet: find Crikston Gundlefop near Freeport"
	f.want(f.msgs(), line)
	f.tw.talk(finnus)
	f.want(f.msgs(), tabletFirst) // said again as often as asked
	f.qe.syncPointers()
	f.not(f.msgs(), "add:*", "drop:*")

	f.tw.talk(crikston)
	if id := boxID(f.msgs()); id != 0 {
		f.tw.pick(id, 0)
	}
	if step, _ := f.progress(20102); step != 1 {
		t.Fatalf("Crikston's errand is not taken: step %d", step)
	}
	f.qe.syncPointers()
	if _, lines := f.qe.JournalFor(f.tw.s, f.tw.p); len(lines) != 1 || !strings.HasPrefix(lines[0], "Show Crikston's note") {
		t.Errorf("the journal: %q", lines)
	}
	f.msgs()
	f.tw.talk(finnus) // short of the note: the step's own words, and no more
	f.want(f.msgs(), "box:Finnus Sodwin: I talk to Crikston's people. Are you one?")
}

// What is named is the nearest thing to do: further back when more is missing,
// what is under way by its name alone. Finnus, whose own quest waits on the
// tablet's, says the same of that.
func TestSeeFirstNamesTheNearestThingToDo(t *testing.T) {
	f, finnus, _ := seeFirstFixture(t)
	f.tw.talk(finnus)
	f.want(f.msgs(), `box:Finnus Sodwin: You come to me too soon. Take "Old Debts" from Old Rho in Qeynos first.`)

	f.exec(`INSERT INTO charquests (serverid, questid, step, done, updated) VALUES (?, 20100, 2, 0, '2026-12-29')`, f.sid)
	f.qe.ReloadCharacter(f.sid)
	f.msgs()
	f.tw.talk(finnus)
	f.want(f.msgs(), `box:Finnus Sodwin: You come to me too soon. Finish "Old Debts" first.`)

	f.exec(`UPDATE charquests SET step = 0, done = 1 WHERE serverid = ?`, f.sid)
	f.qe.ReloadCharacter(f.sid)
	f.msgs()
	f.tw.talk(finnus)
	f.want(f.msgs(), `box:Finnus Sodwin: You come to me too soon. Take "A New Trainer" from Torenia Eaglesong near Freeport first.`)
}

// Nobody is sent to what they cannot have: another class, a level short, a
// draft, a giver who stands nowhere, or a quest already done.
func TestSeeFirstNamesOnlyWhatCanBeTaken(t *testing.T) {
	for _, c := range []struct {
		name string
		do   func(f *questFixture)
		says bool
	}{
		{"the control", func(f *questFixture) {}, true},
		{"another class", func(f *questFixture) {
			f.exec(`UPDATE quests SET classes = '5' WHERE questid IN (20102, 20103)`)
		}, false},
		{"a level short", func(f *questFixture) { f.tw.p.Level = 29 }, false},
		{"a draft", func(f *questFixture) { f.exec(`UPDATE quests SET enabled = 0 WHERE questid = 20102`) }, false},
		{"nobody gives it", func(f *questFixture) { delete(f.tw.w.NPCs, 802) }, false},
		{"done", func(f *questFixture) { f.did(20102, 20103) }, false},
	} {
		t.Run(c.name, func(t *testing.T) {
			f, finnus, _ := seeFirstFixture(t)
			f.did(20100, 20101)
			c.do(f)
			if err := f.qe.Reload(); err != nil {
				t.Fatal(err)
			}
			f.msgs()
			f.tw.talk(finnus)
			if m := f.msgs(); hasMsg(m, "box:Finnus Sodwin: *") != c.says {
				t.Errorf("Finnus says %q", m)
			}
			f.qe.syncPointers()
			if m := f.msgs(); hasMsg(m, "add:The Runed*") != c.says {
				t.Errorf("the journal: %q", m)
			}
		})
	}
}

// A pointer the player deleted comes back when the NPC names it again, and
// goes when deleted again.
func TestSeeFirstBringsADeletedPointerBack(t *testing.T) {
	f, finnus, _ := seeFirstFixture(t)
	f.did(20100, 20101)
	f.tw.talk(finnus)
	f.qe.syncPointers()
	f.msgs()
	token, _ := f.qe.JournalFor(f.tw.s, f.tw.p)
	msg := protocol.NewMessage(protocol.MessageTypeReliable, protocol.OpcodeDeleteQuest)
	msg.SetData(build(protocol.OpcodeDeleteQuest, 16, func(w *buffer.Writer) {
		w.WriteUint32(token)
		w.Write7BitEncodedInt64(0)
	})[2:])
	if err := f.qe.HandleDrop(f.tw.s, msg); err != nil {
		t.Fatal(err)
	}
	f.want(f.msgs(), "drop:0")
	f.qe.syncPointers()
	f.not(f.msgs(), "add:*")
	f.tw.talk(finnus)
	f.qe.syncPointers()
	f.want(f.msgs(), "add:The Runed Bronze Tablet: find Crikston Gundlefop near Freeport")
}
