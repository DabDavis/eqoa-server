package handlers

import (
	"fmt"
	"log"

	"github.com/eqoa/server/internal/database"
	"github.com/eqoa/server/internal/entity"
	"github.com/eqoa/server/internal/session"
)

// questpathsure.go — a path's pick is warned of and asked a second time before it is taken (the
// owner, 2026-12-25: "for path quests lets give folks a clear pop up with a warning and an extra
// confirm when they pick their spell"; Live petition 6929, after 6916's wrong pick at the level 20
// class quest).
//
// It is asked at a step whose options are of class paths (database.StepOption's Path: the level
// 20, 30 and 40 picks) or of the abilities those paths earned (For: the level 49 and 60 rewards),
// when more than one of them is offered, and only once nothing else refuses the pick: nothing
// changes until the yes, and the yes is checked as the pick was. A path quest's weapon choice has
// neither, so it is not asked again. The "no" is the box's first answer, the one a client's box
// opens on: a button pressed twice takes nothing.

// The warning (the question, at most questAskChars) and its two answers (ours).
const (
	pathSureAsk   = "WARNING: you can take only one. This sets your%s %s, and %s. Are you sure?"
	pathSureRehab = "only a Rehabilitator can change it"
	pathSureKept  = "it cannot be changed"
	pathSureNo    = "No, let me choose again"
	pathSureYes   = "Yes, take %s"
)

// pathSurePick is a pick said yes to: the atNPCLocked call that takes it does not ask again.
type pathSurePick struct{ quest, step, option int }

// pathSureNeeded is whether a pick of step st is asked again; shown is the options offered (nil:
// every one).
func pathSureNeeded(st *database.QuestStep, shown []bool) bool {
	path, offered := false, 0
	for i, o := range st.Choices.Options {
		path = path || o.Path != "" || len(o.For) > 0
		if !o.Stay && (shown == nil || shown[i]) {
			offered++
		}
	}
	return path && offered > 1
}

// pathChangeable is whether a Rehabilitator changes a pick of quest qu: a path quest's at levels
// 20 to 49 (rehabpaths.go), a level 60 epic's ability with world.epic_ability_swap (rehabepic.go).
func pathChangeable(qu *database.Quest) bool {
	if _, _, ok := pathOf(qu); ok {
		return true
	}
	return EpicAbilitySwapOn() && reEpic60Key.MatchString(importKey(qu.Source))
}

// askPathSureLocked opens the warning's box for option pick of step st.
func (q *QuestEngine) askPathSureLocked(sess *session.Session, p *entity.Player, c *questChar, qu *database.Quest, st *database.QuestStep, pick int) {
	opt := &st.Choices.Options[pick]
	what := "ability"
	if opt.Path != "" {
		what = "path"
	}
	tier := q.cat.pathRewardSlots[qu.ID].tier
	if tier == 0 {
		tier = qu.MinLevel
	}
	level := ""
	if tier > 1 {
		level = fmt.Sprintf(" level %d", tier)
	}
	change := pathSureKept
	if pathChangeable(qu) {
		change = pathSureRehab
	}
	q.askLocked(sess, c, "", "", fmt.Sprintf(pathSureAsk, level, what, change), []questChoice{
		{kind: choicePickAgain, quest: qu.ID, step: st.Step, label: pathSureNo},
		{kind: choicePickSure, quest: qu.ID, step: st.Step, option: pick, label: fmt.Sprintf(pathSureYes, opt.Answer)},
	})
	log.Printf("Quests: %s is asked again before taking %q at %q step %d", p.Name, opt.Answer, qu.Name, st.Step)
}
