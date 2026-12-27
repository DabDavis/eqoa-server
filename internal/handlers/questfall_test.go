package handlers

import (
	"strings"
	"testing"

	"github.com/eqoa/server/internal/database"
	"github.com/eqoa/server/internal/entity"
)

// thugsFixture is Tarlin's Guards (Slagbreath petition 7456): a reach step at the
// foot of the floating tower, then three thugs to kill, or to fall to when fall
// is set, raised before the player; one of their name stands up in the tower.
func thugsFixture(t *testing.T, fall bool, towerY float32) *questFixture {
	t.Helper()
	f := newQuestFixture(t)
	f.tw.p.HP, f.tw.p.MaxHP = 100, 100
	spawn := `{"on":"start","do":"spawn","npc":"Tarlin's guard","hostile":true,"group":true}`
	evs := spawn + "," + spawn + "," + spawn
	if fall {
		evs += `,{"on":"start","do":"fall","text":"The thugs leave you for dead."}`
	}
	f.exec(`INSERT INTO quests (questid, name, enabled, giver) VALUES (143, 'Tarlin''s Guards', 1, 'Daresh')`)
	f.exec(`INSERT INTO queststeps (questid, step, kind, world, x, y, z, radius, journal) VALUES (143, 1, 'reach', 0, 25440, 94, 15725, 40, 'The foot of the tower.')`)
	f.exec(`INSERT INTO queststeps (questid, step, kind, target, count, journal, events) VALUES (143, 2, 'kill', 'Tarlin''s guard', 3, 'Kill or die.', ?)`, "["+evs+"]")
	f.exec(`INSERT INTO queststeps (questid, step, kind, target, journal) VALUES (143, 3, 'talk', 'Daresh', 'Return to Daresh.')`)
	f.qe.Reload()
	guard := &entity.NPC{ServerID: 115554, Name: "Tarlin's guard", Level: 40, Size: 1, HP: 100, MaxHP: 100,
		SpawnX: 25448, SpawnY: towerY, SpawnZ: 15733, X: 25448, Y: towerY, Z: 15733}
	f.tw.w.NPCs[guard.ServerID] = guard
	f.tw.w.SpatialIndex.Insert(guard.ServerID, guard.X, guard.Z)
	f.tw.p.X, f.tw.p.Y, f.tw.p.Z = 25440, 41, 15725
	if _, err := f.qe.SetCharacterQuest(f.sid, 143, QuestSetStep, 1); err != nil {
		t.Fatal(err)
	}
	f.qe.checkReach()
	if s, _ := f.progress(143); s != 2 || len(thugs(f)) != 3 {
		t.Fatalf("at the foot of the tower: step %d, %d thugs, want step 2 and three", s, len(thugs(f)))
	}
	return f
}

// thugs is the living copies a quest raised.
func thugs(f *questFixture) []*entity.NPC {
	var out []*entity.NPC
	for _, c := range f.tw.w.NPCs {
		if c.Temporary && !c.Dead && c.Name == "Tarlin's guard" {
			out = append(out, c)
		}
	}
	return out
}

// Gone, the thugs come again for a player back at the foot of the tower: the
// guard up in it is out of reach from there. With one on the ground beside the
// player they do not: that one can be hunted.
func TestThugsComeBackUnderTheTower(t *testing.T) {
	for _, tc := range []struct {
		name string
		y    float32
		want int
	}{{"a guard 53 up", 94, 3}, {"a guard on the ground", 41, 0}} {
		t.Run(tc.name, func(t *testing.T) {
			f := thugsFixture(t, false, tc.y)
			for _, c := range thugs(f) {
				f.tw.w.DespawnNPC(c.ServerID)
			}
			f.tw.p.X = 25440 + 60 // out of the place
			f.qe.respawnLost()
			if n := len(thugs(f)); n != 0 {
				t.Fatalf("60 off, %d came", n)
			}
			f.tw.p.X = 25440 - 30
			f.qe.respawnLost()
			if n := len(thugs(f)); n != tc.want {
				t.Errorf("back at the foot of the tower: %d thugs, want %d", n, tc.want)
			}
		})
	}
}

