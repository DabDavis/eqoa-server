package handlers

import (
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/eqoa/server/internal/database"
	"github.com/eqoa/server/internal/entity"
)

// marksRig is the portal rig with Heirloom Marks on, its awards written at once and every roll won
// unless rolls says otherwise.
type marksRig struct {
	*portalRig
	m     *HeirloomMarks
	db    *database.SQLiteDB
	rolls int
	roll  float64
}

func newMarksRig(t *testing.T) *marksRig {
	t.Helper()
	r := &marksRig{portalRig: newPortalRig(t)}
	store, inv := gmRows(t, r.chatWorld)
	r.db = store.DB()
	SetHeirloomMarks(true)
	t.Cleanup(func() { SetHeirloomMarks(false) })
	r.m = NewHeirloomMarks(r.db, r.gw, nil, inv, nil)
	r.m.inline = true
	r.m.now = func() time.Time { return r.now }
	r.m.roll = func() float64 { r.rolls++; return r.roll }
	r.ih.marks, r.h.marks = r.m, r.m
	r.pa.Level = 10
	return r
}

func (r *marksRig) marks() database.CharMarks {
	r.t.Helper()
	m, err := r.db.CharMarksOf(r.pa.CharServerID)
	if err != nil {
		r.t.Fatal(err)
	}
	return m
}

// kill is a kill heard of Anna's, a whole roll's time after the last, of a creature spawned at
// (x, z) in world 0.
func (r *marksRig) kill(group int, x, z float32) {
	r.now = r.now.Add(killMarksEvery)
	r.m.killHeard(entity.KillMarks{Sess: r.anna, ServerID: r.pa.CharServerID, Name: r.pa.Name, Group: group,
		NPCRow: 900, NPCName: "orc pawn", World: 0, SpawnX: x, SpawnZ: z})
}

// A quest pays its first finish alone, not a repeatable one, not one outlevelled by 6 (by 5 it
// does), not a level 60 epic and not a 60 that does not relive.
func TestQuestMarksFirstFinishInReach(t *testing.T) {
	r := newMarksRig(t)
	q := &database.Quest{ID: 101, Name: "Ten Minutes", MinLevel: 10, Steps: []database.QuestStep{
		{Kind: database.StepTalk}, {Kind: database.StepKill, Count: 4}, {Kind: database.StepTalk}}}
	r.m.QuestDone(r.anna, r.pa, q, true, r.pa.Level)
	if got := r.marks().Marks; got != 17 {
		t.Fatalf("a 10-minute quest: %d marks, want 17", got)
	}
	if !hasMsg(r.msgs(r.anna), "chat:You earn 17 Heirloom Marks.") {
		t.Error("no line")
	}
	r.m.QuestDone(r.anna, r.pa, q, false, r.pa.Level)
	rep := *q
	rep.Repeatable = true
	r.m.QuestDone(r.anna, r.pa, &rep, true, r.pa.Level)
	r.pa.Level = 16
	r.m.QuestDone(r.anna, r.pa, q, true, r.pa.Level)
	if got := r.marks().Marks; got != 17 {
		t.Fatalf("a second finish, a repeatable and one outlevelled by 6 paid: %d", got)
	}
	r.pa.Level = 15 // the control: by 5 it pays
	r.m.QuestDone(r.anna, r.pa, q, true, r.pa.Level)
	if got := r.marks().Marks; got != 34 {
		t.Fatalf("outlevelled by 5: %d, want 34", got)
	}
	if _, err := r.db.Exec(`CREATE TABLE IF NOT EXISTS quest_import_quests (key TEXT PRIMARY KEY, questid INTEGER NOT NULL, file TEXT NOT NULL DEFAULT '', digest TEXT NOT NULL DEFAULT '', enabled INTEGER NOT NULL DEFAULT 1)`); err != nil {
		t.Fatal(err)
	}
	r.db.Exec(`INSERT INTO quest_import_quests (key, questid) VALUES ('60/epic/warrior', 102)`)
	r.m.keys = nil
	epic := *q
	epic.ID, epic.MinLevel = 102, 59
	r.pa.Level = 59
	r.m.QuestDone(r.anna, r.pa, &epic, true, r.pa.Level)
	r.pa.Level = 60
	r.m.QuestDone(r.anna, r.pa, q, true, r.pa.Level)
	if got := r.marks().Marks; got != 34 {
		t.Fatalf("a level 60 epic or a 60 paid: %d", got)
	}
}

// The real-time limit: a quest taken 3 minutes ago pays at most 10.
func TestQuestMarksRealTimeLimit(t *testing.T) {
	r := newMarksRig(t)
	q := &database.Quest{ID: 103, MinLevel: 10, Steps: []database.QuestStep{{Kind: database.StepTalk}, {Kind: database.StepTalk}, {Kind: database.StepTalk}}}
	qs := database.NewQuestStore(r.db)
	if err := qs.SaveCharQuest(&database.CharQuest{ServerID: r.pa.CharServerID, QuestID: 103, Step: 1}); err != nil {
		t.Fatal(err)
	}
	qs.MarkQuestTaken(r.pa.CharServerID, 103, r.now.Add(-3*time.Minute))
	r.m.QuestDone(r.anna, r.pa, q, true, r.pa.Level)
	if got := r.marks().Marks; got != 10 {
		t.Fatalf("taken 3 minutes ago: %d, want 10 (20 uncapped)", got)
	}
}

