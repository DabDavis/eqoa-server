package database

import (
	"database/sql"
	"fmt"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

// A database made before the faction requirements, the rewards by class and
// the unlocks (its quest tables without factionreq and byclass, no
// questunlocks) opens: the columns are added, its quests read as they were,
// and the new ones are read once written. The control: the same rows without
// the new columns written read with none.
func TestAnOldQuestDatabaseGainsTheNewColumns(t *testing.T) {
	path := filepath.Join(t.TempDir(), "old.db")
	raw, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	for _, q := range []string{
		`CREATE TABLE quests (questid INTEGER PRIMARY KEY, name TEXT NOT NULL DEFAULT '', enabled INTEGER NOT NULL DEFAULT 0,
			giver TEXT NOT NULL DEFAULT '', minlevel INTEGER NOT NULL DEFAULT 1, maxlevel INTEGER NOT NULL DEFAULT 60,
			classes TEXT NOT NULL DEFAULT '', races TEXT NOT NULL DEFAULT '', requires TEXT NOT NULL DEFAULT '',
			repeatable INTEGER NOT NULL DEFAULT 0, offer TEXT NOT NULL DEFAULT '', accept TEXT NOT NULL DEFAULT '',
			decline TEXT NOT NULL DEFAULT '', declined TEXT NOT NULL DEFAULT '', started TEXT NOT NULL DEFAULT '',
			source TEXT NOT NULL DEFAULT '', notes TEXT NOT NULL DEFAULT '', events TEXT NOT NULL DEFAULT '')`,
		`CREATE TABLE queststeps (questid INTEGER NOT NULL, step INTEGER NOT NULL, kind TEXT NOT NULL DEFAULT 'talk',
			target TEXT NOT NULL DEFAULT '', npcid INTEGER NOT NULL DEFAULT 0, items TEXT NOT NULL DEFAULT '',
			tunar INTEGER NOT NULL DEFAULT 0, count INTEGER NOT NULL DEFAULT 1, world INTEGER NOT NULL DEFAULT 0,
			x REAL NOT NULL DEFAULT 0, y REAL NOT NULL DEFAULT 0, z REAL NOT NULL DEFAULT 0, radius REAL NOT NULL DEFAULT 15,
			journal TEXT NOT NULL DEFAULT '', answer TEXT NOT NULL DEFAULT '', says TEXT NOT NULL DEFAULT '',
			waiting TEXT NOT NULL DEFAULT '', notyet TEXT NOT NULL DEFAULT '', reminder TEXT NOT NULL DEFAULT '',
			xp INTEGER NOT NULL DEFAULT 0, rewardtunar INTEGER NOT NULL DEFAULT 0, rewarditems TEXT NOT NULL DEFAULT '',
			factions TEXT NOT NULL DEFAULT '', spells TEXT NOT NULL DEFAULT '', chance REAL NOT NULL DEFAULT 0,
			events TEXT NOT NULL DEFAULT '', PRIMARY KEY (questid, step))`,
		`INSERT INTO quests (questid, name, enabled, giver, repeatable) VALUES (5, 'Old one', 1, 'Malsis', 1)`,
		`INSERT INTO queststeps (questid, step, kind, target, xp, rewarditems) VALUES (5, 1, 'talk', 'Malsis', 100, '7*2')`,
	} {
		if _, err := raw.Exec(q); err != nil {
			t.Fatal(err)
		}
	}
	raw.Close()

	db, err := NewSQLite(path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	for _, c := range [][2]string{{"quests", "factionreq"}, {"queststeps", "byclass"}, {"questunlocks", "dest"}} {
		if has, err := hasColumn(db.DB, c[0], c[1]); err != nil || !has {
			t.Errorf("%s.%s missing after the open (%v)", c[0], c[1], err)
		}
	}
	store := NewQuestStore(db)
	qs, err := store.LoadQuests()
	if err != nil {
		t.Fatal(err)
	}
	if len(qs) != 1 || !qs[0].Repeatable || len(qs[0].FactionReqs) != 0 || len(qs[0].Unlocks) != 0 ||
		len(qs[0].Steps) != 1 || qs[0].Steps[0].ByClass != nil {
		t.Fatalf("the old quest as read: %+v", qs)
	}

	for _, q := range []string{
		`UPDATE quests SET factionreq = 'Freeport Militia:100, Lockjaw:-500..0' WHERE questid = 5`,
		`UPDATE queststeps SET byclass = '{"10": {"xp": 50, "items": "9*3", "spells": "12, 13"}, "0": {"tunar": 20}}' WHERE questid = 5`,
		`INSERT INTO questunlocks VALUES (5, 'Waysender Abodai', 'Neriak')`,
		`INSERT INTO questunlocks VALUES (99, 'Waysender Abodai', 'Neriak')`, // a quest that is not here
	} {
		if _, err := db.Exec(q); err != nil {
			t.Fatal(err)
		}
	}
	qs, err = store.LoadQuests()
	if err != nil {
		t.Fatal(err)
	}
	q := qs[0]
	want := []FactionReq{{Faction: "Freeport Militia", Min: 100}, {Faction: "Lockjaw", Min: -500, Max: 0, HasMax: true}}
	if !reflect.DeepEqual(q.FactionReqs, want) {
		t.Errorf("faction requirements %+v, want %+v", q.FactionReqs, want)
	}
	if len(q.Unlocks) != 1 || q.Unlocks[0] != (QuestUnlock{Quest: 5, NPC: "Waysender Abodai", Dest: "Neriak"}) {
		t.Errorf("unlocks %+v", q.Unlocks)
	}
	mag := q.Steps[0].RewardFor(10)
	if mag.XP != 150 || !reflect.DeepEqual(mag.Items, []ItemCount{{7, 2}, {9, 3}}) || !reflect.DeepEqual(mag.Spells, []int{12, 13}) {
		t.Errorf("a magician's rewards %+v", mag)
	}
	if war := q.Steps[0].RewardFor(0); war.XP != 100 || war.Tunar != 20 || len(war.Spells) != 0 {
		t.Errorf("a warrior's rewards %+v", war)
	}
	if mnk := q.Steps[0].RewardFor(4); mnk.XP != 100 || mnk.Tunar != 0 || !reflect.DeepEqual(mnk.Items, []ItemCount{{7, 2}}) {
		t.Errorf("the control, a monk (no class rewards): %+v", mnk)
	}
}

// A faction requirement reads as written and back; a range is both ends,
// inclusive; what cannot be read is a problem and asks nothing.
func TestFactionRequirements(t *testing.T) {
	rs := ParseFactionReqs(" Freeport Militia : +100 , Lockjaw:-500..-100,  ")
	if got := FormatFactionReqs(rs); got != "Freeport Militia:100, Lockjaw:-500..-100" {
		t.Errorf("written back: %q", got)
	}
	r := rs[1]
	for standing, met := range map[int]bool{-501: false, -500: true, -100: true, -99: false} {
		if r.Met(standing) != met {
			t.Errorf("Lockjaw at %d met %v", standing, !met)
		}
	}
	if !rs[0].Met(2000) || rs[0].Met(99) {
		t.Error("no highest: any standing from 100 up")
	}
	bad := "Freeport Militia, Lockjaw:abc, Coldain:10..5, Good:5"
	if got := ParseFactionReqs(bad); len(got) != 1 || got[0].Faction != "Good" {
		t.Errorf("only the readable one is kept: %+v", got)
	}
	if ps := FactionReqProblems(bad); len(ps) != 3 {
		t.Errorf("three problems, got %q", ps)
	}
	if ps := FactionReqProblems("A:1, B:-5..5"); len(ps) != 0 {
		t.Errorf("the control has problems: %q", ps)
	}
}

// Rewards by class read and write as the byclass column keeps them; a key
// that is no class, items or spells written another way, and broken JSON
// are problems.
func TestRewardsByClass(t *testing.T) {
	m, err := ParseClassRewards(`{"13": {"xp": 10, "tunar": 5, "items": "100*2, 101", "spells": "7"}, "15": {"xp": 1}, "x": {}}`)
	if err != nil {
		t.Fatal(err)
	}
	if len(m) != 1 || !reflect.DeepEqual(m[13], ClassReward{XP: 10, Tunar: 5, Items: []ItemCount{{100, 2}, {101, 1}}, Spells: []int{7}}) {
		t.Fatalf("read: %+v", m)
	}
	if got := FormatClassRewards(m); got != `{"13":{"xp":10,"tunar":5,"items":"100*2, 101","spells":"7"}}` {
		t.Errorf("written: %s", got)
	}
	ps := ClassRewardProblems(`{"13": {"items": "a sword"}, "15": {}, "2": {"xp": -1, "spells": "7, fire"}}`)
	if len(ps) != 4 || !strings.Contains(strings.Join(ps, "\n"), `class "15": no such class`) {
		t.Errorf("problems: %q", ps)
	}
	if ps := ClassRewardProblems(`[1, 2]`); len(ps) != 1 {
		t.Errorf("a list is no object: %q", ps)
	}
	if ps := ClassRewardProblems(`{"0": {"xp": 5, "items": "3", "spells": ""}}`); len(ps) != 0 {
		t.Errorf("the control has problems: %q", ps)
	}
	if m, err := ParseClassRewards(""); m != nil || err != nil {
		t.Errorf("empty: %v %v", m, err)
	}
}

// A step's choice reads as written: its question and options, an option's
// rewards in the step's own forms, one that stays; past six options and an
// answerless one are left out and named, as is a choice on a step done
// nowhere near an NPC.
func TestStepChoices(t *testing.T) {
	c, err := ParseStepChoices(`{"ask": " Which? ", "options": [{"answer": "Blade", "says": "Yours.", "items": "5*2", "spells": "7", "xp": 9},
		{"answer": "No", "stay": true}, {"answer": ""}]}`)
	if err != nil {
		t.Fatal(err)
	}
	want := StepChoices{Ask: "Which?", Options: []StepOption{
		{Answer: "Blade", Says: "Yours.", Reward: ClassReward{XP: 9, Items: []ItemCount{{5, 2}}, Spells: []int{7}}},
		{Answer: "No", Stay: true, Reward: ClassReward{Items: nil, Spells: nil}}}}
	if !reflect.DeepEqual(c, want) {
		t.Errorf("read %+v\nwant %+v", c, want)
	}
	seven := `{"options": [` + strings.Repeat(`{"answer": "a"}, `, 6) + `{"answer": "b"}]}`
	if c, _ := ParseStepChoices(seven); len(c.Options) != MaxStepOptions {
		t.Errorf("%d options kept of seven", len(c.Options))
	}
	ps := strings.Join(ChoiceProblems(`{"options": [{"answer": "", "items": "a sword"}, {"answer": "`+strings.Repeat("x", 64)+`", "xp": -1}]}`, StepKill), "\n")
	for _, want := range []string{"a kill step asks no choice", "option 1 has no answer", `items "a sword"`,
		"option 2's answer is longer than 63", "option 2: experience, tunar, cost and skip"} {
		if !strings.Contains(ps, want) {
			t.Errorf("problems lack %q:\n%s", want, ps)
		}
	}
	if ps := ChoiceProblems(seven, StepTalk); len(ps) != 1 || !strings.Contains(ps[0], "7 options") {
		t.Errorf("seven options: %q", ps)
	}
	if ps := ChoiceProblems(`{"options": [{"answer": "Pay", "cost": 500, "skip": 1}, {"answer": "Stay", "stay": true, "cost": 1}]}`, StepTalk); len(ps) != 1 || !strings.Contains(ps[0], "option 2: an option that stays") {
		t.Errorf("a bribe's problems: %q", ps)
	}
	if c, _ := ParseStepChoices(`{"options": [{"answer": "Pay", "cost": 500, "skip": 1}]}`); c.Options[0].Cost != 500 || c.Options[0].Skip != 1 {
		t.Errorf("a bribe read as %+v", c.Options[0])
	}
	if ps := ChoiceProblems(`{"options": [{"answer": "Gold"}]}`, StepGive); len(ps) != 0 {
		t.Errorf("the control has problems: %q", ps)
	}
	if ps := ChoiceProblems(`[]`, StepTalk); len(ps) != 1 {
		t.Errorf("a list is no choice: %q", ps)
	}
}

// An option's "path" reads as the path a pick of it is of, its "for" as who is
// asked it, comma separated, each trimmed (jibrish, 2026-12-07: the level 49
// and 60 rewards ask what the path picks earned); OfferedTo matches a name in
// any case, MixedPaths a character of mixed picks, and an option saying no
// "for" is offered to every one. The control: an option written before the
// fields says neither.
func TestAChoiceOptionsPathAndFor(t *testing.T) {
	c, err := ParseStepChoices(`{"options": [{"answer": "Bastion", "path": " Gleaming Bastion "},
		{"answer": "Weaker", "for": "Gleaming Bastion, ,Mixed"}, {"answer": "Old", "spells": "7"}]}`)
	if err != nil {
		t.Fatal(err)
	}
	if c.Options[0].Path != "Gleaming Bastion" || c.Options[0].For != nil || c.Options[2].Path != "" || c.Options[2].For != nil ||
		!reflect.DeepEqual(c.Options[1].For, []string{"Gleaming Bastion", "Mixed"}) {
		t.Errorf("read %+v", c.Options)
	}
	bastion, secure, mixed := PathStanding{Path: "gleaming bastion"}, PathStanding{Path: "Secure"}, PathStanding{Mixed: true}
	for _, x := range []struct {
		opt  int
		s    PathStanding
		want bool
	}{{0, secure, true}, {1, bastion, true}, {1, mixed, true}, {1, secure, false}, {1, PathStanding{Path: "Mixed"}, false},
		{2, mixed, true}, {2, secure, true}} {
		if got := c.Options[x.opt].OfferedTo(x.s); got != x.want {
			t.Errorf("option %d to %+v: %v, want %v", x.opt+1, x.s, got, x.want)
		}
	}
	if ps := ChoiceProblems(`{"options": [{"answer": "Bastion", "path": "Gleaming Bastion", "for": "Secure, mixed"}]}`, StepTalk); len(ps) != 0 {
		t.Errorf("a path option has problems: %q", ps)
	}
	// a choice whose options say "for" keeps twelve (the era's 49 and 60 abilities of every path), others six
	many := func(n int, extra string) string {
		return `{"options": [` + strings.TrimSuffix(strings.Repeat(`{"answer": "a"`+extra+`}, `, n), ", ") + `]}`
	}
	if c, _ := ParseStepChoices(many(13, `, "for": "Secure"`)); len(c.Options) != MaxForStepOptions {
		t.Errorf("%d options kept of thirteen saying \"for\"", len(c.Options))
	}
	if c, _ := ParseStepChoices(many(8, "")); len(c.Options) != MaxStepOptions {
		t.Errorf("%d options kept of eight saying nothing", len(c.Options))
	}
	if ps := ChoiceProblems(many(12, `, "for": "mixed"`), StepTalk); len(ps) != 0 {
		t.Errorf("twelve options saying \"for\": %q", ps)
	}
	if ps := ChoiceProblems(many(13, `, "for": "mixed"`), StepTalk); len(ps) != 1 || !strings.Contains(ps[0], "keeps 12") {
		t.Errorf("thirteen options saying \"for\": %q", ps)
	}
}

// A kill or loot step's other creatures (queststeptargets) are read with it,
// in the order written: Targets is its target and then each of them once
// (a spelling of a name already said, any case or spaces, left out), and
// TargetWords says them as one. A database made before the table gains it
// (the old database above opens with it: hasColumn). A talk step's rows are its
// other NPCs (either may take the step). The controls: a reach step's rows are
// kept and named by neither, and a row for no step is left out.
func TestAStepsOtherCreatures(t *testing.T) {
	db, err := NewSQLite(filepath.Join(t.TempDir(), "targets.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if has, err := hasColumn(db.DB, "queststeptargets", "target"); err != nil || !has {
		t.Fatalf("queststeptargets.target missing (%v)", err)
	}
	for _, q := range []string{
		`INSERT INTO quests (questid, name, enabled, giver) VALUES (7, 'New Gear', 1, 'Sythonis')`,
		`INSERT INTO queststeps (questid, step, kind, target) VALUES (7, 1, 'talk', 'Merchant Rokar'), (7, 2, 'loot', 'raven'),
			(7, 3, 'kill', ' Crow '), (7, 4, 'reach', '')`,
		`INSERT INTO queststeptargets (questid, step, target) VALUES (7, 2, 'Magpie '), (7, 2, 'RAVEN'), (7, 2, 'crow'),
			(7, 1, 'Merchant Kertal'), (7, 4, 'Someone'), (7, 9, 'nobody')`,
	} {
		if _, err := db.Exec(q); err != nil {
			t.Fatal(err)
		}
	}
	qs, err := NewQuestStore(db).LoadQuests()
	if err != nil || len(qs) != 1 {
		t.Fatalf("read %d quests: %v", len(qs), err)
	}
	q := qs[0]
	if got := q.Step(2).Targets(); !reflect.DeepEqual(got, []string{"raven", "Magpie", "crow"}) {
		t.Errorf("the loot step's creatures %q", got)
	}
	if got := q.Step(2).TargetWords(); got != "raven, Magpie or crow" {
		t.Errorf("said as %q", got)
	}
	if got := q.Step(3).Targets(); !reflect.DeepEqual(got, []string{"Crow"}) || q.Step(3).TargetWords() != "Crow" {
		t.Errorf("a step of one creature: %q, %q", got, q.Step(3).TargetWords())
	}
	talk := q.Step(1)
	if !reflect.DeepEqual(talk.Also, []string{"Merchant Kertal"}) {
		t.Errorf("the talk step's row was not kept: %q", talk.Also)
	}
	if got := talk.Targets(); !reflect.DeepEqual(got, []string{"Merchant Rokar", "Merchant Kertal"}) {
		t.Errorf("a talk step names %q, want its NPC and its other", got)
	}
	reach := q.Step(4)
	if !reflect.DeepEqual(reach.Also, []string{"Someone"}) || len(reach.Targets()) != 0 {
		t.Errorf("a reach step's row: kept %q, named %q", reach.Also, reach.Targets())
	}
	if !Hunts(StepKill) || !Hunts(StepLoot) || Hunts(StepTalk) || Hunts(StepReach) {
		t.Errorf("Hunts: kill and loot only")
	}
}

// The requires column: numbers apart are each a quest to finish, numbers
// joined by | one group any of them meets ("100880, 101064|101065|101066"),
// written back as read; an old column with any other separator reads as it
// always did (each number its own). UnmetRequire names the first group none
// of whose quests is finished.
func TestRequireGroups(t *testing.T) {
	for _, c := range []struct {
		in, out string
		want    [][]int
	}{
		{"", "", nil},
		{"100868, 100869, 100870", "100868, 100869, 100870", [][]int{{100868}, {100869}, {100870}}},
		{"100868 100869;100870", "100868, 100869, 100870", [][]int{{100868}, {100869}, {100870}}},
		{"101064|101065|101066", "101064|101065|101066", [][]int{{101064, 101065, 101066}}},
		{"100880, 101064 | 101065", "100880, 101064|101065", [][]int{{100880}, {101064, 101065}}},
		{"7|, 8", "7, 8", [][]int{{7}, {8}}},
	} {
		got := ParseRequires(c.in)
		if fmt.Sprint(got) != fmt.Sprint(c.want) {
			t.Errorf("ParseRequires(%q) = %v, want %v", c.in, got, c.want)
		}
		if out := FormatRequires(got); out != c.out {
			t.Errorf("FormatRequires(%v) = %q, want %q", got, out, c.out)
		}
	}
	done := map[int]bool{101065: true, 100880: true}
	finished := func(id int) bool { return done[id] }
	if g, unmet := UnmetRequire(ParseRequires("100880, 101064|101065|101066"), finished); unmet {
		t.Errorf("101065 finished meets its group: %v unmet", g)
	}
	// the controls: a group with none finished, and the same quests apart
	if g, unmet := UnmetRequire(ParseRequires("100880, 101064|101066"), finished); !unmet || fmt.Sprint(g) != "[101064 101066]" {
		t.Errorf("101064|101066 with neither finished: %v %v", g, unmet)
	}
	if g, unmet := UnmetRequire(ParseRequires("101064, 101065, 101066"), finished); !unmet || fmt.Sprint(g) != "[101064]" {
		t.Errorf("101064, 101065, 101066 apart: %v %v, want 101064 unmet", g, unmet)
	}
}

// A spawn's con (QuestEvent.Con): the player's level, plus or minus, 1 to 65;
// "" none; anything else unread, and a step's events naming one refused.
func TestSpawnLevel(t *testing.T) {
	for _, c := range []struct {
		con   string
		level int
		want  int
		ok    bool
	}{{"", 40, 0, true}, {"player", 40, 40, true}, {"player+3", 60, 63, true}, {"Player - 2", 30, 28, true},
		{"player+3", 64, 65, true}, {"player-5", 3, 1, true}, {"player3", 30, 0, false}, {"red", 30, 0, false}, {"player+20", 30, 0, false}} {
		if got, ok := SpawnLevel(c.con, c.level); got != c.want || ok != c.ok {
			t.Errorf("SpawnLevel(%q, %d) = %d, %v; want %d, %v", c.con, c.level, got, ok, c.want, c.ok)
		}
	}
}
