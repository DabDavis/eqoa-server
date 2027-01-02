package handlers

import (
	"fmt"
	"testing"

	"github.com/eqoa/server/internal/database"
	"github.com/eqoa/server/internal/entity"
)

const hornQuest = 10020

// hornFixture is a quest whose boss rises at a reach step, drops a horn at the
// loot step after it, and wants the horn at the giver (Slagbreath quest 100790,
// Khelmarak).
func hornFixture(t *testing.T) (f *questFixture, giver uint32, horn int) {
	t.Helper()
	f = newQuestFixture(t)
	f.tw.p.HP, f.tw.p.MaxHP = 100, 100
	horn = f.pattern("Khelmarak's Horn", 1)
	n := &entity.NPC{ServerID: 122489, Name: "Khelmarak", Level: 50, HP: 100, MaxHP: 100, SpawnX: 26000, SpawnY: 54, SpawnZ: 15725}
	n.X, n.Y, n.Z = n.SpawnX, n.SpawnY, n.SpawnZ
	f.tw.w.NPCs[n.ServerID] = n
	f.tw.w.SpatialIndex.Insert(n.ServerID, n.X, n.Z)
	f.tw.w.SetSpawnOnly(map[string]bool{database.NPCClassKey("Khelmarak"): true})
	giver = f.tw.add(2, &entity.NPC{ServerID: 104753, Name: "Gilthirn", SpawnX: 25403.5, SpawnY: 54.1, SpawnZ: 15725.5})
	f.exec(`INSERT INTO quests (questid, name, enabled, giver, minlevel, maxlevel, classes, offer, accept, decline, started)
		VALUES (?, 'Ore for the Forge', 1, 'Gilthirn', 1, 70, '10', 'Gilthirn: Bring me the horn.', 'I will.', 'Not now.',
		'Gilthirn: Go.')`, hornQuest)
	f.exec(`INSERT INTO queststeps (questid, step, kind, world, x, y, z, radius, journal, events)
		VALUES (?, 1, 'reach', ?, ?, ?, ?, 40, 'Go to the back of the cave.', '[{"on":"done","do":"spawn","npc":"Khelmarak","hostile":true,"group":true,"minutes":60}]')`,
		hornQuest, f.tw.p.World, f.tw.p.X, f.tw.p.Y, f.tw.p.Z)
	f.exec(`INSERT INTO queststeps (questid, step, kind, target, items, count, journal)
		VALUES (?, 2, 'loot', 'Khelmarak', ?, 1, 'Kill Khelmarak and take the horn.')`, hornQuest, fmt.Sprint(horn))
	f.exec(`INSERT INTO queststeps (questid, step, kind, target, items, journal)
		VALUES (?, 3, 'give', 'Gilthirn', ?, 'Give the horn to Gilthirn.')`, hornQuest, fmt.Sprint(horn))
	if err := f.qe.Reload(); err != nil {
		t.Fatal(err)
	}
	return f, giver, horn
}

// hornTaken takes the quest, reaches the cave, kills Khelmarak and loots the horn.
func hornTaken(t *testing.T) (f *questFixture, giver uint32, horn int) {
	t.Helper()
	f, giver, horn = hornFixture(t)
	f.take(giver)
	f.qe.checkReach()
	k := f.liveRaised("Khelmarak")
	if len(k) != 1 {
		t.Fatalf("%d Khelmaraks raised at the cave, want one", len(k))
	}
	f.slayAndLoot(k[0], horn)
	if s, _ := f.progress(hornQuest); s != 3 || f.held(horn) != 1 {
		t.Fatalf("Khelmarak dead: step %d with %d horns, want step 3 with one", s, f.held(horn))
	}
	return f, giver, horn
}

// slayAndLoot kills a raised creature for the character and takes the piece off
// its corpse.
func (f *questFixture) slayAndLoot(k *entity.NPC, piece int) {
	f.t.Helper()
	k.Dead = true
	f.killBy(k.Name, k.ServerID, f.sid)
	f.own(piece, 1)
	f.qe.Looted(f.tw.s, f.tw.p, piece, 1)
}

