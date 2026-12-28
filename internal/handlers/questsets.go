package handlers

import (
	"fmt"
	"log"
	"sort"
	"strings"
	"unicode/utf8"

	"github.com/eqoa/server/internal/database"
	"github.com/eqoa/server/internal/entity"
	"github.com/eqoa/server/internal/session"
)

// Sets: a quest S that wants several others finished first, in any order (The
// Great Crystal's four tests, Three Things for Holman, the orbs and the seals
// of the level 49 paths). Each of them leaves the journal as it is finished,
// and S is offered only once all are, so a player who had finished three of the
// four tests had three lines gone, nothing said of the fourth or of S, and took
// the quest for lost (Slagbreath, 2026-12-28).
//
// So while some of a set is finished and some is not, S has a pointer line in
// the journal (questpointers.go) that names what is left:
//
//	The Great Crystal: still needs The Test of Greed
//
// finishing one of the set says the same, and so does an NPC of the set (S's
// giver, or one where a finished quest of it ended) with nothing else for the
// player. Once all are finished the line is S's ordinary pointer, at the same
// giver too.
//
// Quests that require one another are a chain, not a set: each is offered by
// the one before, and the journal holds the one to do.

// questSetsOf is the catalog's sets (questCatalog.sets).
func questSetsOf(cat *questCatalog) map[int]*database.Quest {
	out := map[int]*database.Quest{}
	for _, s := range cat.all {
		if !s.Enabled || strings.TrimSpace(s.Giver) == "" || !isQuestSet(cat, s) {
			continue
		}
		bare := *s
		bare.Requires, bare.RequireGroups = nil, nil
		out[s.ID] = &bare
	}
	return out
}

// isQuestSet is whether S requires two quests or more, each of them one the
// game offers and none of them behind another.
func isQuestSet(cat *questCatalog, s *database.Quest) bool {
	groups := s.Required()
	if len(groups) < 2 {
		return false
	}
	groupOf := map[int]int{}
	for i, g := range groups {
		offered := false
		for _, id := range g {
			groupOf[id] = i
			if qu := cat.byID[id]; qu != nil && qu.Enabled && strings.TrimSpace(qu.Giver) != "" && qu.First() != nil {
				offered = true
			}
		}
		if !offered {
			return false // a marker the server sets, not a quest to go and do
		}
	}
	for i, g := range groups {
		for _, id := range g {
			seen := map[int]bool{id: true}
			walk := []int{id}
			for len(walk) > 0 {
				qu := cat.byID[walk[0]]
				walk = walk[1:]
				if qu == nil {
					continue
				}
				for _, before := range qu.Required() {
					for _, b := range before {
						if seen[b] {
							continue
						}
						if at, in := groupOf[b]; in && at != i {
							return false
						}
						seen[b] = true
						walk = append(walk, b)
					}
				}
			}
		}
	}
	return true
}

// setLeftLocked is what the set S still needs of the character, a quest for
// each requirement unmet: nil when S is no set, none of it is finished yet, all
// of it is, or S is not for this character. Must be called with q.mu held.
func (q *QuestEngine) setLeftLocked(look *factionLook, p *entity.Player, c *questChar, s *database.Quest) []*database.Quest {
	bare := q.cat.sets[s.ID]
	if bare == nil || p == nil {
		return nil
	}
	begun := false
	var unmet [][]int
	for _, g := range s.Required() {
		met := false
		for _, id := range g {
			if q.requirementDoneLocked(p, c, id) {
				met = true
				break
			}
		}
		if met {
			begun = true
		} else {
			unmet = append(unmet, g)
		}
	}
	if !begun || len(unmet) == 0 || c.timesDone(s.ID) > 0 || q.mayTakeLocked(look, p, c, bare) != "" {
		return nil
	}
	var left []*database.Quest
	for _, g := range unmet {
		if qu := q.setPickLocked(look, p, c, g); qu != nil {
			left = append(left, qu)
		}
	}
	return left
}