// A player the thugs kill has done the step; one who dies away from them, with
// them dead, or on a quest that asks the kills alone has not, nor one alive.
func TestAFallDoesAKillOrDieStep(t *testing.T) {
	for _, tc := range []struct {
		name string
		fall bool
		do   func(f *questFixture)
		want int
	}{
		{"killed by them", true, func(f *questFixture) { f.tw.p.HP = 0 }, 3},
		{"alive among them", true, func(f *questFixture) {}, 2},
		{"dead far off", true, func(f *questFixture) { f.tw.p.HP, f.tw.p.X = 0, f.tw.p.X+200 }, 2},
		{"dead, the thugs too", true, func(f *questFixture) {
			for _, c := range thugs(f) {
				f.tw.w.KillNPCNow(c.ServerID)
			}
			f.tw.p.HP = 0
		}, 2},
		{"a quest that asks the kills", false, func(f *questFixture) { f.tw.p.HP = 0 }, 2},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := thugsFixture(t, tc.fall, 94)
			tc.do(f)
			f.qe.checkFalls()
			if s, _ := f.progress(143); s != tc.want {
				t.Fatalf("at step %d, want %d", s, tc.want)
			}
			if tc.want == 3 && len(thugs(f)) != 0 {
				t.Errorf("%d thugs stand with nobody left to fight them", len(thugs(f)))
			}
		})
	}
}

// One of a group falling leaves the thugs to the others: they stand on, a mate's
// now, who falls to them in its turn and has done the step as well; one who is
// not on the step takes none.
func TestAFallenMatesThugsStay(t *testing.T) {
	f := thugsFixture(t, true, 94)
	mate := &entity.Player{ServerID: 2009, CharServerID: f.sid + 1000, Name: "Mate", HP: 100, MaxHP: 100, X: 25442, Y: 41, Z: 15727}
	f.tw.w.Players[mate.ServerID] = mate
	f.qe.mates = func(*entity.Player) []*entity.Player { return []*entity.Player{f.tw.p, mate} }
	mc := &questChar{serverID: mate.CharServerID, quests: map[int]*database.CharQuest{143: {ServerID: mate.CharServerID, QuestID: 143, Step: 1}}}
	f.qe.mu.Lock()
	f.qe.chars[mate.CharServerID] = mc
	f.qe.handSpawnsLocked(f.tw.p, f.qe.chars[f.sid], 143, 2)
	if n := len(f.qe.spawns[mate.CharServerID]); n != 0 {
		t.Errorf("a mate on another step has %d of the thugs", n)
	}
	mc.quests[143].Step = 2
	f.qe.mu.Unlock()

	f.tw.p.HP = 0
	f.qe.checkFalls()
	if s, _ := f.progress(143); s != 3 {
		t.Fatalf("the fallen is at step %d, want 3", s)
	}
	f.qe.mu.Lock()
	theirs, own := len(f.qe.spawns[mate.CharServerID]), len(f.qe.spawns[f.sid])
	mate.HP = 0
	fell := f.qe.fellOnStepLocked(mate, mc, 143, 2)
	f.qe.mu.Unlock()
	if theirs != 3 || own != 0 || len(thugs(f)) != 3 {
		t.Errorf("the mate has %d thugs, the fallen %d, %d stand: want all three the mate's", theirs, own, len(thugs(f)))
	}
	if !fell {
		t.Error("the mate, dead by the same thugs, has not fallen to them")
	}
}

// A mate who raised none falls to the group's thugs too.
func TestAFallToAMatesThugs(t *testing.T) {
	f := thugsFixture(t, true, 94)
	mate := &entity.Player{ServerID: 2009, CharServerID: f.sid + 1000, Name: "Mate", HP: 100, MaxHP: 100, X: 25442, Y: 41, Z: 15727}
	f.tw.w.Players[mate.ServerID] = mate
	f.qe.mates = func(*entity.Player) []*entity.Player { return []*entity.Player{f.tw.p, mate} }
	f.qe.mu.Lock()
	f.qe.spawns[mate.CharServerID], f.qe.spawns[f.sid] = f.qe.spawns[f.sid], nil
	f.qe.mu.Unlock()
	f.tw.p.HP = 0
	f.qe.checkFalls()
	if s, _ := f.progress(143); s != 3 {
		t.Errorf("at step %d, want 3", s)
	}
	if n := len(thugs(f)); n != 3 {
		t.Errorf("%d of the mate's thugs stand, want three", n)
	}
}

func TestFallEventsAreAKillStepsStart(t *testing.T) {
	if p := database.EventProblems(`[{"on":"start","do":"fall","text":"Down you go."}]`, true); len(p) != 0 {
		t.Errorf("a step's fall on its start: %v", p)
	}
	for _, s := range []string{`[{"on":"done","do":"fall"}]`, `[{"on":"near","do":"fall"}]`} {
		if p := database.EventProblems(s, true); len(p) == 0 || !strings.Contains(p[0], "a fall is a kill step's") {
			t.Errorf("%s: %v", s, p)
		}
	}
	if _, ok := fallEvent(&database.QuestStep{Kind: database.StepLoot, Events: []database.QuestEvent{{On: "start", Do: "fall"}}}); ok {
		t.Error("a loot step takes a fall")
	}
}
