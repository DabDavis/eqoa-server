package handlers

import (
	"strings"
	"testing"
	"time"

	"github.com/eqoa/server/internal/entity"
)

// questnear.go's tests: a step's near events (Heirloom petition 3332, Tallon's
// fortress woken again by a player past its reach step; the owner 2026-11-27).

// nearFixture is quest 90 ("Tallon Zek", repeatable): step 1 a kill with no
// near event, steps 2 and 3 kills whose near events fire "Fortress" (lock
// "fortress", said "Awake already." while held) and "Post" (lock "post") within
// 50 of 100, 200 in world 0; its engine's own ticks stopped, the triggers' on
// the engine every look uses.
func nearFixture(t *testing.T) (*questFixture, *TriggerEngine) {
	t.Helper()
	f := newQuestFixture(t)
	f.qe.Stop()
	f.tw.p.HP, f.tw.p.MaxHP = 100, 100 // a dead player stands nowhere
	e := NewTriggerEngine(f.db, f.tw.w, f.tw.mgr, f.inv)
	triggerEngine.Store(e)
	t.Cleanup(func() { triggerEngine.CompareAndSwap(e, nil) })
	f.exec(`INSERT INTO gmtriggers (slot, name, world, x, y, z, steps) VALUES
		(30, 'Fortress', 0, 100, 0, 200, '[{"do":"lock","lock":"fortress"},{"do":"clock","seconds":7200,"empty":900},{"do":"wait","seconds":7200},{"do":"end"}]'),
		(31, 'Post', 0, 100, 0, 200, '[{"do":"lock","lock":"post"},{"do":"clock","seconds":7200,"empty":900},{"do":"wait","seconds":7200},{"do":"end"}]')`)
	if err := e.Reload(); err != nil {
		t.Fatal(err)
	}
	near := `[{"on":"near","do":"trigger","trigger":"Fortress","world":0,"x":100,"z":200,"radius":50,"text":"Awake already."},` +
		`{"on":"near","do":"trigger","trigger":"Post","x":100,"z":200,"radius":50}]`
	f.exec(`INSERT INTO quests (questid, name, enabled, giver, repeatable) VALUES (90, 'Tallon Zek', 1, 'Julaech', 1)`)
	f.exec(`INSERT INTO queststeps (questid, step, kind, target, journal, events) VALUES
		(90, 1, 'kill', 'Zek troop', 'Kill a Zek troop.', ''),
		(90, 2, 'kill', 'Zek sentry', 'Kill the Zek sentry.', '` + near + `'),
		(90, 3, 'kill', 'Tallon Zek', 'Kill Tallon Zek.', '` + near + `')`)
	if err := f.qe.Reload(); err != nil {
		t.Fatal(err)
	}
	if _, err := f.qe.SetCharacterQuest(f.sid, 90, QuestGive, 0); err != nil {
		t.Fatal(err)
	}
	f.msgs()
	return f, e
}

// woke is which of the two triggers' locks are held.
func woke(e *TriggerEngine) (fort, post bool) { return e.BusyNamed("Fortress"), e.BusyNamed("Post") }

