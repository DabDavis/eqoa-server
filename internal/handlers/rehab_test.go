package handlers

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/eqoa/server/internal/database"
	"github.com/eqoa/server/internal/entity"
	"github.com/eqoa/server/internal/protocol"
)

// rehabFixture is a talk world with a database, the quests running, the
// masteries' catalog, a level 60 warrior in the world beside Rehabilitator
// Anja, and the Rose of Rehabilitation's record.
type rehabFixture struct {
	t     *testing.T
	tw    *talkWorld
	db    *database.SQLiteDB
	store *database.SQLiteCharacterStore
	inv   *database.InventoryStore
	book  *database.SpellbookStore
	qe    *QuestEngine
	cm    *ClassMasteryHandler
	r     *Rehab
	sid   uint32
	anja  uint32 // the object id the session knows her by
	last  []string
}

func newRehabFixture(t *testing.T) *rehabFixture {
	t.Helper()
	tw := newTalkWorld(t, 23431, 19601)
	db, err := database.NewSQLite(t.TempDir() + "/rehab.db")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	store := database.NewSQLiteCharacterStore(db)
	rec := &database.CharacterRecord{CharName: "Talker", AccountID: 1, Level: 60}
	if err := store.Create(rec); err != nil {
		t.Fatal(err)
	}
	p := tw.p
	p.CharServerID, p.Class, p.Race, p.Level, p.BaseStr = rec.ServerID, 0, 0, 60, 130
	p.RecalcStats(true)
	f := &rehabFixture{t: t, tw: tw, db: db, store: store, inv: database.NewInventoryStore(db),
		book: database.NewSpellbookStore(db), sid: rec.ServerID}
	f.item(database.RoseOfRehabilitation, database.RoseOfRehabilitationName, 759960290, -1, 1)
	qe, err := NewQuestEngine(db, tw.w, tw.mgr, f.inv, f.book)
	if err != nil {
		t.Fatal(err)
	}
	qe.Start()
	t.Cleanup(qe.Stop)
	f.qe = qe
	tw.w.SetCMCatalog(testCatalog())
	f.cm = NewClassMasteryHandler(tw.mgr)
	f.cm.SetGameWorld(tw.w)
	f.cm.SetStore(store)
	f.cm.SetSpellbook(f.book)
	f.r = NewRehab(db, tw.w, f.inv, f.book, f.cm, store)
	f.r.quests = func() *QuestEngine { return qe }
	tw.h.rehab = f.r
	f.lists()
	f.anja = tw.add(1, &entity.NPC{ServerID: 2205, Name: "Rehabilitator Anja", NPCType: 0x80,
		SpawnX: 23431.5, SpawnY: 54, SpawnZ: 19601.5})
	return f
}

func (f *rehabFixture) exec(q string, args ...any) {
	f.t.Helper()
	if _, err := f.db.Exec(q, args...); err != nil {
		f.t.Fatal(err)
	}
}

// item adds an item record under its own id: worn in slot (-1 none).
func (f *rehabFixture) item(id int, name string, icon int64, slot, maxStack int) {
	f.t.Helper()
	f.exec(`INSERT INTO itempattern (patternid, itemcost, unk1, itemicon, unk2, equipslot, unk3, trade, rent, unk4,
		attacktype, weapondamage, unk5, levelreq, maxstack, maxhp, duration, classuse, raceuse, procanim, lore, unk6,
		craft, itemname, itemdesc, model, color)
		VALUES (?, 0, 0, ?, 0, ?, 0, 1, 1, 0, 0, 0, 0, 1, ?, 0, 0, 32767, 1023, 0, 0, 0, 0, ?, '', 0, 0)`,
		id, icon, slot, maxStack, name)
}

// spell adds a spell record.
func (f *rehabFixture) spell(id int, name string) {
	f.t.Helper()
	f.exec(`INSERT INTO spellpattern (spellid, abilitylvl, unk2, unk3, range, casttime, power, iconColor, icon, scope,
		recast, eqprequire, spellname, spelldesc) VALUES (?, 30, 0, 0, 16880, 2, 15, 1234, -5678, 1, 1, -1, ?, '')`, id, name)
}

// know puts spells in the book, in order.
func (f *rehabFixture) know(ids ...int) {
	f.t.Helper()
	for _, id := range ids {
		var n int
		f.db.QueryRow(`SELECT COUNT(*) FROM spells WHERE serverid = ?`, f.sid).Scan(&n)
		f.exec(`INSERT INTO spells (serverid, spellid, addedorder, onHotBar, whereonBar, unk1, showhide)
			VALUES (?, ?, ?, 0, -1, 0, -1)`, f.sid, id, n)
	}
}

// knows is whether the book holds a spell.
func (f *rehabFixture) knows(id int) bool {
	var n int
	f.db.QueryRow(`SELECT COUNT(*) FROM spells WHERE serverid = ? AND spellid = ?`, f.sid, id).Scan(&n)
	return n > 0
}

// own gives the character n of an item: worn in a slot (-1 not), in the
// bank (location 1) or not; the client's lists as its MemoryDump left them.
func (f *rehabFixture) own(pattern, n, equipLoc, location int) {
	f.t.Helper()
	f.exec(`INSERT INTO charinventory (serverid, stackleft, remainHP, remaincharge, patternid, equiploc, location, listnumber)
		VALUES (?, ?, 0, 0, ?, ?, ?, (SELECT COALESCE(MAX(listnumber), -1) + 1 FROM charinventory WHERE serverid = ? AND location = ?))`,
		f.sid, n, pattern, equipLoc, location, f.sid, location)
	f.lists()
}

// lists sets the session's copies of the client's pack and bank lists from
// the rows.
func (f *rehabFixture) lists() {
	f.t.Helper()
	rows, err := f.inv.GetCharacterItems(f.sid)
	if err != nil {
		f.t.Fatal(err)
	}
	var pack, bank []database.CharInventoryEntry
	for _, r := range rows {
		if r.Location == 1 {
			bank = append(bank, r)
		} else {
			pack = append(pack, r)
		}
	}
	f.tw.s.SetInventoryList(newInvList(pack))
	f.tw.s.SetBankList(newInvList(bank))
}

// held is how many of an item the character holds, worn or not, anywhere.
func (f *rehabFixture) held(pattern int) int {
	var n int
	f.db.QueryRow(`SELECT COALESCE(SUM(stackleft), 0) FROM charinventory WHERE serverid = ? AND patternid = ?`,
		f.sid, pattern).Scan(&n)
	return n
}

// purse sets the purse, in the world and in the row.
func (f *rehabFixture) purse(n int) {
	f.tw.p.Tunar = n
	f.exec(`UPDATE characters SET tunar = ? WHERE serverid = ?`, n, f.sid)
}

// purseNow is the purse in the world and in the row, which must agree.
func (f *rehabFixture) purseNow() int {
	f.t.Helper()
	var row int
	f.db.QueryRow(`SELECT tunar FROM characters WHERE serverid = ?`, f.sid).Scan(&row)
	if row != f.tw.p.Tunar {
		f.t.Errorf("the purse is %d in the world and %d in the row", f.tw.p.Tunar, row)
	}
	return row
}

// counts is the character's charresets row of a kind: used, paid.
func (f *rehabFixture) counts(kind string) (int, int) {
	f.t.Helper()
	all, err := f.db.CharResets(f.sid)
	if err != nil {
		f.t.Fatal(err)
	}
	return all[kind].Used, all[kind].Paid
}

