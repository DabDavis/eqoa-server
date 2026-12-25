package handlers

import (
	"fmt"
	"strings"
	"testing"

	"github.com/eqoa/server/internal/entity"
)

// A class's path quests as tools/path_reward_tags_20261207.py names them, a path by its line's
// first spell: the level 20, 30 and 40 picks of a path at a trainer not here (10040, 10045, 10046:
// "path" on each option, asked of everyone); a level 49 reward at Arik of each path's specialized
// ability for its specialists, each path's weaker one for the other path's and the mixed, and an
// option for no one in particular (10041); the same reward at Tessa as written before, no option
// saying "for" (10042); at Brin every option for the Burning Mark path alone (10043); and at Ruddish
// a level 60 epic's ability, seven options as the tool leaves one: each path's two epic abilities for
// its specialists, each path's 49 specialized for the mixed, a third for everyone (10047). The data
// is made up.
const (
	qPathL20      = 10040
	qPathReward   = 10041
	qPathUntagged = 10042
	qPathOneFor   = 10043
	qPathL30      = 10045
	qPathL40      = 10046
	qPathEpic     = 10047
)

var epicAnswers = []string{"Mark epic one", "Mark epic two", "Shard epic one", "Shard epic two", "Mark 49 specialized",
	"Shard 49 specialized", "The third"}

var pathRewardAnswers = []string{"Mark, specialized", "Shard, specialized", "Mark, weaker", "Shard, weaker", "Only the staff"}

type pathRewardRig struct {
	*questFixture
	arik, tessa, brin, trainer, ruddish uint32
}

func newPathRewardRig(t *testing.T) *pathRewardRig {
	t.Helper()
	f := &pathRewardRig{questFixture: newQuestFixture(t)}
	f.tw.p.Level = 49
	f.arik = f.tw.add(3, &entity.NPC{ServerID: 703, Name: "Arik", SpawnX: 25404, SpawnY: 54.1, SpawnZ: 15726})
	f.tessa = f.tw.add(4, &entity.NPC{ServerID: 704, Name: "Tessa", SpawnX: 25404, SpawnY: 54.1, SpawnZ: 15724})
	f.brin = f.tw.add(5, &entity.NPC{ServerID: 705, Name: "Brin", SpawnX: 25402, SpawnY: 54.1, SpawnZ: 15726})
	f.trainer = f.tw.add(6, &entity.NPC{ServerID: 706, Name: "Trainer", SpawnX: 25402, SpawnY: 54.1, SpawnZ: 15724})
	f.ruddish = f.tw.add(7, &entity.NPC{ServerID: 707, Name: "Ruddish", SpawnX: 25403, SpawnY: 54.1, SpawnZ: 15727})
	choice := func(fors ...string) string {
		var opts []string
		for i, a := range pathRewardAnswers {
			o := fmt.Sprintf(`{"answer":%q,"says":"It is yours."`, a)
			if i < len(fors) && fors[i] != "" {
				o += fmt.Sprintf(`,"for":%q`, fors[i])
			}
			opts = append(opts, o+"}")
		}
		return `{"ask":"Which do you take?","options":[` + strings.Join(opts, ",") + `]}`
	}
	pick := `{"ask":"Which do you take?","options":[{"answer":"The Mark","path":"Burning Mark"},{"answer":"The Shard","path":" Ice Shard "}]}`
	f.exec(`INSERT INTO quests (questid, name, enabled, giver, minlevel, maxlevel) VALUES
		(?, 'Specialization', 1, 'Nobody', 20, 60), (?, 'The Reward, Level 30', 1, 'Nobody', 30, 60),
		(?, 'The Reward, Level 40', 1, 'Nobody', 40, 60), (?, 'The Reward, Level 49', 1, 'Arik', 49, 60),
		(?, 'The Old Reward, Level 49', 1, 'Tessa', 49, 60), (?, 'The One Path Reward', 1, 'Brin', 49, 60)`,
		qPathL20, qPathL30, qPathL40, qPathReward, qPathUntagged, qPathOneFor)
	f.exec(`INSERT INTO queststeps (questid, step, kind, target, journal, choices) VALUES
		(?, 1, 'talk', 'Trainer', 'Choose.', ?), (?, 1, 'talk', 'Trainer', 'Choose.', ?), (?, 1, 'talk', 'Trainer', 'Choose.', ?),
		(?, 1, 'talk', 'Arik', 'Choose.', ?), (?, 1, 'talk', 'Tessa', 'Choose.', ?), (?, 1, 'talk', 'Brin', 'Choose.', ?)`,
		qPathL20, pick, qPathL30, pick, qPathL40, pick,
		qPathReward, choice("Burning Mark", "ice shard", "Ice Shard, mixed", "Burning Mark, MIXED", ""),
		qPathUntagged, choice(),
		qPathOneFor, choice("Burning Mark", "Burning Mark", "Burning Mark", "Burning Mark", "Burning Mark"))
	var epic []string
	for i, a := range epicAnswers {
		o := fmt.Sprintf(`{"answer":%q,"spells":"%d"`, a, 900+i)
		if fr := []string{"Burning Mark", "Burning Mark", "Ice Shard", "Ice Shard", "mixed", "mixed", ""}[i]; fr != "" {
			o += fmt.Sprintf(`,"for":%q`, fr)
		}
		epic = append(epic, o+"}")
	}
	f.exec(`INSERT INTO quests (questid, name, enabled, giver, minlevel, maxlevel) VALUES (?, 'The Epic Reward', 1, 'Ruddish', 60, 60)`,
		qPathEpic)
	f.exec(`INSERT INTO queststeps (questid, step, kind, target, journal, choices) VALUES (?, 1, 'talk', 'Ruddish', 'Choose.', ?)`,
		qPathEpic, `{"ask":"Which do you take?","options":[`+strings.Join(epic, ",")+`]}`)
	f.qe.ReloadQuests()
	return f
}

