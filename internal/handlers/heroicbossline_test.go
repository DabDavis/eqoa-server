package handlers

import (
	"strings"
	"testing"

	"github.com/eqoa/server/internal/database"
)

// zekLikeSteps is a heroic raid whose boss comes only once a player stands within 60 of the trigger's place (the Zek
// Camp's trigger: tools/heroic_raids2_20261128.py's steps_zek).
const zekLikeSteps = `[{"do":"awaitnear","start":true,"radius":60},{"do":"lock","lock":"test zek"},
	{"do":"spawn","npc":"Test Kraken","hostile":true,"minutes":60,"world":14,"x":1000,"y":50,"z":1080},
	{"do":"awaitdead","npc":"Test Kraken"},{"do":"broadcast","text":"The camp is broken, %p."}]`

// Petitions 3813 and 3855 (the owner's yes of 2026-12-02): the opening line of a heroic raid's copy whose boss comes
// later says a boss waits and where to walk. The test raid lands at (1000, 1150); the trigger's place is 70 north of
// it and starts within 60, as the Zek Camp's: "walk about 15 north". The trigger turned off, the line is as before; a
// trigger of the open world, or one a GM fires by hand, is no boss of a dungeon.
func TestHeroicOpeningLineSaysWhereTheBossWaits(t *testing.T) {
	h := newHeroicTrigRig(t)
	h.setTrigger(907, "Heroic Test Zek", 14, 1000, 50, 1080, zekLikeSteps)
	pendingOf(h.anna)
	h.enter(h.anna, h.pa)
	got := chatTexts(pendingOf(h.anna))
	want := "Anna opens an instance of Test Raid for their party: 1 creatures await. A boss waits: walk about 15 north " +
		"from where you land to start the fight."
	if !strings.Contains(got, want) {
		t.Fatalf("opening line %q, want %q", got, want)
	}

	// turned off (a heroic raid taken out of the game): the line is as before
	if _, err := h.db.Exec(`UPDATE gmtriggers SET enabled = 0 WHERE slot = 907`); err != nil {
		t.Fatal(err)
	}
	if err := h.e.Reload(); err != nil {
		t.Fatal(err)
	}
	pendingOf(h.cora)
	h.enter(h.cora, h.pc)
	got = chatTexts(pendingOf(h.cora))
	if !strings.Contains(got, "Cora opens an instance of Test Raid for their party: 1 creatures await.") || strings.Contains(got, "boss") {
		t.Fatalf("with the trigger off, opening line %q", got)
	}
}

func TestTriggerBossStarts(t *testing.T) {
	trig := func(slot int, on bool, world int, radius float32, steps string) database.GMTrigger {
		return database.GMTrigger{Slot: slot, Name: "t", Enabled: on, Scope: "near", Radius: radius, World: world,
			X: 1000, Y: 50, Z: 1080, Steps: steps}
	}
	const near300 = `[{"do":"awaitnear","start":true},{"do":"broadcast","text":"hi"}]`
	const talk = `[{"do":"awaittalk","start":true,"npc":"Test Kraken"},{"do":"broadcast","text":"hi"}]`
	const fired = `[{"do":"broadcast","text":"hi"}]`
	got := triggerBossStarts([]database.GMTrigger{
		trig(1, true, 14, 300, zekLikeSteps), // the step's own radius
		trig(2, true, 14, 250, near300),      // none of the step's: the trigger's reach
		trig(3, false, 14, 300, zekLikeSteps),
		trig(4, true, -1, 300, zekLikeSteps), // at the firing GM: no place of its own
		trig(5, true, 14, 300, talk),         // started by a talk, not a walk
		trig(6, true, 14, 300, fired),        // fired by hand
		trig(7, true, 14, 300, `not json`),
	})
	if len(got) != 2 || got[0].Radius != 60 || got[1].Radius != 250 || got[0].World != 14 || got[0].X != 1000 ||
		got[0].Z != 1080 {
		t.Fatalf("boss starts %+v, want triggers 1 (radius 60) and 2 (250) at (1000, 1080) in world 14", got)
	}
}
