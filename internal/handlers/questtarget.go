package handlers

import (
	"strings"

	"github.com/eqoa/server/internal/database"
	"github.com/eqoa/server/internal/entity"
)

// The Defector remains available for the next conversation. The opponent
// has the same name but a different object id in every client's view. Use
// the quest's spawn records, never a nearby NPC picked by name. The progress
// pass runs on a quest change and again each second, including after a retry.
func (q *QuestEngine) syncDefectorTargetsLocked() {
	if q.gw == nil {
		return
	}
	const name = "Akessan Defector"
	// Two players can form a group after starting separate fights. Prefer
	// each player's own copy and never guess between two shared opponents.
	shared := make(map[uint32]questSpawn)
	for owner, list := range q.spawns {
		for _, s := range list {
			if s.id == 0 || !strings.EqualFold(s.npc, name) || !q.gw.NPCAlive(s.id) {
				continue
			}
			qu := q.cat.byID[s.quest]
			if qu == nil {
				continue
			}
			st := qu.Step(s.step)
			if st == nil || st.Kind != database.StepLoot || !strings.EqualFold(st.Target, name) {
				continue
			}
			q.offerDefectorLocked(owner, s)
			if !s.group {
				continue
			}
			p := q.inWorldLocked(owner)
			if p == nil {
				continue
			}
			members := q.gw.GroupMembers
			if q.mates != nil {
				members = q.mates
			}
			for _, m := range members(p) {
				if m == nil || m.CharServerID == owner {
					continue
				}
				id := m.CharServerID
				if other, ok := shared[id]; ok && other.id != s.id {
					shared[id] = questSpawn{}
				} else {
					shared[id] = s
				}
			}
		}
	}
	for id, s := range shared {
		if s.id != 0 && !q.spawnStandsLocked(id, s.quest, s.step) {
			q.offerDefectorLocked(id, s)
		}
	}
}

func (q *QuestEngine) offerDefectorLocked(id uint32, s questSpawn) {
	c := q.chars[id]
	if c == nil {
		return
	}
	if cq := c.quests[s.quest]; cq == nil || !cq.Active() || cq.Step != s.step {
		return
	}
	sess := q.sessionOf(id)
	if sess == nil || !sess.CharacterInWorld() {
		return
	}
	if target := q.gw.QuestCopyTarget(sess, id, s.id); target != entity.NoAssist {
		SendAssistTarget(sess, target)
	}
}