// picked sets the character's finished path quests, each "quest:picks" (picks "" for a quest done
// before picks were kept), and gives it the level 49 rewards to do.
func (f *pathRewardRig) picked(rows ...string) {
	f.t.Helper()
	f.exec(`DELETE FROM charquests WHERE serverid = ?`, f.sid)
	for _, r := range rows {
		var quest int
		q, picks, _ := strings.Cut(r, ":")
		fmt.Sscan(q, &quest)
		f.exec(`INSERT INTO charquests (serverid, questid, step, count, done, slot, updated, picks) VALUES (?, ?, 0, 0, 1, 0, '', ?)`,
			f.sid, quest, picks)
	}
	f.qe.ReloadCharacter(f.sid)
	for _, q := range []int{qPathReward, qPathUntagged, qPathOneFor, qPathEpic} {
		if msg, err := f.qe.SetCharacterQuest(f.sid, q, QuestGive, 0); err != nil {
			f.t.Fatalf("%s %v", msg, err)
		}
	}
	f.msgs()
}

func (f *pathRewardRig) useClassPathSources() {
	f.t.Helper()
	for id, key := range map[int]string{
		qPathL20:    "1-20/freeport/magician/L20",
		qPathL30:    "30,40,49/group-6-evil/L30-magician",
		qPathL40:    "30,40,49/group-6-evil/L40-magician",
		qPathReward: "30,40,49/group-6-evil/L49-magician",
		qPathEpic:   "60/evil-caster/reward-magician",
	} {
		f.exec("UPDATE quests SET source=? WHERE questid=?", "EQOA-Data "+key+" (tools/import_quests.py)", id)
	}
	for i := 0; i < 4; i++ {
		f.exec("UPDATE queststeps SET choices=json_set(choices, ?, ?) WHERE questid=?",
			fmt.Sprintf("$.options[%d].spells", i), fmt.Sprint(800+i), qPathReward)
	}
	// A mislabeled two-spell offer cannot pass a single-ability menu.
	f.exec(`UPDATE queststeps SET choices=json_set(choices, '$.options[4].spells', '820,821',
		'$.options[4].for', 'mixed') WHERE questid=?`, qPathReward)
	f.exec(`UPDATE queststeps SET choices=json_set(choices, '$.options[6].for', 'all') WHERE questid=?`, qPathEpic)
	f.qe.ReloadQuests()
}

func TestEraPathRewardsRequireThreeMatchingPicksForSpecialization(t *testing.T) {
	f := newPathRewardRig(t)
	f.tw.p.Level = 60
	f.useClassPathSources()
	f.picked(picks3("0", "1", "0")...)
	f.wantAsked("mixed level 49", f.arik, 2, 3)
	f.wantAsked("mixed epic", f.ruddish, 4, 5, 6)
	f.picked(picks3("0", "0", "0")...)
	f.wantAsked("specialized level 49", f.arik, 0, 3)
	f.wantAsked("specialized epic", f.ruddish, 0, 1, 6)
	f.picked(picks3("0", "", "0")...)
	f.wantAsked("missing pick receives the non-specialist level 49 menu", f.arik, 2, 3)
	f.wantAsked("missing pick receives the Broken epic menu", f.ruddish, 4, 5, 6)
	if got := f.qe.offeredOptions(f.sid, qPathL30, 1); got != nil {
		t.Fatalf("level 30 must keep both normal choices: %v", got)
	}
}

