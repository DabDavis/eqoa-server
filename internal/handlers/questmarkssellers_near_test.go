package handlers

import (
	"reflect"
	"testing"
	"time"

	"github.com/eqoa/server/internal/entity"
)

// Live petition 5771: a give step's item that three merchants sell, the step's journal line naming none of them,
// marked the nearest two: the one 210 from the hand-in NPC, whose "?" sits on the hand-in NPC's own on the map, and
// one 1,100 off in another town, the only seller's mark the player could pick out ("it makes the designated
// merchant ... all the way in Fayspires"). The layout is Live's (Salithal's Weapon, step 2): the hand-in NPC where
// the player stands, the sellers 210, 1,100 and 3,600 off, their spawn ids and names in Live's orders (the nearest
// the highest id and the first by name). Now the nearest seller alone is marked; and wherever the player stands,
// the one nearest it (the control: by the far town, that town's).
func TestQuestSellerMarkIsTheNearestOfThree(t *testing.T) {
	f := newQuestFixture(t)
	f.qe.mu.Lock()
	f.qe.noPackCache = true
	f.qe.mu.Unlock()
	f.tw.p.HP = 100
	malsis := f.tw.add(1, &entity.NPC{ServerID: 701, Name: "Malsis", SpawnX: 25403.5, SpawnY: 54.1, SpawnZ: 15725.5})
	kellina := f.tw.add(2, &entity.NPC{ServerID: 702, Name: "Kellina", SpawnX: 25404, SpawnY: 54.1, SpawnZ: 15726})
	sellers := []struct {
		id   entity.EntityID
		name string
		x, z float32
	}{
		{913, "Bowyer Eoli", 25404 - 3052, 15726 + 2000},
		{104435, "Bowyer Lylora", 25404 + 915, 15726 - 640},
		{104706, "Bowyer Derinthal", 25404 - 208, 15726 + 31},
	}
	for i, s := range sellers {
		f.tw.add(3+i, &entity.NPC{ServerID: s.id, Name: s.name, SpawnX: s.x, SpawnY: 69.4, SpawnZ: s.z, NPCType: 129})
		f.exec(`INSERT INTO npcs (id, npc_name, npc_type, npc_id) VALUES (?, ?, 129, ?)`, s.id, s.name, s.id)
		f.exec(`INSERT INTO npcitem (npcid, stackleft, remainHP, patternid, listnumber) VALUES (?, 20, 0, ?, 0)`, s.id, f.pincer)
	}
	for _, id := range []entity.EntityID{701, 702, 913, 104435, 104706} {
		f.tw.w.NPCs[id].World = 0
	}
	if err := f.qe.Reload(); err != nil {
		t.Fatal(err)
	}
	f.qe.SetMarkers(f.tw.s, f.tw.p, true)
	f.tw.talk(malsis)
	f.tw.pick(boxID(f.msgs()), 0)
	f.tw.talk(kellina) // the talk step: now the give step
	f.qe.syncMarks(time.Now())
	marks, _ := sentMarks(t, f.tw.s)
	want := []string{"Kellina ?: 2 cracked ant pincer", "Bowyer Derinthal ?: Sells cracked ant pincer"}
	if got := marksAt(marks); !reflect.DeepEqual(got, want) {
		t.Fatalf("by the hand-in NPC, the give step's marks\n got %q\nwant %q", got, want)
	}

	// the control: by the far town, its seller
	f.tw.p.X, f.tw.p.Z = 25404+900, 15726-630
	f.qe.syncMarks(time.Now())
	marks, _ = sentMarks(t, f.tw.s)
	want = []string{"Bowyer Lylora ?: Sells cracked ant pincer", "Kellina ?: 2 cracked ant pincer"}
	if got := marksAt(marks); !reflect.DeepEqual(got, want) {
		t.Fatalf("by the far town, the give step's marks\n got %q\nwant %q", got, want)
	}
}