// talk talks to Anja and returns what was sent.
func (f *rehabFixture) talk() []string {
	f.t.Helper()
	f.tw.talk(f.anja)
	f.last = questMsgs(f.tw.s)
	return f.last
}

// resets talks to Anja and answers her menu's reset: the question which.
func (f *rehabFixture) resets() []string {
	f.t.Helper()
	f.talk()
	return f.pick(0)
}

// pick answers the last question with option n and returns what was sent.
func (f *rehabFixture) pick(n byte) []string {
	f.t.Helper()
	id := boxID(f.last)
	if id == 0 {
		f.t.Fatalf("no question to answer in %q", f.last)
	}
	f.tw.pick(id, n)
	f.last = questMsgs(f.tw.s)
	return f.last
}

// asked is the last question in msgs: its words and answers.
func asked(msgs []string) (string, []string) {
	for i := len(msgs) - 1; i >= 0; i-- {
		if strings.HasPrefix(msgs[i], "ask#") {
			_, rest, _ := strings.Cut(msgs[i], ":")
			parts := strings.Split(rest, "|")
			return parts[0], parts[1:]
		}
	}
	return "", nil
}

// rehabSays is whether a box in msgs holds part.
func rehabSays(msgs []string, part string) bool {
	for _, m := range msgs {
		if strings.HasPrefix(m, "box:") && strings.Contains(m, part) {
			return true
		}
	}
	return false
}

// giveMastery gives the warrior Brawn 1 (the test catalog's rank 1, 10
// points), in the world and in its rows.
func (f *rehabFixture) giveMastery() {
	f.t.Helper()
	p := f.tw.p
	p.CMs = map[int]int{1: 10}
	p.Mastery = entity.Mastery{Points: 90, Spent: 10}
	if err := f.store.BuyCM(f.sid, database.OwnedCM{ID: 1, Cost: 10}, database.MasteryRow{Points: 90, Spent: 10}); err != nil {
		f.t.Fatal(err)
	}
}

// spendTraining has the warrior spend points on STR and STA, as the trainer
// does: its base stats raised and its row's tp columns.
func (f *rehabFixture) spendTraining(str, sta int) {
	f.t.Helper()
	bs := entity.LookupBaseStats(f.tw.p.Race, f.tw.p.Class)
	f.tw.p.BaseStr, f.tw.p.BaseSta = bs.Str+str, bs.Sta+sta
	f.tw.p.RecalcStats(true)
	f.exec(`UPDATE characters SET tpstrength = ?, tpstamina = ?, unusedTP = 0, totalTP = ? WHERE serverid = ?`,
		str, sta, str+sta, f.sid)
}

// The menu is the greeting and four answers: a reset (then which), a path, a
// build saved and a saved build used (rehabtemplates.go), with no price, free count or rose
// anywhere (the user, 2026-11-06: every reset free). The question is a
// rehabilitator's box (0x54), which no other NPC answers; a Close (255) and an
// old box do nothing.
func TestRehabilitatorsMenu(t *testing.T) {
	f := newRehabFixture(t)
	m := f.talk()
	if !rehabSays(m, "Rehabilitator Anja: Be welcome, Talker.") {
		t.Fatalf("the greeting: %q", m)
	}
	q, answers := asked(m)
	want := []string{"Reset my masteries or stat points", "Choose a path again", "Save my current build", "Use a saved build"}
	if q != rehabAskMenu || strings.Join(answers, "|") != strings.Join(want, "|") {
		t.Fatalf("the menu: %q %q", q, answers)
	}
	first := boxID(m)
	if !IsRehabBox(first) || first&0xFF000000 != 0x54000000 {
		t.Errorf("the box id %#x is not a rehabilitator's", first)
	}
	all := append([]string(nil), m...)
	m = f.pick(0)
	all = append(all, m...)
	q, answers = asked(m)
	want = []string{"My Combat Masteries", "My stat points", "Both"}
	if q != rehabAskResets || strings.Join(answers, "|") != strings.Join(want, "|") {
		t.Fatalf("which reset: %q %q", q, answers)
	}
	for _, l := range all {
		for _, w := range []string{"free", "tunar", "Rose", "rose", " left"} {
			if strings.Contains(l, w) {
				t.Errorf("%q says %q", l, w)
			}
		}
	}
	// a Close keeps the box; the old menu's id answers nothing now
	f.tw.pick(boxID(m), 255)
	f.tw.pick(first, 1)
	if m := questMsgs(f.tw.s); len(m) != 0 {
		t.Errorf("a close or an old box did something: %q", m)
	}
	// the control: an NPC of another name is no rehabilitator
	other := f.tw.add(2, &entity.NPC{ServerID: 2206, Name: "Rehab Anja", NPCType: 0x80, SpawnX: 23431.5, SpawnY: 54, SpawnZ: 19601.5})
	f.tw.talk(other)
	if m := questMsgs(f.tw.s); boxID(m) != 0 {
		t.Errorf("another NPC opened the menu: %q", m)
	}
}

// pricedAsBefore sets the GMs' old settings to charge from the first reset:
// no free one of any kind and every price high. The rehabilitators no longer
// read them, so a test that passes with them set shows nothing is charged.
func (f *rehabFixture) pricedAsBefore() {
	f.t.Helper()
	for setting, v := range map[string]int{"free_mastery": 0, "free_training": 0, "free_path": 0, "price_mastery": 1_000_000,
		"price_training": 1_000_000, "price_both": 2_000_000, "price_rose": 10_000_000} {
		f.exec(`UPDATE rehabsettings SET value = ? WHERE setting = ?`, v, setting)
	}
}

// saysNothingOfAPrice fails when a box in msgs speaks of a price, a free
// count or a rose.
func (f *rehabFixture) saysNothingOfAPrice(msgs []string) {
	f.t.Helper()
	for _, m := range msgs {
		for _, w := range []string{"tunar", "paid", "free", "Rose", " left"} {
			if strings.Contains(m, w) {
				f.t.Errorf("%q says %q", m, w)
			}
		}
	}
}

// A Combat Mastery reset is free every time: the masteries go, their points
// come back, the count is kept; the fourth in a row is as free as the first,
// with no tunar at all and the GMs' old prices set, and asks only "Shall I
// begin?". Nothing to reset: said, nothing counted.
func TestRehabMasteryResetAlwaysFree(t *testing.T) {
	f := newRehabFixture(t)
	f.pricedAsBefore()
	f.purse(0)
	for i := 1; i <= 4; i++ {
		f.giveMastery()
		m := f.resets()
		f.saysNothingOfAPrice(m)
		m = f.pick(0)
		if q, a := asked(m); q != rehabAskBegin || strings.Join(a, "|") != "Yes, begin.|Not now." {
			t.Fatalf("reset %d's question: %q %q (%q)", i, q, a, m)
		}
		f.saysNothingOfAPrice(m)
		m = f.pick(0)
		if len(f.tw.p.CMs) != 0 || f.tw.p.Mastery.Points != 100 {
			t.Fatalf("after reset %d: %v %+v (%q)", i, f.tw.p.CMs, f.tw.p.Mastery, m)
		}
		if owned, _ := f.store.LoadOwnedCMs(f.sid); len(owned) != 0 {
			t.Errorf("reset %d: the ranks kept: %v", i, owned)
		}
		if !rehabSays(m, "It is done. 1 mastery is unlearned, and 10 points are yours to spend again.") {
			t.Errorf("reset %d's lines: %q", i, m)
		}
		f.saysNothingOfAPrice(m)
		if u, p := f.counts(database.ResetMastery); u != i || p != 0 || f.purseNow() != 0 {
			t.Errorf("reset %d: used %d paid %d, purse %d: want %d 0 0", i, u, p, f.purseNow(), i)
		}
	}
	// nothing to reset: said, nothing counted
	f.resets()
	if m := f.pick(0); !rehabSays(m, rehabNoMastery) || boxID(m) != 0 {
		t.Errorf("no masteries: %q", m)
	}
	if u, _ := f.counts(database.ResetMastery); u != 4 {
		t.Errorf("nothing reset, yet counted: %d", u)
	}
}

