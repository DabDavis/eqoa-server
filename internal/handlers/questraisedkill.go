package handlers

import (
	"fmt"
	"log"
	"sort"
	"strings"

	"github.com/eqoa/server/internal/database"
	"github.com/eqoa/server/internal/entity"
)

// questraisedkill.go — a quest spawn's kill counts for those it was raised for
// (board 3039; the owner, 2026-12-08, the Greyvax vampires made quest spawns: "if
// they kill it it should progress the quest to where they cant chain pop it to
// farm it").
//
// A kill counts on a kill step for the players it is credited to: the killer,
// its group's members within entity.KillShareRange, and those who died in its
// fight (entity.World.creditKillLocked). A step's spawn of a creature standing
// out of the world is made again for a player still on the step once none of
// its spawns stands (respawnLost), so one who raised it and kept out of the
// kill's reach stayed on the step and raised it again when its corpse went, for
// the group to kill again, its loot each time. Now the kill of a quest spawn
// also counts for the one it was raised for, on the kill step that raised it,
// wherever that one stands; and the kill of a group spawn (database.QuestEvent.
// Group: one set for a group, a raid too) for the raiser's group mates on a
// kill step of theirs the kill counts for whose own spawns are a group's of the
// creature: the group's creature is dead, so none of them raises it again. It
// is the step's count alone: no experience, faction or loot of the kill. A loot
// step counts what is taken off the corpse, as ever.

// questRaise is a quest spawn's record and the character it was raised for.
type questRaise struct {
	owner uint32
	s     questSpawn
}

// raisesOfLocked is the quest spawns the kill's creature is, with whom each was
// raised for, read before the kill moves any step on (a step done takes its
// spawns' records: clearSpawnsLocked). Must be called with q.mu held.
func (q *QuestEngine) raisesOfLocked(k entity.KillCredit) []questRaise {
	if k.NPCID == 0 || len(q.spawns) == 0 {
		return nil
	}
	var raises []questRaise
	for owner, list := range q.spawns {
		for _, s := range list {
			if s.id == k.NPCID {
				raises = append(raises, questRaise{owner, s})
			}
		}
	}
	sort.Slice(raises, func(i, j int) bool { return raises[i].owner < raises[j].owner })
	return raises
}

// creditRaisedForLocked counts a quest spawn's kill for the characters it was
// raised for (raises: raisesOfLocked's, read before the kill counted) whom the
// kill was not credited to. Must be called with q.mu held.
func (q *QuestEngine) creditRaisedForLocked(k entity.KillCredit, raises []questRaise) {
	if len(raises) == 0 {
		return
	}
	credited := make(map[uint32]bool, len(k.Players))
	for _, kp := range k.Players {
		credited[kp.ServerID] = true
	}
	members := q.mates
	if members == nil && q.gw != nil {
		members = q.gw.GroupMembers
	}
	for _, r := range raises {
		q.creditRaiserLocked(k, r.owner, r.s.quest, r.s.step, credited)
		if !r.s.group || members == nil {
			continue
		}
		owner := q.inWorldLocked(r.owner)
		if owner == nil {
			continue
		}
		for _, m := range members(owner) {
			if m != nil && m.CharServerID != r.owner {
				q.creditRaiserLocked(k, m.CharServerID, 0, 0, credited)
			}
		}
	}
}

// creditRaiserLocked counts the kill on a character's kill step it counts for:
// the step quest/step when quest is set (the step that raised it), else any whose
// own spawns are a group's of the creature (a group mate's). credited is who has
// been counted already, the character added once counted. Must be called with
// q.mu held.
func (q *QuestEngine) creditRaiserLocked(k entity.KillCredit, id uint32, quest, step int, credited map[uint32]bool) {
	if id == 0 || credited[id] {
		return
	}
	p := q.inWorldLocked(id)
	name := ""
	if p != nil {
		name = p.Name
	}
	c := q.namedLocked(id, name)
	var kp entity.KillPlayer
	kp.ServerID, kp.Name = id, name
	if q.sessionOf != nil {
		kp.Session = q.sessionOf(id)
	}
	for _, cq := range c.active() {
		if quest != 0 && (cq.QuestID != quest || cq.Step != step) {
			continue
		}
		qu := q.cat.byID[cq.QuestID]
		if qu == nil || q.heldLocked(qu.ID) {
			continue
		}
		st := qu.Step(cq.Step)
		if st == nil || st.Kind != database.StepKill || !stepKill(st, k) {
			continue
		}
		if quest == 0 && !raisesForGroup(qu, st, k.NPCName) {
			continue
		}
		credited[id] = true
		who := name
		if who == "" {
			who = fmt.Sprintf("character %d", id)
		}
		log.Printf("Quests: %q's kill counted for %s, whom it was raised for (step %d of %q)", k.NPCName, who, st.Step, qu.Name)
		q.countKillLocked(k, kp, c, qu, cq, st)
	}
}

// raisesForGroup is whether a step's own spawns are a group's (every one a group
// spawn event) and name the creature.
func raisesForGroup(qu *database.Quest, st *database.QuestStep, npc string) bool {
	evs, names := stepSpawns(qu, st)
	if !groupSpawns(evs) {
		return false
	}
	for _, n := range names {
		if strings.EqualFold(strings.TrimSpace(n), strings.TrimSpace(npc)) {
			return true
		}
	}
	return false
}

// inWorldLocked is a character's player in the world, nil when it is not.
func (q *QuestEngine) inWorldLocked(id uint32) *entity.Player {
	if q.sessionOf == nil || q.playerOf == nil {
		return nil
	}
	sess := q.sessionOf(id)
	if sess == nil {
		return nil
	}
	return q.playerOf(sess)
}
