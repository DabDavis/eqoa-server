package handlers

import (
	"fmt"
	"log"
	"strings"

	"github.com/eqoa/server/internal/database"
	"github.com/eqoa/server/internal/entity"
)

// Heirloom petitions 3825 and 3827 (the owner's yes of 2026-12-02, both shards): "Human eastern alc 13qst alana in
// mars temple was not marked in map", "marker send you to Dilina instead of mars fist to buy the oil". A give step
// names the NPC it is handed in to, so its "?" was that NPC alone, though its item is bought from a merchant (The
// Small Dirk's blessed water from Alana at the Temple of Marr, The Blue Ravens' yerg oil from Merchant Lorili Ashgo
// at Marr's Fist). The marks now add, for a give or show step's item the player lacks that merchants sell
// (npcitem), a mark of their own (markSell) at those merchants: the ones the step's journal line names, when it names any ("Buy yerg oil from
// Merchant Lorili Ashgo at Marr's Fist": some 150 merchants sell yerg oil; at most maxMarkSpots spawns, as every
// step's), else the one of all of them nearest the player. Once the player holds it, the hand-in NPC alone is marked.
// A PS2 is sent no marks at all (questmarks.go).
//
// The nearest one alone (Live petition 5771): until 2026-12-02 a line naming no merchant marked the nearest two of
// all of them, as two spawns of one name are marked. For a bough of wood three bowyers sell, that was the one 210
// from the hand-in NPC, whose "?" sat on the hand-in NPC's own on the map, and one 1,100 off in another town, the
// only seller's mark the player could pick out, so the far one read as the quest's merchant.

// maxSellerItems bounds the items of one step whose merchants are marked.
const maxSellerItems = 3

// sellerSources reads, for the give and show steps' items of the quests, the merchants that sell each; none on an
// error (the marks stay the hand-in NPC's).
func sellerSources(store *database.QuestStore, quests []*database.Quest) map[int][]string {
	items := map[int]bool{}
	for _, qu := range quests {
		for i := range qu.Steps {
			if st := &qu.Steps[i]; st.Kind == database.StepGive || st.Kind == database.StepShow {
				for _, it := range st.Items {
					items[it.PatternID] = true
				}
			}
		}
	}
	if len(items) == 0 || store == nil {
		return nil
	}
	src, err := store.SellerSources(items)
	if err != nil {
		log.Printf("quest marks: seller sources: %v", err)
		return nil
	}
	return src
}

// sellerNames is every merchant that sells one of a give or show step's items (the marks read where they stand).
func (q *QuestEngine) sellerNames(st *database.QuestStep) []string {
	if st.Kind != database.StepGive && st.Kind != database.StepShow {
		return nil
	}
	var out []string
	for _, it := range st.Items {
		out = append(out, q.sellerSrc[it.PatternID]...)
	}
	return out
}

// sellerMark is a mark at the merchants that sell one of a step's items: a talk step at them (stepSpotsLocked finds
// their nearest spawns) and the mark's detail.
type sellerMark struct {
	step   *database.QuestStep
	detail string
	// nearest: the step's journal line names none of the merchants, so the
	// one nearest the player alone is marked (the file's doc)
	nearest bool
}

// sellerStepsLocked is, for a give or show step, a mark at the merchants that sell each of its items the player
// lacks (sellersFor): none for another step, an item held, or one no merchant sells. Must be called with q.mu held.
func (q *QuestEngine) sellerStepsLocked(p *entity.Player, st *database.QuestStep) []sellerMark {
	if st.Kind != database.StepGive && st.Kind != database.StepShow || len(q.sellerSrc) == 0 {
		return nil
	}
	sold := false
	for _, it := range st.Items {
		sold = sold || len(q.sellerSrc[it.PatternID]) > 0
	}
	if !sold {
		return nil // no plan of the pack for a step whose items no one sells
	}
	var out []sellerMark
	for _, id := range q.planHandInLocked(p, st).lackIDs {
		names, named := sellersFor(q.sellerSrc[id], st.Journal)
		if len(names) == 0 {
			continue
		}
		name := q.names[id]
		if name == "" {
			name = fmt.Sprintf("item %d", id)
		}
		out = append(out, sellerMark{
			step:    &database.QuestStep{Kind: database.StepTalk, Target: names[0], Also: append([]string(nil), names[1:]...)},
			detail:  "Sells " + name,
			nearest: !named,
		})
		if len(out) == maxSellerItems {
			break
		}
	}
	return out
}

// sellersFor is the merchants of sellers a step's journal line names (the quest's own seller; named true), else all
// of them (named false: the one nearest the player is marked).
func sellersFor(sellers []string, journal string) (names []string, named bool) {
	j := foldName(journal)
	for _, n := range sellers {
		if namesWhole(j, foldName(n)) {
			names = append(names, n)
		}
	}
	if len(names) > 0 {
		return names, true
	}
	return sellers, false
}

// namesWhole is whether text holds name as whole words (no letter or digit just before or after it).
func namesWhole(text, name string) bool {
	if len(name) < 3 {
		return false
	}
	for from := 0; ; {
		i := strings.Index(text[from:], name)
		if i < 0 {
			return false
		}
		i += from
		end := i + len(name)
		if (i == 0 || !wordByte(text[i-1])) && (end == len(text) || !wordByte(text[end])) {
			return true
		}
		from = i + 1
	}
}

// wordByte is a byte of a word: a letter, a digit, or any byte of a rune past ASCII.
func wordByte(b byte) bool {
	return b >= 'a' && b <= 'z' || b >= 'A' && b <= 'Z' || b >= '0' && b <= '9' || b >= 0x80
}
