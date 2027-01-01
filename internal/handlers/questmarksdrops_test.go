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

// dropFeathers is a give step for feathers, its hunt step and the engine that
// knows what drops them: crows of levels 1 to 6 and ravens of 6 to 8.
func dropFeathers(more ...string) (*QuestEngine, *database.QuestStep) {
	const feathers = 4882
	q := &QuestEngine{dropSrc: map[int][]string{feathers: append([]string{"crow", "Bloodfeather raven"}, more...)},
		dropLevels: map[int]map[string][]database.DropLevels{feathers: {"crow": {{Min: 1, Max: 6}}, "bloodfeather raven": {{Min: 6, Max: 8}}}}}
	give := &database.QuestStep{Kind: database.StepGive, Target: "Necromancer", Items: []database.ItemCount{{PatternID: feathers, Count: 2}}}
	return q, q.dropSteps(give, nil)[0]
}

// campAt is a camp of three of a creature of a level.
func campAt(id int, name string, level int, world uint8, x, z float32) []entity.NPCSpot {
	var out []entity.NPCSpot
	for i := range 3 {
		s := spotAt(id+i, name, world, x+float32(i)*10, z)
		s.Level = level
		out = append(out, s)
	}
	return out
}

// A level 3 necromancer after raven feathers (2026-12-31): the crows a little
// farther off are marked, not the level 7 ravens; a level 7 is sent to the
// nearest of them all. The controls: ravens far nearer than any crow are marked
// all the same, as are they where no crow stands in the player's world.
func TestDropHuntMarksWhatThePlayerCanTake(t *testing.T) {
	ravens := campAt(1, "Bloodfeather raven", 7, 0, 350, 0)
	for _, c := range []struct {
		what  string
		level int
		crows []entity.NPCSpot
		want  string
	}{
		{"a level 3", 3, campAt(11, "crow", 3, 0, 420, 0), "crow"},
		{"a level 7", 7, campAt(11, "crow", 3, 0, 420, 0), "Bloodfeather raven"},
		{"crows far off", 3, campAt(11, "crow", 3, 0, 9000, 0), "Bloodfeather raven"},
		{"crows of another world", 3, campAt(11, "crow", 3, 1, 10, 0), "Bloodfeather raven"},
		{"no crows", 3, nil, "Bloodfeather raven"},
	} {
		q, h := dropFeathers()
		kind, at := q.dropSpotsLocked(map[string][]entity.NPCSpot{"crow": c.crows, "bloodfeather raven": ravens}, h, 0, c.level, 0, 0, 0)
		if kind != markHunt || len(at) == 0 || at[0].Name != c.want {
			t.Errorf("%s: kind %d at %+v, want %s first", c.what, kind, at, c.want)
		}
	}
}

// A creature of a level its loot rows do not take in drops none, so its camp is
// no mark; the control: one they do.
func TestDropHuntPassesOverLevelsThatDropNone(t *testing.T) {
	q, h := dropFeathers()
	spots := map[string][]entity.NPCSpot{"crow": append(campAt(1, "crow", 20, 0, 100, 0), campAt(11, "crow", 6, 0, 5000, 0)...)}
	if _, at := q.dropSpotsLocked(spots, h, 0, 30, 0, 0, 0); len(at) != 1 || at[0].X < 5000 {
		t.Errorf("marks %+v, want the level 6 crows' alone", at)
	}
	delete(spots, "crow")
	spots["crow"] = campAt(1, "crow", 20, 0, 100, 0)
	q, h = dropFeathers()
	if _, at := q.dropSpotsLocked(spots, h, 0, 30, 0, 0, 0); len(at) != 0 {
		t.Errorf("marks %+v at crows that drop none", at)
	}
}

// An item more than maxDropNames creatures drop is hunted too: no mark but the
// hand-in NPC's was sent for one until 2026-12-31.
func TestDropHuntOfManyCreatures(t *testing.T) {
	store := newQuestFixture(t).qe.store
	var names []string
	for _, n := range []string{"a", "b", "c", "d", "e", "f", "g", "h", "i", "j"} {
		names = append(names, n+" rat")
	}
	q := &QuestEngine{dropSrc: map[int][]string{5: names}}
	h := q.dropSteps(&database.QuestStep{Kind: database.StepGive, Items: []database.ItemCount{{PatternID: 5, Count: 1}}}, nil)
	if len(h) != 1 || len(h[0].Targets()) != 10 {
		t.Fatalf("hunts %+v", h)
	}
	if _, at := q.dropSpotsLocked(map[string][]entity.NPCSpot{"j rat": campAt(1, "j rat", 2, 0, 50, 0)}, h[0], 0, 3, 0, 0, 0); len(at) != 1 || at[0].Name != "j rat" {
		t.Errorf("marks %+v, want the last rat's", at)
	}
	if src, levels := dropSources(store, nil); src != nil || levels != nil {
		t.Errorf("no quests: %v %v", src, levels)
	}
}

// The nearest few are nearestFirst's first, one a place: the player's world by
// distance, equals and another world's in the order given.
func TestPlacesNearestIsNearestFirstsOrder(t *testing.T) {
	spots := []entity.NPCSpot{spotAt(1, "a", 1, 0, 0), spotAt(2, "b", 0, 90, 0), spotAt(3, "c", 0, 30, 0), spotAt(4, "d", 0, 30.5, 0),
		spotAt(5, "e", 0, 0, 30), spotAt(6, "f", 1, 5, 5), spotAt(7, "g", 0, 10, 0)}
	for most, want := range [][]int{{}, {7}, {7, 3}, {7, 3, 5}, {7, 3, 5, 2}, {7, 3, 5, 2, 1}, {7, 3, 5, 2, 1, 6}, {7, 3, 5, 2, 1, 6}} {
		got := []int{}
		for _, s := range placesNearest(spots, most, 0, 0, 0) {
			got = append(got, int(s.ID))
		}
		if !reflect.DeepEqual(got, want) {
			t.Errorf("the nearest %d: %v, want %v", most, got, want)
		}
	}
}
