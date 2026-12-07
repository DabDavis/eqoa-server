package handlers

import (
	"fmt"
	"strings"
	"testing"

	"github.com/eqoa/server/internal/entity"
)

// A magician's path quests as tools/path_reward_tags_20261207.py names them, a path by its line's
// first spell (archivistPathLines[10]): a level 20 pick of a path at a trainer not here (10040:
// Burning Mark, Ice Shard, a path no reward names, Secure, and an option of two paths); a second
// path quest, the same (10044); a level 30
// reward at Arik of each path's ability with either weapon and an option naming no path (10041);
// the same reward at Tessa as written before, naming none (10042); and at Brin every option named
// (10043). The data is made up.
const (
	qPathL20       = 10040
	qPathReward    = 10041
	qPathUntagged  = 10042
	qPathAllNamed  = 10043
	qPathL20Again  = 10044
	spBurningMarkQ = 700100
)

var pathRewardAnswers = []string{"Burning Mark and the sword", "Burning Mark and the staff", "Ice Shard and the sword",
	"Ice Shard and the staff", "Only the sword"}

type pathRewardRig struct {
	*questFixture
	arik, tessa, brin uint32
}

func newPathRewardRig(t *testing.T) *pathRewardRig {
	t.Helper()
	f := &pathRewardRig{questFixture: newQuestFixture(t)}
	f.tw.p.Level = 30
	f.arik = f.tw.add(3, &entity.NPC{ServerID: 703, Name: "Arik", SpawnX: 25404, SpawnY: 54.1, SpawnZ: 15726})
	f.tessa = f.tw.add(4, &entity.NPC{ServerID: 704, Name: "Tessa", SpawnX: 25404, SpawnY: 54.1, SpawnZ: 15724})
	f.brin = f.tw.add(5, &entity.NPC{ServerID: 705, Name: "Brin", SpawnX: 25402, SpawnY: 54.1, SpawnZ: 15726})
	choice := func(paths ...string) string {
		var opts []string
		for i, a := range pathRewardAnswers {
			o := fmt.Sprintf(`{"answer":%q,"says":"It is yours."`, a)
			if i < len(paths) && paths[i] != "" {
				o += fmt.Sprintf(`,"path":%q`, paths[i])
			}
			opts = append(opts, o+"}")
		}
		return `{"ask":"Which do you take?","options":[` + strings.Join(opts, ",") + `]}`
	}
	f.exec(`INSERT INTO quests (questid, name, enabled, giver, minlevel, maxlevel) VALUES
		(?, 'Specialization', 1, 'Trainer', 20, 60), (?, 'Specialization again', 1, 'Trainer', 25, 60),
		(?, 'The Reward, Level 30', 1, 'Arik', 30, 60), (?, 'The Old Reward, Level 30', 1, 'Tessa', 30, 60),
		(?, 'The Named Reward, Level 30', 1, 'Brin', 30, 60)`,
		qPathL20, qPathL20Again, qPathReward, qPathUntagged, qPathAllNamed)
	pick20 := `{"ask":"Choose your path.","options":[{"answer":"Burning Mark","path":"Burning Mark"},` +
		`{"answer":"Ice Shard","path":" ice shard "},{"answer":"Secure","path":"Secure"},{"answer":"Both","path":"Burning Mark, Ice Shard"}]}`
	f.exec(`INSERT INTO queststeps (questid, step, kind, target, journal, choices) VALUES
		(?, 1, 'talk', 'Trainer', 'Choose your path.', ?), (?, 1, 'talk', 'Trainer', 'Choose your path.', ?),
		(?, 1, 'talk', 'Arik', 'Choose your reward.', ?), (?, 1, 'talk', 'Tessa', 'Choose your reward.', ?),
		(?, 1, 'talk', 'Brin', 'Choose your reward.', ?)`,
		qPathL20, pick20, qPathL20Again, pick20,
		qPathReward, choice("Burning Mark", "Burning Mark", "Ice Shard", "Ice Shard", ""), qPathUntagged, choice(),
		qPathAllNamed, choice("Burning Mark", "Burning Mark", "Ice Shard", "Ice Shard", "Ice Shard"))
	f.qe.ReloadQuests()
	return f
}