// A level 60 epic's turn-in (its reward quest) pays a flat 90 to a 60 that does not relive, taken a
// minute ago (no real-time limit), on its first finish alone; the epic's other quests and a GM's
// turn-in pay nothing (work 3009).
func TestQuestMarksEpicTurnInPaysFlatNinety(t *testing.T) {
	r := newMarksRig(t)
	if _, err := r.db.Exec(`CREATE TABLE IF NOT EXISTS quest_import_quests (key TEXT PRIMARY KEY, questid INTEGER NOT NULL, file TEXT NOT NULL DEFAULT '', digest TEXT NOT NULL DEFAULT '', enabled INTEGER NOT NULL DEFAULT 1)`); err != nil {
		t.Fatal(err)
	}
	r.db.Exec(`INSERT INTO quest_import_quests (key, questid) VALUES ('60/good-melee/ep2-2', 201), ('60/good-melee/reward-ranger', 202)`)
	r.m.keys = nil
	steps := []database.QuestStep{{Kind: database.StepTalk}, {Kind: database.StepTalk}}
	episode := &database.Quest{ID: 201, MinLevel: 60, Steps: steps}
	reward := &database.Quest{ID: 202, MinLevel: 60, Steps: steps}
	qs := database.NewQuestStore(r.db)
	if err := qs.SaveCharQuest(&database.CharQuest{ServerID: r.pa.CharServerID, QuestID: 202, Step: 1}); err != nil {
		t.Fatal(err)
	}
	qs.MarkQuestTaken(r.pa.CharServerID, 202, r.now.Add(-time.Minute))
	r.pa.Level = 60
	r.m.QuestDone(r.anna, r.pa, episode, true, 60)
	if got := r.marks().Marks; got != 0 {
		t.Fatalf("an epic episode paid %d", got)
	}
	r.pa.GM = true
	r.m.QuestDone(r.anna, r.pa, reward, true, 60)
	if got := r.marks().Marks; got != 0 {
		t.Fatalf("a GM's turn-in paid %d", got)
	}
	r.pa.GM = false
	r.m.QuestDone(r.anna, r.pa, reward, true, 60)
	if got := r.marks().Marks; got != database.EpicRewardMarks {
		t.Fatalf("the turn-in at 60: %d marks, want %d", got, database.EpicRewardMarks)
	}
	if !hasMsg(r.msgs(r.anna), "chat:You earn 90 Heirloom Marks.") {
		t.Error("no line")
	}
	r.m.QuestDone(r.anna, r.pa, reward, false, 60)
	if got := r.marks().Marks; got != database.EpicRewardMarks {
		t.Fatalf("a second turn-in paid: %d", got)
	}
}

// A quest is judged by the level it was finished at, before its experience: a reward that took its
// finisher past minlevel + 5, or to 60, does not take its marks away. The controls: finished at 16,
// or at 60, it pays nothing.
func TestQuestMarksJudgeTheLevelBeforeTheReward(t *testing.T) {
	r := newMarksRig(t)
	q := &database.Quest{ID: 104, MinLevel: 10, Steps: []database.QuestStep{
		{Kind: database.StepTalk}, {Kind: database.StepKill, Count: 4}, {Kind: database.StepTalk}}}
	r.pa.Level = 19 // where the reward left it
	r.m.QuestDone(r.anna, r.pa, q, true, 16)
	if got := r.marks().Marks; got != 0 {
		t.Fatalf("finished at 16: %d marks, want 0", got)
	}
	r.m.QuestDone(r.anna, r.pa, q, true, 15)
	if got := r.marks().Marks; got != 17 {
		t.Fatalf("finished at 15, its reward taking it to 19: %d marks, want 17", got)
	}
	top := *q
	top.ID, top.MinLevel = 105, 55
	r.pa.Level = 60
	r.m.QuestDone(r.anna, r.pa, &top, true, 60)
	if got := r.marks().Marks; got != 17 {
		t.Fatalf("finished at 60: %d marks, want 17", got)
	}
	r.m.QuestDone(r.anna, r.pa, &top, true, 59)
	if got := r.marks().Marks; got != 34 {
		t.Fatalf("finished at 59, its reward taking it to 60: %d marks, want 34", got)
	}
}

// Through the quest engine: a quest whose own experience levels its finisher past the quest's limit
// pays its marks. The fixture's quest 10010 (minlevel 1: it pays to level 6) given to a level 6 with
// the experience of levels 6 and 7 leaves it at 8.
func TestQuestMarksAQuestsRewardDoesNotOutlevelIt(t *testing.T) {
	f := newQuestFixture(t)
	f.exec(`UPDATE queststeps SET xp = ? WHERE questid = 10010 AND step = 2`, entity.CharXPDict[6]+entity.CharXPDict[7])
	if err := f.qe.Reload(); err != nil {
		t.Fatal(err)
	}
	m := NewHeirloomMarks(f.db, f.tw.w, nil, f.inv, nil)
	m.inline = true
	later := time.Now().Add(time.Hour) // the real-time limit out of the way
	m.now = func() time.Time { return later }
	SetHeirloomMarks(true)
	SetHeirloomMarksService(m)
	t.Cleanup(func() { SetHeirloomMarks(false); SetHeirloomMarksService(nil) })
	f.tw.p.Level = 6
	malsis := f.tw.add(1, &entity.NPC{ServerID: 701, Name: "Malsis", SpawnX: 25403.5, SpawnY: 54.1, SpawnZ: 15725.5})
	kellina := f.tw.add(2, &entity.NPC{ServerID: 702, Name: "Kellina", SpawnX: 25404, SpawnY: 54.1, SpawnZ: 15726})
	f.tw.talk(malsis)
	f.tw.pick(boxID(f.msgs()), 0)
	f.tw.talk(kellina)
	f.msgs()
	f.own(f.pincer, 2)
	f.tw.talk(kellina)
	f.tw.pick(boxID(f.msgs()), 0)
	msgs := f.msgs()
	if s, d := f.progress(10010); s != 0 || d != 1 {
		t.Fatalf("not finished: step %d done %d", s, d)
	}
	if f.tw.p.Level != 8 {
		t.Fatalf("the reward left it at level %d, want 8", f.tw.p.Level)
	}
	got, err := f.db.CharMarksOf(f.sid)
	if err != nil {
		t.Fatal(err)
	}
	if got.Marks != 13 {
		t.Fatalf("finished at 6, its reward taking it to 8: %d marks, want 13", got.Marks)
	}
	f.want(msgs, "chat:You earn 13 Heirloom Marks.")
}