// A stat point reset gives back the points spent, as #rst_both's training
// half: the base stats as born, the row's tp columns 0, the trainer told
// (0x001D); free every time, the fourth too, the GMs' old prices set.
func TestRehabStatPointsResetAlwaysFree(t *testing.T) {
	f := newRehabFixture(t)
	f.pricedAsBefore()
	f.purse(800_000)
	for i := 1; i <= 4; i++ {
		f.spendTraining(5, 3)
		f.resets()
		m := f.pick(1)
		if q, _ := asked(m); q != rehabAskBegin {
			t.Fatalf("reset %d's question: %q (%q)", i, q, m)
		}
		m = f.pick(0)
		rec, _ := f.store.GetByServerID(f.sid)
		bs := entity.LookupBaseStats(0, 0)
		if rec.TPStrength != 0 || rec.TPStamina != 0 || rec.UnusedTP != 8 || f.tw.p.BaseStr != bs.Str || f.tw.p.UnusedTP != 8 {
			t.Fatalf("after reset %d: row tp %d/%d unused %d, base STR %d (born %d), unused %d", i, rec.TPStrength, rec.TPStamina,
				rec.UnusedTP, f.tw.p.BaseStr, bs.Str, f.tw.p.UnusedTP)
		}
		if !rehabSays(m, "8 training points are yours to spend again.") {
			t.Errorf("reset %d's lines: %q", i, m)
		}
		if !hasMsg(m, fmt.Sprintf("op:%04X", uint16(protocol.OpcodeUpdateTrainingPoints))) && !hasMsg(m, "op:001D") {
			t.Errorf("reset %d: the trainer not told: %q", i, m)
		}
		f.saysNothingOfAPrice(m)
		if u, p := f.counts(database.ResetTraining); u != i || p != 0 || f.purseNow() != 800_000 {
			t.Errorf("reset %d: used %d paid %d, purse %d", i, u, p, f.purseNow())
		}
		f.tw.p.UnusedTP = 0
		f.exec(`UPDATE characters SET unusedTP = 0 WHERE serverid = ?`, f.sid)
	}
}

// A stat point reset takes with the points the masteries they held up (the
// player's report of 2026-12-02: STR trained to buy Brawn, reset, spent
// elsewhere, Brawn kept): said before it is done, then each one unlearned, its
// points back, its row gone. The control: a rank the points did not hold up
// (Brawn 1 on an untrained STR, a GM's grant) is left.
func TestRehabStatPointsResetTakesTheMasteriesTheyHeldUp(t *testing.T) {
	f := newRehabFixture(t)
	f.spendTraining(25, 3) // STR 75 + 25: Brawn 1's 100
	f.giveMastery()
	f.tw.w.RestoreCMs(f.tw.s, []database.OwnedCM{{ID: 1, Cost: 10}})
	f.resets()
	m := f.pick(1)
	if !rehabSays(m, "Some of your masteries stand on the stats those points gave") || !rehabSays(m, "spend again: Brawn 1.") {
		t.Fatalf("the reset's words: %q", m)
	}
	m = f.pick(0)
	if len(f.tw.p.CMs) != 0 || f.tw.p.Mastery.Points != 100 || f.tw.p.Mastery.Spent != 0 {
		t.Fatalf("after: %v %+v (%q)", f.tw.p.CMs, f.tw.p.Mastery, m)
	}
	if owned, _ := f.store.LoadOwnedCMs(f.sid); len(owned) != 0 {
		t.Errorf("the rank kept in its rows: %v", owned)
	}
	if row, _ := f.store.LoadMastery(f.sid); row.Points != 100 || row.Spent != 0 {
		t.Errorf("the points' row: %+v", row)
	}
	if !rehabSays(m, "28 training points are yours to spend again. 1 mastery that needed those stats is unlearned, and 10 mastery points are yours to spend again.") {
		t.Errorf("the lines: %q", m)
	}

	f.tw.p.UnusedTP = 0
	f.exec(`UPDATE characters SET unusedTP = 0 WHERE serverid = ?`, f.sid)
	f.spendTraining(0, 10) // STR untrained: Brawn 1 given, not held up by it
	f.giveMastery()
	f.tw.w.RestoreCMs(f.tw.s, []database.OwnedCM{{ID: 1, Cost: 10}})
	f.resets()
	if m := f.pick(1); rehabSays(m, "Some of your masteries") {
		t.Errorf("the control's words: %q", m)
	}
	m = f.pick(0)
	if len(f.tw.p.CMs) != 1 || !rehabSays(m, "10 training points are yours to spend again.") || rehabSays(m, "unlearned") {
		t.Errorf("the control: %v (%q)", f.tw.p.CMs, m)
	}
}

// Both together, free every time: four in a row with the GMs' old prices
// set, each counted as one of each kind, the purse untouched; with only the
// masteries to reset, both does them alone (said so).
func TestRehabBothTogether(t *testing.T) {
	f := newRehabFixture(t)
	f.pricedAsBefore()
	f.purse(4_000_000)
	for i := 1; i <= 4; i++ {
		f.giveMastery()
		f.spendTraining(4, 0)
		m := f.resets()
		if _, a := asked(m); a[2] != "Both" {
			t.Fatalf("the label: %q", a[2])
		}
		m = f.pick(2)
		if q, _ := asked(m); q != rehabAskBegin || !rehabSays(m, rehabBothIs) {
			t.Fatalf("reset %d's question: %q (%q)", i, q, m)
		}
		m = f.pick(0)
		if len(f.tw.p.CMs) != 0 || f.tw.p.UnusedTP != 4 {
			t.Fatalf("reset %d not done: %v, unused %d", i, f.tw.p.CMs, f.tw.p.UnusedTP)
		}
		f.saysNothingOfAPrice(m)
		f.tw.p.UnusedTP = 0
		f.exec(`UPDATE characters SET unusedTP = 0 WHERE serverid = ?`, f.sid)
	}
	um, pm := f.counts(database.ResetMastery)
	ut, pt := f.counts(database.ResetTraining)
	if um != 4 || pm != 0 || ut != 4 || pt != 0 || f.purseNow() != 4_000_000 {
		t.Errorf("mastery used %d paid %d, training used %d paid %d, purse %d: want 4 0 4 0 4000000", um, pm, ut, pt, f.purseNow())
	}
	// the masteries alone, through both
	f.giveMastery()
	f.resets()
	if m := f.pick(2); !rehabSays(m, "You have spent no training points, so I will draw out your masteries alone.") {
		t.Fatalf("both with no stat points spent: %q", m)
	}
	f.pick(0)
	if um, _ := f.counts(database.ResetMastery); um != 5 || len(f.tw.p.CMs) != 0 {
		t.Errorf("the masteries alone: used %d, ranks %v", um, f.tw.p.CMs)
	}
	if ut, _ := f.counts(database.ResetTraining); ut != 4 {
		t.Errorf("no stat points reset, yet counted: %d", ut)
	}
}