// picked sets the character's finished path quests, each "quest:picks@updated", and gives it the
// reward quests to do.
func (f *pathRewardRig) picked(rows ...string) {
	f.t.Helper()
	f.exec(`DELETE FROM charquests WHERE serverid = ?`, f.sid)
	for _, r := range rows {
		var quest int
		var picks, updated string
		head, at, _ := strings.Cut(r, "@")
		q, p, _ := strings.Cut(head, ":")
		fmt.Sscan(q, &quest)
		picks, updated = strings.ReplaceAll(p, ";", ", "), at
		f.exec(`INSERT INTO charquests (serverid, questid, step, count, done, slot, updated, picks) VALUES (?, ?, 0, 0, 1, 0, ?, ?)`,
			f.sid, quest, updated, picks)
	}
	f.qe.ReloadCharacter(f.sid)
	for _, q := range []int{qPathReward, qPathUntagged, qPathAllNamed} {
		if msg, err := f.qe.SetCharacterQuest(f.sid, q, QuestGive, 0); err != nil {
			f.t.Fatalf("%s %v", msg, err)
		}
	}
	f.msgs()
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
	var w []string
	for _, i := range want {
		w = append(w, pathRewardAnswers[i])
	}
	if got := f.asked(npc); strings.Join(got, "|") != strings.Join(w, "|") {
		f.t.Errorf("%s: asked %q, want %q", what, got, w)
	}
}

// A reward step whose options name paths asks the character its own path's (the level 20 pick's,
// named in any case) and the option naming none; the pick is kept as the option's own index. A
// path no option names is asked the one naming none, and every option where none is left to it.
// The controls: a character of no known path (its pick not kept, or no path quest) is asked every
// option, as before; a pick of an option naming two paths says no path.
func TestAPathRewardOffersTheCharactersOwnPath(t *testing.T) {
	f := newPathRewardRig(t)

	f.picked(fmt.Sprintf("%d:1:1@2026-12-01T00:00:00Z", qPathL20))
	f.wantAsked("the Ice Shard path", f.arik, 2, 3, 4)
	f.tw.talk(f.arik)
	f.tw.pick(boxID(f.msgs()), 1) // the second asked: Ice Shard and the staff, the step's option 3
	if s, d := f.progress(qPathReward); s != 0 || d != 1 {
		t.Fatalf("the reward picked: step %d done %d", s, d)
	}
	var picks string
	f.db.QueryRow(`SELECT picks FROM charquests WHERE serverid = ? AND questid = ?`, f.sid, qPathReward).Scan(&picks)
	if picks != "1:3" {
		t.Errorf("the pick kept %q, want the step's own option 3 (1:3)", picks)
	}

	f.picked(fmt.Sprintf("%d:1:0@2026-12-01T00:00:00Z", qPathL20))
	f.wantAsked("the Burning Mark path", f.arik, 0, 1, 4)

	f.picked(fmt.Sprintf("%d:@2026-12-01T00:00:00Z", qPathL20)) // done before picks were kept
	f.wantAsked("no path known", f.arik, 0, 1, 2, 3, 4)

	f.picked() // no path quest at all (a character moved from another server without its rows)
	f.wantAsked("no path quest", f.arik, 0, 1, 2, 3, 4)

	f.picked(fmt.Sprintf("%d:1:2@2026-12-01T00:00:00Z", qPathL20)) // Secure: no option of it here
	f.wantAsked("a path the step names no option of", f.arik, 4)
	f.wantAsked("a path no option is left to", f.brin, 0, 1, 2, 3, 4)

	f.picked(fmt.Sprintf("%d:1:1@2026-12-01T00:00:00Z", qPathL20))
	f.wantAsked("the Ice Shard path, every option named", f.brin, 2, 3, 4)

	f.picked(fmt.Sprintf("%d:1:3@2026-12-01T00:00:00Z", qPathL20)) // an option of two paths
	f.wantAsked("a pick of two paths", f.arik, 0, 1, 2, 3, 4)
}