// Kill marks: each won roll a mark, no roll past 38 in the hour; a group of four earners x1.3 and a
// Hot zone's +35% on a creature spawned inside it, the fraction carried; #hotzone off stops the
// bonus at once; a lost roll gives nothing.
func TestKillMarksCapGroupAndHotZone(t *testing.T) {
	r := newMarksRig(t)
	for i := 0; i < database.KillMarksAnHour; i++ {
		r.kill(0, 0, 0)
	}
	if got := r.marks().Marks; got != database.KillMarksAnHour {
		t.Fatalf("%d kills: %d marks", database.KillMarksAnHour, got)
	}
	rolled := r.rolls
	r.kill(0, 0, 0)
	if r.rolls != rolled || r.marks().Marks != database.KillMarksAnHour {
		t.Fatalf("past the cap: rolled %v, %d marks", r.rolls != rolled, r.marks().Marks)
	}
	r.now = r.now.Add(time.Hour)
	r.roll = 0.6 // the control: a lost roll (a whole one is won under 0.575)
	r.kill(0, 0, 0)
	if r.marks().Marks != database.KillMarksAnHour {
		t.Fatal("a lost roll paid")
	}
	r.roll = 0
	// a Hot zone round (5000, 5000), made by a GM's #hotzone where Anna stands
	r.pa.X, r.pa.Z = 5000, 5000
	r.m.hotZoneCommand(r.anna, r.pa, "here 100 Orc Camp")
	zones, _ := r.db.HotZones()
	if len(zones) != 1 || !zones[0].Enabled || zones[0].BonusPct != 35 {
		t.Fatalf("zones %+v", zones)
	}
	before := r.marks().Marks
	for i := 0; i < 10; i++ {
		r.kill(3, 5010, 5010) // four earners: x1.3, in the zone x1.35: 1.755 a kill
	}
	if got := r.marks().Marks - before; got != 17 {
		t.Fatalf("ten kills at 1.755: %d, want 17", got)
	}
	var bonus float64
	r.db.QueryRow(`SELECT bonus FROM charmarks_log ORDER BY id DESC LIMIT 1`).Scan(&bonus)
	if bonus < 1.754 || bonus > 1.756 {
		t.Fatalf("the last kill's bonus %v", bonus)
	}
	r.m.hotZoneCommand(r.anna, r.pa, "off 1")
	r.kill(0, 5010, 5010)
	r.db.QueryRow(`SELECT bonus FROM charmarks_log ORDER BY id DESC LIMIT 1`).Scan(&bonus)
	if bonus != 1 {
		t.Fatalf("after #hotzone off: bonus %v", bonus)
	}
	var audit int
	r.db.QueryRow(`SELECT COUNT(*) FROM gm_audit WHERE tbl = 'hotzones'`).Scan(&audit)
	if audit != 2 {
		t.Errorf("%d audit lines, want 2", audit)
	}
	// a kill outside the zone: no zone bonus (the control)
	r.m.hotZoneCommand(r.anna, r.pa, "on 1")
	r.kill(0, 9000, 9000)
	r.db.QueryRow(`SELECT bonus FROM charmarks_log ORDER BY id DESC LIMIT 1`).Scan(&bonus)
	if bonus != 1 {
		t.Fatalf("a kill outside the zone: bonus %v", bonus)
	}
}

// Kill marks go by the time hunted, not the kills (jibrish, 2026-11-30): an hour of kills 1, 15 or
// 45 s apart, or ten at once every 3 min, hands out about the hour's 80 whole rolls; kills 90 s
// apart roll whole, 40 of them. Time away is kept, to 4 whole rolls; each character has its own.
func TestKillMarksGoByTimeNotKills(t *testing.T) {
	r := newMarksRig(t)
	start := r.now
	for i, c := range []struct {
		every time.Duration
		burst int
		want  float64
	}{{time.Second, 1, 80}, {15 * time.Second, 1, 80}, {45 * time.Second, 1, 80}, {90 * time.Second, 1, 40},
		{3 * time.Minute, 10, 77}} { // the first burst has only its first kill's whole roll
		sum := 0.0
		for at := time.Duration(0); at < time.Hour; at += c.every {
			for n := 0; n < c.burst; n++ {
				sum += r.m.killShare(uint32(1000+i), start.Add(at))
			}
		}
		if sum < c.want-0.1 || sum > c.want+1.1 {
			t.Errorf("%d kills every %v: %.2f whole rolls in the hour, want about %v", c.burst, c.every, sum, c.want)
		}
	}
	// an hour away: the first four kills roll whole, the fifth not at all
	r.m.killShare(2000, start)
	for i, want := range []float64{1, 1, 1, 1, 0} {
		if got := r.m.killShare(2000, start.Add(time.Hour)); got != want {
			t.Fatalf("kill %d after an hour away: %v of a roll, want %v", i+1, got, want)
		}
	}
	// another character's kill at the same moment is its own
	if got := r.m.killShare(2001, start.Add(time.Hour)); got != 1 {
		t.Fatalf("another character's first kill: %v of a roll, want 1", got)
	}
}

