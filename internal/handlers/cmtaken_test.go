package handlers

import (
	"slices"
	"testing"

	"github.com/eqoa/server/internal/database"
)

// takenMastery is keptMastery keeping what purchases took (cmTakenStore).
type takenMastery struct {
	keptMastery
	taken map[int]map[int]bool
}

// RemoveSpellFromBook is the real store's: true only when the book held it.
func (k *takenMastery) RemoveSpellFromBook(id uint32, spellID int) (bool, error) {
	_, held := k.book.spells[spellID]
	k.keptMastery.RemoveSpellFromBook(id, spellID)
	return held, nil
}

func (k *takenMastery) NoteCMTaken(_ uint32, cm int, ids []int) error {
	if k.taken == nil {
		k.taken = map[int]map[int]bool{}
	}
	if k.taken[cm] == nil {
		k.taken[cm] = map[int]bool{}
	}
	for _, id := range append([]int{0}, ids...) {
		k.taken[cm][id] = true
	}
	return nil
}

func (k *takenMastery) CMTaken(_ uint32, cms []int) (map[int]map[int]bool, error) {
	out := map[int]map[int]bool{}
	for _, cm := range cms {
		if s, ok := k.taken[cm]; ok {
			out[cm] = s
		}
	}
	return out, nil
}

func (k *takenMastery) ClearCMTaken(_ uint32, cms []int) error {
	for _, cm := range cms {
		delete(k.taken, cm)
	}
	return nil
}

// jib's board #441 (Heirloom petition 2882): Exorcise takes Holy Word, Retribution and
// Justice out and puts its undead spells in; removed, it gives back only those of the three
// the book held when it was bought. Here the book holds Holy Word alone: bought, Holy Word
// goes and the new spell comes; removed, the new spell goes and Holy Word comes back,
// Retribution not. The controls: a reset gives back the same; a store that keeps nothing
// (a purchase from before) gives back both, as before.
func TestAMasteryGivesBackOnlyWhatItTook(t *testing.T) {
	rows := append(testCatalog(),
		database.CMRankRow{ID: 21, Category: 4, Classes: 1 << 0, Races: 2047, Mastery: "Exorcist", Rank: 1, Name: "Exorcise",
			Cost: 20, Level: 20, Adds: "Holy Water@60", AddSpells: "610",
			Removes: "Holy Word@39; Retribution@49", RemoveSpells: "600,601", Enabled: true})
	for _, tracked := range []bool{true, false} {
		c := newCMTest(t, 0, 0, 60)
		c.w.gw.SetCMCatalog(rows)
		store := &takenMastery{}
		c.kept.book = c.book
		if tracked {
			store.book = c.book
			c.h.SetStore(store)
			c.kept = &store.keptMastery
		}
		c.book.spells[600] = "Holy Word"
		c.p.Mastery.Points = 200
		if rs, red := c.send(cmBuy, 21); len(red) != 0 || rs[0][0] != cmRespBought {
			t.Fatalf("buying Exorcise: % x %v", rs, red)
		}
		if _, ok := c.book.spells[600]; ok || !slices.Equal(c.book.added, []int{610}) {
			t.Fatalf("bought: Holy Word kept %v, added %v", ok, c.book.added)
		}
		if tracked && !(store.taken[21][0] && store.taken[21][600] && !store.taken[21][601]) {
			t.Fatalf("what it took: %v", store.taken[21])
		}
		c.book.added = nil
		if rs, red := c.send(cmRemove, 21); len(red) != 0 || rs[0][0] != cmRespRemoved {
			t.Fatalf("removing Exorcise: % x %v", rs, red)
		}
		_, word := c.book.spells[600]
		_, retribution := c.book.spells[601]
		_, water := c.book.spells[610]
		if !word || water {
			t.Errorf("tracked %v: removed, Holy Word back %v, Holy Water gone %v", tracked, word, !water)
		}
		if retribution != !tracked {
			t.Errorf("tracked %v: Retribution, never held, back: %v", tracked, retribution)
		}
		if tracked && len(store.taken) != 0 {
			t.Errorf("what it took is still kept: %v", store.taken)
		}
		if !tracked {
			continue
		}
		// a reset the same
		delete(c.book.spells, 601)
		c.send(cmBuy, 21)
		c.h.GMReset(c.sess, 0)
		_, word = c.book.spells[600]
		_, retribution = c.book.spells[601]
		if !word || retribution {
			t.Errorf("a reset: Holy Word back %v, Retribution back %v", word, retribution)
		}
	}
}