// A player on a near step standing in its place fires its triggers, both, once
// each coming in: not again while it stays (the runs ended under it), again
// when it steps out and in. The controls: on a step with no near event (step
// 1) nothing fires at the place; on the step, outside the radius, nothing; the
// quest moved on to a step of the same place while it stands there is no
// coming in; a login is one.
func TestANearStepFiresItsTriggersOnceEachComingIn(t *testing.T) {
	f, e := nearFixture(t)
	stop := func() { e.StopRuns(30); e.StopRuns(31) }

	f.at(110, 210) // at the place, on step 1
	f.qe.checkNear(time.Now())
	if fort, post := woke(e); fort || post {
		t.Fatalf("off the step: fired (%v, %v)", fort, post)
	}
	if _, err := f.qe.SetCharacterQuest(f.sid, 90, QuestSetStep, 2); err != nil {
		t.Fatal(err)
	}
	f.at(100, 260) // 60 away
	f.qe.checkNear(time.Now())
	if fort, post := woke(e); fort || post {
		t.Fatalf("outside the radius: fired (%v, %v)", fort, post)
	}
	f.at(100, 240) // 40 away
	f.qe.checkNear(time.Now())
	if fort, post := woke(e); !fort || !post {
		t.Fatalf("on the step in the place: fired (%v, %v), want both", fort, post)
	}
	if m := f.msgs(); strings.Contains(strings.Join(m, "\n"), "Awake already.") {
		t.Errorf("told the lock is held by its own firing: %q", m)
	}

	stop()
	f.qe.checkNear(time.Now())
	f.qe.checkNear(time.Now())
	if fort, post := woke(e); fort || post {
		t.Fatalf("fired again while it stayed (%v, %v)", fort, post)
	}

	f.at(300, 300) // out
	f.qe.checkNear(time.Now())
	f.at(95, 205) // and in again
	f.qe.checkNear(time.Now())
	if fort, post := woke(e); !fort || !post {
		t.Fatalf("in again: fired (%v, %v), want both", fort, post)
	}

	// step 2 done in the fortress: step 3's place is the same, no coming in
	stop()
	if _, err := f.qe.SetCharacterQuest(f.sid, 90, QuestSetStep, 3); err != nil {
		t.Fatal(err)
	}
	f.qe.checkNear(time.Now())
	if fort, post := woke(e); fort || post {
		t.Fatalf("the next step at the same place fired again (%v, %v)", fort, post)
	}

	// a login there is a coming in
	f.qe.LoggedIn(f.sid)
	f.qe.checkNear(time.Now())
	if fort, post := woke(e); !fort || !post {
		t.Fatalf("a login in the place: fired (%v, %v), want both", fort, post)
	}
}

// While a run holds the fortress's lock the player coming in is told the
// trigger event's text, once that coming in, and nothing fires (not the post
// either: the place's events run together, as step 4's reach waits on both);
// the lock free while it stays, they run then. The control: another coming in
// with the lock held is told again.
func TestANearStepWaitsForItsTriggersLock(t *testing.T) {
	f, e := nearFixture(t)
	if _, err := f.qe.SetCharacterQuest(f.sid, 90, QuestSetStep, 3); err != nil {
		t.Fatal(err)
	}
	if _, err := e.FireNamed("Fortress", TriggerFirer{Name: "Other", Quiet: true}); err != nil {
		t.Fatal(err)
	}
	f.msgs()
	told := func() int {
		n := 0
		for _, m := range f.msgs() {
			if strings.Contains(m, "Awake already.") {
				n++
			}
		}
		return n
	}

	f.at(100, 200)
	f.qe.checkNear(time.Now())
	f.qe.checkNear(time.Now())
	f.qe.checkNear(time.Now())
	if n := told(); n != 1 {
		t.Errorf("told %d times in three looks, want once", n)
	}
	if _, post := woke(e); post {
		t.Fatal("the post fired while the fortress's lock was held")
	}

	f.at(400, 400)
	f.qe.checkNear(time.Now())
	f.at(100, 200)
	f.qe.checkNear(time.Now())
	if n := told(); n != 1 {
		t.Errorf("coming in again with the lock held: told %d times, want once", n)
	}

	e.StopRuns(30) // the other raid's run ends
	if fort, _ := woke(e); fort {
		t.Fatal("the lock still held after its run ended")
	}
	f.qe.checkNear(time.Now())
	if fort, post := woke(e); !fort || !post {
		t.Fatalf("the lock free while it stayed: fired (%v, %v), want both", fort, post)
	}
	f.qe.checkNear(time.Now())
	if n := told(); n != 0 {
		t.Errorf("told %d times after its own firing, want none", n)
	}
}

// A near event with no place of its own holds at its step's (its radius and
// height): the control, a step with neither, has none.
func TestANearEventTakesItsStepsPlace(t *testing.T) {
	f, e := nearFixture(t)
	f.exec(`INSERT INTO quests (questid, name, enabled, giver) VALUES (91, 'Fort Reach', 1, 'Julaech')`)
	f.exec(`INSERT INTO queststeps (questid, step, kind, target, world, x, y, z, radius, height, journal, events) VALUES
		(91, 1, 'kill', 'Zek sentry', 0, 500, 10, 500, 20, 5, 'Kill the sentry.', '[{"on":"near","do":"trigger","trigger":"Fortress"}]')`)
	if err := f.qe.Reload(); err != nil {
		t.Fatal(err)
	}
	if _, err := f.qe.SetCharacterQuest(f.sid, 91, QuestGive, 0); err != nil {
		t.Fatal(err)
	}
	f.tw.p.Y = 30 // 20 above the step's floor: out of its height
	f.at(505, 505)
	f.qe.checkNear(time.Now())
	if fort, _ := woke(e); fort {
		t.Fatal("fired out of the step's height")
	}
	f.tw.p.Y = 12
	f.at(530, 500) // 30 away: past its 20
	f.qe.checkNear(time.Now())
	if fort, _ := woke(e); fort {
		t.Fatal("fired outside the step's radius")
	}
	f.at(515, 500)
	f.qe.checkNear(time.Now())
	if fort, _ := woke(e); !fort {
		t.Fatal("not fired within the step's place")
	}
}

