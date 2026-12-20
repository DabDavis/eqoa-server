package entity

import (
	"testing"

	"github.com/eqoa/server/internal/database"
)

// withShelf runs the test at the shelf and puts 100 back after.
func withShelf(t *testing.T, pct int) {
	t.Helper()
	if err := SetNPCMeleeACShelfPct(pct); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { npcMeleeACShelf.Store(0) })
}

// floorAC is the least AC at which every hit of the creature on the player
// is its floor (the highest draw no more than the floor), through the roll
// npcMeleeOn lands.
func floorAC(npc *NPC, p *Player) int {
	for ac := 0; ac < 20000; ac++ {
		p.AC = ac
		r := npcMeleeRollOn(npc, p)
		if _, hi := rollRange(r, p); hi <= r.Floor {
			return ac
		}
	}
	return -1
}

// At 100 (unset, or set back) the roll on a player is npcMeleeRollFor's to
// the bit, for every level, AC, AGI, class and DEF mod: the old behaviour.
func TestACShelf100IsTheOldRoll(t *testing.T) {
	check := func(when string) {
		for lvl := 1; lvl <= 70; lvl += 3 {
			for _, class := range []int{0, 4, 8, 12} {
				for _, def := range []int{0, 3} {
					p := &Player{Class: class, Level: lvl, AC: 37 * lvl, Agi: 5 * lvl}
					p.Mods.DefMod = def
					npc := &NPC{Level: lvl + 2}
					if got, want := npcMeleeRollOn(npc, p), npcMeleeRollFor(npc, p); got != want {
						t.Fatalf("%s: L%d class %d def %d: %+v, want %+v", when, lvl, class, def, got, want)
					}
				}
			}
		}
	}
	check("unset")
	withShelf(t, 180)
	withShelf(t, 100)
	check("set back to 100")
}

// At 180 the AC a player needs before an ordinary creature's every hit is
// its floor is 1.8 times what it was (to the rounding: only the AC slope
// moves), for an even fight and a red one, low AGI and high (capped).
func TestACShelf180Shelf(t *testing.T) {
	cases := []struct{ pl, cl, agi int }{{38, 42, 60}, {38, 42, 400}, {38, 38, 60}, {60, 64, 60}}
	for _, c := range cases {
		p := &Player{Class: 0, Level: c.pl, Agi: c.agi}
		npc := &NPC{Level: c.cl}
		npcMeleeACShelf.Store(0)
		a := floorAC(npc, p)
		if err := SetNPCMeleeACShelfPct(180); err != nil {
			t.Fatal(err)
		}
		b := floorAC(npc, p)
		npcMeleeACShelf.Store(0)
		if want := float64(a) * 1.8; a <= 0 || float64(b) < want-2 || float64(b) > want+2 {
			t.Errorf("L%d on L%d, AGI %d: floor AC %d at 100, %d at 180; want 1.8 times", c.pl, c.cl, c.agi, a, b)
		}
	}
}

// A runtime toggle: 180 then 100 with nothing restarted gives the old roll
// back, hit for hit through npcMeleeOn.
func TestACShelfToggle(t *testing.T) {
	p := &Player{Class: 0, Level: 38, AC: 900, Agi: 60}
	npc := &NPC{Level: 42}
	top := func(n int) int { return n - 1 }
	base := npcMeleeOn(npc, p, top)
	withShelf(t, 180)
	shelved := npcMeleeOn(npc, p, top)
	if shelved <= base {
		t.Fatalf("at 180 the top hit is %d, at 100 %d: the shelf took nothing", shelved, base)
	}
	if err := SetNPCMeleeACShelfPct(100); err != nil {
		t.Fatal(err)
	}
	if got := npcMeleeOn(npc, p, top); got != base {
		t.Fatalf("back at 100: %d, before %d", got, base)
	}
	for _, bad := range []int{0, 99, 401} {
		if SetNPCMeleeACShelfPct(bad) == nil {
			t.Errorf("%d taken", bad)
		}
	}
	if NPCMeleeACShelfPct() != 100 {
		t.Errorf("after the refusals: %d", NPCMeleeACShelfPct())
	}
}

// At 180 a training dummy's roll, a boosted creature's (softFloor), a merc's
// (mercHitOn's npcMeleeRollFor) and a pet's (npcMeleeRoll) are as they were.
func TestACShelfLeavesDummiesBossesPetsMercs(t *testing.T) {
	p := &Player{Class: 0, Level: 50, AC: 1200, Agi: 100}
	dummy := &NPC{Level: 45, Dummy: TrainingDummy}
	boss := &NPC{Level: 55, tmpl: &ClassTemplate{ClassTemplate: database.ClassTemplate{MeleePct: 400}}}
	plain := &NPC{Level: 55}
	before := map[string]meleeRoll{"dummy": npcMeleeRollOn(dummy, p), "boss": npcMeleeRollOn(boss, p)}
	merc, pet := npcMeleeRollFor(plain, p), npcMeleeRoll(plain)
	plainBefore := npcMeleeRollOn(plain, p)
	withShelf(t, 180)
	if got := npcMeleeRollOn(dummy, p); got != before["dummy"] {
		t.Errorf("the dummy's: %+v, was %+v", got, before["dummy"])
	}
	if got := npcMeleeRollOn(boss, p); got != before["boss"] {
		t.Errorf("the boss's: %+v, was %+v", got, before["boss"])
	}
	if npcMeleeRollFor(plain, p) != merc || npcMeleeRoll(plain) != pet {
		t.Error("a merc's or a pet's roll moved")
	}
	got := npcMeleeRollOn(plain, p)
	want := plainBefore
	want.ACSlope = plainBefore.ACSlope / 1.8
	if got.Floor != want.Floor || got.Top != want.Top || got.Width != want.Width || got.Level != want.Level ||
		got.ACSlope < want.ACSlope*0.999999 || got.ACSlope > want.ACSlope*1.000001 {
		t.Errorf("an ordinary creature's: %+v, want %+v (the AC slope alone, / 1.8)", got, want)
	}
}
