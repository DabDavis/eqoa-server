package entity

import (
	"testing"

	"github.com/eqoa/server/internal/database"
)

// Standings is the Standing of each faction named, at once: the listed ones',
// and one's the player has a standing of its own with (the quest marks read
// those a quest asks for, a pass). None that is not named is in it.
func TestStandingsIsEveryStanding(t *testing.T) {
	f := newAggroFix(t, 10)
	f.p.Race, f.p.Class = 2, 3
	f.w.SetFactionStarts([]database.FactionStartRow{
		{Race: 2, Class: -1, HumType: -1, Faction: "Citizens of Neriak", Standing: 1500},
	})
	f.p.Factions = map[string]int{"Citizens of Qeynos": -3, "A Faction Of Its Own": 40}
	var names []string
	for _, d := range database.DefaultFactions {
		names = append(names, d.Name)
	}
	names = append(names, "A Faction Of Its Own")
	all, ok := f.w.Standings(f.sess, names, map[string]int{"left from another": 7})
	if !ok {
		t.Fatal("no standings")
	}
	if len(all) != len(names) {
		t.Errorf("%d standings for the %d factions named", len(all), len(names))
	}
	for _, d := range database.DefaultFactions {
		want, _ := f.w.Standing(f.sess, d.Name)
		if got, ok := all[d.Name]; !ok || got != want {
			t.Errorf("%s: %d (%v), want %d", d.Name, got, ok, want)
		}
	}
	for name, own := range f.p.Factions {
		if all[name] != own {
			t.Errorf("%s: %d, want its own %d", name, all[name], own)
		}
	}
	if all["Citizens of Neriak"] != 1500 {
		t.Errorf("its start: %d", all["Citizens of Neriak"])
	}
}
