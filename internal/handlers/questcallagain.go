package handlers

import (
	"fmt"
	"log"
	"strings"

	"github.com/eqoa/server/internal/database"
	"github.com/eqoa/server/internal/entity"
)

// questcallagain.go — a quest's lost creatures called again by the hunt that
// called them (Live petition 8168; a dozen characters stood on that step).
//
// "Kill the earths until the spirits come": a hunt step whose creatures come
// before the player once the hunt before it is done (stepSpawns). They stay ten
// minutes (questSpawnLife). A player who died to them, came back late and went
// on killing earths, as the quest had said, called nothing: lost, they came
// again only within questRespawnReach of where the creature they copy stands
// (respawnLost), 94 units from the earths. Now one more kill of the creature that
// called them calls them again as the first time, and a player whose time with
// them runs out is told so.
//
// As respawnLost, only where the step cannot be done otherwise: every creature
// of the step's that its spawns copy stands out of the world
// (entity/spawnonly.go), and none of its spawns stands or lies for the player.

// questGone is said as a step's creatures go with their time: the creature, and
// the one whose next kill calls it again.
const questGone = "%s is gone. Kill another %s and it comes again."

// callerOf is the hunt whose kills called st's creatures, with the spawns that
// bring them and the creatures' names: nil when st is no hunt, none is before
// it, they come at places of their own (byPlacedSpot), or one of a name stands
// in the world to be hunted.
func (q *QuestEngine) callerOf(qu *database.Quest, st *database.QuestStep) (by *database.QuestStep, evs []database.QuestEvent, names []string) {
	if q.gw == nil || st == nil {
		return nil, nil, nil
	}
	for i := range qu.Steps {
		if s := &qu.Steps[i]; s.Step < st.Step && (by == nil || s.Step > by.Step) {
			by = s
		}
	}
	if by == nil || !database.Hunts(by.Kind) {
		return nil, nil, nil
	}
	if evs, names = stepSpawns(qu, st); len(evs) == 0 {
		return nil, nil, nil
	}
	for _, e := range evs {
		if e.X != 0 || e.Z != 0 {
			return nil, nil, nil
		}
	}
	for _, n := range names {
		if in, out := q.gw.NamedStands(n); in || !out {
			return nil, nil, nil
		}
	}
	return by, evs, names
}

// callAgainLocked is a player's kill of the creature that called its step's own
// (callerOf): those lost, they come again before it. Must be called with q.mu
// held.
func (q *QuestEngine) callAgainLocked(k entity.KillCredit, kp entity.KillPlayer, c *questChar, qu *database.Quest, cq *database.CharQuest, st *database.QuestStep) {
	by, evs, names := q.callerOf(qu, st)
	if by == nil || !stepKill(by, k) || kp.Session == nil || q.playerOf == nil {
		return
	}
	p := q.playerOf(kp.Session)
	if p == nil || p.IsDead() || q.spawnStandsLocked(c.serverID, qu.ID, st.Step) {
		return
	}
	if _, held := q.away[c.serverID][[2]int{qu.ID, st.Step}]; held {
		return // they come as it is back at the fight (questheld.go)
	}
	if groupSpawns(evs) && q.mateSpawnStandsLocked(p, c, qu.ID, st.Step, eventNPCs(evs)...) != "" {
		return // its group's stand: the group fights those
	}
	if _, _, retry := q.spawnRetryLocked(p, c.serverID, qu.ID, st.Step, evs); retry {
		return // its NPC is told first (questspawnretry.go)
	}
	left := waveUnbounded
	if st.Kind == database.StepKill {
		if left = max(st.Count, 1) - cq.Count; left <= 0 {
			return
		}
	}
	log.Printf("Quests: %q step %d: %s killed another %s: %s come again", qu.Name, st.Step, p.Name, k.NPCName, strings.Join(names, ", "))
	q.spawnWaveLocked(p, c, qu, st.Step, evs, names, left, false, 0)
}

// sayCallAgainLocked tells a character on the quest's step, the last of whose
// creatures' time is up, what calls them again (questGone). Nothing where a kill
// does not, or while one stands or lies yet. Must be called with q.mu held.
func (q *QuestEngine) sayCallAgainLocked(serverID uint32, quest, step int) {
	c, qu := q.chars[serverID], q.cat.byID[quest]
	if c == nil || qu == nil || q.sessionOf == nil {
		return
	}
	if cq := c.quests[quest]; cq == nil || !cq.Active() || cq.Step != step || q.spawnStandsLocked(serverID, quest, step) {
		return
	}
	by, _, names := q.callerOf(qu, qu.Step(step))
	if by == nil {
		return
	}
	if in, _ := q.gw.NamedStands(by.Target); !in {
		return // called once, by a creature that was called itself
	}
	if sess := q.sessionOf(serverID); sess != nil {
		SendClientMessage(sess, fmt.Sprintf(questGone, upperFirst(names[0]), by.Target))
	}
}
