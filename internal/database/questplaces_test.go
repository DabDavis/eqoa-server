package database

import (
	"path/filepath"
	"testing"
)

// A reach step's other places (queststeps.places, Live petition 7983): the
// column made on an open; read with the step, a place of no x and z left out;
// the step reached at its own place and at each other, each at its own radius
// (15 when none) and height, and nowhere else.
func TestAReachStepsOtherPlaces(t *testing.T) {
	db, err := NewSQLite(filepath.Join(t.TempDir(), "q.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if has, err := hasColumn(db.DB, "queststeps", "places"); err != nil || !has {
		t.Fatalf("queststeps.places missing (%v)", err)
	}
	if _, err := db.Exec(`INSERT INTO quests (questid, name, enabled) VALUES (1, 'Books', 1)`); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`INSERT INTO queststeps (questid, step, kind, world, x, y, z, radius, height, places) VALUES
		(1, 1, 'reach', 0, 100, 10, 200, 6, 4, '[{"world":0,"x":500,"y":50,"z":600,"radius":8,"height":4,"note":"the library"},
			{"world":2,"x":900,"z":950},{"world":0,"note":"no place"}]'),
		(1, 2, 'reach', 0, 100, 10, 200, 0, 0, ''),
		(1, 3, 'reach', 0, 0, 0, 0, 0, 0, '[{"world":0,"x":70,"z":80}]')`); err != nil {
		t.Fatal(err)
	}
	qs, err := NewQuestStore(db).LoadQuests()
	if err != nil || len(qs) != 1 || len(qs[0].Steps) != 3 {
		t.Fatalf("read %+v: %v", qs, err)
	}
	st := &qs[0].Steps[0]
	if len(st.Places) != 2 {
		t.Fatalf("the other places: %+v", st.Places)
	}
	for _, c := range []struct {
		step    int
		world   int
		x, y, z float32
		want    float32 // the reached place's x, 0 none
	}{
		{1, 0, 103, 11, 203, 100},
		{1, 0, 108, 11, 200, 0},    // past its 6
		{1, 0, 100, 15, 200, 0},    // a floor up
		{1, 0, 505, 51, 605, 500},  // the library
		{1, 0, 505, 56, 605, 0},    // its next floor
		{1, 1, 505, 51, 605, 0},    // another world
		{1, 2, 910, 400, 960, 900}, // no radius: 15; no height: any
		{1, 2, 916, 400, 950, 0},   // past 15
		{2, 0, 110, 300, 205, 100}, // its own place alone
		{2, 0, 500, 50, 600, 0},    // the other step's
		{3, 0, 70, 0, 80, 70},      // no place of its own
		{3, 0, 0, 0, 0, 0},         // and 0, 0 is none
	} {
		pl := qs[0].Step(c.step).ReachedAt(c.world, c.x, c.y, c.z)
		if c.want == 0 && pl != nil || c.want != 0 && (pl == nil || pl.X != c.want) {
			t.Errorf("step %d at world %d (%v, %v, %v): %+v, want the place at x %v", c.step, c.world, c.x, c.y, c.z, pl, c.want)
		}
	}
	var none *QuestStep
	if none.ReachPlaces() != nil || none.ReachedAt(0, 100, 10, 200) != nil {
		t.Error("no step has places")
	}
}

// What the panel says of a places column.
func TestPlaceProblems(t *testing.T) {
	for _, c := range []struct {
		s, kind string
		want    int
	}{
		{"", StepTalk, 0},
		{`[{"world":0,"x":500,"z":600}]`, StepReach, 0},
		{`[{"world":0,"x":500,"z":600}]`, StepTalk, 1},
		{`[{"world":0}]`, StepReach, 1},
		{`[{"world":0,"x":5,"z":6,"radius":-1}]`, StepReach, 1},
		{`{"x":5}`, StepReach, 1},
	} {
		if got := PlaceProblems(c.s, c.kind); len(got) != c.want {
			t.Errorf("%q on a %s step: %q, want %d", c.s, c.kind, got, c.want)
		}
	}
	if _, err := ParseStepPlaces(`{"x":5}`); err == nil {
		t.Error("an object read as a list")
	}
}

// Reach steps next to one another with anyorder are one group, as steps at an
// NPC are; a kill between them, or anyorder off, ends it.
func TestReachStepsMayBeAGroup(t *testing.T) {
	q := &Quest{Steps: []QuestStep{
		{Step: 1, Kind: StepTalk}, {Step: 2, Kind: StepReach, AnyOrder: true}, {Step: 3, Kind: StepReach, AnyOrder: true},
		{Step: 4, Kind: StepTalk, AnyOrder: true}, {Step: 5, Kind: StepKill, AnyOrder: true}, {Step: 6, Kind: StepReach, AnyOrder: true}}}
	if g := q.AnyOrderGroup(3); len(g) != 3 || g[0].Step != 2 || g[2].Step != 4 {
		t.Errorf("step 3's group: %+v", g)
	}
	for _, n := range []int{1, 5, 6} {
		if g := q.AnyOrderGroup(n); g != nil {
			t.Errorf("step %d is in a group: %+v", n, g)
		}
	}
}