// A whole roll is won 46 times in 80 (57.5%), one 15 s after the last kill a third of that, one at
// the same moment never; kills past the cap use their time too, so a new hour starts with no burst.
func TestKillMarkChanceByTime(t *testing.T) {
	r := newMarksRig(t)
	kill := func(after time.Duration, roll float64) bool {
		r.now, r.roll = r.now.Add(after), roll
		before := r.marks().Marks
		r.m.killHeard(entity.KillMarks{Sess: r.anna, ServerID: r.pa.CharServerID, Name: r.pa.Name, NPCRow: 900, NPCName: "orc pawn"})
		return r.marks().Marks > before
	}
	for i, c := range []struct {
		after time.Duration
		roll  float64
		won   bool
	}{{0, 0.574, true}, {45 * time.Second, 0.576, false}, {45 * time.Second, 0.574, true},
		{15 * time.Second, 0.191, true}, {15 * time.Second, 0.192, false}, {0, 0, false}} {
		if got := kill(c.after, c.roll); got != c.won {
			t.Fatalf("kill %d, %v after the last, a roll of %v: won %v, want %v", i+1, c.after, c.roll, got, c.won)
		}
	}
	for r.marks().KillHourNow(r.now) < database.KillMarksAnHour {
		if !kill(killMarksEvery, 0) {
			t.Fatal("a whole roll of 0 lost under the cap")
		}
	}
	// five minutes of kills past the cap: none pays, and none of their time is kept
	for i := 0; i < 20; i++ {
		if kill(15*time.Second, 0) {
			t.Fatal("a kill past the cap paid")
		}
	}
	if got := r.m.killShare(r.pa.CharServerID, r.now.Add(15*time.Second)); got < 0.33 || got > 0.34 {
		t.Fatalf("the next kill, 15 s on: %.2f of a roll, want a third (no time kept past the cap)", got)
	}
}

// kill60 is a kill heard of Anna's as a level 60 not reliving (At60), a whole roll's time after the
// last, its group's earners group and with its 60s group60.
func (r *marksRig) kill60(group, group60 int, x, z float32) {
	r.now = r.now.Add(killMarksEvery)
	r.m.killHeard(entity.KillMarks{Sess: r.anna, ServerID: r.pa.CharServerID, Name: r.pa.Name, Group: group,
		At60: true, Group60: group60, NPCRow: 901, NPCName: "drake", World: 0, SpawnX: x, SpawnZ: z})
}

// A level 60 earns no kill mark anywhere until a GM opens a camp zone to 60s (#hotzone level60 <id>
// on): then its creatures roll for it as for an earner, the group's 60s counting for the group
// bonus there (for those below 60 too). The controls: the same zone before it is opened, a kill
// outside it, the zone turned off; a quest zone cannot be opened.
func TestKillMarksAtSixtyOnlyWhereAZoneIsOpenToThem(t *testing.T) {
	r := newMarksRig(t)
	r.pa.Level = 60
	r.kill60(0, 0, 5010, 5010)
	if r.rolls != 0 || r.marks().Marks != 0 {
		t.Fatalf("no zone: %d rolls, %d marks", r.rolls, r.marks().Marks)
	}
	r.pa.X, r.pa.Z = 5000, 5000
	r.m.hotZoneCommand(r.anna, r.pa, "here 100 Drake Camp")
	r.kill60(0, 0, 5010, 5010)
	if r.rolls != 0 || r.marks().Marks != 0 {
		t.Fatalf("a Hot zone not open to 60s: %d rolls, %d marks", r.rolls, r.marks().Marks)
	}
	r.drain()
	r.m.hotZoneCommand(r.anna, r.pa, "level60 1 on")
	if got := r.msgs(r.anna); !hasMsg(got, "chat:Level 60s earn here: 1 on: Drake Camp, +35%, level 60 too, world 0 (5000, *") {
		t.Fatalf("#hotzone level60 on: %q", got)
	}
	r.kill60(0, 2, 5010, 5010) // two 60s of its group near: x1.2, in the zone x1.35 (a new zone's default)
	if r.rolls != 1 || r.marks().Marks != 1 {
		t.Fatalf("an open zone: %d rolls, %d marks", r.rolls, r.marks().Marks)
	}
	var bonus float64
	r.db.QueryRow(`SELECT bonus FROM charmarks_log ORDER BY id DESC LIMIT 1`).Scan(&bonus)
	if bonus < 1.619 || bonus > 1.621 {
		t.Fatalf("a 60's kill in an open zone: bonus %v, want 1.62", bonus)
	}
	r.kill60(0, 0, 9000, 9000)
	if r.rolls != 1 {
		t.Fatal("a 60's kill outside the zone rolled")
	}
	// one below 60 in the open zone counts its 60s too
	r.pa.Level = 30
	r.kill(0, 5010, 5010)
	r.db.QueryRow(`SELECT bonus FROM charmarks_log ORDER BY id DESC LIMIT 1`).Scan(&bonus)
	if bonus < 1.349 || bonus > 1.351 {
		t.Fatalf("a level 30 alone in the open zone: bonus %v", bonus)
	}
	r.now = r.now.Add(killMarksEvery)
	r.m.killHeard(entity.KillMarks{Sess: r.anna, ServerID: r.pa.CharServerID, Name: r.pa.Name, Group: 0, Group60: 3,
		NPCRow: 900, NPCName: "orc pawn", World: 0, SpawnX: 5010, SpawnZ: 5010})
	r.db.QueryRow(`SELECT bonus FROM charmarks_log ORDER BY id DESC LIMIT 1`).Scan(&bonus)
	if bonus < 1.754 || bonus > 1.756 {
		t.Fatalf("a level 30 with three 60s in the open zone: bonus %v, want 1.755", bonus)
	}
	r.pa.Level = 60
	rolled := r.rolls
	r.m.hotZoneCommand(r.anna, r.pa, "off 1")
	r.kill60(0, 0, 5010, 5010)
	if r.rolls != rolled {
		t.Fatal("a 60's kill rolled in a zone turned off")
	}
	r.m.hotZoneCommand(r.anna, r.pa, "quests homelands/erudite Erudite quests")
	r.drain()
	r.m.hotZoneCommand(r.anna, r.pa, "level60 2 on")
	if got := r.msgs(r.anna); !hasMsg(got, "chat:"+hotZone60Camp) {
		t.Fatalf("a quest zone opened to 60s: %q", got)
	}
	zones, _ := r.db.HotZones()
	if len(zones) != 2 || !zones[0].Level60 || zones[1].Level60 {
		t.Fatalf("zones %+v", zones)
	}
}

