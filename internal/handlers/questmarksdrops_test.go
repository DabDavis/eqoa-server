package handlers

import (
	"reflect"
	"testing"

	"github.com/eqoa/server/internal/database"
	"github.com/eqoa/server/internal/entity"
)

// Petition 3221: a give step's sashes are farmed off creatures through their loot
// tables; the step marks their camp as a hunt (at its place), not only the giver.
func TestGiveStepMarksItsItemsDropCamp(t *testing.T) {
	q := &QuestEngine{dropSrc: map[int][]string{701525: {"bandit", "bandit henchman"}}}
	give := &database.QuestStep{Kind: database.StepGive, Target: "Zarakiel", World: 0, X: 14700, Z: 14520,
		Items: []database.ItemCount{{PatternID: 701525, Count: 4}}}
	hunts := q.dropSteps(give, nil)
	if len(hunts) != 1 {
		t.Fatalf("dropSteps: %d hunts, want 1", len(hunts))
	}
	h := hunts[0]
	if h.Kind != database.StepLoot || h.Target != "bandit" || len(h.Also) != 1 || h.NPCID != 0 {
		t.Fatalf("dropSteps: %+v", h)
	}
	if give.Kind != database.StepGive || give.Target != "Zarakiel" {
		t.Fatalf("the give step itself was changed: %+v", give)
	}
	spots := map[string][]entity.NPCSpot{"bandit": {
		spotAt(1, "bandit", 0, 14859, 14518), spotAt(2, "bandit", 0, 14857, 14590), spotAt(3, "bandit", 0, 14718, 14500),
		spotAt(4, "bandit", 0, 24000, 1000), spotAt(5, "bandit", 0, 24020, 1010), spotAt(6, "bandit", 0, 24030, 1020),
		spotAt(7, "bandit", 0, 24040, 1030),
	}, "bandit henchman": {spotAt(8, "bandit henchman", 0, 14800, 14540)}}
	kind, at := q.stepSpotsLocked(spots, h, 0, 0, 14084, 14525)
	if kind != markHunt || len(at) == 0 {
		t.Fatalf("no hunt mark: %v %v", kind, at)
	}
	for _, s := range at {
		if s.X > 15000 {
			t.Errorf("a mark at the far camp: %v", at)
		}
	}
	// the giver's own mark is unchanged
	if k, g := q.stepSpotsLocked(map[string][]entity.NPCSpot{"zarakiel": {spotAt(9, "Zarakiel", 0, 15000, 15000)}}, give, 0, 0, 0, 0); k != markStep || len(g) != 1 {
		t.Errorf("the giver: %v %v", k, g)
	}
	// controls: no creature drops it, or not a give step
	if q.dropSteps(&database.QuestStep{Kind: database.StepGive, Target: "Zarakiel", Items: []database.ItemCount{{PatternID: 5, Count: 1}}}, nil) != nil {
		t.Error("an item nothing drops marked")
	}
	if q.dropSteps(&database.QuestStep{Kind: database.StepTalk, Target: "Zarakiel"}, nil) != nil {
		t.Error("a talk step marked")
	}
}

// Heirloom petition 4754 (The Smoky Dagger: firefly wings and bat meat): each dropped item still lacking marks its own
// creatures, and one in the pack marks none. The first item's alone were marked, until the whole step was in hand.
func TestGiveStepMarksEachDroppedItemStillLacking(t *testing.T) {
	f := newQuestFixture(t)
	f.qe.mu.Lock()
	f.qe.noPackCache = true
	f.qe.dropSrc = map[int][]string{f.pincer: {"ant"}, f.bone: {"skeleton"}}
	f.qe.mu.Unlock()
	give := &database.QuestStep{Kind: database.StepGive, Target: "Kellina",
		Items: []database.ItemCount{{PatternID: f.pincer, Count: 2}, {PatternID: f.bone, Count: 1}}}
	hunted := func() []string {
		f.qe.mu.Lock()
		defer f.qe.mu.Unlock()
		out := []string{}
		for _, h := range f.qe.lackedDropsLocked(f.tw.p, give) {
			out = append(out, h.Target)
		}
		return out
	}
	for _, c := range []struct {
		own, n int
		want   []string
	}{{0, 0, []string{"ant", "skeleton"}}, {f.pincer, 2, []string{"skeleton"}}, {f.bone, 1, []string{}}} {
		if c.n > 0 {
			f.own(c.own, c.n)
		}
		if got := hunted(); !reflect.DeepEqual(got, c.want) {
			t.Errorf("with %d of item %d more: hunts %q, want %q", c.n, c.own, got, c.want)
		}
	}
}
