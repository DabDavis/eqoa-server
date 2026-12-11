package handlers

import (
	"regexp"
	"sort"
	"strconv"
	"strings"

	"github.com/eqoa/server/internal/database"
)

// A character's paths, as a rehabilitator changes them (rehab.go). The user,
// 2026-10-30: a path respec is "the level 20 pick (the class quest's choice of
// two scrolls)" and "the 30/40/49 path quests", chosen again "on the spot".
// In the quests (the import's keys, tools/quests/data/) those picks are:
//
//   - level 20: a city or homeland class quest whose last step asks the
//     guide's choice of two paths, a scroll each
//     (tools/fill_class_quest_rewards.py). One that kept a single path asks
//     nothing, so there is no pick of it to change;
//   - levels 30, 40 and 49: a 30/40/49 group's class reward
//     (30,40,49/<group>/L<30|40|49>-<class>): a talk step or two asking for
//     an ability, a weapon, or both.
//
// A pick is changed for another option of its step on the spot: what the old
// option gave goes back (its spells out of the book, its items taken where the
// character holds them), the new one's is given, and the pick is kept in the
// quest's row (charquests.picks); the rows stay, no quest is done again. A
// step done before picks were kept is read off what the book and the pack hold
// (inferPick). A spell another quest the character keeps gives (the 60 epics
// offer the 49 paths' other abilities), or that a merchant sells as a scroll,
// stays. A pick changed here changes no other level's options but the level 49
// and 60 rewards', which ask what the level 20, 30 and 40 picks earned
// (questpathoptions.go, jibrish 2026-12-07), as does a change of one of those
// rewards' picks here; the 30/40/49 group is the character's city's.

// The import keys of the quests that ask a path's pick.
var (
	reL20Key  = regexp.MustCompile(`^1-20/[^/]+/([a-z]+)/L20$`)
	rePathKey = regexp.MustCompile(`^30,40,49/(group-[^/]+)/L(30|40|49)-([a-z]+)$`)
)

// pathClasses are the classes as the import's keys spell them.
var pathClasses = map[string]bool{
	"warrior": true, "ranger": true, "paladin": true, "shadowknight": true, "monk": true, "bard": true,
	"rogue": true, "druid": true, "shaman": true, "cleric": true, "magician": true, "necromancer": true,
	"enchanter": true, "wizard": true, "alchemist": true,
}

// importKey is a quest's import key, read off its source ("EQOA-Data
// 1-20/freeport/warrior/L20 (tools/import_quests.py)"), or "".
func importKey(source string) string {
	rest, ok := strings.CutPrefix(strings.TrimSpace(source), "EQOA-Data ")
	if !ok || !strings.HasSuffix(rest, "(tools/import_quests.py)") {
		return ""
	}
	key, _, _ := strings.Cut(rest, " ")
	return key
}

// pathOf is the path a quest asks the pick of: its level and its 30/40/49
// group ("" at level 20); false for any other quest, and for one of those
// keys that asks no choice.
func pathOf(qu *database.Quest) (level int, group string, ok bool) {
	if qu == nil {
		return 0, "", false
	}
	key := importKey(qu.Source)
	if m := reL20Key.FindStringSubmatch(key); m != nil && pathClasses[m[1]] {
		level = 20
	} else if m := reHomelandL20Key.FindStringSubmatch(key); m != nil && pathClasses[m[1]] {
		level = 20
	} else if m := rePathKey.FindStringSubmatch(key); m != nil && pathClasses[m[3]] {
		level, _ = strconv.Atoi(m[2])
		group = m[1]
	} else {
		return 0, "", false
	}
	for i := range qu.Steps {
		if len(qu.Steps[i].Choices.Options) > 0 {
			return level, group, true
		}
	}
	return 0, "", false
}

// pathQuest is a quest asking a path's pick that a character has a row of.
type pathQuest struct {
	level int
	group string
	quest *database.Quest // the catalog's, never written once read
	row   database.CharQuest
}

// pathQuests is every quest asking a path's pick that the character has a
// row of, done or under way, by level, then id.
func (q *QuestEngine) pathQuests(serverID uint32) []pathQuest {
	if q == nil {
		return nil
	}
	q.mu.Lock()
	defer q.mu.Unlock()
	c := q.charLocked(serverID)
	var out []pathQuest
	for id, cq := range c.quests {
		qu := q.cat.byID[id]
		level, group, ok := pathOf(qu)
		if !ok || q.pathMirrorLocked(c, qu, *cq) || q.pathRewardRefusalLocked(c, qu, false) != "" {
			continue
		}
		out = append(out, pathQuest{level: level, group: group, quest: qu, row: *cq})
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].level != out[j].level {
			return out[i].level < out[j].level
		}
		return out[i].quest.ID < out[j].quest.ID
	})
	return out
}