// /marks says the marks, the hour, the ring, the rank and the zones; at 60 not reliving, the line
// that says how to earn.
func TestMarksCommand(t *testing.T) {
	r := newMarksRig(t)
	r.db.AwardMarks(r.pa.CharServerID, database.MarksAward{Source: "quest", Base: 1960, Bonus: 1}, r.now)
	r.db.SpendMarks(r.pa.CharServerID, 1548, "test", func(c *database.CharMarks) error { c.HeirloomRank = 2; return nil }, r.now)
	r.drain()
	r.m.marksCommand(r.anna, r.pa)
	got := r.msgs(r.anna)
	want := []string{"chat:Heirloom Marks: 412 (1,960 earned in all).", "chat:Kill marks this hour: 0 of 46.",
		"chat:Ring of Guises: none yet. Heirloom rank: 51.", "chat:Hot zones: none."}
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Fatalf("/marks: %q", got)
	}
	r.pa.Level = 60
	r.m.marksCommand(r.anna, r.pa)
	if !hasMsg(r.msgs(r.anna), "chat:"+marksAt60Line) {
		t.Error("a 60 is not told how to earn")
	}
}

// The Keeper's ring: rank 1 for 100, the next for 125; a guise not unlocked cannot be picked.
func TestRingOfGuisesRanks(t *testing.T) {
	r := newMarksRig(t)
	if ringPrice(1) != 100 || ringPrice(14) != 425 {
		t.Fatalf("prices %d, %d", ringPrice(1), ringPrice(14))
	}
	sum := 0
	for i := 1; i <= len(ringGuises); i++ {
		sum += ringPrice(i)
	}
	if sum != 3675 || len(ringGuises) != 14 {
		t.Fatalf("all 14: %d", sum)
	}
	r.db.AwardMarks(r.pa.CharServerID, database.MarksAward{Source: "gm", Base: 300, Bonus: 1}, r.now)
	r.m.buy(r.anna, r.pa, keeperRank) // the control: a rank is bought without an item
	if m := r.marks(); m.HeirloomRank != 1 || m.Marks != 150 {
		t.Fatalf("rank 1: %+v", m)
	}
	r.db.SpendMarks(r.pa.CharServerID, 0, "", func(c *database.CharMarks) error { c.RingRank, c.RingGuise = 2, ringGuises[0]; return nil }, r.now)
	r.m.setGuise(r.anna, r.pa, ringGuises[5]) // rank 6's: locked
	if r.marks().RingGuise != ringGuises[0] {
		t.Fatal("a locked guise was set")
	}
	r.m.setGuise(r.anna, r.pa, ringGuises[1])
	if r.marks().RingGuise != ringGuises[1] {
		t.Fatal("an unlocked guise was not set")
	}
	total := 0
	for _, p := range heirloomRankPrices {
		total += p
	}
	if total != 3650 {
		t.Errorf("the ranks: %d in all", total)
	}
}

// The ring casts its guise factionless (jibrish, 2026-12-07: "inform them they are factionless on
// the ring of guises"): the guise's spell as the enchanter has it, its body and its DEX, but no
// faction change (entity/racefaction.go), an item's cast for 30 minutes.
func TestRingOfGuisesCastsFactionless(t *testing.T) {
	r := newMarksRig(t)
	r.m.spells = database.NewSpellbookStore(r.db)
	id := ringGuises[0]
	for _, q := range []string{
		`INSERT INTO spellpattern (spellid, abilitylvl, unk2, unk3, range, casttime, power, iconColor, icon, scope, recast, eqprequire, spellname, spelldesc)
		 VALUES (?, 20, 0, 0, 16880, 5, 120, 1, 2, 0, 1, -1, 'Illusion: Human', '')`,
		`INSERT INTO spelleffect (spellid, line, fxdict, source, effects) VALUES (?, '', 0, 'test',
		 '{"v":1,"scope":"self","target_type":"Self","duration_s":600,"effects":[{"kind":"stat","stat":"dex","amount":10},{"kind":"faction"},{"kind":"illusion","sprite":"0x01020304"}]}')`,
	} {
		if _, err := r.db.Exec(q, id); err != nil {
			t.Fatal(err)
		}
	}
	r.db.SpendMarks(r.pa.CharServerID, 0, "", func(c *database.CharMarks) error { c.RingRank, c.RingGuise = 1, id; return nil }, r.now)
	spell, why := r.m.ringCast(r.pa)
	if why != "" {
		t.Fatalf("refused: %q", why)
	}
	kinds := map[entity.EffectKind]bool{}
	for _, e := range spell.Def.Effects {
		kinds[e.Kind] = true
	}
	if spell.Def.RaceFaction || kinds[entity.EffectDisguise] {
		t.Errorf("the ring's guise carries a faction: race faction %v, faction change %v", spell.Def.RaceFaction, kinds[entity.EffectDisguise])
	}
	if !kinds[entity.EffectIllusion] || !kinds[entity.EffectStat] || spell.Def.FormModel == 0 {
		t.Errorf("the guise lost its look or its DEX: %+v", spell.Def.Effects)
	}
	if !spell.ItemCast || spell.PowerCost != 0 || spell.Def.Duration != ringLasts {
		t.Errorf("item cast %v, power %d, %v", spell.ItemCast, spell.PowerCost, spell.Def.Duration)
	}
	// the control: the same record as the enchanter casts it keeps its faction
	sp, _ := r.m.spells.SpellPattern(id)
	fx, _, _ := r.m.spells.SpellEffectRow(id)
	own := castSpellRow(&database.CharSpellEntry{Pattern: *sp}, fx)
	if !slices.ContainsFunc(own.Def.Effects, func(e entity.SpellEffect) bool { return e.Kind == entity.EffectDisguise }) {
		t.Errorf("the enchanter's own cast lost its faction change: %+v", own.Def.Effects)
	}
}