// The spells, items and quests of a warrior's paths: a level 20 class quest
// whose pick is a scroll, group 5's level 30, 40 and 49 rewards, the 60
// epic's reward and a quest of no path.
const (
	spRoar, spStrength, spHowl, spForce, spBattlecry, spWarcry = 9001, 9002, 9003, 9004, 9005, 9006
	spMend, spBellow, spMight, spRally                         = 9010, 9020, 9021, 9030
	itBellow, itMight                                          = 8568, 8569
	itFalchion, itPoleaxe, itSteelwind, itFoereaver            = 5943, 5554, 1026, 5631
	qL20, qL30, qL40, qL49, qEpic, qOther                      = 100100, 100801, 100802, 100803, 100900, 100500
)

// choice is a choices column: each option an answer and what it gives, as
// "spells:items".
func choice(options ...string) string {
	var parts []string
	for _, o := range options {
		answer, gives, _ := strings.Cut(o, "=")
		spells, items, _ := strings.Cut(gives, ":")
		parts = append(parts, fmt.Sprintf(`{"answer":%q,"says":"It is yours.","spells":%q,"items":%q}`, answer, spells, items))
	}
	return `{"ask":"Which do you take?","options":[` + strings.Join(parts, ",") + `]}`
}

// quest adds a quest by its import key, given by giver, a talk step at it a
// choices column (none: a step with no choice, teaching spells).
func (f *rehabFixture) quest(id int, key, giver string, steps ...string) {
	f.t.Helper()
	f.exec(`INSERT INTO quests (questid, name, enabled, giver, minlevel, maxlevel, classes, source)
		VALUES (?, ?, 1, ?, 1, 60, '0', ?)`, id, "Quest "+key, giver, "EQOA-Data "+key+" (tools/import_quests.py)")
	for i, st := range steps {
		if strings.HasPrefix(st, "{") {
			f.exec(`INSERT INTO queststeps (questid, step, kind, target, journal, choices) VALUES (?, ?, 'talk', ?, 'Talk.', ?)`,
				id, i+1, giver, st)
		} else {
			f.exec(`INSERT INTO queststeps (questid, step, kind, target, journal, spells) VALUES (?, ?, 'talk', ?, 'Talk.', ?)`,
				id, i+1, giver, st)
		}
	}
}

// done marks a quest finished with its picks ("" none kept).
func (f *rehabFixture) done(id int, picks string) {
	f.t.Helper()
	f.exec(`INSERT INTO charquests (serverid, questid, step, count, done, slot, picks) VALUES (?, ?, 0, 0, 1, 0, ?)`, f.sid, id, picks)
}

// row is whether the character has a row of the quest.
func (f *rehabFixture) row(id int) bool {
	var n int
	f.db.QueryRow(`SELECT COUNT(*) FROM charquests WHERE serverid = ? AND questid = ?`, f.sid, id).Scan(&n)
	return n > 0
}

// warriorPaths is the warrior having taken every path: Bellow at 20 (its
// scroll used), Roar at 30, Howl and the Falchion at 40 (picks kept), and at
// 49 (from before picks were kept) Battlecry and the Steelwind, banked; the
// epic's Warcry and a quest of no path's Mend besides.
func (f *rehabFixture) warriorPaths() {
	f.t.Helper()
	for id, name := range map[int]string{spRoar: "Roar", spStrength: "Pillar of Strength", spHowl: "Howl", spForce: "Pillar of Force",
		spBattlecry: "Battlecry", spWarcry: "Warcry", spMend: "Mend", spBellow: "Bellow", spMight: "Pillar of Might", spRally: "Jakai's Rallying Cry"} {
		f.spell(id, name)
	}
	f.item(itBellow, "Bellow", scrollIcon, -1, 1)
	f.item(itMight, "Pillar of Might", scrollIcon, -1, 1)
	f.item(itFalchion, "Calamitous Falchion", 5, 12, 1)
	f.item(itPoleaxe, "Calamitous Poleaxe", 5, 15, 1)
	f.item(itSteelwind, "Steelwind", 5, 14, 1)
	f.item(itFoereaver, "Foereaver", 5, 15, 1)
	f.quest(qL20, "1-20/freeport/warrior/L20", "Captain Norgam", choice(fmt.Sprintf("Bellow=:%d", itBellow), fmt.Sprintf("Pillar of Might=:%d", itMight)))
	f.quest(qL30, "30,40,49/group-5-evil/L30-warrior", "Warlord Honan", choice(fmt.Sprintf("Roar=%d:", spRoar), fmt.Sprintf("Pillar of Strength=%d:", spStrength)))
	f.quest(qL40, "30,40,49/group-5-evil/L40-warrior", "Zentar Reese",
		choice(fmt.Sprintf("Howl and the Calamitous Falchion=%d:%d", spHowl, itFalchion), fmt.Sprintf("Pillar of Force and the Calamitous Poleaxe=%d:%d", spForce, itPoleaxe)))
	f.quest(qL49, "30,40,49/group-5-evil/L49-warrior", "Warlord Honan",
		choice(fmt.Sprintf("Battlecry=%d:", spBattlecry), fmt.Sprintf("Warcry=%d:", spWarcry)),
		choice(fmt.Sprintf("The Steelwind=:%d", itSteelwind), fmt.Sprintf("The Foereaver=:%d", itFoereaver)))
	f.exec(`UPDATE queststeps SET choices=json_set(choices, '$.options[0].for', 'mixed', '$.options[1].for', 'mixed')
		WHERE questid=? AND step=1`, qL49)
	f.quest(qEpic, "60/evil-tank/reward-warrior", "Ediopolus", choice(fmt.Sprintf("Jakai's Rallying Cry=%d:", spRally), fmt.Sprintf("Warcry=%d:", spWarcry)))
	f.quest(qOther, "23-47/23/p1", "Feria Hurkert", fmt.Sprint(spMend))
	f.done(qL20, "1:0")
	f.done(qL30, "1:0")
	f.done(qL40, "1:0")
	f.done(qL49, "")
	f.done(qEpic, "1:1")
	f.done(qOther, "")
	f.know(spBellow, spRoar, spHowl, spBattlecry, spWarcry, spMend)
	f.own(itFalchion, 1, -1, 0)
	f.own(itSteelwind, 1, -1, 1)
	if msg := f.qe.ReloadQuests(); !strings.HasPrefix(msg, "at once") {
		f.t.Fatalf("reload: %s", msg)
	}
	f.qe.ReloadCharacter(f.sid)
}

// pathsAsked talks to Anja, answers Choose a path again, and returns the
// picks offered.
func (f *rehabFixture) pathsAsked() []string {
	f.t.Helper()
	f.talk()
	m := f.pick(1)
	q, a := asked(m)
	if q != rehabAskPath {
		f.t.Fatalf("the paths not asked: %q", m)
	}
	return a
}

// picks is the character's kept picks of a quest.
func (f *rehabFixture) picks(quest int) string {
	var picks string
	f.db.QueryRow(`SELECT picks FROM charquests WHERE serverid = ? AND questid = ?`, f.sid, quest).Scan(&picks)
	return picks
}

// rowsAsTheyWere is whether every quest row of warriorPaths is still there,
// finished once, at no step: nothing was done again.
func (f *rehabFixture) rowsAsTheyWere() bool {
	for _, id := range []int{qL20, qL30, qL40, qL49, qEpic, qOther} {
		var step, done int
		if err := f.db.QueryRow(`SELECT step, done FROM charquests WHERE serverid = ? AND questid = ?`, f.sid, id).Scan(&step, &done); err != nil ||
			step != 0 || done != 1 {
			return false
		}
	}
	return true
}

