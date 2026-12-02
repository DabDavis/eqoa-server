package handlers

import (
	"slices"
	"strings"
	"testing"

	"github.com/eqoa/server/internal/database"
)

// wigglingRow is a rank as Warlock's Wiggling Fingers (cmcatalog 2661): it needs Fingers of Thunder, Frost and
// Flame and binds them into one spell, taking the three out. ids are its require_spells and remove_spells.
func wigglingRow(ids string) database.CMRankRow {
	const three = "Fingers of Thunder@60; Fingers of Frost@60; Fingers of Flame@60"
	return database.CMRankRow{ID: 2661, Category: 2, Classes: 1 << 0, Races: 2047, Mastery: "Warlocks Wiggling Fingers",
		Rank: 1, Name: "Warlock's Wiggling Fingers", Cost: 5, Level: 60,
		Requires: three, RequireSpells: ids, Adds: "Warlock's Wiggling Fingers@60", AddSpells: "900784",
		Removes: three, RemoveSpells: ids, Enabled: true}
}

// The owner's ruling of 2026-12-02 (Heirloom petition 3826): "no ascended wiggling, its too OP, but ascended can
// upgrade to wiggling if they have all 3 of any fashion eg; any mix of each individual line of ascended or non
// ascended fingers". With each line written "base|Ascended" (require_spells, which took stand-ins already, and
// remove_spells), a book of regular Thunder, Ascended Frost and regular Flame buys it: the three go, whichever form
// each was in, the regular Wiggling comes. Removed, it gives back what was used: the Ascended Frost, not a regular
// one; a reset the same. The controls: a book missing a line is refused; the row as it was (regular ids alone)
// refuses the Ascended Frost.
func TestWigglingFingersTakesAnyMixOfAscendedFingers(t *testing.T) {
	const mixed = "900778|907247,900777|907246,900776|907245"
	c := newCMTest(t, 0, 0, 60)
	c.w.gw.SetCMCatalog(append(testCatalog(), wigglingRow(mixed)))
	store := &takenMastery{}
	store.book = c.book
	c.h.SetStore(store)
	c.kept = &store.keptMastery
	c.book.spells[900778] = "Fingers of Thunder"
	c.book.spells[907246] = "Fingers of Frost" // the Ascended one
	c.book.spells[900776] = "Fingers of Flame"
	c.p.Mastery.Points = 200
	if rs, red := c.send(cmBuy, 2661); len(red) != 0 || rs[0][0] != cmRespBought {
		t.Fatalf("buying Wiggling with an Ascended Frost: % x %v", rs, red)
	}
	for _, id := range []int{900778, 907246, 900776} {
		if _, ok := c.book.spells[id]; ok {
			t.Errorf("bought: spell %d kept", id)
		}
	}
	if !slices.Equal(c.book.added, []int{900784}) {
		t.Fatalf("bought: added %v, want the regular Wiggling alone", c.book.added)
	}
	if got := store.taken[2661]; !(got[900778] && got[907246] && got[900776]) || got[900777] || got[907245] || got[907247] {
		t.Fatalf("what it took: %v, want the three the book held", got)
	}

	c.book.added = nil
	if rs, red := c.send(cmRemove, 2661); len(red) != 0 || rs[0][0] != cmRespRemoved {
		t.Fatalf("removing Wiggling: % x %v", rs, red)
	}
	for id, want := range map[int]bool{900778: true, 907246: true, 900776: true, 900777: false, 900784: false} {
		if _, held := c.book.spells[id]; held != want {
			t.Errorf("removed: spell %d held %v, want %v", id, held, want)
		}
	}

	// a reset the same
	c.send(cmBuy, 2661)
	if _, ok := c.book.spells[907246]; ok {
		t.Fatal("bought again: the Ascended Frost kept")
	}
	c.h.GMReset(c.sess, 0)
	for id, want := range map[int]bool{900778: true, 907246: true, 900776: true, 900777: false, 900784: false} {
		if _, held := c.book.spells[id]; held != want {
			t.Errorf("reset: spell %d held %v, want %v", id, held, want)
		}
	}

	// the controls
	for _, k := range []struct {
		name, ids string
		book      []int
	}{
		{"a line missing", mixed, []int{900778, 907245}},
		{"the row as it was", "900778,900777,900776", []int{900778, 907246, 900776}},
	} {
		c := newCMTest(t, 0, 0, 60)
		c.w.gw.SetCMCatalog(append(testCatalog(), wigglingRow(k.ids)))
		for _, id := range k.book {
			c.book.spells[id] = "a Fingers"
		}
		c.p.Mastery.Points = 200
		_, red := c.send(cmBuy, 2661)
		if len(red) == 0 || !strings.Contains(red[0], "You must know Fingers of Frost") {
			t.Errorf("%s: %v, want refused for Frost", k.name, red)
		}
	}
}