// A tome: refused below 60, while reliving, at the mastery cap; read at 60.
func TestMasteryTomeRefusals(t *testing.T) {
	p := &entity.Player{Level: 59}
	if tomeRefusal(p, entity.Mastery{}) != tomeNot60 {
		t.Fatal("below 60")
	}
	p.Level = 60
	if tomeRefusal(p, entity.Mastery{}) != "" {
		t.Fatal("the control: a 60")
	}
	if tomeRefusal(p, entity.Mastery{Points: entity.MasteryCap}) != tomeCapped {
		t.Fatal("at the cap")
	}
	p.Relive, p.Level = &entity.ReliveState{Level: 60}, 20
	if tomeRefusal(p, entity.Mastery{}) != tomeReliving {
		t.Fatal("reliving")
	}
	if tomeXP != 150*327448 {
		t.Errorf("the tome's experience %d", tomeXP)
	}
}

// Relive: it starts with gear above the level picked worn (the owner, 2026-12-03, Heirloom petition 3890: it was
// refused, "Take off what asks more than level 30 first"), the row active, the player at its level
// and its save the 60's; while it lasts the character's own gear above the Relive level is its to
// wear, scaled down to it (relivegear.go: Plate of 55's 300 AC at 30 is 164, asking level 30), and
// gear at or below the level is its own; /relive end puts the 60 back, its gear whole, with the row
// kept for Resume, which the menu then offers.
func TestReliveAtTheRehabilitators(t *testing.T) {
	r := newMarksRig(t)
	r.gw.OnReliveSave(r.m.saveRelive)
	r.m.heir = NewHeirlooms(r.db)
	r.db.SetPatternView(r.m.heir.View)
	t.Cleanup(func() { r.db.SetPatternView(nil) })
	r.pa.Level = 60
	n := func(v int) *int { return &v }
	items := database.NewItemPatternStore(r.db)
	for _, rec := range []*database.ItemPatternRecord{
		{PatternID: 900100, ItemName: "Plate of 55", EquipSlot: 5, LevelReq: 55, AC: n(300), Sta: n(11), ClassUse: 1, RaceUse: 32767, Rent: 1, MaxStack: 1},
		{PatternID: 900101, ItemName: "Bow of 60", EquipSlot: 16, LevelReq: 60, AttackType: 7, WeaponDamage: 600, Unk5: 25, Dex: n(1), ClassUse: 1, RaceUse: 32767, Rent: 1, MaxStack: 1},
		{PatternID: 900102, ItemName: "Ring of 12", EquipSlot: 8, LevelReq: 12, AC: n(20), ClassUse: 1, RaceUse: 32767, Rent: 1, MaxStack: 1},
	} {
		if err := items.UpsertItemPattern(rec); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := r.db.Exec(`INSERT INTO charinventory (serverid, stackleft, remainHP, remaincharge, patternid, equiploc, location, listnumber)
		VALUES (?, 1, 100, 0, 900100, 5, 0, 0), (?, 1, 100, 0, 900101, -1, 0, 1), (?, 1, 100, 0, 900102, 8, 0, 2)`,
		r.pa.CharServerID, r.pa.CharServerID, r.pa.CharServerID); err != nil {
		t.Fatal(err)
	}
	inv := database.NewInventoryStore(r.db)
	seen := func() map[int]database.ItemPatternRecord {
		t.Helper()
		got, err := inv.GetCharacterItems(r.pa.CharServerID)
		if err != nil {
			t.Fatal(err)
		}
		out := map[int]database.ItemPatternRecord{}
		for _, it := range got {
			out[it.Pattern.PatternID] = it.Pattern
		}
		return out
	}
	if l, _ := r.m.reliveMenu(r.pa); len(l) != 1 || l[0] != reliveAnswer {
		t.Fatalf("a 60's menu: %q", l)
	}
	r.drain()
	r.m.start(r.anna, r.pa, "Rehabilitator Anja", 30, 0, 0)
	if !r.pa.Reliving() || r.pa.Level != 30 {
		t.Fatalf("not reliving at 30 with the plate worn: level %d, %q", r.pa.Level, r.msgs(r.anna))
	}
	v := seen()
	plate, bow, ring := v[900100], v[900101], v[900102]
	if plate.LevelReq != 30 || *plate.AC != 164 || *plate.Sta != 6 || bow.LevelReq != 30 || bow.WeaponDamage != 300 ||
		*bow.Dex != 1 || bow.Unk5 != 25 || ring.LevelReq != 12 || *ring.AC != 20 {
		t.Fatalf("reliving at 30: plate %d AC %d STA %d, bow %d DMG %d DEX %d range %d, ring %d AC %d", plate.LevelReq, *plate.AC,
			*plate.Sta, bow.LevelReq, bow.WeaponDamage, *bow.Dex, bow.Unk5, ring.LevelReq, *ring.AC)
	}
	if why := cannotWear(r.pa, &bow); why != "" {
		t.Fatalf("the bow at Relive 30: %q", why)
	}
	if rec, _ := items.GetItemPattern(900100); rec == nil || *rec.AC != 300 || rec.LevelReq != 55 {
		t.Fatalf("the record itself changed: %+v", rec)
	}
	r.m.end(r.anna, r.pa, "")
	r.m.start(r.anna, r.pa, "Rehabilitator Anja", 55, 0, 0)
	if v := seen(); v[900100].LevelReq != 55 || *v[900100].AC != 300 || v[900101].WeaponDamage != 550 {
		t.Fatalf("reliving at 55: plate %d AC %d, bow DMG %d", v[900100].LevelReq, *v[900100].AC, v[900101].WeaponDamage)
	}
	row, ok, _ := r.db.CharReliveOf(r.pa.CharServerID)
	if !r.pa.Reliving() || r.pa.Level != 55 || !ok || !row.Active || row.Level != 55 {
		t.Fatalf("level %d, row %+v %v", r.pa.Level, row, ok)
	}
	if lvl, _, _ := r.pa.SavedProgress(); lvl != 60 {
		t.Fatalf("its save writes %d", lvl)
	}
	if l, _ := r.m.reliveMenu(r.pa); len(l) != 1 || l[0] != reliveEndAnswer {
		t.Fatalf("a reliving menu: %q", l)
	}
	r.m.reliveCommand(r.anna, r.pa, "end")
	row, _, _ = r.db.CharReliveOf(r.pa.CharServerID)
	if r.pa.Reliving() || r.pa.Level != 60 || row.Active || row.Level != 55 {
		t.Fatalf("ended: level %d, row %+v", r.pa.Level, row)
	}
	if l, _ := r.m.reliveMenu(r.pa); len(l) != 2 || l[1] != "Resume at 55" {
		t.Fatalf("after: %q", l)
	}
	if v := seen(); v[900100].LevelReq != 55 || *v[900100].AC != 300 || v[900101].WeaponDamage != 600 {
		t.Fatalf("back at 60: plate %d AC %d, bow DMG %d", v[900100].LevelReq, *v[900100].AC, v[900101].WeaponDamage)
	}
}

// Petition 2963: the Hot zones show their creatures' levels, the lowest and highest of the attackable
// creatures spawned in a camp zone's radius, so a player can delevel to one: in the herald's lines and
// answers, /marks and #hotzone. The controls: a town person (NPC bit), a pet and a creature out of the
// radius count for nothing; a quest zone shows none; a moved zone is counted again at once.
func TestHotZonesShowTheirCreatureLevels(t *testing.T) {
	r := newMarksRig(t)
	add := func(id entity.EntityID, name string, level int, x, z float32, typ int, owner entity.EntityID) {
		r.gw.NPCs[id] = &entity.NPC{ServerID: id, Name: name, Level: level, World: 0, X: x, Z: z, SpawnX: x, SpawnZ: z,
			NPCType: typ, Owner: owner}
	}
	add(91001, "orc pawn", 12, 5010, 5010, 0, 0)
	add(91002, "orc centurion", 18, 4950, 5040, 0, 0)
	add(91003, "a townsperson", 2, 5005, 5005, 0x80, 0)
	add(91004, "a pet", 40, 5002, 5002, 0, r.pa.ServerID)
	add(91005, "far orc", 50, 5300, 5300, 0, 0)
	add(91006, "Hot Zone Herald", 30, 5001, 5000, 0x80, 0)

	r.m.hotZoneCommand(r.anna, r.pa, "here 100 Orc Camp")
	if got := r.msgs(r.anna); len(got) != 1 || !strings.HasSuffix(got[0], ", levels 12-18") {
		t.Fatalf("#hotzone here: %q", got)
	}
	r.m.hotZoneCommand(r.anna, r.pa, "quests orcs Orc Quests")
	r.drain()
	r.m.hotZoneCommand(r.anna, r.pa, "")
	got := r.msgs(r.anna)
	if len(got) != 2 || !strings.HasSuffix(got[0], ", levels 12-18") || strings.Contains(got[1], "level") {
		t.Fatalf("#hotzone: %q", got)
	}

	r.m.marksCommand(r.anna, r.pa)
	if !hasMsg(r.msgs(r.anna), "chat:Hot zones: Orc Camp (+35%, levels 12-18), Orc Quests (+35%).") {
		t.Error("/marks shows no levels")
	}

	h := r.gw.NPCs[91006]
	h.X, h.Y, h.Z = r.pa.X, r.pa.Y, r.pa.Z // in reach
	r.talk(r.anna, h)
	said := strings.Join(r.msgs(r.anna), "\n")
	// a box's '%' goes doubled on the wire (dialogueText), shown as one
	if !strings.Contains(said, "Orc Camp: creatures of levels 12-18, +35%% Heirloom Marks.") ||
		!strings.Contains(said, "|Orc Camp (L12-18)|Orc Quests") || strings.Contains(said, "||") {
		t.Fatalf("the herald: %q", said)
	}

	// moved onto the far orc alone: counted again at once
	zones, _ := r.db.HotZones()
	r.pa.X, r.pa.Z = 5300, 5300
	r.m.hotZoneCommand(r.anna, r.pa, fmt.Sprintf("move %d", zones[0].ID))
	if got := r.msgs(r.anna); len(got) != 1 || !strings.HasSuffix(got[0], ", level 50") {
		t.Fatalf("moved: %q", got)
	}
}

// The Keeper's menu only looks until a Yes (jibrish, 2026-12-08: "make it more clear that examining the
// items doesnt buy them"; "they need to feel safe clicking through, with an explicit confirmation on
// purchase"): a pick says what it gives and asks "Buy ...?"; No goes back to the menu with nothing spent,
// a pick too dear says so and lists again, and only Yes spends.
func TestKeeperPicksLookUntilYes(t *testing.T) {
	r := newMarksRig(t)
	r.db.AwardMarks(r.pa.CharServerID, database.MarksAward{Source: "gm", Base: 300, Bonus: 1}, r.now)
	menu := func(got []string, marks string) uint32 {
		t.Helper()
		box := heroesBoxOf(got)
		want := fmt.Sprintf("ask#%d:You hold %s Heirloom Marks. Pick one to see what it gives; nothing is spent until you say Yes.|", box, marks)
		for _, m := range got {
			if strings.HasPrefix(m, want) {
				return box
			}
		}
		t.Fatalf("no menu for %s marks: %q", marks, got)
		return 0
	}
	r.drain()
	r.m.keeperMenu(r.anna, r.pa, 0)
	box := menu(r.msgs(r.anna), "300") // the ring's rank 1, Heirloom Rank 1, the tome

	// the tome: what it gives, then a Buy question; No spends nothing and lists again
	r.pick(r.anna, box, 2)
	got := r.msgs(r.anna)
	buy := heroesBoxOf(got)
	if !hasMsg(got, "box:Heirloom Keeper: A Mastery Tome: read at level 60, not while reliving, it gives 49,117,200 experience, about 150 even-con level 60 kills.*") ||
		!hasMsg(got, fmt.Sprintf("ask#%d:Buy a Mastery Tome for 100 of your 300 Heirloom Marks?|Yes, buy it.|No, back to the list.", buy)) {
		t.Fatalf("the tome looked at: %q", got)
	}
	r.pick(r.anna, buy, 1)
	box = menu(r.msgs(r.anna), "300")
	if m := r.marks(); m.Marks != 300 || m.HeirloomRank != 0 {
		t.Fatalf("a No spent: %+v", m)
	}

	// a rank: what it gives, its question, and Yes buys it
	r.pick(r.anna, box, 1)
	got = r.msgs(r.anna)
	buy = heroesBoxOf(got)
	if !hasMsg(got, fmt.Sprintf("box:Heirloom Keeper: Heirloom Rank 1: your heirlooms grow with you up to level %d,*", heirloomTopLevel+1)) ||
		!hasMsg(got, fmt.Sprintf("ask#%d:%s|Yes, buy it.|No, back to the list.", buy, keeperRankQuestion(1, 0, 150, 300))) {
		t.Fatalf("the rank looked at: %q", got)
	}
	if m := r.marks(); m.Marks != 300 || m.HeirloomRank != 0 {
		t.Fatalf("a look spent: %+v", m)
	}
	r.pick(r.anna, buy, 0)
	if m := r.marks(); m.Marks != 150 || m.HeirloomRank != 1 {
		t.Fatalf("Yes: %+v", m)
	}

	// rank 2 (300) with 150: what it gives, how far short, and the menu again
	r.drain()
	r.m.keeperMenu(r.anna, r.pa, 0)
	box = menu(r.msgs(r.anna), "150")
	r.pick(r.anna, box, 1)
	got = r.msgs(r.anna)
	if !hasMsg(got, "box:Heirloom Keeper: Heirloom Rank 2:*") || !hasMsg(got, "box:Heirloom Keeper: That costs 300 Heirloom Marks, and you hold 150.") {
		t.Fatalf("a rank too dear: %q", got)
	}
	menu(got, "150")
	if m := r.marks(); m.Marks != 150 || m.HeirloomRank != 1 {
		t.Fatalf("a rank too dear spent: %+v", m)
	}

	// the menu's question, each answer and the ring's Buy question fit CLIENT's box
	if l := len([]rune(fmt.Sprintf(keeperQuestion, commas(9_999_999)))); l > keeperQuestionMost {
		t.Errorf("the menu's question is %d characters", l)
	}
	for _, s := range []string{keeperYes, keeperNo} {
		if len(s) > questAnswerChars {
			t.Errorf("%q is too long an answer", s)
		}
	}
	if q := fmt.Sprintf(keeperAskBuy, "rank 14 of the Ring of Guises, the guise of "+strings.Repeat("G", 24), "425", "9,999,999"); len([]rune(q)) > keeperQuestionMost {
		t.Errorf("the ring's question is %d characters: %q", len([]rune(q)), q)
	}
}

// Every unlocked guise can be picked: a ring of more guises than the client's box holds is
// paged with "More..." and "Back", the newest first (Heirloom petition 4479: at rank 14 only
// the newest six were offered, the oldest lost).
func TestRingOfGuisesPagesEveryGuise(t *testing.T) {
	r := newMarksRig(t)
	r.db.SpendMarks(r.pa.CharServerID, 0, "", func(c *database.CharMarks) error {
		c.RingRank, c.RingGuise = len(ringGuises), ringGuises[len(ringGuises)-1]
		return nil
	}, r.now)
	r.m.mu.Lock()
	if r.m.names == nil {
		r.m.names = map[int]string{}
	}
	for i, id := range ringGuises { // the rig reads no spells: each guise a name of its own
		r.m.names[id] = fmt.Sprintf("Illusion: Guise %d", i+1)
	}
	r.m.mu.Unlock()
	answers := func() (uint32, []string) {
		t.Helper()
		got := r.msgs(r.anna)
		box := heroesBoxOf(got)
		for _, m := range got {
			if rest, ok := strings.CutPrefix(m, fmt.Sprintf("ask#%d:%s|", box, keeperAskGuises)); ok {
				return box, strings.Split(rest, "|")
			}
		}
		t.Fatalf("no guise box: %q", got)
		return 0, nil
	}
	r.drain()
	r.m.askGuise(r.anna, r.pa, 0, 0)
	seen := map[string]bool{}
	var box uint32
	var a []string
	for pages := 0; ; pages++ {
		if pages > len(ringGuises) {
			t.Fatal("the pages never end")
		}
		box, a = answers()
		if len(a) > dialogRoom(r.anna) {
			t.Fatalf("%d answers in a box of %d: %q", len(a), dialogRoom(r.anna), a)
		}
		more := -1
		for i, l := range a {
			switch l {
			case "More...":
				more = i
			case "Back":
			default:
				seen[l] = true
			}
		}
		if more < 0 {
			break
		}
		r.pick(r.anna, box, byte(more))
	}
	if len(seen) != len(ringGuises) {
		t.Fatalf("%d of %d guises offered: %v", len(seen), len(ringGuises), seen)
	}
	// the last page holds the oldest, rank 1's guise: it is set from there
	oldest := r.m.guiseName(ringGuises[0])
	for i, l := range a {
		if l == oldest {
			r.pick(r.anna, box, byte(i))
			if g := r.marks().RingGuise; g != ringGuises[0] {
				t.Fatalf("the oldest guise picked: ring wears %d", g)
			}
			return
		}
	}
	t.Fatalf("the oldest guise %q not on the last page: %q", oldest, a)
}