// fillPack fills the pack with records of an item that does not stack until
// it holds n records.
func (f *rehabFixture) fillPack(n int) int {
	f.t.Helper()
	f.item(4999, "cracked shell", 5, -1, 1)
	for {
		var have int
		f.db.QueryRow(`SELECT COUNT(*) FROM charinventory WHERE serverid = ? AND location = 0`, f.sid).Scan(&have)
		if have >= n {
			return 4999
		}
		f.own(4999, 1, -1, 0)
	}
}

// count is how many messages of an opcode are in msgs.
func countOp(msgs []string, op uint16) int {
	n := 0
	for _, m := range msgs {
		if m == fmt.Sprintf("op:%04X", op) {
			n++
		}
	}
	return n
}

// A pick chosen again on the spot: the level 30 Roar for Pillar of Strength.
// The picks are offered a step each (the 49's two, read off the book and the
// bank as picks from before were not kept; the epic's Warcry is not the 49's),
// then the step's other options; on the yes Roar leaves the book (0x00B8),
// Pillar of Strength enters it (0x00B3), the pick is kept, every quest row stays
// as it was, no experience comes, the 40 and 49 picks stay, and the change is
// counted, free. The control: "Not now." changes nothing.
func TestRehabPathChosenAgainOnTheSpot(t *testing.T) {
	f := newRehabFixture(t)
	f.warriorPaths()
	paths := f.pathsAsked()
	want := []string{"Level 20: Bellow", "Level 30: Roar", "Level 40: Howl and the Calamitous Falchion", "Level 49: Battlecry",
		"Level 49: The Steelwind"}
	if strings.Join(paths, "|") != strings.Join(want, "|") {
		t.Fatalf("the paths: %q", paths)
	}
	m := f.pick(1)
	if q, a := asked(m); q != "What will you take instead of Roar?" || strings.Join(a, "|") != "Pillar of Strength" {
		t.Fatalf("the other options: %q %q", q, a)
	}
	m = f.pick(0)
	if !rehabSays(m, "Your level 30 path will be Pillar of Strength, not Roar.") ||
		!rehabSays(m, "Roar leaves your book and Pillar of Strength enters it.") {
		t.Fatalf("the question's words: %q", m)
	}
	if q, a := asked(m); q != rehabAskChange || strings.Join(a, "|") != "Yes, change it.|Not now." {
		t.Fatalf("the question: %q %q", q, a)
	}
	f.pick(1) // not now
	if !f.knows(spRoar) || f.knows(spStrength) || f.picks(qL30) != "1:0" {
		t.Fatal("the control: Not now. changed something")
	}
	if u, _ := f.counts(database.ResetPath); u != 0 {
		t.Fatalf("Not now. counted a respec: %d", u)
	}

	f.pathsAsked()
	f.pick(1)
	f.pick(0)
	m = f.pick(0)
	if f.knows(spRoar) || !f.knows(spStrength) || f.picks(qL30) != "1:1" {
		t.Fatalf("after: Roar %v, Pillar of Strength %v, picks %q", f.knows(spRoar), f.knows(spStrength), f.picks(qL30))
	}
	if !f.rowsAsTheyWere() || !f.knows(spHowl) || !f.knows(spBattlecry) || f.held(itFalchion) != 1 || f.held(itSteelwind) != 1 {
		t.Errorf("more changed than the 30's pick: rows %v Howl %v Battlecry %v falchion %d steelwind %d", f.rowsAsTheyWere(),
			f.knows(spHowl), f.knows(spBattlecry), f.held(itFalchion), f.held(itSteelwind))
	}
	if countOp(m, uint16(protocol.OpcodeAbilityRemove)) != 1 || countOp(m, 0x00B3) != 1 || hasMsg(m, "xp") ||
		hasMsg(m, "box:"+questFinished) {
		t.Errorf("the client was told: %q", m)
	}
	if !rehabSays(m, "It is done. Your level 30 path is Pillar of Strength now.") ||
		!rehabSays(m, "Out of your book: Roar. Into it: Pillar of Strength.") {
		t.Errorf("the lines: %q", m)
	}
	f.saysNothingOfAPrice(m)
	if u, p := f.counts(database.ResetPath); u != 1 || p != 0 {
		t.Errorf("path used %d paid %d", u, p)
	}
}

// A pick's items change with it: the 40's Howl and the Calamitous Falchion for
// Pillar of Force and the Calamitous Poleaxe, the falchion taken back and the
// poleaxe given.
func TestRehabPathChangeTradesItsItems(t *testing.T) {
	f := newRehabFixture(t)
	f.warriorPaths()
	f.pathsAsked()
	m := f.pick(2)
	if _, a := asked(m); strings.Join(a, "|") != "Pillar of Force and the Calamitous Poleaxe" {
		t.Fatalf("the other options: %q", a)
	}
	m = f.pick(0)
	if !rehabSays(m, "Howl leaves your book, Pillar of Force enters it, I take back the Calamitous Falchion and I give you the Calamitous Poleaxe.") {
		t.Fatalf("the question's words: %q", m)
	}
	m = f.pick(0)
	if f.knows(spHowl) || !f.knows(spForce) || f.held(itFalchion) != 0 || f.held(itPoleaxe) != 1 || f.picks(qL40) != "1:1" {
		t.Fatalf("after: Howl %v Force %v falchion %d poleaxe %d picks %q", f.knows(spHowl), f.knows(spForce), f.held(itFalchion),
			f.held(itPoleaxe), f.picks(qL40))
	}
	if !hasMsg(m, "take:0*1") || !hasMsg(m, "item") || !f.rowsAsTheyWere() {
		t.Errorf("the client was told %q; rows as they were %v", m, f.rowsAsTheyWere())
	}
}

// A path that asks each ability with a choice of weapons (four options of two abilities, as the class quests of
// level 30, 40 and 49 ask) can be chosen again: the book holding the ability its pick gave is no reward too
// many, though two options teach it. The control is a book that holds both abilities, which keeps them.
func TestRehabPathOfAnAbilityAndAWeapon(t *testing.T) {
	four := func(f *rehabFixture) {
		f.warriorPaths()
		f.exec(`UPDATE queststeps SET choices = ? WHERE questid = ?`, choice(
			fmt.Sprintf("Pillar of Force and the Calamitous Falchion=%d:%d", spForce, itFalchion),
			fmt.Sprintf("Pillar of Force and the Calamitous Poleaxe=%d:%d", spForce, itPoleaxe),
			fmt.Sprintf("Howl and the Calamitous Falchion=%d:%d", spHowl, itFalchion),
			fmt.Sprintf("Howl and the Calamitous Poleaxe=%d:%d", spHowl, itPoleaxe)), qL40)
		f.exec(`UPDATE charquests SET picks = '1:2' WHERE questid = ?`, qL40)
		f.qe.ReloadQuests()
		f.qe.ReloadCharacter(f.sid)
	}
	for _, c := range []struct {
		name               string
		to                 byte
		picks              string
		howl, force        bool
		falchion, poleaxe  int
		says               string
		bothBefore, noneGo bool
	}{
		{"the other ability, the same weapon", 0, "1:0", false, true, 1, 0, "Howl leaves your book and Pillar of Force enters it.", false, false},
		{"the other ability, the other weapon", 1, "1:1", false, true, 0, 1,
			"Howl leaves your book, Pillar of Force enters it, I take back the Calamitous Falchion and I give you the Calamitous Poleaxe.", false, false},
		{"the same ability, the other weapon", 2, "1:3", true, false, 0, 1,
			"I take back the Calamitous Falchion and I give you the Calamitous Poleaxe.", false, false},
		{"both abilities in the book", 0, "1:0", true, true, 1, 0, rehabKnowsAll, true, true},
	} {
		t.Run(c.name, func(t *testing.T) {
			f := newRehabFixture(t)
			four(f)
			if c.bothBefore {
				f.know(spForce)
			}
			if c.falchion == 1 { // kept, so it may stay worn
				f.exec(`UPDATE charinventory SET equiploc = 12 WHERE serverid = ? AND patternid = ?`, f.sid, itFalchion)
				f.lists()
			}
			f.pathsAsked()
			m := f.pick(2)
			if _, a := asked(m); len(a) != 3 {
				t.Fatalf("the other options: %q", m)
			}
			m = f.pick(c.to)
			if !rehabSays(m, c.says) || rehabSays(m, rehabKnowsAll) != c.noneGo {
				t.Fatalf("the question's words: %q", m)
			}
			f.pick(0)
			if f.knows(spHowl) != c.howl || f.knows(spForce) != c.force || f.held(itFalchion) != c.falchion || f.held(itPoleaxe) != c.poleaxe ||
				f.picks(qL40) != c.picks || !f.rowsAsTheyWere() {
				t.Errorf("after: Howl %v Force %v falchion %d poleaxe %d picks %q", f.knows(spHowl), f.knows(spForce), f.held(itFalchion),
					f.held(itPoleaxe), f.picks(qL40))
			}
		})
	}
}

