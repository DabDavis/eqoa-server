package handlers

import (
	"log"
	"time"

	"github.com/eqoa/server/internal/database"
)

// questresume.go — a quest given up past a step that raised a boss goes on,
// taken again, from where it was given up (board 3039; the owner, 2026-12-08, the
// Greyvax vampires made quest spawns: "if they kill it it should progress the
// quest to where they cant chain pop it to farm it").
//
// The player's own delete of a quest's journal line gives it up (HandleDrop),
// and taken again it began at its first step (startLocked). A quest whose steps
// raise a creature that stands out of the world (a step's spawn event of a
// spawn-only NPC: entity/spawnonly.go) could so be given up once its boss was
// dead and taken again to raise the boss again, its loot each time round. Now
// the player's delete keeps the step it was at (table charquestresume, with the
// options picked at its choices) when a step before it raises such a creature,
// and the player taking the quest again goes on from that step: the steps
// behind it are not done again, nothing they gave is given again and their
// creatures are not raised. A delete before any such step starts the quest over
// as ever. A GM's give and set-step start where the GM says, and a GM's give,
// complete or reset takes the kept step away (questgm.go).

// questResumeLine is what a player taking up again a quest it gave up is told.
const questResumeLine = "You take up %q again where you left it."

// raisedBehind reports whether a step before step raises a creature that stands
// out of the world: its spawns (stepSpawns: its start's and the step before's
// done's) name one of its creatures, and that creature is spawn-only.
func (q *QuestEngine) raisedBehind(qu *database.Quest, step int) bool {
	if q.gw == nil || qu == nil {
		return false
	}
	if a := q.lavaSiteLocked(qu.ID); a != nil && step > a.reach {
		return true
	}
	for i := range qu.Steps {
		st := &qu.Steps[i]
		if st.Step >= step {
			continue
		}
		_, names := stepSpawns(qu, st)
		for _, n := range names {
			if q.gw.SpawnOnlyNamed(n) {
				return true
			}
		}
	}
	return false
}

// paidBehind reports a completed step with an XP or tunar payment. XP may
// have gone partly or entirely to mastery. Neither balance is rolled back
// when the journal entry is deleted. Check the current run's progress, not
// the finish count: a repeatable quest starts fresh after a real turn-in.
func paidBehind(qu *database.Quest, step int) bool {
	if qu == nil {
		return false
	}
	for i := range qu.Steps {
		st := &qu.Steps[i]
		if st.Step < step && (st.XP > 0 || st.RewardTunar > 0) {
			return true
		}
	}
	return false
}

// keepResumeLocked keeps the step of a quest the player is giving up when a
// step behind it raised a creature, granted a path reward or paid XP or tunar.
// It goes on from there when taken again. False on a write failure, so the
// caller can leave the journal entry intact. Must be called with q.mu held.
func (q *QuestEngine) keepResumeLocked(c *questChar, cq *database.CharQuest) bool {
	if c == nil || cq == nil || !cq.Active() {
		return true
	}
	qu := q.cat.byID[cq.QuestID]
	paid := q.cat.pathRewardSlots[cq.QuestID].tier != 0 && pathRewardPassed(qu, *cq)
	if !paid && !paidBehind(qu, cq.Step) && !q.raisedBehind(qu, cq.Step) {
		return true
	}
	r := database.QuestResume{Step: cq.Step, Picks: cq.Picks}
	if err := q.store.KeepQuestResume(c.serverID, qu.ID, r, time.Now()); err != nil {
		log.Printf("Quests: keeping where character %d gave up %q: %v", c.serverID, qu.Name, err)
		return false
	}
	if c.resume == nil {
		c.resume = map[int]database.QuestResume{}
	}
	c.resume[qu.ID] = r
	log.Printf("Quests: character %d gave up %q at step %d: taken again, it goes on from there",
		c.serverID, qu.Name, cq.Step)
	return true
}

// resumeStepLocked is the step a quest the player takes goes on from (nil: none
// kept, or a step the quest no longer has) and the picks kept with it. Must be
// called with q.mu held.
func (q *QuestEngine) resumeStepLocked(c *questChar, qu *database.Quest) (*database.QuestStep, string) {
	r, ok := c.resume[qu.ID]
	if !ok {
		return nil, ""
	}
	return qu.Step(r.Step), r.Picks
}

// forgetResumeLocked takes away the step a quest given up would go on from. Must
// be called with q.mu held.
func (q *QuestEngine) forgetResumeLocked(c *questChar, quest int) {
	if c == nil {
		return
	}
	if _, ok := c.resume[quest]; !ok {
		return
	}
	delete(c.resume, quest)
	if err := q.store.ForgetQuestResume(c.serverID, quest); err != nil {
		log.Printf("Quests: forgetting where character %d gave up quest %d: %v", c.serverID, quest, err)
	}
}
