package handlers

import (
	"testing"

	"github.com/eqoa/server/internal/entity"
	"github.com/eqoa/server/internal/session"
)

// Heirloom petition 4743 (Wanuven): Arios the Battered's step 11 brings
// Bloodletter by his npcs row ("#168608": four more of the name stand on the
// Isle of Dread). A keep restart mid-fight, or a fight lost, took him for good:
// nothing knew "#168608" for the step's creature. He comes again at once after
// a keep restart, and else by the NPC of the step before; not away from it, and
// not while he stands.
func TestALostSpawnPickedByItsRowComesBack(t *testing.T) {
	f := newQuestFixture(t)
	f.tw.p.HP, f.tw.p.MaxHP = 100, 100
	const cx, cz = 24276, 3544
	f.exec(`INSERT INTO npcs (id, npc_name) SELECT 168608, 'Bloodletter'`)
	f.exec(`INSERT INTO quests (questid, name, enabled, giver) VALUES (131, 'Arios the Battered', 1, 'Arios')`)
	f.exec(`INSERT INTO queststeps (questid, step, kind, target, journal) VALUES (131, 1, 'talk', 'Graumaud Ritualist', 'Speak.')`)
	f.exec(`INSERT INTO queststeps (questid, step, kind, target, journal, events)
		VALUES (131, 2, 'kill', 'Bloodletter', 'Defeat him.', '[{"on":"start","do":"spawn","npc":"#168608","hostile":true}]')`)
	f.qe.Reload()
	put := func(id entity.EntityID, name string, x float32) {
		n := &entity.NPC{ServerID: id, Name: name, Level: 55, HP: 100, MaxHP: 100,
			SpawnX: x, SpawnY: 54, SpawnZ: cz, X: x, Y: 54, Z: cz}
		f.tw.w.NPCs[id] = n
		f.tw.w.SpatialIndex.Insert(id, n.X, n.Z)
	}
	put(122786, "Graumaud Ritualist", cx)
	put(168608, "Bloodletter", cx+900)
	put(163618, "Bloodletter", cx+950)
	f.tw.p.X, f.tw.p.Z = cx+3, cz
	if _, err := f.qe.SetCharacterQuest(f.sid, 131, QuestSetStep, 2); err != nil {
		t.Fatal(err)
	}
	if n := f.liveCopies(); n != 1 {
		t.Fatalf("the step started: %d Bloodletters, want 1", n)
	}
	lose := func() {
		t.Helper()
		back := f.qe.sessionOf
		f.qe.sessionOf = func(uint32) *session.Session { return nil }
		f.qe.expireSpawns()
		f.qe.sessionOf = back
		if n := f.liveCopies(); n != 0 {
			t.Fatalf("lost, %d stay", n)
		}
	}
	lose()
	f.tw.p.X = cx + 60
	f.qe.respawnLost()
	if n := f.liveCopies(); n != 0 {
		t.Fatalf("60 from the ritualist: %d came", n)
	}
	f.tw.p.X = cx + 5
	f.qe.respawnLost()
	f.qe.respawnLost()
	if n := f.liveCopies(); n != 1 {
		t.Fatalf("by the ritualist again: %d Bloodletters, want 1", n)
	}

	// the keep restart: owed where the player stands
	lose()
	f.tw.p.X = cx + 60
	f.tw.s.SetCharacterInWorld(true)
	f.qe.owed = map[uint32]map[[2]int]bool{f.sid: {{131, 2}: true}}
	f.qe.respawnLost()
	if n := f.liveCopies(); n != 1 {
		t.Fatalf("after a keep restart: %d Bloodletters, want 1", n)
	}
}
