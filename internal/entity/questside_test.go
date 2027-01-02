package entity

import (
	"testing"

	"github.com/eqoa/server/internal/database"
)

// A faction that turns most of the evil characters away is good, one that turns
// the good away evil, one that turns few of either away neutral; an NPC has its
// faction's side, wherever it stands. The controls: no faction, a name of two
// sides, and a world with no starting standings have none.
func TestSidesAreByWhomAFactionTurnsAway(t *testing.T) {
	w := NewWorld()
	w.SetFactionDefaults([]database.FactionDefault{{Name: evilCity, Standing: -500}, {Name: goodCity, Standing: 100}, {Name: "Citizens of Freeport", Standing: 0}, {Name: "Everyone's foes", Standing: -900}})
	w.SetNPCFactions([]database.NPCFactionRow{
		{Name: "Tanadril N`Thael", World: -1, Faction: evilCity}, {Name: "Adrwyiel Niteshyre", World: -1, Faction: goodCity},
		{Name: "Scribe Cathassa", World: -1, Faction: "Citizens of Freeport"}, {Name: "a gnoll", World: -1, Faction: "Everyone's foes"},
		{Name: "Twice", World: 0, Faction: evilCity}, {Name: "Twice", World: -1, Faction: goodCity}})
	people := []database.StartSpot{{Race: 1, Class: 0}, {Race: 1, Class: 9}, {Race: 7, Class: 0}, {Race: 2, Class: 0}, {Race: 5, Class: 0}}
	w.setSides(people)
	if got := w.SideOf("Tanadril N`Thael"); got != SideUnknown {
		t.Errorf("with no starting standings: %d, want unknown", got)
	}
	var starts []database.FactionStartRow
	for _, race := range []int{2, 5} { // the evil, loved in Neriak and hated in Fayspires
		starts = append(starts, database.FactionStartRow{Race: race, Class: -1, HumType: -1, Faction: evilCity, Standing: 200},
			database.FactionStartRow{Race: race, Class: -1, HumType: -1, Faction: goodCity, Standing: -600})
	}
	w.SetFactionStarts(starts)
	w.setSides(people)
	for name, want := range map[string]Side{"Tanadril N`Thael": SideEvil, "Adrwyiel Niteshyre": SideGood, "Scribe Cathassa": SideNeutral,
		"a gnoll": SideUnknown, "Twice": SideUnknown, "Nobody": SideUnknown, "": SideUnknown} {
		if got := w.SideOf(name); got != want {
			t.Errorf("%q: side %d, want %d", name, got, want)
		}
	}
}