// A shared item stays in place. A missing item cannot fund an exchange.
func TestRehabPathChangeItemsSharedAndLost(t *testing.T) {
	t.Run("shared", func(t *testing.T) {
		f := newRehabFixture(t)
		f.warriorPaths()
		f.exec(`UPDATE queststeps SET choices = ? WHERE questid = ?`, choice(fmt.Sprintf("Howl and the Calamitous Falchion=%d:%d", spHowl, itFalchion),
			fmt.Sprintf("Pillar of Force and the Calamitous Falchion=%d:%d", spForce, itFalchion)), qL40)
		f.qe.ReloadQuests()
		f.pathsAsked()
		f.pick(2)
		m := f.pick(0)
		if !rehabSays(m, "Howl leaves your book and Pillar of Force enters it.") {
			t.Fatalf("the question's words: %q", m)
		}
		m = f.pick(0)
		if f.held(itFalchion) != 1 || hasMsg(m, "item") || strings.Contains(strings.Join(m, "\n"), "take:") || !f.knows(spForce) {
			t.Errorf("the falchion %d, Force %v (%q)", f.held(itFalchion), f.knows(spForce), m)
		}
	})
	t.Run("lost", func(t *testing.T) {
		f := newRehabFixture(t)
		f.warriorPaths()
		f.exec(`DELETE FROM charinventory WHERE serverid = ? AND patternid = ?`, f.sid, itFalchion)
		f.lists()
		f.pathsAsked()
		f.pick(2)
		m := f.pick(0)
		if !rehabSays(m, "Bring back Calamitous Falchion before exchanging this path's rewards.") ||
			f.held(itPoleaxe) != 0 || !f.knows(spHowl) || f.knows(spForce) || f.picks(qL40) != "1:0" {
			t.Fatalf("missing reward exchange changed the character: %q", m)
		}
	})
}

func TestRehabPathSwapRollsBackAllRewardsOnFailure(t *testing.T) {
	f := newRehabFixture(t)
	f.warriorPaths()
	f.pathsAsked()
	f.pick(2)
	f.pick(0)
	f.exec(fmt.Sprintf(`CREATE TRIGGER fail_path_swap BEFORE INSERT ON spells WHEN NEW.spellid = %d
		BEGIN SELECT RAISE(ABORT, 'test failure'); END`, spForce))
	m := f.pick(0)
	var resets int
	if err := f.db.QueryRow("SELECT count(*) FROM charresets WHERE serverid=? AND kind=?", f.sid, database.ResetPath).Scan(&resets); err != nil {
		t.Fatal(err)
	}
	if f.held(itFalchion) != 1 || f.held(itPoleaxe) != 0 || !f.knows(spHowl) || f.knows(spForce) ||
		f.picks(qL40) != "1:0" || resets != 0 ||
		countOp(m, uint16(protocol.OpcodeAbilityRemove)) != 0 || !rehabSays(m, rehabTrouble) {
		t.Fatalf("failed swap changed rewards, picks, or reset count: %q", m)
	}
}

// An epic spell from the other reward tier stays. If a merchant's scroll
// would leave two abilities at level 30, the swap is refused without
// changing the spellbook or the saved pick.
func TestRehabPathChangePreservesOtherRewardsWithoutAddingADuplicate(t *testing.T) {
	f := newRehabFixture(t)
	f.warriorPaths()
	f.exec(`UPDATE charquests SET picks = '1:1' WHERE serverid = ? AND questid = ?`, f.sid, qL49) // Warcry
	f.exec(`DELETE FROM spells WHERE serverid = ? AND spellid = ?`, f.sid, spBattlecry)
	f.qe.ReloadCharacter(f.sid)
	if paths := f.pathsAsked(); paths[3] != "Level 49: Warcry" {
		t.Fatalf("the paths: %q", paths)
	}
	f.pick(3)
	m := f.pick(0)
	if !rehabSays(m, "Battlecry enters it.") || rehabSays(m, "leaves your book") {
		t.Fatalf("the question's words: %q", m)
	}
	f.pick(0)
	if !f.knows(spWarcry) || !f.knows(spBattlecry) || f.picks(qL49) != "1:0" {
		t.Errorf("after: Warcry %v Battlecry %v picks %q", f.knows(spWarcry), f.knows(spBattlecry), f.picks(qL49))
	}

	f.item(4100, "Roar", scrollIcon, -1, 1)
	f.exec(`INSERT INTO npcitem (npcid, stackleft, remainHP, patternid, listnumber) VALUES (3100, 1, 0, 4100, 0)`)
	f.pathsAsked()
	f.pick(1)
	m = f.pick(0)
	if !rehabSays(m, rehabPathBookConflict) {
		t.Fatalf("the refusal: %q", m)
	}
	if !f.knows(spRoar) || f.knows(spStrength) || f.picks(qL30) != "1:0" {
		t.Errorf("after: Roar %v Pillar of Strength %v picks %q", f.knows(spRoar), f.knows(spStrength), f.picks(qL30))
	}
}

// A book that holds two options' spells nothing else explains had them from a
// class grant (a GM's grant_spell "all", #template): the change keeps them all
// and says so, the pick changed. The controls: TestRehabPathChosenAgainOnTheSpot's
// book, which holds only Roar, and Roar leaves; TestRehabInferredPickChanged's,
// whose 49 Warcry the epic explains, and Battlecry leaves.
func TestRehabPathChangeLeavesAGrantedBook(t *testing.T) {
	f := newRehabFixture(t)
	f.warriorPaths()
	f.know(spStrength)
	f.pathsAsked()
	f.pick(1)
	m := f.pick(0)
	if !rehabSays(m, "You know every ability this path offers already: none leaves your book.") || rehabSays(m, "leaves your book and") {
		t.Fatalf("the question's words: %q", m)
	}
	m = f.pick(0)
	if !f.knows(spRoar) || !f.knows(spStrength) || f.picks(qL30) != "1:1" || countOp(m, uint16(protocol.OpcodeAbilityRemove)) != 0 {
		t.Errorf("after: Roar %v Pillar of Strength %v picks %q (%q)", f.knows(spRoar), f.knows(spStrength), f.picks(qL30), m)
	}
}

