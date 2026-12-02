package handlers

import (
	"log"

	"github.com/eqoa/server/internal/entity"
)

// cmtaken.go — a mastery's removal gives back only the replaced spells its purchase took (jib's
// board #441, owner-approved, Heirloom petition 2882: Exorcise "removes Holy Word, Retribution
// and Justice ... If they remove the mastery, give back any of the three old spells they had
// before. Don't give them ones they never had"). Each purchase of a rank that replaces spells
// keeps what it took out of the book (database.cmtaken, noteTaken: those the book held, none
// for none); at the rank's removal (the window's, a reset, a template's) a spell it replaced
// goes back only when it took it. A rank bought before this was kept (no row) gives back every
// spell it replaces, as before; and a spell another removed rank replaced without such a row
// goes back as before too.

// cmTakenStore keeps what purchases took (database.SQLiteCharacterStore).
type cmTakenStore interface {
	NoteCMTaken(serverID uint32, cmID int, spellIDs []int) error
	CMTaken(serverID uint32, cmIDs []int) (map[int]map[int]bool, error)
	ClearCMTaken(serverID uint32, cmIDs []int) error
}

// noteTaken keeps, for each of the ranks bought that replaces spells, which of them the
// purchase took out of the book (took: every spell taken, of all of them).
func (h *ClassMasteryHandler) noteTaken(serverID uint32, ranks []*entity.CMRank, took []int) {
	ts, ok := h.store.(cmTakenStore)
	if !ok {
		return
	}
	gone := map[int]bool{}
	for _, id := range took {
		gone[id] = true
	}
	for _, r := range ranks {
		if r == nil {
			continue
		}
		_, takes := r.BookChange()
		if len(takes) == 0 {
			continue
		}
		var mine []int
		for _, a := range takes {
			if a.SpellID <= 0 {
				continue
			}
			for _, id := range append([]int{a.SpellID}, a.Alts...) { // the one the book held (takeAbilitiesIDs)
				if id > 0 && gone[id] {
					mine = append(mine, id)
				}
			}
		}
		if err := ts.NoteCMTaken(serverID, r.ID, mine); err != nil {
			log.Printf("ClassMastery: character %d's %s: what it took not kept: %v", serverID, r.Name, err)
		}
	}
}

// heldBack is back (the spells the removed ranks replaced, to go back in the book) less those
// a tracked removed rank replaced and did not take, and no untracked removed rank replaces;
// what the removed ranks took is forgotten.
func (h *ClassMasteryHandler) heldBack(serverID uint32, removed []int, back []entity.CMAbility) []entity.CMAbility {
	ts, ok := h.store.(cmTakenStore)
	if !ok || len(back) == 0 || h.gameWorld == nil {
		return back
	}
	taken, err := ts.CMTaken(serverID, removed)
	if err != nil {
		log.Printf("ClassMastery: character %d: what its masteries took not read: %v", serverID, err)
		return back
	}
	if len(taken) == 0 {
		return back
	}
	// each spell: whether a removed rank without a row replaces it (back as before), or a
	// tracked one took it (an ability's stand-in among them: the one the book held,
	// takeAbilitiesIDs)
	asBefore, took := map[int]bool{}, map[int]bool{}
	for _, r := range h.ranksOf(removed) {
		_, takes := r.BookChange()
		set, tracked := taken[r.ID]
		for _, a := range takes {
			if !tracked {
				asBefore[a.SpellID] = true
				continue
			}
			for _, id := range append([]int{a.SpellID}, a.Alts...) {
				if set[id] {
					took[id] = true
				}
			}
		}
	}
	var out []entity.CMAbility
	for _, a := range back {
		if a.SpellID <= 0 || asBefore[a.SpellID] {
			out = append(out, a)
			continue
		}
		// what was taken goes back: the spell itself, or the stand-in the book held in
		// its place (an Ascended Fingers for Warlock's Wiggling Fingers)
		given := false
		for _, id := range append([]int{a.SpellID}, a.Alts...) {
			if id > 0 && took[id] {
				out = append(out, entity.CMAbility{Name: a.Name, Level: a.Level, SpellID: id})
				given = true
			}
		}
		if !given {
			log.Printf("ClassMastery: character %d never had %s before its mastery: not given back", serverID, a.Name)
		}
	}
	if err := ts.ClearCMTaken(serverID, removed); err != nil {
		log.Printf("ClassMastery: character %d: what its masteries took not forgotten: %v", serverID, err)
	}
	return out
}