// asked talks to the NPC and returns the answers of the choice it asks.
func (f *pathRewardRig) asked(npc uint32) []string {
	f.t.Helper()
	f.tw.talk(npc)
	var last string
	for _, m := range f.msgs() {
		if strings.HasPrefix(m, "ask#") {
			last = m
		}
	}
	_, rest, ok := strings.Cut(last, ":Which do you take?|")
	if !ok {
		f.t.Fatalf("no choice asked: %q", last)
	}
	return strings.Split(rest, "|")
}

func (f *pathRewardRig) wantAsked(what string, npc uint32, want ...int) {
	f.t.Helper()
	answers := pathRewardAnswers
	if npc == f.ruddish {
		answers = epicAnswers
	}
	var w []string
	for _, i := range want {
		w = append(w, answers[i])
	}
	if got := f.asked(npc); strings.Join(got, "|") != strings.Join(w, "|") {
		f.t.Errorf("%s: asked %q, want %q", what, got, w)
	}
}

// one character's picks at 20, 30 and 40: "0" the Burning Mark path's, "1" the Ice Shard path's
func picks3(at20, at30, at40 string) []string {
	return []string{fmt.Sprintf("%d:1:%s", qPathL20, at20), fmt.Sprintf("%d:1:%s", qPathL30, at30), fmt.Sprintf("%d:1:%s", qPathL40, at40)}
}

// The level 49 reward asks what the 20, 30 and 40 picks earned (jibrish, 2026-12-07; Prima's
// specialized and non-specialized 49s): every pick of one path, that path's specialized ability or
// the other path's weaker one; picks of both paths, the weaker one of each; the option for no one
// in particular always. The pick is kept as the option's own index.
func TestThe49RewardAsksWhatThePathPicksEarned(t *testing.T) {
	f := newPathRewardRig(t)

	f.picked(picks3("0", "0", "0")...)
	f.wantAsked("every pick of the Burning Mark path", f.arik, 0, 3, 4)
	f.tw.talk(f.arik)
	f.tw.pick(boxID(f.msgs()), 1) // the second asked: the other path's weaker one, the step's option 3
	f.yes(f.msgs())
	if s, d := f.progress(qPathReward); s != 0 || d != 1 {
		t.Fatalf("the reward picked: step %d done %d", s, d)
	}
	var picks string
	f.db.QueryRow(`SELECT picks FROM charquests WHERE serverid = ? AND questid = ?`, f.sid, qPathReward).Scan(&picks)
	if picks != "1:3" {
		t.Errorf("the pick kept %q, want the step's own option 3 (1:3)", picks)
	}

	f.picked(picks3("1", "1", "1")...)
	f.wantAsked("every pick of the Ice Shard path", f.arik, 1, 2, 4)

	f.picked(picks3("0", "0", "1")...)
	f.wantAsked("picks of both paths (Burning Mark at 20 and 30, Ice Shard at 40)", f.arik, 2, 3, 4)

	f.picked(fmt.Sprintf("%d:1:1", qPathL20)) // only the level 20 done: a path of one pick
	f.wantAsked("one pick, of the Ice Shard path", f.arik, 1, 2, 4)
}

// A character whose picks are not known is asked every option, as before: a path quest done
// before picks were kept, even beside kept ones, or no path quest done at all (one moved from
// another server without its rows).
func TestUnknownPicksAreAskedEveryOption(t *testing.T) {
	f := newPathRewardRig(t)
	f.picked(fmt.Sprintf("%d:", qPathL20), fmt.Sprintf("%d:1:0", qPathL30), fmt.Sprintf("%d:1:0", qPathL40))
	f.wantAsked("the level 20 pick not kept", f.arik, 0, 1, 2, 3, 4)
	f.picked()
	f.wantAsked("no path quest", f.arik, 0, 1, 2, 3, 4)
}