// destroyHorn takes the horn out of the pack, as a Destroy does.
func (f *questFixture) destroyHorn(horn int) *database.CharInventoryEntry {
	f.t.Helper()
	rows, err := f.inv.GetCharacterItems(f.sid)
	if err != nil {
		f.t.Fatal(err)
	}
	var gone *database.CharInventoryEntry
	for i := range rows {
		if rows[i].Pattern.PatternID == horn {
			gone = &rows[i]
		}
	}
	if gone == nil {
		f.t.Fatal("no horn to destroy")
	}
	f.exec(`DELETE FROM charinventory WHERE serverid = ? AND patternid = ?`, f.sid, horn)
	rows, err = f.inv.GetCharacterItems(f.sid)
	if err != nil {
		f.t.Fatal(err)
	}
	f.tw.s.SetInventoryList(newInvList(rows))
	return gone
}

// The horn destroyed and not to be bought back, the quest given up and taken
// again goes back to the hunt, and Khelmarak rises again for the player in the
// cave (Slagbreath ticket 9010: it went on at the step that wants the horn,
// with nobody to raise Khelmarak).
func TestAQuestTakenAgainGoesBackToTheHuntForALostPiece(t *testing.T) {
	f, giver, horn := hornTaken(t)
	f.destroyHorn(horn)
	f.giveUp(hornQuest)
	f.relog()
	msgs := f.take(giver)
	if s, _ := f.progress(hornQuest); s != 2 {
		t.Fatalf("taken again without the horn, the quest is at step %d, want 2", s)
	}
	f.want(msgs, "box:"+fmt.Sprintf(questResumeLostLine, "Ore for the Forge", "Khelmarak's Horn"))
	f.qe.respawnLost()
	k := f.liveRaised("Khelmarak")
	if len(k) != 1 {
		t.Fatalf("%d Khelmaraks for the player in the cave, want one", len(k))
	}
	f.slayAndLoot(k[0], horn)
	if s, _ := f.progress(hornQuest); s != 3 || f.held(horn) != 1 {
		t.Fatalf("Khelmarak dead again: step %d with %d horns, want step 3 with one", s, f.held(horn))
	}
}

// The controls: the horn held, or on the buy-back list (named to the player),
// and the quest goes on at the step that wants it.
func TestAQuestTakenAgainKeepsItsStepWithThePieceToHand(t *testing.T) {
	t.Run("held", func(t *testing.T) {
		f, giver, _ := hornTaken(t)
		f.giveUp(hornQuest)
		f.relog()
		msgs := f.take(giver)
		if s, _ := f.progress(hornQuest); s != 3 {
			t.Fatalf("taken again with the horn, the quest is at step %d, want 3", s)
		}
		f.want(msgs, "box:"+fmt.Sprintf(questResumeLine, "Ore for the Forge"))
	})
	t.Run("on the buy-back list", func(t *testing.T) {
		f, giver, horn := hornTaken(t)
		row := f.destroyHorn(horn)
		if _, _, err := f.inv.AddBuyBack(f.sid, row, 1, 125, database.BuyBackDestroyed); err != nil {
			t.Fatal(err)
		}
		f.giveUp(hornQuest)
		f.relog()
		msgs := f.take(giver)
		if s, _ := f.progress(hornQuest); s != 3 {
			t.Fatalf("taken again with the horn to buy back, the quest is at step %d, want 3", s)
		}
		f.want(msgs, "box:"+fmt.Sprintf(questResumeBuyLine, "Khelmarak's Horn"))
	})
	// a hunt that paid is not done again: its reward would be paid twice
	t.Run("the hunt paid", func(t *testing.T) {
		f, giver, horn := hornTaken(t)
		f.exec(`UPDATE queststeps SET xp = 100 WHERE questid = ? AND step = 2`, hornQuest)
		if err := f.qe.Reload(); err != nil {
			t.Fatal(err)
		}
		f.destroyHorn(horn)
		f.giveUp(hornQuest)
		f.relog()
		f.take(giver)
		if s, _ := f.progress(hornQuest); s != 3 {
			t.Fatalf("taken again after a hunt that paid, the quest is at step %d, want 3", s)
		}
	})
}
