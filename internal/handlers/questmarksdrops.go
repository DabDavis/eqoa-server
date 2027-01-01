package handlers

import (
	"log"
	"slices"

	"github.com/eqoa/server/internal/database"
	"github.com/eqoa/server/internal/entity"
)

// maxDropNames is how many creatures a hunt mark's detail names; of more, the
// one marked alone. An item more than this many drop had no hunt mark at all
// until 2026-12-31: rat fur, bat meat, snake scales and the like, 18 items of
// the level 3 and 4 quests mostly, whose "?" was the hand-in NPC's alone.
const maxDropNames = 8

// Petition 3221 (Paladin Exemplar's Bandit Justice): "it only shows the quest
// giver". A give step names the NPC it is handed in to, so its mark was that
// NPC alone, though the item (a bandit sash) is farmed off creatures through
// their loot tables (npcloot), not through a loot step. The marks now add, for
// a give step's item that creatures drop, the camp of those creatures as a
// hunt mark, at the step's own place when it has one (queststeps x, z, world:
// the camp east of Darvor Manor), else the nearest camps.
//
// Only creatures of the levels their loot rows drop the item at count; which of
// their camps is marked is every hunt's (questmarkshunt.go).

// dropSources reads, for the give steps' items of the quests, the creatures
// that drop each and the
// levels they drop it at; none on an error (the marks stay the giver's).
func dropSources(store *database.QuestStore, quests []*database.Quest) (map[int][]string, map[int]map[string][]database.DropLevels) {
	items := map[int]bool{}
	for _, qu := range quests {
		for i := range qu.Steps {
			if st := &qu.Steps[i]; st.Kind == database.StepGive {
				for _, it := range st.Items {
					items[it.PatternID] = true
				}
			}
		}
	}
	if len(items) == 0 || store == nil {
		return nil, nil
	}
	src, levels, err := store.DropSources(items)
	if err != nil {
		log.Printf("quest marks: drop sources: %v", err)
		return nil, nil
	}
	return src, levels
}

// maxDropItems bounds the items of one step whose creatures are marked.
const maxDropItems = 3

// dropSteps is a hunt step for each of a give step's items that creatures drop
// (the first maxDropItems of them): a loot step for those creatures at the give
// step's place; none for any other step. lacks, when given, is asked of each
// item: only those still lacking count. The first such item alone was marked,
// until the whole step was in hand: a quest for firefly wings and bat meat sent
// its player to the fireflies with the wings in the pack, and to no bat
// (Heirloom petition 4754, The Smoky Dagger).
func (q *QuestEngine) dropSteps(st *database.QuestStep, lacks func(id int) bool) []*database.QuestStep {
	if st.Kind != database.StepGive {
		return nil
	}
	var out []*database.QuestStep
	for _, it := range st.Items {
		names := q.dropSrc[it.PatternID]
		if len(names) == 0 || lacks != nil && !lacks(it.PatternID) {
			continue
		}
		h := *st
		h.Kind = database.StepLoot
		h.Target, h.Also = names[0], append([]string(nil), names[1:]...)
		h.NPCID = 0
		h.Items = []database.ItemCount{it}
		out = append(out, &h)
		if lacks != nil && len(out) == maxDropItems {
			break
		}
	}
	return out
}

// lackedDropsLocked is dropSteps for what the player's pack still lacks.
func (q *QuestEngine) lackedDropsLocked(p *entity.Player, st *database.QuestStep) []*database.QuestStep {
	if len(q.dropSteps(st, nil)) == 0 || q.lackingLocked(p, st) == "" {
		return nil // no plan of the pack for a step whose items nothing drops
	}
	lack := q.planHandInLocked(p, st).lackIDs
	return q.dropSteps(st, func(id int) bool { return slices.Contains(lack, id) })
}

// dropSpotsLocked is dropSpotsFor for a player of level at (x, z) in world, its
// height not asked. Must be called with q.mu held.
func (q *QuestEngine) dropSpotsLocked(spots map[string][]entity.NPCSpot, h *database.QuestStep, serverID uint32, level int, world uint8, x, z float32) (byte, []entity.NPCSpot) {
	return q.dropSpotsFor(spots, h, serverID, markEye{level: level, world: world, x: x, z: z})
}

// dropSpotsFor is stepSpotsFor for a hunt of dropSteps: the creatures that drop
// its item at their level alone. Must be called with q.mu held.
func (q *QuestEngine) dropSpotsFor(spots map[string][]entity.NPCSpot, h *database.QuestStep, serverID uint32, eye markEye) (byte, []entity.NPCSpot) {
	if len(q.copiesLocked(serverID, h.Targets())) > 0 {
		return q.stepSpotsFor(spots, h, serverID, eye)
	}
	return markHunt, q.huntSpotsLocked(spots, h, h.Targets(), h.Items[0].PatternID, eye)
}

// dropsAt is whether the creature at s drops the item its loot rows are at: one
// of them takes in its level, and is its own or its whole name's (none known: yes).
func dropsAt(at []database.DropLevels, s entity.NPCSpot) bool {
	return len(at) == 0 || slices.ContainsFunc(at, func(l database.DropLevels) bool {
		return s.Level >= l.Min && s.Level <= l.Max && (l.NPC == 0 || entity.EntityID(l.NPC) == s.ID)
	})
}