// Coming in again while one's own creature stands: told it is here, not that
// others are (Live petition 7703). A group mate's run the same. Once it has
// fallen and the lock is still held, that it is to come again (petition 7738).
// The control: a stranger's run keeps the words for a lock held, whatever stands.
func TestANearStepNamesOnesOwnCreature(t *testing.T) {
	const (
		others = "Others are there already. Come back when they are done."
		here   = "Rauntet is here already. Have a look around."
		fell   = "Rauntet has only just fallen. Stay close, and it will be back for you soon."
		yet    = "It isn't over here yet. Stay close."
	)
	for _, tc := range []struct {
		name string
		by   string // whose run: "own" (its near event's), "mate", "stranger"
		now  string // what became of what it raised: "" it stands, "fell", "gone" (not by a death)
		want string
	}{
		{"one's own", "own", "", here},
		{"a group mate's", "mate", "", here},
		{"a stranger's", "stranger", "", others},
		{"one's own, its creature dead", "own", "fell", fell},
		{"a group mate's, its creature dead", "mate", "fell", fell},
		{"a stranger's, its creature dead", "stranger", "fell", others},
		{"one's own, its creature gone", "own", "gone", yet},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f, e := nearFixture(t)
			f.tw.w.NPCs[706] = &entity.NPC{ServerID: 706, Name: "Rauntet", HP: 100, MaxHP: 100, Level: 38, X: 100, Y: 0, Z: 200}
			f.exec(`INSERT INTO gmtriggers (slot, name, world, x, y, z, steps) VALUES (32, 'Rauntet', 0, 100, 0, 200,
				'[{"do":"lock","lock":"rauntet"},{"do":"clock","seconds":3600,"empty":900},{"do":"spawn","npc":"Rauntet","minutes":60},{"do":"wait","seconds":3000},{"do":"end"},{"do":"despawn"}]')`)
			if err := e.Reload(); err != nil {
				t.Fatal(err)
			}
			f.exec(`INSERT INTO quests (questid, name, enabled, giver) VALUES (91, 'Ore for the Forge', 1, 'Smith')`)
			f.exec(`INSERT INTO queststeps (questid, step, kind, target, count, journal, events) VALUES (91, 1, 'kill', 'Rauntet', 1, 'Kill him.',
				'[{"on":"near","do":"trigger","trigger":"Rauntet","world":0,"x":100,"z":200,"radius":50}]')`)
			if err := f.qe.Reload(); err != nil {
				t.Fatal(err)
			}
			if _, err := f.qe.SetCharacterQuest(f.sid, 91, QuestGive, 0); err != nil {
				t.Fatal(err)
			}
			other := &entity.Player{CharServerID: 4242, Name: "Other"}
			if tc.by == "mate" {
				f.qe.mates = func(p *entity.Player) []*entity.Player { return []*entity.Player{p, other} }
			}
			if tc.by != "own" {
				if _, err := e.FireNamed("Rauntet", TriggerFirer{Name: other.Name, Player: other, Quiet: true}); err != nil {
					t.Fatal(err)
				}
			} else {
				f.at(100, 200)
				f.qe.checkNear(time.Now()) // its own rises
				if m := strings.Join(f.msgs(), "\n"); strings.Contains(m, others) || strings.Contains(m, here) {
					t.Fatalf("told on its own firing: %q", m)
				}
			}
			if up := e.RunStanding("rauntet"); len(up) != 1 || up[0] != "Rauntet" {
				t.Fatalf("standing: %q, want Rauntet", up)
			}
			if tc.now != "" {
				e.mu.Lock()
				for _, r := range e.runs {
					r.spawns = nil
					if tc.now == "fell" {
						r.fell = append(r.fell, "Rauntet")
					}
				}
				e.mu.Unlock()
			}
			f.at(400, 400)
			f.qe.checkNear(time.Now())
			f.msgs()
			f.at(100, 200)
			f.qe.checkNear(time.Now())
			f.qe.checkNear(time.Now())
			if m := strings.Join(f.msgs(), "\n"); strings.Count(m, tc.want) != 1 {
				t.Errorf("told %q, want once %q", m, tc.want)
			}
		})
	}
}

