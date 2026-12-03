package entity

import (
	"strings"
	"testing"
	"time"
)

// openingLine opens Test Guk for the rig's first player (alone, so its leader) with the given bosses that come later,
// and is the line that told it so.
func openingLine(t *testing.T, starts []DungeonBossStart) string {
	t.Helper()
	r := newDungeons(t, 1)
	r.w.SetDungeonBossStarts(starts)
	if why, ok := r.w.DungeonEnter(r.ss[0], "guk", r.now); !ok {
		t.Fatal(why)
	}
	for _, l := range redLines(r.ss[0]) {
		if strings.Contains(l, "opens an instance") {
			return l
		}
	}
	t.Fatalf("no opening line in %q", redLines(r.ss[0]))
	return ""
}

// Petitions 3813 and 3855 (the owner's yes of 2026-12-02): a heroic raid's boss comes only when a player walks within
// its trigger's radius, and the Warden lands the party outside it (the Zek Camp: 70 from the camp's middle, which
// starts within 60), so a party read "0 creatures await" and wandered off. The opening line says a boss waits and how
// far and which way to walk. Test Guk lands at (1000, 1150), facing north.
func TestDungeonOpeningLineSaysWhereABossWaits(t *testing.T) {
	const base = "Raider0 opens an instance of Test Guk for their party: 3 creatures await."
	for _, c := range []struct {
		name   string
		starts []DungeonBossStart
		want   string
	}{
		{"none", nil, base},
		// the Zek Camp's geometry: 70 from the landing, a radius of 60: 10 to its edge, 5 more, so 15
		{"outside the radius", []DungeonBossStart{{World: 14, X: 1000, Y: 50, Z: 1080, Radius: 60}},
			base + " A boss waits: walk about 15 north from where you land to start the fight."},
		{"another way", []DungeonBossStart{{World: 14, X: 1080, Y: 50, Z: 1070, Radius: 40}},
			base + " A boss waits: walk about 80 northeast from where you land to start the fight."},
		{"inside the radius", []DungeonBossStart{{World: 14, X: 1000, Y: 50, Z: 1080, Radius: 80}},
			base + " A boss waits, and the fight starts where you land."},
		{"two, the nearest named", []DungeonBossStart{
			{World: 14, X: 1000, Y: 50, Z: 950, Radius: 60},
			{World: 14, X: 920, Y: 50, Z: 1100, Radius: 30},
		}, base + " 2 bosses wait: walk about 70 northwest from where you land to start the nearest."},
		{"two, the landing inside one", []DungeonBossStart{
			{World: 14, X: 1000, Y: 50, Z: 950, Radius: 60},
			{World: 14, X: 1000, Y: 50, Z: 1100, Radius: 60},
		}, base + " 2 bosses wait, and the nearest's fight starts where you land."},
		// not this dungeon's: another dungeon's box, outside every box, another world
		{"none of its own", []DungeonBossStart{
			{World: 14, X: 5000, Y: 50, Z: 1000, Radius: 60},
			{World: 14, X: 3000, Y: 50, Z: 1000, Radius: 60},
			{World: 0, X: 1000, Y: 50, Z: 1080, Radius: 60},
		}, base},
	} {
		t.Run(c.name, func(t *testing.T) {
			if got := openingLine(t, c.starts); got != c.want {
				t.Errorf("opening line\n got %q\nwant %q", got, c.want)
			}
		})
	}
}

// The bosses come from the trigger engine, which may read its table before the dungeons are set (or a GM turns the
// dungeons off and on): setting the dungeons keeps them.
func TestDungeonBossStartsOutliveSetDungeons(t *testing.T) {
	r := newDungeons(t, 1)
	r.w.SetDungeonBossStarts([]DungeonBossStart{{World: 14, X: 1000, Y: 50, Z: 1080, Radius: 60}})
	r.w.SetDungeons(true, 14, dungeonsTestDefs(), DungeonSettings{CloseAfter: 10 * time.Minute})
	if why, ok := r.w.DungeonEnter(r.ss[0], "guk", r.now); !ok {
		t.Fatal(why)
	}
	found := false
	for _, l := range redLines(r.ss[0]) {
		found = found || strings.Contains(l, "A boss waits: walk about 15 north")
	}
	if !found {
		t.Errorf("the boss was forgotten when the dungeons were set again: %q", redLines(r.ss[0]))
	}
}

func TestCompassWord(t *testing.T) {
	for _, c := range []struct {
		dx, dz float32
		want   string
	}{
		{0, 70, "south"}, {0, -70, "north"}, {70, 0, "east"}, {-70, 0, "west"},
		{50, -50, "northeast"}, {-50, -50, "northwest"}, {50, 50, "southeast"}, {-50, 50, "southwest"},
		{10, -70, "north"}, {-20, 70, "south"}, {-70, 1, "west"},
	} {
		if got := compassWord(c.dx, c.dz); got != c.want {
			t.Errorf("compassWord(%v, %v) = %s, want %s", c.dx, c.dz, got, c.want)
		}
	}
}
