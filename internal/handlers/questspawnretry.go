package handlers

import (
	"slices"
	"strings"
	"time"

	"github.com/eqoa/server/internal/database"
	"github.com/eqoa/server/internal/entity"
	"github.com/eqoa/server/internal/session"
)

type KeptQuestSpawnRetry struct {
	Quest int       `json:"quest"`
	Step  int       `json:"step"`
	At    time.Time `json:"at,omitzero"`
}

func (q *QuestEngine) keepSpawnRetries(id uint32) []KeptQuestSpawnRetry {
	q.mu.Lock()
	defer q.mu.Unlock()
	var kept []KeptQuestSpawnRetry
	for _, s := range q.spawns[id] {
		if s.id == 0 && s.retryNPC != "" {
			kept = append(kept, KeptQuestSpawnRetry{Quest: s.quest, Step: s.step, At: s.retryAt})
		}
	}
	return kept
}

func (q *QuestEngine) restoreSpawnRetries(id uint32, kept []KeptQuestSpawnRetry) {
	q.mu.Lock()
	defer q.mu.Unlock()
	for _, k := range kept {
		qu := q.cat.byID[k.Quest]
		if qu == nil || qu.Step(k.Step) == nil {
			continue
		}
		evs, _ := stepSpawns(qu, qu.Step(k.Step))
		if len(evs) != 1 || evs[0].RetryNPC == "" {
			continue
		}
		e := evs[0]
		if q.spawns == nil {
			q.spawns = make(map[uint32][]questSpawn)
		}
		q.spawns[id] = append(q.spawns[id], questSpawn{quest: k.Quest, step: k.Step, npc: e.NPC, group: e.Group,
			retryNPC: e.RetryNPC, retryDelay: time.Duration(e.RetryMinutes * float64(time.Minute)), retryAt: k.At})
	}
}

func (q *QuestEngine) spawnRetryReadyLocked(owner uint32, index int) bool {
	at := q.spawns[owner][index].retryAt
	return !at.IsZero() && !time.Now().Before(at)
}

func (q *QuestEngine) finishSpawnRetryLocked(owner uint32, index int, retry bool, player uint32, from int) {
	if retry && len(q.spawns[player]) > from {
		q.spawns[owner] = slices.Delete(q.spawns[owner], index, index+1)
		if len(q.spawns[owner]) == 0 {
			delete(q.spawns, owner)
		}
	}
}

// spawnRetryLocked finds a missed encounter for this questor or one of the
// questor's party members, including the other epic route to the same boss.
func (q *QuestEngine) spawnRetryLocked(p *entity.Player, id uint32, quest, step int, evs []database.QuestEvent) (uint32, int, bool) {
	if len(evs) != 1 || evs[0].RetryNPC == "" {
		return 0, 0, false
	}
	event := evs[0]
	for i, s := range q.spawns[id] {
		if s.id == 0 && s.quest == quest && s.step == step {
			return id, i, true
		}
	}
	if !event.Group || q.gw == nil {
		return 0, 0, false
	}
	members := q.gw.GroupMembers
	if q.mates != nil {
		members = q.mates
	}
	for _, m := range members(p) {
		if m == nil || m.CharServerID == id {
			continue
		}
		for i, s := range q.spawns[m.CharServerID] {
			if s.id == 0 && s.group && strings.EqualFold(s.npc, event.NPC) && strings.EqualFold(s.retryNPC, event.RetryNPC) {
				return m.CharServerID, i, true
			}
		}
	}
	return 0, 0, false
}

func (q *QuestEngine) reportExpiredSpawnLocked(sess *session.Session, p *entity.Player, c *questChar, npc string) bool {
	for _, cq := range c.active() {
		qu := q.cat.byID[cq.QuestID]
		if qu == nil || qu.Step(cq.Step) == nil {
			continue
		}
		evs, _ := stepSpawns(qu, qu.Step(cq.Step))
		id, i, ok := q.spawnRetryLocked(p, c.serverID, qu.ID, cq.Step, evs)
		if !ok || !strings.EqualFold(q.spawns[id][i].retryNPC, npc) {
			continue
		}
		now := time.Now()
		retry := &q.spawns[id][i]
		line := "Return to where you last saw it. You can try again."
		if retry.retryAt.IsZero() {
			retry.retryAt = now.Add(retry.retryDelay)
			line = "I'll raise it again. Give me time, then return to where you last saw it."
		} else if now.Before(retry.retryAt) {
			line = "It is too soon. Come back when it has had time to rise."
		}
		q.tellLocked(c, sess, npc, line)
		return true
	}
	return false
}