// A creature hunted where it is raised rises again for whoever stays in the
// place and still hunts it (the owner, 2026-12-29: one of a group looted what
// another's coming in had raised, and nothing rose for the one still standing
// there), nearAgainAfter past its body gone and the lock free, told once while
// the lock is held past its death that it will be back; nearAgainMost times a
// coming in, and afresh after stepping out and in. The controls: while it
// stands, while its body lies, while the lock is held and too soon after,
// nothing; its step done, nothing; a trigger that raises two (a fortress) does
// not wake again for standing in it.
func TestAHuntedCreatureRisesAgainForWhoStays(t *testing.T) {
	const back = "Rauntet has only just fallen. Stay close, and it will be back for you soon."
	setup := func(t *testing.T, spawns string) (*questFixture, *TriggerEngine) {
		f, e := nearFixture(t)
		f.tw.w.NPCs[706] = &entity.NPC{ServerID: 706, Name: "Rauntet", HP: 100, MaxHP: 100, Level: 38, X: 900, Y: 0, Z: 900, Dead: true}
		f.tw.w.NPCs[707] = &entity.NPC{ServerID: 707, Name: "Guard", HP: 100, MaxHP: 100, Level: 38, X: 900, Y: 0, Z: 900, Dead: true}
		f.exec(`INSERT INTO gmtriggers (slot, name, world, x, y, z, steps) VALUES (32, 'Rauntet', 0, 100, 0, 200,
			'[{"do":"lock","lock":"rauntet"},` + spawns + `{"do":"wait","seconds":3000}]')`)
		if err := e.Reload(); err != nil {
			t.Fatal(err)
		}
		f.exec(`INSERT INTO quests (questid, name, enabled, giver) VALUES (91, 'Ore for the Forge', 1, 'Smith')`)
		f.exec(`INSERT INTO queststeps (questid, step, kind, target, items, count, journal, events) VALUES
			(91, 1, 'loot', 'Rauntet', '5', 1, 'Kill him.', '[{"on":"near","do":"trigger","trigger":"Rauntet","world":0,"x":100,"z":200,"radius":50}]'),
			(91, 2, 'talk', 'Smith', '', 0, 'Go back.', '')`)
		if err := f.qe.Reload(); err != nil {
			t.Fatal(err)
		}
		if _, err := f.qe.SetCharacterQuest(f.sid, 91, QuestGive, 0); err != nil {
			t.Fatal(err)
		}
		return f, e
	}
	// copies is the spawned Rauntets in the world; fall ends them, a body or none
	copies := func(f *questFixture) (ids []entity.EntityID) {
		for id, n := range f.tw.w.NPCs {
			if n.Temporary && n.Name == "Rauntet" && !n.Dead {
				ids = append(ids, id)
			}
		}
		return ids
	}
	fall := func(t *testing.T, f *questFixture, e *TriggerEngine) {
		t.Helper()
		ids := copies(f)
		if len(ids) != 1 {
			t.Fatalf("%d of it stand, want one", len(ids))
		}
		f.tw.w.DespawnNPC(ids[0])
		e.mu.Lock()
		for _, r := range e.runs {
			r.spawns, r.fell = nil, append(r.fell, "Rauntet")
		}
		e.mu.Unlock()
	}
	one := `{"do":"spawn","npc":"Rauntet","minutes":60},`

	t.Run("one creature", func(t *testing.T) {
		f, e := setup(t, one)
		now := time.Date(2026, 12, 29, 21, 37, 0, 0, time.UTC)
		look := func(after time.Duration) int { // a look that much later: how many stand
			now = now.Add(after)
			f.qe.checkNear(now)
			return len(copies(f))
		}
		f.at(100, 200)
		if n := look(0); n != 1 {
			t.Fatalf("coming in: %d rose, want one", n)
		}
		for i := 0; i < 5; i++ {
			if n := look(time.Minute); n != 1 { // it stands: no second
				t.Fatalf("while it stands: %d, want one", n)
			}
		}
		f.msgs()
		fall(t, f, e)
		if n := look(time.Second) + look(time.Second); n != 0 || strings.Contains(strings.Join(f.msgs(), "\n"), back) {
			t.Fatalf("a second past its end: %d rose, or told already", n)
		}
		if n := look(4*time.Second) + look(time.Minute); n != 0 { // the lock is held still
			t.Fatalf("while the lock is held: %d rose", n)
		}
		if m := strings.Join(f.msgs(), "\n"); strings.Count(m, back) != 1 {
			t.Fatalf("told %q, want once %q", m, back)
		}
		for i := 1; i <= nearAgainMost; i++ {
			e.StopRuns(32) // the lock is free
			if n := look(0) + look(nearAgainAfter-time.Second); n != 0 {
				t.Fatalf("again %d: %d rose too soon", i, n)
			}
			if n := look(time.Second); n != 1 {
				t.Fatalf("again %d: %d rose, want one", i, n)
			}
			fall(t, f, e)
			look(time.Second)
		}
		e.StopRuns(32)
		if n := look(0) + look(time.Hour); n != 0 {
			t.Fatalf("past %d times: %d rose", nearAgainMost, n)
		}
		f.at(400, 400)
		look(time.Second)
		f.at(100, 200)
		if n := look(time.Second); n != 1 {
			t.Fatalf("out and in again: %d rose, want one", n)
		}
		// the step done: it is hunted no more
		fall(t, f, e)
		e.StopRuns(32)
		if _, err := f.qe.SetCharacterQuest(f.sid, 91, QuestSetStep, 2); err != nil {
			t.Fatal(err)
		}
		if n := look(0) + look(time.Hour); n != 0 {
			t.Fatalf("its step done: %d rose", n)
		}
	})

	t.Run("its body lies", func(t *testing.T) {
		f, e := setup(t, one)
		now := time.Now()
		f.at(100, 200)
		f.qe.checkNear(now)
		ids := copies(f)
		if len(ids) != 1 {
			t.Fatalf("%d rose, want one", len(ids))
		}
		n := f.tw.w.NPCs[ids[0]]
		n.Dead, n.DeathTime = true, now
		e.StopRuns(32)
		f.tw.w.NPCs[ids[0]] = n // a stop takes a run's spawns away: its body is to lie
		f.qe.checkNear(now)
		f.qe.checkNear(now.Add(nearAgainAfter + time.Second))
		if got := len(copies(f)); got != 0 {
			t.Fatalf("over its body: %d rose", got)
		}
	})

	t.Run("a fortress", func(t *testing.T) {
		f, e := setup(t, one+`{"do":"spawn","npc":"Guard","minutes":60},`)
		now := time.Now()
		f.at(100, 200)
		f.qe.checkNear(now)
		fall(t, f, e)
		e.StopRuns(32)
		f.qe.checkNear(now)
		f.qe.checkNear(now.Add(time.Hour))
		if got := len(copies(f)); got != 0 {
			t.Fatalf("woken again by standing in it: %d rose", got)
		}
	})
}

