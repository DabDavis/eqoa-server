package handlers

import (
	"testing"
	"time"

	"github.com/eqoa/server/internal/content"
	"github.com/eqoa/server/internal/database"
	"github.com/eqoa/server/internal/entity"
)

// A character's marks and pointers are worked out again when something they
// are made from changed, when it went some way or to another world, and when
// they are ten seconds old; else not. The controls: nothing changed, a few
// steps, another character's change, a standing no quest asks for.
func TestASetIsMadeAgainOnlyWhenItMayHaveChanged(t *testing.T) {
	defer database.SetInventorySettle(database.SetInventorySettle(0))
	qe, ps, ss, cs := newMarksBench(t, 200, 2)
	at := time.Now()
	look := func(what string, do func(), want bool) {
		t.Helper()
		if do != nil {
			do()
		}
		at = at.Add(time.Second)
		pointers := cs[0].pointersKept.at
		qe.syncMarks(at)
		if again := cs[0].marksKept.at.Equal(at); again != want {
			t.Errorf("%s: the marks made again: %v, want %v", what, again, want)
		}
		if what == "ten seconds" {
			return // the pointers go by the clock itself
		}
		qe.syncPointers()
		if again := !cs[0].pointersKept.at.Equal(pointers); again != want {
			t.Errorf("%s: the pointers made again: %v, want %v", what, again, want)
		}
	}
	for i, c := range cs {
		c.marksOn = true
		ps[i].X, ps[i].Z = 20000, 15000
	}
	pack := func(char uint32) func() { // one of its things put on
		return func() {
			rows, err := qe.inv.HandInRows(char)
			if err != nil || len(rows) == 0 {
				t.Fatal("no pack to change", err)
			}
			if err := qe.inv.SetEquipLoc(char, rows[0].ItemID, 3); err != nil {
				t.Fatal(err)
			}
		}
	}
	look("the first look", nil, true)
	look("nothing", nil, false)
	look("a few steps", func() { ps[0].X += 9; ps[0].Z += 9 }, false)
	look("some way", func() { ps[0].X += 9 }, true)
	look("nothing, there", nil, false)
	look("another world", func() { ps[0].World = 2 }, true)
	look("and back", func() { ps[0].World = 0 }, true)
	look("a step of its quests", func() { qe.nudgeChar(ps[0].CharServerID) }, true)
	look("the control, another's step", func() { qe.nudgeChar(ps[1].CharServerID) }, false)
	look("a level", func() { ps[0].Level++ }, true)
	look("its tunar", func() { ps[0].Tunar += 5 }, true)
	look("its pack", pack(ps[0].CharServerID), true)
	look("the control, another's pack", pack(ps[1].CharServerID), false)
	look("a standing a quest asks for", func() { ps[0].Factions = map[string]int{"Bench Guild": 7} }, true)
	look("the control, one none does", func() { ps[0].Factions["Somebody Else"] = 7 }, false)
	look("where standings start", func() {
		qe.gw.SetFactionDefaults([]database.FactionDefault{{Name: "Bench Guild", Standing: 200}})
	}, true)
	look("an illusion's race", func() {
		ps[0].Effects = append(ps[0].Effects, &entity.ActiveEffect{Form: 1, Rules: entity.EffectRules{FactionRace: 3}, Until: time.Now().Add(time.Hour)})
	}, true)
	look("the illusion over", func() { ps[0].Effects = nil }, true)
	look("a content pack", func() { content.Use(nil) }, true)
	look("a GM's edit", qe.nudge, true)
	look("the quests read again", func() {
		if err := qe.Reload(); err != nil {
			t.Fatal(err)
		}
	}, true)
	look("its map's filter", func() { cs[0].marksFilter = markFilterSpells }, true)
	look("nothing again", nil, false)
	look("ten seconds", func() { at = at.Add(keptPassAge) }, true)

	// a client that asks again is sent its set whatever was kept
	qe.SetMarkers(ss[0], ps[0], true)
	if cs[0].marksSent == "" {
		t.Error("asked for again, no marks went out")
	}
	// spawns of its own walk: marked every second
	qe.spawns = map[uint32][]questSpawn{ps[0].CharServerID: {{npc: "Bench Rat"}}}
	for range 2 {
		at = at.Add(time.Second)
		qe.syncMarks(at)
		if !cs[0].marksKept.at.IsZero() {
			t.Error("the marks were kept with spawns of its own about")
		}
	}
}

// The journal's pointers taken off for a quest's line come back at the next
// look, though nothing they are made from changed.
func TestPointersTakenOffComeBack(t *testing.T) {
	defer database.SetInventorySettle(database.SetInventorySettle(0))
	qe, ps, ss, cs := newMarksBench(t, 200, 1)
	qe.syncPointers()
	c := cs[0]
	if len(c.pointerIDs) == 0 {
		t.Skip("the rig's character has no pointers")
	}
	want := append([]string(nil), c.shown...)
	qe.mu.Lock()
	qe.stripPointersLocked(ss[0], c)
	qe.mu.Unlock()
	if len(c.pointerIDs) != 0 || sameLines(want, c.shown) {
		t.Fatal("the pointers were not taken off")
	}
	qe.syncPointers()
	if !sameLines(want, c.shown) {
		t.Errorf("%s's journal is %q, want %q", ps[0].Name, c.shown, want)
	}
}
