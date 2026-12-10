package handlers

import (
	"fmt"
	"strings"
	"testing"
)

func TestPathRewardClaimSurvivesDroppingJournalEntry(t *testing.T) {
	f := newPathRewardRig(t)
	for id, key := range map[int]string{
		qPathReward:   "30,40,49/group-2-good/L49-magician",
		qPathUntagged: "30,40,49/group-6-evil/L49-magician",
	} {
		f.exec("UPDATE quests SET source = ? WHERE questid = ?", "EQOA-Data "+key+" (tools/import_quests.py)", id)
	}
	f.exec("INSERT INTO queststeps (questid, step, kind, target, journal) VALUES (?, 2, 'talk', 'Trainer', 'Speak to Trainer.')", qPathReward)
	f.qe.ReloadQuests()

	f.take(f.arik)
	f.tw.talk(f.tessa)
	f.not(f.msgs(), "ask#*")
	f.giveUp(qPathReward) // no reward yet: free to take another route
	f.take(f.tessa)
	f.giveUp(qPathUntagged)

	f.take(f.arik)
	// The old server could leave both quests under way before any reward.
	if _, err := f.qe.SetCharacterQuest(f.sid, qPathUntagged, QuestGive, 0); err != nil {
		t.Fatal(err)
	}
	f.msgs()
	f.tw.talk(f.arik)
	f.tw.pick(boxID(f.msgs()), 0)
	if step, _ := f.progress(qPathReward); step != 2 {
		t.Fatalf("first reward left step %d, want 2", step)
	}
	f.msgs()
	f.tw.talk(f.tessa)
	f.want(f.msgs(), "box:Tessa: You can only earn one level 49 path reward. Another route is already underway or claimed.")
	f.giveUp(qPathUntagged)
	f.giveUp(qPathReward)
	f.relog()
	f.tw.talk(f.tessa)
	f.not(f.msgs(), "ask#*")
	f.take(f.arik)
	if step, _ := f.progress(qPathReward); step != 2 {
		t.Fatalf("rejoined at step %d, want 2", step)
	}
	var picks string
	f.db.QueryRow("SELECT picks FROM charquests WHERE serverid=? AND questid=?", f.sid, qPathReward).Scan(&picks)
	if picks != "1:0" {
		t.Fatalf("resumed picks %q", picks)
	}
}

func TestHomelandPathIsOneClaimAndOneRespec(t *testing.T) {
	f := newRehabFixture(t)
	f.warriorPaths()
	const home = 10081
	f.quest(home, "homelands/hillgiant/L20/warrior", "Halvek",
		choice(fmt.Sprintf("Bellow=:%d", itBellow), fmt.Sprintf("Pillar of Might=:%d", itMight)))
	f.exec(`UPDATE quests SET events='[{"on":"finish","do":"classquest","level":20}]' WHERE questid=?`, home)
	f.exec("UPDATE charquests SET picks='' WHERE serverid=? AND questid=?", f.sid, qL20)
	f.done(home, "1:0")
	f.qe.ReloadQuests()
	f.qe.ReloadCharacter(f.sid)
	picks := f.r.pickedPaths(f.tw.p)
	if len(picks) == 0 || picks[0].pq.quest.ID != home {
		t.Fatalf("first respec should use the homeland choice, got %+v", picks)
	}
	for _, pick := range picks {
		if pick.pq.quest.ID == qL20 {
			t.Fatal("city quest marked finished by the homeland offered another respec")
		}
	}
}

func TestPathRespecCannotLeaveIneligibleHigherReward(t *testing.T) {
	f := newPathRewardRig(t)
	f.exec("UPDATE quests SET source=? WHERE questid=?", "EQOA-Data 30,40,49/group-6-evil/L49-magician (tools/import_quests.py)", qPathReward)
	f.exec("UPDATE quests SET source=? WHERE questid=?", "EQOA-Data 60/evil-caster/reward-magician (tools/import_quests.py)", qPathEpic)
	f.qe.ReloadQuests()

	for _, tier := range []int{qPathReward, qPathEpic} {
		f.picked(picks3("0", "0", "0")...)
		f.exec("UPDATE charquests SET step=0,done=1,picks='1:0' WHERE serverid=? AND questid=?", f.sid, tier)
		f.qe.ReloadCharacter(f.sid)
		pick := pathPick{pq: pathQuest{quest: f.qe.cat.byID[qPathL30]}, step: 1}
		if line := f.qe.pathChangeRefusal(f.sid, pick, 1); !strings.Contains(line, "your new path can keep") {
			t.Fatalf("changing to mixed should protect reward %d, got %q", tier, line)
		}
		f.exec("UPDATE charquests SET picks=? WHERE serverid=? AND questid=?",
			map[int]string{qPathReward: "1:3", qPathEpic: "1:6"}[tier], f.sid, tier)
		f.qe.ReloadCharacter(f.sid)
		if line := f.qe.pathChangeRefusal(f.sid, pick, 1); line != "" {
			t.Fatalf("changing to mixed with an eligible reward %d: %s", tier, line)
		}
	}
}