// The level 20, 30 and 40 picks stay free: a step whose options say only "path" asks every one of
// any character. The data as written before (no "for") is asked whole whatever the picks; and a
// step that leaves a character no option for it asks every one.
func TestThePathPicksAndOldDataAskEveryOption(t *testing.T) {
	f := newPathRewardRig(t)
	f.picked(fmt.Sprintf("%d:1:0", qPathL20))
	if msg, err := f.qe.SetCharacterQuest(f.sid, qPathL30, QuestGive, 0); err != nil {
		t.Fatalf("%s %v", msg, err)
	}
	f.msgs()
	f.tw.talk(f.trainer)
	f.want(f.msgs(), "ask#*")
	f.tw.talk(f.trainer)
	if m := f.msgs(); len(m) == 0 || !strings.HasSuffix(m[len(m)-1], ":Which do you take?|The Mark|The Shard") {
		t.Errorf("the level 30 pick of a Burning Mark character: %q, want both paths", m)
	}

	f.picked(picks3("0", "0", "0")...)
	f.wantAsked("untagged, of one path", f.tessa, 0, 1, 2, 3, 4)
	f.picked(picks3("0", "1", "1")...)
	f.wantAsked("untagged, mixed", f.tessa, 0, 1, 2, 3, 4)
	f.wantAsked("every option for one path alone, of a mixed character", f.brin, 0, 1, 2, 3, 4)
	f.picked(picks3("0", "0", "0")...)
	f.wantAsked("every option for one path alone, of that path", f.brin, 0, 1, 2, 3, 4)
}

// An option not for the character, picked from a box asked before, is not taken: the ones for it
// are asked again and the step stays to do; a rehabilitator offers no other (offeredOptions).
func TestAnOptionNotForTheCharacterIsAskedAgain(t *testing.T) {
	f := newPathRewardRig(t)
	f.picked(picks3("1", "1", "1")...)
	f.qe.mu.Lock()
	c := f.qe.charLocked(f.sid)
	qu, cq := f.qe.cat.byID[qPathReward], c.quests[qPathReward]
	f.qe.atNPCLocked(f.tw.s, f.tw.p, c, qu, cq, qu.First(), true, 0) // the Burning Mark path's specialized
	f.qe.mu.Unlock()
	const want = ":Which do you take?|Shard, specialized|Mark, weaker|Only the staff"
	if m := f.msgs(); len(m) == 0 || !strings.HasPrefix(m[len(m)-1], "ask#") || !strings.HasSuffix(m[len(m)-1], want) {
		t.Errorf("an option not for it: %q, want those for it asked again (%q)", m, want)
	}
	if s, _ := f.progress(qPathReward); s != 1 {
		t.Errorf("an option not for it did the step: step %d", s)
	}
	if got := fmt.Sprint(f.qe.offeredOptions(f.sid, qPathReward, 1)); got != "[false true true false true]" {
		t.Errorf("offered to the rehabilitator's change: %s", got)
	}
	if got := f.qe.offeredOptions(f.sid, qPathUntagged, 1); got != nil {
		t.Errorf("an untagged step offered %v, want every option (nil)", got)
	}
}

// The level 60 epic as the era had it (jibrish, 2026-12-07: "follow era"; TeamJosh's epic guide,
// SOE 2005): every pick of one path, its two epic abilities and the third; picks of both paths (the
// "Broken" path), the 49 specialized of each and the third. A character whose picks are not known is
// asked every option as before, a PS2's box showing the first six, the options written before the
// tool's.
func TestThe60EpicAsksWhatThePathPicksEarned(t *testing.T) {
	f := newPathRewardRig(t)
	f.tw.p.Level = 60
	f.picked(picks3("0", "0", "0")...)
	f.wantAsked("the epic, every pick of the Burning Mark path", f.ruddish, 0, 1, 6)
	f.picked(picks3("1", "1", "1")...)
	f.wantAsked("the epic, every pick of the Ice Shard path", f.ruddish, 2, 3, 6)
	f.picked(picks3("1", "0", "1")...)
	f.wantAsked("the epic, picks of both paths", f.ruddish, 4, 5, 6)
	f.picked()
	f.wantAsked("the epic, no path known: a box of six", f.ruddish, 0, 1, 2, 3, 4, 5)
	f.picked(picks3("0", "0", "0")...)
	f.tw.talk(f.ruddish)
	f.tw.pick(boxID(f.msgs()), 2) // the third, the step's option 6: past the six a box of the step shows
	f.yes(f.msgs())
	var picks string
	f.db.QueryRow(`SELECT picks FROM charquests WHERE serverid = ? AND questid = ?`, f.sid, qPathEpic).Scan(&picks)
	if s, d := f.progress(qPathEpic); s != 0 || d != 1 || picks != "1:6" {
		t.Errorf("the third picked: step %d done %d picks %q, want done with 1:6", s, d, picks)
	}
}
