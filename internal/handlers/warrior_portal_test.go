package handlers

import (
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/eqoa/server/internal/entity"
)

func TestTheWarriorWrongPortalEjectsOnlyWrongCreditedPlayers(t *testing.T) {
	w := newTrigWorld(t)
	_, right := w.join(10, "Right route", 25000, 15000, 0)
	_, wrong := w.join(11, "Wrong route", 25002, 15002, 0)
	_, spectator := w.join(12, "Spectator", 25003, 15003, 0)
	_, looted := w.join(13, "Already looted the shard", 25004, 15004, 0)
	if _, err := w.db.Exec(`INSERT INTO charquests (serverid, questid, step) VALUES (?, 110163, 2)`, right.CharServerID); err != nil {
		t.Fatal(err)
	}
	if _, err := w.db.Exec(`INSERT INTO charquests (serverid, questid, step) VALUES (?, 110163, 3)`, looted.CharServerID); err != nil {
		t.Fatal(err)
	}
	w.setAt(4320, "Qeynos portal", "near", 100, 0, 25000, 54, 15000, `[
		{"do":"teleport","world":0,"x":4621,"y":57.66,"z":17186,"wakers_only":true,"unless_quest":110163,"unless_step":2}
	]`, true)
	party := &entity.WakerParty{Chars: []uint32{right.CharServerID, wrong.CharServerID, looted.CharServerID}}
	if _, err := w.e.Fire(4320, TriggerFirer{Waker: party, Quiet: true}); err != nil {
		t.Fatal(err)
	}
	if right.X != 25000 || spectator.X != 25003 || wrong.X != 4621 || wrong.Z != 17186 {
		t.Fatalf("portal moved the wrong players: right (%v, %v), wrong (%v, %v), spectator (%v, %v)",
			right.X, right.Z, wrong.X, wrong.Z, spectator.X, spectator.Z)
	}
	if looted.X != 25004 {
		t.Fatal("a character who already looted the right shard was moved")
	}
}

func TestTheWarriorJournalFlowFromInstaller(t *testing.T) {
	python, err := exec.LookPath("python3")
	if err != nil {
		t.Skip("the data installer needs python3")
	}
	f := newQuestFixture(t)
	f.tw.p.Level, f.tw.p.HP, f.tw.p.MaxHP = 60, 100, 100
	for _, id := range []int{700959, 701416, 701441} {
		donor := f.pattern("Quest item prototype", 1)
		f.exec("UPDATE itempattern SET patternid = ?, equipslot = -1 WHERE patternid = ?", id, donor)
	}
	hide := f.pattern("Bat hide prototype", 20)
	f.exec("UPDATE itempattern SET equipslot = -1 WHERE patternid = ?", hide)
	for _, name := range []string{"Khal Cavalry", "Guard Feston", "Gnadriin", "Portal of Zek",
		"bolash bat", "chiktar king", "chiktar royal guard"} {
		f.exec(`INSERT INTO npcs (npc_name, npc_level, npc_type, modelid, world, x_coord, y_coord, z_coord, size, hp)
			VALUES (?, 60, 0, 0, 0, 200, 54, 250, 1, 100)`, name)
	}
	f.exec(`INSERT INTO lootcreature (npc_name, region, source) VALUES ('chiktar royal guard', 'desert', 'category-seed')`)
	f.exec(`INSERT INTO spellpattern
		(spellid, abilitylvl, unk2, unk3, range, casttime, power, iconColor, icon, scope, recast, eqprequire, spellname, spelldesc)
		VALUES (700672, 50, 0, 0, 0, 0, 0, 0, 0, 0, 0, -1, 'Spiritform', '')`)
	var seq int
	var schema, path string
	if err := f.db.QueryRow("PRAGMA database_list").Scan(&seq, &schema, &path); err != nil {
		t.Fatal(err)
	}
	if out, err := exec.Command(python, "-I", filepath.Join("..", "..", "tools", "harbingers_part4_20261205.py"),
		path, "--apply").CombinedOutput(); err != nil {
		t.Fatalf("applying Part IV to the test database: %v\n%s", err, out)
	}
	if err := f.qe.Reload(); err != nil {
		t.Fatal(err)
	}
	const quest = 110161
	wantStep := func(want int) {
		t.Helper()
		if got, done := f.progress(quest); got != want || done != 0 {
			t.Fatalf("quest step = %d, done = %d, want step %d", got, done, want)
		}
	}
	warrior := f.tw.add(1, &entity.NPC{ServerID: 701, Name: "The Warrior (Freeport)", SpawnX: 25404, SpawnY: 54.1, SpawnZ: 15725})
	salin := f.tw.add(2, &entity.NPC{ServerID: 702, Name: "Salin", SpawnX: 25404, SpawnY: 54.1, SpawnZ: 15726})
	talk := func(npc uint32) {
		f.msgs()
		f.tw.talk(npc)
		if ask := boxID(f.msgs()); ask != 0 {
			f.tw.pick(ask, 0)
		}
	}
	talk(warrior)
	wantStep(1)
	loot := func(item, n int) {
		f.own(item, n)
		f.qe.Looted(f.tw.s, f.tw.p, item, n)
	}
	loot(718540, 1)
	wantStep(2)
	loot(718545, 1) // the Highpass shard
	wantStep(2)
	loot(718544, 1) // the Freeport shard
	wantStep(3)
	talk(salin)
	wantStep(4)
	f.killFor("Desmosdus Roost", 700)
	wantStep(5)
	loot(718541, 5)
	wantStep(6)
	talk(salin)
	wantStep(7)
	f.at(19333.4, 23158.7)
	f.tw.p.Y = 24.97
	f.qe.checkReach()
	wantStep(8)
	loot(718542, 1)
	wantStep(9)
	f.at(25403, 15725)
	f.tw.p.Y = 54.1
	talk(salin)
	if _, done := f.progress(quest); done != 1 || f.held(718543) != 1 {
		t.Fatalf("Part IV did not finish and grant Shiimea'Roh, done = %d, reward = %d", done, f.held(718543))
	}
	var charges int
	if err := f.db.QueryRow(`SELECT remaincharge FROM charinventory WHERE serverid = ? AND patternid = 718543`,
		f.sid).Scan(&charges); err != nil || charges != 5 {
		t.Fatalf("Shiimea'Roh charges = %d, want 5: %v", charges, err)
	}
}
