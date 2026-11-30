package handlers

import (
	"bytes"
	"testing"
	"time"

	"github.com/eqoa/server/internal/database"
	"github.com/eqoa/server/internal/entity"
)

// A familiar whose name has a row in npcclass shows its name, level and class
// when talked to, where world.mob_info is on (Heirloom petition 3685: Mini
// Metal Moogie): a PS2 in a dialogue box of three lines, a client that answered
// the offer with layout 2 in its details box (the class an extra line), one
// with layout 1 in the dialogue box. The controls: with the switch off it shows
// nothing; a familiar with no npcclass row (Healbot) shows nothing, as before.
func TestAFamiliarWithAClassShowsItsLevelAndClass(t *testing.T) {
	db, err := database.NewSQLite(t.TempDir() + "/familiar.db")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	for _, q := range []string{
		`INSERT INTO familiars (patternid, name, model, size, hp, regen, cast_ms, heal, heal_below, heal_every_ms)
			VALUES (715060, 'Healbot', 4222348032, 1, 100000, 2000, 2000, 600, 75, 6000)`,
		`INSERT INTO familiars (patternid, name, model, size, hp, regen, cast_ms, heal, heal_below, heal_every_ms)
			VALUES (1000574, 'Mini Metal Moogie', 100810757, 2, 100000, 0, 2000, 0, 75, 6000)`,
		`INSERT INTO npcclass (name, class, source) VALUES ('mini metal moogie', 0, 'test')`,
	} {
		if _, err := db.Exec(q); err != nil {
			t.Fatal(err)
		}
	}
	healbot, ok, err := db.Familiar(715060)
	if err != nil || !ok || healbot.Class != -1 {
		t.Fatalf("Healbot's row: class %d, %v %v; want -1 (no npcclass row)", healbot.Class, ok, err)
	}
	moogie, ok, err := db.Familiar(1000574)
	if err != nil || !ok || moogie.Class != 0 {
		t.Fatalf("Mini Metal Moogie's row: class %d, %v %v; want 0 (its npcclass row)", moogie.Class, ok, err)
	}

	call := func(row database.FamiliarRow) (*talkWorld, uint32) {
		t.Helper()
		tw := newTalkWorld(t, 25403, 15725)
		tw.p.HP, tw.p.MaxHP = 500, 500
		if !tw.w.RestoreFamiliar(tw.s, familiarDefOf(row), 1, time.Now()) {
			t.Fatal("no familiar called")
		}
		for _, n := range tw.w.NPCs {
			if n.Name == row.Name {
				n.SpawnX, n.SpawnY, n.SpawnZ = n.X, n.Y, n.Z
				return tw, tw.add(1, n)
			}
		}
		t.Fatalf("%s is not in the world", row.Name)
		return nil, 0
	}

	tw, id := call(moogie)
	tw.taken()
	tw.talk(id)
	if got := tw.taken(); len(got) != 0 {
		t.Fatalf("the control, the switch off: the talk answered %d messages", len(got))
	}

	mobInfoSwitch(t)
	want := "Mini Metal Moogie\nLevel 30\n" + entity.ClassName(0)
	tw.talk(id)
	if got := tw.taken(); len(got) != 1 || mobBox(got[0]) != want {
		t.Fatalf("a PS2's talk: %q, want one box %q", mobBoxes(got), want)
	}
	tw.s.SetMobInfo(true) // layout 1: the class has no place in its details box, so the box
	tw.talk(id)
	if got := tw.taken(); len(got) != 1 || mobBox(got[0]) != want {
		t.Fatalf("a layout 1 client's talk: %q, want one box %q", mobBoxes(got), want)
	}
	tw.s.SetMobInfoLayout(2)
	tw.talk(id)
	wire := buildMobInfoLayout(2, id, "Mini Metal Moogie", 30, []string{entity.ClassName(0)})
	if got := tw.taken(); len(got) != 1 || !bytes.Equal(got[0], wire) {
		t.Fatalf("a layout 2 client's talk: %x, want %x", got, wire)
	}

	// the control: a familiar with no class shows nothing, the switch on
	tw, id = call(healbot)
	tw.taken()
	tw.talk(id)
	if got := tw.taken(); len(got) != 0 {
		t.Fatalf("Healbot (no npcclass row): the talk answered %q", mobBoxes(got))
	}
}
