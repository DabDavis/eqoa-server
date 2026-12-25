package handlers

import (
	"strings"
	"testing"

	"github.com/eqoa/server/internal/database"
)

// yes answers the msgs' path pick warning with its yes.
func (f *questFixture) yes(m []string) []string {
	f.t.Helper()
	if line := askLine(m); !strings.HasPrefix(line, "WARNING:") {
		f.t.Fatalf("no path warning asked: %q", m)
	}
	f.tw.pick(boxID(m), 1)
	return f.msgs()
}

// A path's pick is warned of and asked again: nothing is taken until the yes, "no" (the first
// answer) asks the pick again, and the pick kept is the one said yes to.
func TestAPathPickIsAskedTwice(t *testing.T) {
	f := newPathRewardRig(t)
	f.tw.p.Level = 20
	f.useClassPathSources()
	if msg, err := f.qe.SetCharacterQuest(f.sid, qPathL20, QuestGive, 0); err != nil {
		t.Fatal(msg, err)
	}
	f.msgs()
	picks := func() string {
		var s string
		f.db.QueryRow(`SELECT picks FROM charquests WHERE serverid = ? AND questid = ?`, f.sid, qPathL20).Scan(&s)
		return s
	}
	const warning = "WARNING: you can take only one. This sets your level 20 path, and only a Rehabilitator can change it. " +
		"Are you sure?|No, let me choose again|Yes, take The Shard"

	f.tw.talk(f.trainer)
	m := f.msgs()
	f.tw.pick(boxID(m), 1) // The Shard
	m = f.msgs()
	if got := askLine(m); got != warning {
		t.Fatalf("the warning asked %q", got)
	}
	if _, done := f.progress(qPathL20); done != 0 || picks() != "" {
		t.Fatalf("taken before the yes: done %d picks %q", done, picks())
	}

	f.tw.pick(boxID(m), 0) // no: the pick again
	m = f.msgs()
	if got := askLine(m); got != "Which do you take?|The Mark|The Shard" {
		t.Fatalf("after no, asked %q", got)
	}
	if _, done := f.progress(qPathL20); done != 0 {
		t.Fatal("taken on a no")
	}

	f.tw.pick(boxID(m), 0) // The Mark, then yes: it, not the Shard said no to
	m = f.msgs()
	if got := askLine(m); !strings.HasSuffix(got, "|Yes, take The Mark") {
		t.Fatalf("the warning of the other answer: %q", got)
	}
	f.yes(m)
	if _, done := f.progress(qPathL20); done != 1 || picks() != "1:0" {
		t.Fatalf("after yes: done %d picks %q", done, picks())
	}
}

// Without a talk's two boxes: the Sky passage's automatic pick asks nothing.
func TestThePassageTakesAPathPickUnasked(t *testing.T) {
	f := newPathRewardRig(t)
	f.useClassPathSources()
	if msg, err := f.qe.SetCharacterQuest(f.sid, qPathL20, QuestGive, 0); err != nil {
		t.Fatal(msg, err)
	}
	f.msgs()
	if n := f.qe.PassSteps(f.tw.s, f.tw.p, "Trainer", 0, [][2]int{{qPathL20, 1}}); n != 1 {
		t.Fatalf("passed %d steps", n)
	}
	if _, done := f.progress(qPathL20); done != 1 {
		t.Fatalf("the passage left the pick: done %d, asked %q", done, askLine(f.msgs()))
	}
}

// A 60 epic's warning says a Rehabilitator changes it only where the swap is on.
func TestTheEpicWarningSaysWhetherItCanBeChanged(t *testing.T) {
	was := EpicAbilitySwapOn()
	t.Cleanup(func() { SetEpicAbilitySwap(was) })
	for on, want := range map[bool]string{true: "only a Rehabilitator can change it", false: "it cannot be changed"} {
		SetEpicAbilitySwap(on)
		f := newPathRewardRig(t)
		f.tw.p.Level = 60
		f.useClassPathSources()
		f.picked(picks3("0", "0", "0")...)
		f.tw.talk(f.ruddish)
		m := f.msgs()
		f.tw.pick(boxID(m), 0)
		if got := askLine(f.msgs()); !strings.HasPrefix(got, "WARNING: you can take only one. This sets your level 60 ability, and "+want+".") {
			t.Errorf("swap on %v: %q", on, got)
		}
	}
}

func TestPathSureNeeded(t *testing.T) {
	step := func(opts ...database.StepOption) *database.QuestStep {
		return &database.QuestStep{Choices: database.StepChoices{Options: opts}}
	}
	mark := database.StepOption{Answer: "The Mark", Path: "Burning Mark"}
	shard := database.StepOption{Answer: "The Shard", Path: "Ice Shard"}
	forMark := database.StepOption{Answer: "Mark epic", For: []string{"Burning Mark"}}
	forNone := database.StepOption{Answer: "The third"}
	sword, staff := database.StepOption{Answer: "A sword"}, database.StepOption{Answer: "A staff"}
	stay := database.StepOption{Answer: "Not yet", Stay: true}
	for _, c := range []struct {
		name  string
		st    *database.QuestStep
		shown []bool
		want  bool
	}{
		{"two paths", step(mark, shard), nil, true},
		{"abilities of a path, one for anyone", step(forMark, forNone), nil, true},
		{"one offered", step(forMark, forNone), []bool{false, true}, false},
		{"one path and a stay", step(mark, stay), nil, false},
		{"weapons", step(sword, staff), nil, false},
	} {
		if got := pathSureNeeded(c.st, c.shown); got != c.want {
			t.Errorf("%s: asked again %v, want %v", c.name, got, c.want)
		}
	}
}