// setPickLocked is the quest of a requirement's alternatives to name: the one
// under way, else the first the player may take, else the first the game offers.
func (q *QuestEngine) setPickLocked(look *factionLook, p *entity.Player, c *questChar, g []int) *database.Quest {
	var may, any *database.Quest
	for _, id := range g {
		qu := q.cat.byID[id]
		if qu == nil || !qu.Enabled || strings.TrimSpace(qu.Giver) == "" {
			continue
		}
		if cq := c.quests[id]; cq != nil && cq.Active() {
			return qu
		}
		if may == nil && q.mayTakeLocked(look, p, c, qu) == "" {
			may = qu
		}
		if any == nil {
			any = qu
		}
	}
	if may != nil {
		return may
	}
	return any
}

// setLine is S's line while some of its set is left, in max characters: as many
// of the quests' names as fit, then how many more.
func setLine(s *database.Quest, left []*database.Quest, max int) string {
	return strings.TrimSpace(s.Name) + ": still needs " +
		setNames(left, max-utf8.RuneCountInString(strings.TrimSpace(s.Name)+": still needs "))
}

// setNames is quests' names as a line says them ("A, B and C"), in max
// characters: the first at least, then how many more there are.
func setNames(left []*database.Quest, max int) string {
	names := make([]string, len(left))
	for i, qu := range left {
		names[i] = strings.TrimSpace(qu.Name)
	}
	for n := len(names); n > 0; n-- {
		parts := append([]string(nil), names[:n]...)
		if more := len(names) - n; more > 0 {
			parts = append(parts, fmt.Sprintf("%d more", more))
		}
		line := parts[0]
		if k := len(parts); k > 1 {
			line = strings.Join(parts[:k-1], ", ") + " and " + parts[k-1]
		}
		if n == 1 || utf8.RuneCountInString(line) <= max {
			return line
		}
	}
	return ""
}

// setLinesLocked is what finishing qu says of the sets it is of: what each
// still needs. A set it completes says nothing here: its giver offers S.
func (q *QuestEngine) setLinesLocked(sess *session.Session, p *entity.Player, c *questChar, qu *database.Quest) []string {
	var lines []string
	for _, s := range q.cat.successors[qu.ID] {
		if q.cat.sets[s.ID] == nil {
			continue
		}
		if left := q.setLeftLocked(q.lookAt(sess), p, c, s); len(left) > 0 {
			lines = append(lines, setLine(s, left, questLineChars)+".")
		}
	}
	return lines
}

// questSetLeft is what an NPC of a set says of what is left of it.
const questSetLeft = "For %q you have still to finish %s."

// saySetLeftLocked has the NPC called name, S's giver or one where a finished
// quest of its set ended, say what the set still needs. It reports whether it
// spoke. The journal's line comes back if the player had deleted it.
func (q *QuestEngine) saySetLeftLocked(sess *session.Session, p *entity.Player, c *questChar, look *factionLook, name string) bool {
	ids := make([]int, 0, len(q.cat.sets))
	for id := range q.cat.sets {
		if s := q.cat.byID[id]; foldName(s.Giver) == foldName(name) || q.setEndedAtLocked(c, s, name) {
			ids = append(ids, id)
		}
	}
	sort.Ints(ids)
	for _, id := range ids {
		s := q.cat.byID[id]
		left := q.setLeftLocked(look, p, c, s)
		if len(left) == 0 {
			continue
		}
		c.box = nil
		if c.dismissed[id] {
			delete(c.dismissed, id)
			if err := q.store.RestorePointer(c.serverID, id); err != nil {
				log.Printf("Quests: %s's deleted pointer to %d: %v", p.Name, id, err)
			}
		}
		q.tellLocked(c, sess, name, fmt.Sprintf(questSetLeft, strings.TrimSpace(s.Name), setNames(left, questLineChars)))
		log.Printf("Quests: %s tells %s what %q still needs (%d left)", name, p.Name, s.Name, len(left))
		return true
	}
	return false
}

// setEndedAtLocked is whether a quest S requires that the character has
// finished ended at the NPC called name.
func (q *QuestEngine) setEndedAtLocked(c *questChar, s *database.Quest, name string) bool {
	for _, g := range s.Required() {
		for _, id := range g {
			if !c.hasFinished(id) {
				continue
			}
			if st := lastStep(q.cat.byID[id]); st != nil && database.AtNPC(st.Kind) && foldName(st.Target) == foldName(name) {
				return true
			}
		}
	}
	return false
}