// passed is whether a quest's row is past one of its steps: every step of a
// finished quest, the steps before the one to do of one under way.
func passed(row database.CharQuest, step int) bool {
	return row.Done > 0 || (row.Active() && step < row.Step)
}

// optionPick is an option a quest's row may have been given: kept is
// whether its pick was kept (else it is one of a step's options, any of
// which may have been the one).
type optionPick struct {
	database.StepOption
	kept bool
}

// pickedOptions is what a quest's row was given at its choices but at step
// skip (0 none): at each step passed, the option it kept the pick of, else
// every option (a pick from before picks were kept). An option that stays did
// nothing.
func pickedOptions(qu *database.Quest, row database.CharQuest, skip int) []optionPick {
	picks := database.ParsePicks(row.Picks)
	var out []optionPick
	for i := range qu.Steps {
		st := &qu.Steps[i]
		opts := st.Choices.Options
		if len(opts) == 0 || !passed(row, st.Step) || st.Step == skip {
			continue
		}
		if k, ok := picks[st.Step]; ok && k < len(opts) {
			if !opts[k].Stay {
				out = append(out, optionPick{opts[k], true})
			}
			continue
		}
		for _, o := range opts {
			if !o.Stay {
				out = append(out, optionPick{o, false})
			}
		}
	}
	return out
}

// spellsKeptBut is the spells the character's quests give but at one quest's
// step (the pick being changed): for each quest it has a row of, at each step
// passed, the step's own spells for its class and its choice's (the kept
// pick's, else every option's).
func (q *QuestEngine) spellsKeptBut(serverID uint32, class int, questID, step int) map[int]bool {
	out := map[int]bool{}
	if q == nil {
		return out
	}
	q.mu.Lock()
	defer q.mu.Unlock()
	return q.spellsKeptButLocked(serverID, class, questID, step)
}

// spellsKeptButLocked is spellsKeptBut with q.mu held.
func (q *QuestEngine) spellsKeptButLocked(serverID uint32, class int, questID, step int) map[int]bool {
	return q.questRewardSpellsLocked(serverID, class, questID, step, 0)
}

// Some epic choices teach the same spell the level 49 quest offers.
func (q *QuestEngine) epicPathRewardsKept(serverID uint32, class int) map[int]bool {
	q.mu.Lock()
	defer q.mu.Unlock()
	return q.questRewardSpellsLocked(serverID, class, 0, 0, 60)
}

func (q *QuestEngine) questRewardSpellsLocked(serverID uint32, class, questID, step, tier int) map[int]bool {
	out := map[int]bool{}
	c := q.charLocked(serverID)
	var scrollNames *spellIndex
	var hasSpell func(int) bool
	for id, cq := range q.pathQuestRowsLocked(c) {
		qu := q.cat.byID[id]
		if qu == nil || tier != 0 && q.cat.pathRewardSlots[id].tier != tier || q.pathMirrorLocked(c, qu, cq) {
			continue
		}
		for i := range qu.Steps {
			if passed(cq, qu.Steps[i].Step) {
				for _, sp := range qu.Steps[i].RewardFor(class).Spells {
					out[sp] = true
				}
			}
		}
		skip := 0
		if id == questID {
			skip = step
		}
		for _, o := range pickedOptions(qu, cq, skip) {
			for _, sp := range o.Reward.Spells {
				out[sp] = true
			}
			if q.cat.pathRewardSlots[id].tier != 20 || q.items == nil || q.spells == nil {
				continue
			}
			for _, it := range o.Reward.Items {
				pat, err := q.items.GetItemPattern(it.PatternID)
				if err != nil || pat == nil || !isScroll(pat) {
					continue
				}
				if scrollNames == nil {
					names, _ := q.spells.SpellNames()
					scrollNames = newSpellIndex(names)
					byClass, _ := q.spells.ClassSpellIDs(class)
					hasSpell = func(id int) bool { return byClass[id] }
				}
				if sp, ok := scrollNames.scrollSpell(pat.ItemName, pat.LevelReq, hasSpell); ok {
					out[sp.SpellID] = true
				}
			}
		}
	}
	return out
}

// setPick keeps a character's pick at a quest's step (a rehabilitator's
// change, rehab.go): its row's picks, the row otherwise as it was. False when
// the character has no row of the quest.
func (q *QuestEngine) setPick(serverID uint32, questID, step, option int) bool {
	if q == nil {
		return false
	}
	q.mu.Lock()
	defer q.mu.Unlock()
	cq := q.charLocked(serverID).quests[questID]
	if cq == nil {
		return false
	}
	cq.Picks = database.WithPick(cq.Picks, step, option)
	q.saveLocked(cq)
	return true
}
