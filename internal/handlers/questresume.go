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
// behind it are not done again, nothing they gave is given again (but a No
// Trade item the quest still needs and the player lost: questneeds.go) and
// their creatures are not raised. A delete before any such step starts the quest over
// as ever. A GM's give and set-step start where the GM says, and a GM's give,
// complete or reset takes the kept step away (questgm.go).

// questResumeLine is what a player taking up again a quest it gave up is told.
const questResumeLine = "You take up %q again where you left it."

// questResumeLostLine is the same with an item it needs gone, one to be had again
// (handoutAgainLocked).
const questResumeLostLine = "You take up %q again. You no longer have the %s it needs, so you must get another."

// questResumeBuyLine is said too for a piece a hunt gave that is on the
// buy-back list (lootAgainLocked).
const questResumeBuyLine = "Your %s can be bought back from any merchant, at the bottom of their list."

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

// paidBehind reports a completed step that gave the character something: XP,
// tunar, items, spells or faction, its own or its class's or a choice's, or a
// give at its done. Nothing it gave is taken back when the journal entry is
// deleted. Check the current run's progress, not the finish count: a
// repeatable quest starts fresh after a real turn-in.
func paidBehind(qu *database.Quest, step int) bool {
	if qu == nil {
		return false
	}
	for i := range qu.Steps {
		st := &qu.Steps[i]
		if st.Step < step && stepPays(st) {
			return true
		}
	}
	return false
}

// stepPays reports whether doing st gives the character anything to keep.
func stepPays(st *database.QuestStep) bool {
	if st.XP > 0 || st.RewardTunar > 0 || len(st.RewardItems) > 0 || len(st.Spells) > 0 || len(st.Factions) > 0 {
		return true
	}
	for _, cr := range st.ByClass {
		if rewardPays(cr) {
			return true
		}
	}
	for _, o := range st.Choices.Options {
		if rewardPays(o.Reward) {
			return true
		}
	}
	for _, e := range st.Events {
		if e.On == database.EventDone && e.Do == database.EventGive {
			return true
		}
	}
	return false
}

// rewardPays reports whether a class's or a choice's reward gives anything.
func rewardPays(r database.ClassReward) bool {
	return r.XP > 0 || r.Tunar > 0 || len(r.Items) > 0 || len(r.Spells) > 0
}

// keepResumeLocked keeps the step of a quest the player is giving up when a
// step behind it raised a creature, granted a path reward or paid anything.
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