// The data as written before, no option naming a path, is asked whole whatever the path.
func TestAnUntaggedRewardIsAskedWhole(t *testing.T) {
	f := newPathRewardRig(t)
	f.picked(fmt.Sprintf("%d:1:1@2026-12-01T00:00:00Z", qPathL20))
	f.wantAsked("untagged, of the Ice Shard path", f.tessa, 0, 1, 2, 3, 4)
	f.picked()
	f.wantAsked("untagged, no path", f.tessa, 0, 1, 2, 3, 4)
}

// The path is the last pick: the row saved last (a rehabilitator's change saves it), whatever the
// quest's level.
func TestThePathIsTheLastPick(t *testing.T) {
	f := newPathRewardRig(t)
	f.picked(fmt.Sprintf("%d:1:1@2026-12-01T00:00:00Z", qPathL20), fmt.Sprintf("%d:1:0@2026-12-05T00:00:00Z", qPathL20Again))
	f.wantAsked("Burning Mark picked last", f.arik, 0, 1, 4)
	f.picked(fmt.Sprintf("%d:1:1@2026-12-06T00:00:00Z", qPathL20), fmt.Sprintf("%d:1:0@2026-12-05T00:00:00Z", qPathL20Again))
	f.wantAsked("Ice Shard picked last", f.arik, 2, 3, 4)
}

// A pick of another path's option from a box asked before is not taken: the own path's are asked
// again and the step stays to do.
func TestAnotherPathsPickIsAskedAgain(t *testing.T) {
	f := newPathRewardRig(t)
	f.picked(fmt.Sprintf("%d:1:1@2026-12-01T00:00:00Z", qPathL20))
	f.qe.mu.Lock()
	c := f.qe.charLocked(f.sid)
	qu, cq := f.qe.cat.byID[qPathReward], c.quests[qPathReward]
	f.qe.atNPCLocked(f.tw.s, f.tw.p, c, qu, cq, qu.First(), true, 0) // Burning Mark and the sword
	f.qe.mu.Unlock()
	const want = ":Which do you take?|Ice Shard and the sword|Ice Shard and the staff|Only the sword"
	if m := f.msgs(); len(m) == 0 || !strings.HasPrefix(m[len(m)-1], "ask#") || !strings.HasSuffix(m[len(m)-1], want) {
		t.Errorf("another path's pick: %q, want the own path's asked again (%q)", m, want)
	}
	if s, _ := f.progress(qPathReward); s != 1 {
		t.Errorf("another path's pick did the step: step %d", s)
	}
}

// A path the Spell Archivist wrote into the book (a line's spell no quest gave) is the path asked,
// over the quests' last pick: no other path's option could be picked past it (questpathpick.go).
func TestTheArchivistsPathIsAsked(t *testing.T) {
	f := newPathRewardRig(t)
	f.exec(`INSERT INTO spellpattern (spellid, abilitylvl, unk2, unk3, range, casttime, power, iconColor, icon, scope, recast,
		eqprequire, spellname, spelldesc) VALUES (?, 20, 0, 0, 16880, 2, 15, 1234, -5678, 1, 1, -1, 'Burning Mark', '')`, spBurningMarkQ)
	f.exec(`INSERT INTO spells (serverid, spellid, addedorder, onHotBar, whereonBar, unk1, showhide) VALUES (?, ?, 0, 0, -1, 0, -1)`,
		f.sid, spBurningMarkQ)
	f.picked(fmt.Sprintf("%d:1:1@2026-12-01T00:00:00Z", qPathL20))
	f.wantAsked("the archivist's Burning Mark over the Ice Shard pick", f.arik, 0, 1, 4)
}
