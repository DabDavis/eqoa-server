package handlers

import (
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/eqoa/server/internal/database"
	"github.com/eqoa/server/internal/entity"
)

// marksAt is the marks' NPCs with their kind and detail, "Name ?: detail" ("!" for a quest to take, "~" a hand-in not all held, "$" a seller).
func marksAt(marks []questMark) []string {
	var out []string
	for _, m := range marks {
		k := "?"
		if m.kind == markTake {
			k = "!"
		}
		if m.kind == markWait {
			k = "~"
		}
		if m.kind == markSell {
			k = "$"
		}
		d := ""
		if len(m.quests) > 0 {
			d = m.quests[0].detail
		}
		out = append(out, m.npc+" "+k+": "+d)
	}
	return out
}

// Petitions 3825 and 3827: a give step's item bought from a merchant marked only the NPC it is handed in to. With the
// pincers sold by three merchants (and held by a creature as loot, no merchant), the give step marks Kellina and the
// nearest merchant, "Sells cracked ant pincer" (its line names none: the nearest alone, Live petition 5771); once the
// player holds them, Kellina alone.
func TestQuestMarksTheSellersOfAGiveStepsItem(t *testing.T) {
	f := newQuestFixture(t)
	f.qe.mu.Lock()
	f.qe.noPackCache = true // the pack read at every pass: the pincers bought count at once
	f.qe.mu.Unlock()
	f.tw.p.HP = 100
	malsis := f.tw.add(1, &entity.NPC{ServerID: 701, Name: "Malsis", SpawnX: 25403.5, SpawnY: 54.1, SpawnZ: 15725.5})
	kellina := f.tw.add(2, &entity.NPC{ServerID: 702, Name: "Kellina", SpawnX: 25404, SpawnY: 54.1, SpawnZ: 15726})
	f.tw.add(3, &entity.NPC{ServerID: 703, Name: "Merchant Near", SpawnX: 25450, SpawnY: 54.1, SpawnZ: 15750, NPCType: 129})
	f.tw.add(4, &entity.NPC{ServerID: 704, Name: "Merchant Nearer", SpawnX: 25420, SpawnY: 54.1, SpawnZ: 15740, NPCType: 129})
	f.tw.add(5, &entity.NPC{ServerID: 705, Name: "Merchant Far", SpawnX: 27000, SpawnY: 54.1, SpawnZ: 17000, NPCType: 129})
	f.tw.add(6, &entity.NPC{ServerID: 706, Name: "pincer hoarder", SpawnX: 25410, SpawnY: 54.1, SpawnZ: 15730})
	for id := entity.EntityID(701); id <= 706; id++ {
		f.tw.w.NPCs[id].World = 0
	}
	for _, r := range []struct {
		name    string
		npcType int
		npcID   int
	}{{"Merchant Near", 129, 703}, {"Merchant Nearer", 129, 704}, {"Merchant Far", 129, 705}, {"pincer hoarder", 0, 706}} {
		f.exec(`INSERT INTO npcs (npc_name, npc_type, npc_id) VALUES (?, ?, ?)`, r.name, r.npcType, r.npcID)
		f.exec(`INSERT INTO npcitem (npcid, stackleft, remainHP, patternid, listnumber) VALUES (?, 20, 0, ?, 0)`, r.npcID, f.pincer)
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
	got := marksAt(marks)
	want := []string{"Kellina ~: 2 cracked ant pincer", "Merchant Nearer $: Sells cracked ant pincer"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("the give step's marks\n got %q\nwant %q", got, want)
	}
	for _, m := range marks[1:] {
		if m.quests[0].name != "The pincers" || m.quests[0].line != "Bring Kellina two cracked ant pincers." {
			t.Errorf("a seller's mark %+v, want the quest's name and the step's line", m.quests[0])
		}
	}

	// one of the two held: still no "?"
	f.own(f.pincer, 1)
	f.qe.syncMarks(time.Now())
	if marks, ok := sentMarks(t, f.tw.s); ok {
		for _, m := range marks {
			if m.kind == markStep {
				t.Fatalf("one pincer of two held: %q, want no step to complete", marksAt(marks))
			}
		}
	}

	// held: the hand-in NPC alone, a "?" now
	f.own(f.pincer, 1)
	f.qe.syncMarks(time.Now())
	marks, _ = sentMarks(t, f.tw.s)
	if got := marksAt(marks); !reflect.DeepEqual(got, []string{"Kellina ?: 2 cracked ant pincer"}) {
		t.Fatalf("with the pincers held: %q, want Kellina's alone", got)
	}
}

// The step's journal line names its seller ("Buy yerg oil from Merchant Lorili Ashgo at Marr's Fist": some 150
// merchants sell yerg oil): that one is marked, whoever is nearer; a line naming none of them marks the nearest.
func TestQuestSellerMarkIsTheOneTheStepNames(t *testing.T) {
	sellers := []string{"Dominic Sorelli", "Merchant Lorili Ashgo", "Alana", "Merchant Ash"}
	for _, c := range []struct {
		journal string
		want    []string
		named   bool
	}{
		{"Buy yerg oil from Merchant Lorili Ashgo at Marr's Fist, west of Freeport, for Dilina McNerian.", []string{"Merchant Lorili Ashgo"}, true},
		{"Buy a bottle of blessed water from Alana at the Temple of Marr, north-east of Freeport, for Dilina.", []string{"Alana"}, true},
		{"Bring Dilina some yerg oil.", sellers, false},
		// a name inside another word is no name ("Alanaria", "Merchant Ashgo" is not "Merchant Ash")
		{"Ask at Alanaria's stall, or Merchant Ashgo's.", sellers, false},
	} {
		if got, named := sellersFor(sellers, c.journal); !reflect.DeepEqual(got, c.want) || named != c.named {
			t.Errorf("%q: %q (named %v), want %q (named %v)", c.journal, got, named, c.want, c.named)
		}
	}
}

// sellerStepsLocked marks only a give or show step's sold items the pack lacks.
func TestQuestSellerStepsOnlyForWhatIsSold(t *testing.T) {
	f := newQuestFixture(t)
	f.qe.mu.Lock()
	defer f.qe.mu.Unlock()
	f.qe.sellerSrc = map[int][]string{f.pincer: {"Merchant Near"}}
	f.qe.names = map[int]string{f.pincer: "cracked ant pincer"}
	give := &database.QuestStep{Kind: database.StepGive, Target: "Kellina", Items: []database.ItemCount{{PatternID: f.pincer, Count: 2}}}
	show := &database.QuestStep{Kind: database.StepShow, Target: "Kellina", Items: []database.ItemCount{{PatternID: f.pincer, Count: 1}}}
	for _, st := range []*database.QuestStep{give, show} {
		got := f.qe.sellerStepsLocked(f.tw.p, st)
		if len(got) != 1 || got[0].detail != "Sells cracked ant pincer" || got[0].step.Kind != database.StepTalk ||
			got[0].step.Target != "Merchant Near" {
			t.Fatalf("%s step: %+v", st.Kind, got)
		}
	}
	// controls: an item no merchant sells, a talk step, a loot step
	for _, st := range []*database.QuestStep{
		{Kind: database.StepGive, Target: "Kellina", Items: []database.ItemCount{{PatternID: f.bone, Count: 1}}},
		{Kind: database.StepTalk, Target: "Kellina"},
		{Kind: database.StepLoot, Target: "ant", Items: []database.ItemCount{{PatternID: f.pincer, Count: 1}}},
	} {
		if got := f.qe.sellerStepsLocked(f.tw.p, st); len(got) != 0 {
			t.Errorf("%s step of %v: %+v, want none", st.Kind, st.Items, got)
		}
	}
	if n := f.qe.sellerNames(give); !strings.EqualFold(strings.Join(n, ","), "Merchant Near") {
		t.Errorf("sellerNames %q", n)
	}
}