// Petition 8721: a player on the edge of a near place was told the lock's line
// at every small step in and out. One who has come in leaves only nearLeave
// past the edge. The control: from further out it is a coming in, told again.
func TestSteppingOverANearPlacesEdgeIsNotAComingIn(t *testing.T) {
	const awake = "Awake already."
	f, e := nearFixture(t)
	if _, err := f.qe.SetCharacterQuest(f.sid, 90, QuestSetStep, 3); err != nil {
		t.Fatal(err)
	}
	if _, err := e.FireNamed("Fortress", TriggerFirer{Name: "Other", Quiet: true}); err != nil {
		t.Fatal(err)
	}
	told := func(z float32) int {
		f.at(100, z)
		f.qe.checkNear(time.Now())
		return strings.Count(strings.Join(f.msgs(), "\n"), awake)
	}
	if n := told(249); n != 1 { // 49 of 50 away
		t.Fatalf("coming in: told %d times", n)
	}
	for i := 0; i < 3; i++ {
		if n := told(252) + told(249); n != 0 {
			t.Fatalf("over the edge and back: told %d times again", n)
		}
	}
	if n := told(261) + told(249); n != 1 { // gone past the edge by more than nearLeave
		t.Fatalf("out and in again: told %d times, want once", n)
	}
}