// A book full to its last display index (251) still takes a path change of
// one spell for one: the new one goes where the old one leaves a gap
// (Heirloom petition 4156; it had been refused as full). The control is
// TestRehabPathChosenAgainOnTheSpot's book; a book with no gap at all is
// TestDisplayRunFillsTheGaps'.
func TestRehabPathChangeNeedsRoomInTheBook(t *testing.T) {
	f := newRehabFixture(t)
	f.warriorPaths()
	for id := 20000; id < 20246; id++ {
		f.spell(id, fmt.Sprintf("Filler %d", id))
		f.know(id)
	}
	f.pathsAsked()
	f.pick(1)
	var roarAt int
	f.db.QueryRow(`SELECT addedorder FROM spells WHERE serverid = ? AND spellid = ?`, f.sid, spRoar).Scan(&roarAt)
	m := f.pick(0)
	if rehabSays(m, "Your spell book has no room for Pillar of Strength.") || !rehabSays(m, "Roar leaves your book and Pillar of Strength enters it.") {
		t.Fatalf("a book full to its end, one for one: %q", m)
	}
	f.pick(0)
	if f.knows(spRoar) || !f.knows(spStrength) {
		t.Fatal("the change was not made")
	}
	var at int
	f.db.QueryRow(`SELECT addedorder FROM spells WHERE serverid = ? AND spellid = ?`, f.sid, spStrength).Scan(&at)
	if at != roarAt {
		t.Errorf("Pillar of Strength at %d, want Roar's %d", at, roarAt)
	}
}

// A level 20 pick is a scroll: Bellow (scribed) for Pillar of Might, Bellow
// out of the book and Pillar of Might's scroll given to scribe.
func TestRehabLevel20PickChangesItsScroll(t *testing.T) {
	f := newRehabFixture(t)
	f.warriorPaths()
	f.pathsAsked()
	f.pick(0)
	m := f.pick(0)
	if !rehabSays(m, "Bellow leaves your book and I give you the Pillar of Might.") {
		t.Fatalf("the question's words: %q", m)
	}
	f.pick(0)
	if f.knows(spBellow) || f.held(itMight) != 1 || f.picks(qL20) != "1:1" || !f.rowsAsTheyWere() {
		t.Errorf("after: Bellow %v, the Pillar of Might scroll %d, picks %q, rows %v", f.knows(spBellow), f.held(itMight),
			f.picks(qL20), f.rowsAsTheyWere())
	}
}

// A pick from before picks were kept is read off the book: the 49's
// Battlecry (Warcry is the epic's), changed for Warcry, which the book holds
// already through the epic: Battlecry leaves, nothing is taught twice, and the
// pick is kept from then on.
func TestRehabInferredPickChanged(t *testing.T) {
	f := newRehabFixture(t)
	f.warriorPaths()
	f.pathsAsked()
	m := f.pick(3)
	if q, a := asked(m); q != "What will you take instead of Battlecry?" || strings.Join(a, "|") != "Warcry" {
		t.Fatalf("the other options: %q %q", q, a)
	}
	m = f.pick(0)
	if !rehabSays(m, "Battlecry leaves your book.") || rehabSays(m, "enters it") {
		t.Fatalf("the question's words: %q", m)
	}
	m = f.pick(0)
	if f.knows(spBattlecry) || !f.knows(spWarcry) || f.picks(qL49) != "1:1" || f.picks(qEpic) != "1:1" ||
		countOp(m, 0x00B3) != 0 {
		t.Errorf("after: Battlecry %v Warcry %v picks %q/%q (%q)", f.knows(spBattlecry), f.knows(spWarcry), f.picks(qL49), f.picks(qEpic), m)
	}
}

// A path's item worn is taken off first, and a pack with no room for the new
// item refuses: both before anything moves, nothing counted. The controls:
// taken off, and with the falchion in the pack (its record freed for the
// poleaxe), the change goes through, free, past the two free path respecs
// there were (the rose held is not taken).
func TestRehabPathChangeRefusedBeforeAnythingMoves(t *testing.T) {
	f := newRehabFixture(t)
	f.warriorPaths()
	f.exec(`INSERT INTO charresets (serverid, kind, used) VALUES (?, 'path', 2)`, f.sid)
	f.own(database.RoseOfRehabilitation, 1, -1, 1)
	unchanged := func(what string) {
		t.Helper()
		if !f.knows(spHowl) || f.knows(spForce) || f.held(itFalchion) != 1 || f.held(itPoleaxe) != 0 ||
			f.picks(qL40) != "1:0" {
			t.Fatalf("%s, yet changed: Howl %v Force %v falchion %d poleaxe %d roses %d picks %q", what, f.knows(spHowl),
				f.knows(spForce), f.held(itFalchion), f.held(itPoleaxe), f.held(database.RoseOfRehabilitation), f.picks(qL40))
		}
		if u, p := f.counts(database.ResetPath); u != 2 || p != 0 {
			t.Fatalf("%s, yet counted: used %d paid %d", what, u, p)
		}
	}

	f.exec(`UPDATE charinventory SET equiploc = 14 WHERE serverid = ? AND patternid = ?`, f.sid, itFalchion)
	f.lists()
	f.pathsAsked()
	f.pick(2)
	m := f.pick(0)
	if !rehabSays(m, "Take off the Calamitous Falchion first: what a path gave goes back with it.") || boxID(m) != 0 {
		t.Fatalf("worn: %q", m)
	}
	unchanged("worn")

	// banked, the falchion frees no record in a full pack
	f.exec(`UPDATE charinventory SET equiploc = -1, location = 1 WHERE serverid = ? AND patternid = ?`, f.sid, itFalchion)
	filler := f.fillPack(40)
	f.pathsAsked()
	f.pick(2)
	m = f.pick(0)
	if !rehabSays(m, "Your pack is too full for the Calamitous Poleaxe. Make room and come back to me.") || boxID(m) != 0 {
		t.Fatalf("a full pack: %q", m)
	}
	unchanged("a full pack")

	// in the pack, taking it back frees the record the poleaxe needs
	f.exec(`DELETE FROM charinventory WHERE itemid = (SELECT MIN(itemid) FROM charinventory WHERE serverid = ? AND patternid = ?)`, f.sid, filler)
	f.exec(`UPDATE charinventory SET location = 0 WHERE serverid = ? AND patternid = ?`, f.sid, itFalchion)
	f.lists()
	f.pathsAsked()
	f.pick(2)
	m = f.pick(0)
	if q, _ := asked(m); q != rehabAskChange {
		t.Fatalf("the control's question: %q", m)
	}
	f.pick(0)
	if f.knows(spHowl) || f.held(itFalchion) != 0 || f.held(itPoleaxe) != 1 || f.held(database.RoseOfRehabilitation) != 1 {
		t.Errorf("the control: Howl %v falchion %d poleaxe %d roses %d", f.knows(spHowl), f.held(itFalchion), f.held(itPoleaxe),
			f.held(database.RoseOfRehabilitation))
	}
	if u, p := f.counts(database.ResetPath); u != 3 || p != 0 {
		t.Errorf("path used %d paid %d: want 3 0", u, p)
	}
}

