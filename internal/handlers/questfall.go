package handlers

import (
	"log"
	"strings"

	"github.com/eqoa/server/internal/database"
	"github.com/eqoa/server/internal/entity"
)

// questfall.go — a kill step the player's own fall does too (database.EventFall:
// {"on":"start","do":"fall"}).
//
// The guide's level 40 quest "Tarlin's Guards": "Three lvl 40 thugs spawn. Kill
// or die; return to Daresh." The beating is the point: a lone player of level 40
// is no match for three of its own level. Only the kills counted here, so three
// players whom the thugs killed within seconds were left on the step (Slagbreath
// petition 7456).
//
//   - The event is held while its step is the one to do, as a ward is. Once a
//     second (checkFalls), a player on the step lying dead within questFallReach
//     of a living spawn of the step, its own or a group mate's group spawn, has
//     done it: the event's text is said, and the quest goes on as after the kills.
//     A death elsewhere, or with the step's creatures dead or gone, does nothing.
//   - The group spawns the fallen raised go to a group mate still on the step
//     (one standing before one lying): the fight is theirs, where a step done
//     takes its spawns out of the world.

// questFallReach is how near a living spawn of the step the body must lie: a
// chase's length past its reach. Ours.
const questFallReach = 60

// fallEvent is a kill step's fall event, ok false for a step with none.
func fallEvent(st *database.QuestStep) (e database.QuestEvent, ok bool) {
	if st == nil || st.Kind != database.StepKill {
		return e, false
	}
	for _, e := range database.EventsOn(st.Events, database.EventStart) {
		if e.Do == database.EventFall {
			return e, true
		}
	}
	return e, false
}

// fallQuestsOf is the quests with a fall event on a step, by id.
func fallQuestsOf(all []*database.Quest) map[int]bool {
	out := map[int]bool{}
	for _, qu := range all {
		for i := range qu.Steps {
			if _, ok := fallEvent(&qu.Steps[i]); ok {
				out[qu.ID] = true
				break
			}
		}
	}
	return out
}

// checkFalls does the kill steps their players have fallen on (the file's doc).
// Once a second, off the engine's own goroutine.
func (q *QuestEngine) checkFalls() {
	if q.sessionOf == nil || q.playerOf == nil || q.gw == nil {
		return
	}
	q.mu.Lock()
	defer q.mu.Unlock()
	if len(q.cat.falls) == 0 {
		return
	}
	for id, c := range q.chars {
		for _, cq := range c.active() {
			if !q.cat.falls[cq.QuestID] {
				continue
			}
			qu := q.cat.byID[cq.QuestID]
			if qu == nil {
				continue
			}
			st := qu.Step(cq.Step)
			e, ok := fallEvent(st)
			if !ok {
				continue
			}
			sess := q.sessionOf(id)
			if sess == nil {
				break
			}
			p := q.playerOf(sess)
			if p == nil {
				break
			}
			if _, _, _, _, stands := q.gw.PlayerPlace(p); stands || !q.fellOnStepLocked(p, c, qu.ID, st.Step) {
				continue
			}
			if q.waitsForRoomLocked(sess, p, c, qu, cq, st) {
				continue
			}
			log.Printf("Quests: %q step %d: %s fell to its fight, which does the step", qu.Name, st.Step, p.Name)
			q.handSpawnsLocked(p, c, qu.ID, st.Step)
			if text := strings.TrimSpace(e.Text); text != "" {
				q.tellLocked(c, sess, "", text)
			}
			q.completeStepLocked(sess, p, c, qu, cq, st, nil, nil)
		}
	}
}

// groupMatesLocked is the player's group's members but itself, a raid's too.
func (q *QuestEngine) groupMatesLocked(p *entity.Player, c *questChar) []*entity.Player {
	members := q.mates
	if members == nil {
		members = q.gw.GroupMembers
	}
	var out []*entity.Player
	for _, m := range members(p) {
		if m != nil && m != p && m.CharServerID != c.serverID {
			out = append(out, m)
		}
	}
	return out
}

// fellOnStepLocked reports p lying dead by a living spawn of the quest's step:
// its own, or a group mate's group spawn. Must be called with q.mu held.
func (q *QuestEngine) fellOnStepLocked(p *entity.Player, c *questChar, quest, step int) bool {
	by := func(owner uint32, groupOnly bool) bool {
		for _, s := range q.spawns[owner] {
			if s.quest == quest && s.step == step && s.id != 0 && (s.group || !groupOnly) && q.gw.FellBy(p, s.id, questFallReach) {
				return true
			}
		}
		return false
	}
	if by(c.serverID, false) {
		return true
	}
	for _, m := range q.groupMatesLocked(p, c) {
		if by(m.CharServerID, true) {
			return true
		}
	}
	return false
}

// handSpawnsLocked gives the group spawns c raised for the quest's step to a
// group mate on that step, one standing before one lying dead (who may have
// fallen to them the same second), so they stay in the world for the rest of
// the group. With no such mate they stay c's. Must be called with q.mu held.
func (q *QuestEngine) handSpawnsLocked(p *entity.Player, c *questChar, quest, step int) {
	var to *entity.Player
	for _, m := range q.groupMatesLocked(p, c) {
		mc := q.chars[m.CharServerID]
		if mc == nil {
			continue
		}
		if cq := mc.quests[quest]; cq == nil || !cq.Active() || cq.Step != step {
			continue
		}
		if _, _, _, _, stands := q.gw.PlayerPlace(m); stands {
			to = m
			break
		}
		if to == nil {
			to = m
		}
	}
	if to == nil {
		return
	}
	var keep []questSpawn
	n := 0
	for _, s := range q.spawns[c.serverID] {
		if s.quest == quest && s.step == step && s.group && s.id != 0 {
			q.spawns[to.CharServerID] = append(q.spawns[to.CharServerID], s)
			n++
			continue
		}
		keep = append(keep, s)
	}
	if n == 0 {
		return
	}
	if len(keep) == 0 {
		delete(q.spawns, c.serverID)
	} else {
		q.spawns[c.serverID] = keep
	}
	log.Printf("Quests: %s's %d spawns of step %d are %s's now", p.Name, n, step, to.Name)
}