// A path is free every time: past the two free respecs there were, with no
// tunar, no rose and the GMs' old prices set, the same level 30 pick changed
// back and forth four times on the spot, each counted, nothing paid, no rose
// asked for or offered; a rose the character holds stays where it is, and a
// mastery reset leaves it too.
func TestRehabPathsAlwaysFree(t *testing.T) {
	f := newRehabFixture(t)
	f.warriorPaths()
	f.pricedAsBefore()
	f.exec(`INSERT INTO charresets (serverid, kind, used) VALUES (?, 'path', 2)`, f.sid)
	f.own(database.RoseOfRehabilitation, 1, -1, 0)
	f.purse(0)
	want := []string{"Pillar of Strength", "Roar"}
	for i := 1; i <= 4; i++ {
		m := f.talk()
		f.saysNothingOfAPrice(m)
		if _, a := asked(m); a[1] != "Choose a path again" {
			t.Fatalf("change %d: the menu %q", i, a)
		}
		m = f.pick(1)
		if q, _ := asked(m); q != rehabAskPath {
			t.Fatalf("change %d: the paths not asked: %q", i, m)
		}
		f.pick(1) // the level 30 pick
		m = f.pick(0)
		if q, _ := asked(m); q != rehabAskChange {
			t.Fatalf("change %d's question: %q", i, m)
		}
		f.saysNothingOfAPrice(m)
		m = f.pick(0)
		now := want[(i+1)%2]
		if !rehabSays(m, "It is done. Your level 30 path is "+now+" now.") {
			t.Fatalf("change %d: %q", i, m)
		}
		f.saysNothingOfAPrice(m)
		if u, p := f.counts(database.ResetPath); u != 2+i || p != 0 || f.purseNow() != 0 || f.held(database.RoseOfRehabilitation) != 1 {
			t.Fatalf("change %d: used %d paid %d, purse %d, roses %d", i, u, p, f.purseNow(), f.held(database.RoseOfRehabilitation))
		}
	}
	if !f.knows(spRoar) || f.knows(spStrength) || f.picks(qL30) != "1:0" {
		t.Errorf("after four changes: Roar %v, Pillar of Strength %v, picks %q", f.knows(spRoar), f.knows(spStrength), f.picks(qL30))
	}
	// a mastery reset leaves the rose too
	f.giveMastery()
	f.resets()
	f.pick(0)
	f.pick(0)
	if len(f.tw.p.CMs) != 0 || f.held(database.RoseOfRehabilitation) != 1 || f.purseNow() != 0 {
		t.Errorf("a mastery reset: ranks %v, roses %d, purse %d", f.tw.p.CMs, f.held(database.RoseOfRehabilitation), f.purseNow())
	}
}

// A pick made through the quests is kept with the quest's row, and the
// rehabilitator changes exactly it: Pillar of Strength, picked at Warlord
// Honan, is the path offered and the spell that goes for Roar.
func TestRehabPathPickedThroughTheQuests(t *testing.T) {
	f := newRehabFixture(t)
	f.spell(spRoar, "Roar")
	f.spell(spStrength, "Pillar of Strength")
	f.quest(qL30, "30,40,49/group-5-evil/L30-warrior", "Warlord Honan", choice(fmt.Sprintf("Roar=%d:", spRoar), fmt.Sprintf("Pillar of Strength=%d:", spStrength)))
	f.qe.ReloadQuests()
	honan := f.tw.add(3, &entity.NPC{ServerID: 3001, Name: "Warlord Honan", NPCType: 0x80, SpawnX: 23431.5, SpawnY: 54, SpawnZ: 19601.5})
	f.tw.talk(honan) // given at once: no answer to take it
	questMsgs(f.tw.s)
	f.tw.talk(honan)
	m := questMsgs(f.tw.s)
	if q, a := asked(m); q != "Which do you take?" || len(a) != 2 {
		t.Fatalf("the pick: %q", m)
	}
	f.tw.pick(boxID(m), 1)
	questMsgs(f.tw.s)
	if f.picks(qL30) != "1:1" || !f.knows(spStrength) {
		t.Fatalf("the pick kept: %q, Pillar of Strength known %v", f.picks(qL30), f.knows(spStrength))
	}
	if paths := f.pathsAsked(); strings.Join(paths, "|") != "Level 30: Pillar of Strength" {
		t.Fatalf("the paths: %q", paths)
	}
	f.pick(0)
	f.pick(0)
	f.pick(0)
	if f.knows(spStrength) || !f.knows(spRoar) || f.picks(qL30) != "1:0" || !f.row(qL30) {
		t.Fatalf("after: Pillar of Strength %v, Roar %v, picks %q, row %v", f.knows(spStrength), f.knows(spRoar), f.picks(qL30), f.row(qL30))
	}
}

// Rehabilitator Frejo talks rather than fights: with the NPC bit (0x80, what
// tools/seed_rehabilitation.py gives him) his talk opens the menu and the
// World will not have him attacked; the control: without it he is a
// creature to fight.
func TestRehabFrejoTalksNotFights(t *testing.T) {
	f := newRehabFixture(t)
	frejo := &entity.NPC{ServerID: 101943, Name: "Rehabilitator Frejo", NPCType: 0x80, Level: 31,
		SpawnX: 23431.5, SpawnY: 54, SpawnZ: 19601.5, HP: 500, MaxHP: 500}
	id := f.tw.add(2, frejo)
	f.tw.talk(id)
	if m := questMsgs(f.tw.s); !IsRehabBox(boxID(m)) || !rehabSays(m, "Rehabilitator Frejo: Be welcome") {
		t.Fatalf("Frejo's talk: %q", m)
	}
	if f.tw.w.EngageAttack(f.tw.s, id, entity.Swing{Reach: 50}, time.Now()) {
		t.Error("Frejo with the NPC bit can be attacked")
	}
	frejo.NPCType = 0
	if !f.tw.w.EngageAttack(f.tw.s, id, entity.Swing{Reach: 50}, time.Now()) {
		t.Error("the control: Frejo without the NPC bit cannot be attacked")
	}
}

// A merchant will not buy a Rose of Rehabilitation (its worth is a path, and
// an epic's would be ten million tunar): refused with a line, the rose kept;
// the control: another item sells.
func TestMerchantsDoNotBuyTheRose(t *testing.T) {
	f := newRehabFixture(t)
	f.item(4242, "Shiny Pebble", 5, -1, 1)
	f.exec(`UPDATE itempattern SET itemcost = 10 WHERE patternid = 4242`)
	f.own(database.RoseOfRehabilitation, 1, -1, 0)
	f.own(4242, 1, -1, 0)
	merchant := &entity.NPC{ServerID: 3100, Name: "Merchant Yulia", NPCID: 3100, NPCType: 0x81, SpawnX: 23431.5, SpawnY: 54, SpawnZ: 19601.5}
	mid := f.tw.add(4, merchant)
	win := NewNPCWindowHandler(f.tw.mgr, f.inv)
	win.SetGameWorld(f.tw.w)
	f.tw.p.Tunar = 0
	if win.sell(f.tw.s, mid, 0, 1) {
		t.Fatal("a merchant bought the rose")
	}
	if got := texts(heard(t, f.tw.s)); !hasLine(got, roseNotSold) {
		t.Errorf("the refusal not said: %q", got)
	}
	f.tw.s.Queue().GetPending()
	if f.held(database.RoseOfRehabilitation) != 1 || f.tw.p.Tunar != 0 {
		t.Fatalf("refused, yet the rose %d, the purse %d", f.held(database.RoseOfRehabilitation), f.tw.p.Tunar)
	}
	if !win.sell(f.tw.s, mid, 1, 1) || f.tw.p.Tunar != 10 {
		t.Errorf("the control: the pebble did not sell (purse %d)", f.tw.p.Tunar)
	}
}
