package handlers

import (
	"encoding/binary"
	"sort"
	"strings"
	"testing"

	"github.com/eqoa/server/internal/entity"
	"github.com/eqoa/server/internal/protocol"
)

// filterFixture is a quest fixture with a chain and a quest of each filter:
// for the magician (class 10) the fixture's player is,
//
//   - Malsis's chain: 30001 "Bracer" (level 1, armour) -> 30002 "Spark"
//     (level 3, a spell) -> 30003 "Bolt" (level 8, a spell);
//   - Kellina's 30004 "Errand" (level 1, nothing of a filter: the control),
//     30005 "Flare" (level 12, a spell, requiring none) and 30006 "Blaze"
//     (level 16, the same: past the window);
//   - Hajyd's 30007 "Pelts" (level 2, a hunt and gather);
//   - the guardian's 30008 "Gate key" (level 4) -> 30009 "The gate" (level
//     20: it opens the trip to the test isle);
//   - Kellina's 30010 "Path" (level 30, a path quest by its source,
//     requiring Bolt).
func filterFixture(t *testing.T) *questFixture {
	t.Helper()
	f := newQuestFixture(t)
	f.tw.p.HP = 100
	f.tw.add(1, &entity.NPC{ServerID: 701, Name: "Malsis", SpawnX: 25403.5, SpawnZ: 15725.5})
	f.tw.add(2, &entity.NPC{ServerID: 702, Name: "Kellina", SpawnX: 25410, SpawnZ: 15726})
	f.tw.add(3, &entity.NPC{ServerID: 703, Name: "Hajyd", SpawnX: 25420, SpawnZ: 15726})
	f.tw.add(4, &entity.NPC{ServerID: 704, Name: "Gate Guardian", SpawnX: 25430, SpawnZ: 15726})
	bracer := f.pattern("Militia Bracer", 1)
	f.exec(`UPDATE itempattern SET equipslot = 7 WHERE patternid = ?`, bracer)
	f.exec(`INSERT INTO quests (questid, name, enabled, giver, minlevel, maxlevel, classes, requires, source) VALUES
		(30001, 'Bracer', 1, 'Malsis', 1, 60, '10', '', ''),
		(30002, 'Spark', 1, 'Malsis', 3, 60, '10', '30001', ''),
		(30003, 'Bolt', 1, 'Malsis', 8, 60, '10', '30002', ''),
		(30004, 'Errand', 1, 'Kellina', 1, 60, '', '', ''),
		(30005, 'Flare', 1, 'Kellina', 12, 60, '10', '', ''),
		(30006, 'Blaze', 1, 'Kellina', 16, 60, '10', '', ''),
		(30007, 'Pelts', 1, 'Hajyd', 2, 60, '', '', 'EQOA-Data HuntAndGather/hajyd/pelts'),
		(30008, 'Gate key', 1, 'Gate Guardian', 4, 60, '', '', ''),
		(30009, 'The gate', 1, 'Gate Guardian', 20, 60, '', '30008', ''),
		(30010, 'Path', 1, 'Kellina', 30, 60, '10', '30003', 'EQOA-Data 30,40,49/group-1-good/L30-magician')`)
	f.exec(`INSERT INTO queststeps (questid, step, kind, target, journal, spells, rewarditems) VALUES
		(30001, 1, 'talk', 'Kellina', 'a', '', ?), (30002, 1, 'talk', 'Kellina', 'b', '236', ''),
		(30003, 1, 'talk', 'Kellina', 'c', '237', ''), (30004, 1, 'talk', 'Malsis', 'd', '', ''),
		(30005, 1, 'talk', 'Malsis', 'e', '238', ''), (30006, 1, 'talk', 'Malsis', 'f', '239', ''),
		(30007, 1, 'talk', 'Malsis', 'g', '', ''), (30008, 1, 'talk', 'Malsis', 'h', '', ''),
		(30009, 1, 'talk', 'Malsis', 'i', '', ''), (30010, 1, 'talk', 'Malsis', 'j', '', '')`, itoa(bracer))
	f.exec(`INSERT INTO questunlocks (questid, npc, dest) VALUES (30009, 'Gate Guardian', 'the test isle')`)
	if err := f.qe.Reload(); err != nil {
		t.Fatal(err)
	}
	f.msgs()
	return f
}

// filtered is the quests to take a filter marks, sorted: "Name" for now,
// "Name@N" for later at level N; and each one's detail by name.
func (f *questFixture) filtered(filter uint8) ([]string, map[string]string) {
	f.t.Helper()
	f.qe.SetMarkersFiltered(f.tw.s, f.tw.p, true, filter)
	marks, _ := sentMarks(f.t, f.tw.s)
	f.qe.SetMarkers(f.tw.s, f.tw.p, false)
	var out []string
	detail := map[string]string{}
	for _, m := range marks {
		if m.kind != markTake {
			out = append(out, "?"+m.quests[0].name)
			continue
		}
		for _, q := range m.quests {
			if q.later {
				out = append(out, q.name+"@"+itoa(q.min))
			} else {
				out = append(out, q.name)
			}
			detail[q.name] = q.detail
		}
	}
	sort.Strings(out)
	return out, detail
}

// finishAll is finish (quests_notyet_test.go) for each.
func (f *questFixture) finishAll(ids ...int) {
	f.t.Helper()
	for _, id := range ids {
		f.finish(id)
	}
}

// A filter marks its own quests and the earlier quests of their chains, at
// any level below the player's, and the next of each chain the player's
// level alone keeps from it, for later at its level (the owner's "if you
// have the level 30 path done, aren't level 40 yet, itll show you the level
// 40 path next but it should say that its for level 40"); one that requires
// none only within laterStartWithin levels. The controls: the unfiltered set
// has no later quest and every quest the player may take near its level;
// another class's quest and a quest of no filter are in none.
func TestQuestMarksFilterAChainsNext(t *testing.T) {
	f := filterFixture(t)
	f.tw.p.Level = 5
	got := func(filter uint8) string {
		names, _ := f.filtered(filter)
		return strings.Join(names, "|")
	}
	cases := []struct {
		name   string
		filter uint8
		want   string
	}{
		// Bracer leads to Spark; Spark and Bolt wait on it; Flare (12)
		// within ten levels, Blaze (16) past them
		{"spells", markFilterSpells, "Bracer|Flare@12"},
		{"armour", markFilterArmour, "Bracer"},
		{"places", markFilterPlaces, "Gate key"},
		{"epic and path", markFilterEpic, "Bracer"},
		{"hunt and gather", markFilterHunt, "Pelts"},
		{"none", 0, "Bracer|Errand|Gate key|Pelts|The pincers"},
	}
	for _, c := range cases {
		if g := got(c.filter); g != c.want {
			t.Errorf("%s at level 5, nothing finished: %q, want %q", c.name, g, c.want)
		}
	}
	// Bracer and Spark finished: Bolt (8) is the chain's next, for later
	f.finishAll(30001, 30002)
	if g := got(markFilterSpells); g != "Bolt@8|Flare@12" {
		t.Errorf("spells after Spark: %q, want Bolt and Flare for later", g)
	}
	if g := got(markFilterEpic); g != "Bolt@8" {
		t.Errorf("epic after Spark: %q, want Bolt (it leads to the path) for later", g)
	}
	// Bolt finished at level 9: the path is the chain's next, 21 levels on,
	// still marked (a chain's next however far); the unfiltered set has none
	f.tw.p.Level = 9
	f.finish(30003)
	if g := got(markFilterEpic); g != "Path@30" {
		t.Errorf("epic after Bolt: %q, want the path for later at 30", g)
	}
	if g := got(0); strings.Contains(g, "@") || strings.Contains(g, "Path") {
		t.Errorf("unfiltered: %q, want no later quest", g)
	}
	// the gate's key finished: the gate (20) is next, for later, saying where
	f.finish(30008)
	names, detail := f.filtered(markFilterPlaces)
	if strings.Join(names, "|") != "The gate@20" || !strings.HasPrefix(detail["The gate"], "Opens travel to the test isle") {
		t.Errorf("places after the key: %v %q, want the gate for later opening the isle", names, detail["The gate"])
	}
	// at 30, the path's own level: to take now, at a level the unfiltered
	// set leaves out too (its quests near the player's level)
	f.tw.p.Level = 30
	if g := got(markFilterEpic); g != "Path" {
		t.Errorf("epic at level 30: %q, want the path to take", g)
	}
	if g := got(markFilterHunt); g != "Pelts" {
		t.Errorf("hunt and gather at 30: %q, want Pelts (level 2) still", g)
	}
	if g := got(0); strings.Contains(g, "Pelts") {
		t.Errorf("unfiltered at 30: %q, want Pelts left out (not near the level)", g)
	}
}

// A quest that leads to a filter's says which before its rewards, a trip's
// the place it opens; one of the filter's own says nothing more. Another
// class sees none of the magician's chain.
func TestQuestMarksFilterSaysWhereItLeads(t *testing.T) {
	f := filterFixture(t)
	f.tw.p.Level = 5
	_, detail := f.filtered(markFilterSpells)
	if !strings.HasPrefix(detail["Bracer"], "Leads to Spark (level 3). ") || !strings.Contains(detail["Bracer"], "Militia Bracer") {
		t.Errorf("Bracer's detail %q, want what it leads to, then its rewards", detail["Bracer"])
	}
	_, detail = f.filtered(markFilterArmour)
	if strings.Contains(detail["Bracer"], "Leads") {
		t.Errorf("Bracer under armour %q: its own, nothing it leads to", detail["Bracer"])
	}
	_, detail = f.filtered(markFilterPlaces)
	if detail["Gate key"] != "Leads to travel to the test isle" {
		t.Errorf("the key's detail %q", detail["Gate key"])
	}
	f.tw.p.Class = 13 // a wizard
	if names, _ := f.filtered(markFilterSpells); len(names) != 0 {
		t.Errorf("a wizard's spells: %v, want none of the magician's", names)
	}
}

// The client's answer carries the filter in its second byte; the offer says
// the server takes one; the later flag rides after the set; a keep restart
// carries the filter.
func TestQuestMarksFilterAnswerAndFlags(t *testing.T) {
	f := filterFixture(t)
	f.tw.p.Level = 5
	if b := buildQuestMarkersOffer(); binary.LittleEndian.Uint32(b[len(b)-4:])&(questMarksOfferFilters|questMarksOfferMore) != questMarksOfferFilters|questMarksOfferMore {
		t.Fatalf("the offer %v: no filters bit, or not the masteries' and the gear's", b)
	}
	h := NewQuestMarkersHandler(f.tw.w)
	answer := func(v uint32) {
		msg := protocol.NewMessage(protocol.MessageTypeReliable, protocol.OpcodeQuestMarkers)
		msg.SetData(binary.LittleEndian.AppendUint32(nil, v))
		if err := h.HandleQuestMarkers(f.tw.s, msg); err != nil {
			t.Fatal(err)
		}
	}
	answer(1 | uint32(markFilterHunt)<<8)
	marks, ok := sentMarks(t, f.tw.s)
	if !ok || len(marks) != 1 || marks[0].quests[0].name != "Pelts" {
		t.Fatalf("hunt and gather answered: %+v (sent %v), want Pelts alone", marks, ok)
	}
	if on, _, filter := f.qe.keptFlags(f.tw.p); !on || filter != markFilterHunt {
		t.Errorf("kept: on %v filter %#x, want on with hunt and gather", on, filter)
	}
	answer(1 | uint32(markFilterSpells)<<8)
	marks, _ = sentMarks(t, f.tw.s)
	later := map[string]bool{}
	for _, m := range marks {
		for _, q := range m.quests {
			later[q.name] = q.later
		}
	}
	if len(later) != 2 || later["Bracer"] || !later["Flare"] {
		t.Errorf("spells answered: later flags %v, want Bracer now and Flare later", later)
	}
	answer(1) // every quest again
	if _, _, filter := f.qe.keptFlags(f.tw.p); filter != 0 {
		t.Errorf("after 1: filter %#x, want none", filter)
	}
	answer(0)
	if on, _, filter := f.qe.keptFlags(f.tw.p); on || filter != 0 {
		t.Errorf("after 0: on %v filter %#x", on, filter)
	}
	body := encodeQuestMarks([]questMark{{kind: markTake, npc: "A", quests: []markQuest{{name: "x", later: true}, {name: "y", ability: true, later: true}}}})
	if tail := body[len(body)-2:]; tail[0] != questFlagLater || tail[1] != questFlagAbility|questFlagLater {
		t.Errorf("the flags %v, want 2 3", tail)
	}
}

// The kept take candidates give a filtered pass the set a pass that keeps
// nothing gives (questtakecache.go), and are made again when the filter
// changes.
func TestQuestMarksFilterTakeCacheMatchesAFreshPass(t *testing.T) {
	f := filterFixture(t)
	f.tw.p.Level = 5
	f.finishAll(30001, 30002)
	for _, filter := range []uint8{markFilterSpells, markFilterEpic, 0, markFilterPlaces, markFilterSpells} {
		kept, _ := f.filtered(filter)
		f.qe.mu.Lock()
		f.qe.noTakeCache = true
		f.qe.mu.Unlock()
		fresh, _ := f.filtered(filter)
		f.qe.mu.Lock()
		f.qe.noTakeCache = false
		f.qe.mu.Unlock()
		if strings.Join(kept, "|") != strings.Join(fresh, "|") {
			t.Errorf("filter %#x: kept %v, fresh %v", filter, kept, fresh)
		}
	}
}

// The owner, 2026-12-10 (board 1627; Live petition 5996): a "Weres & Vampires"
// filter marks the were lines', the werehunters' and the vampires' quests, and
// a line's card says so whatever the filter: "Starts the ratwere line" on its
// opening quest, "Part of the ratwere line" after. The controls: the other
// filters' quests are not the weres', and a quest of no line says nothing of one.
func TestQuestMarksFilterWeresAndVampires(t *testing.T) {
	f := filterFixture(t)
	f.tw.add(5, &entity.NPC{ServerID: 705, Name: "Shady Swashbuckler", SpawnX: 25440, SpawnZ: 15726})
	f.exec(`INSERT INTO quests (questid, name, enabled, giver, minlevel, maxlevel, classes, requires, source) VALUES
		(30011, 'Debts and Favors', 1, 'Shady Swashbuckler', 3, 60, '', '', 'EQOA-Data Weres/ratwere/p1 (tools/import_quests.py)'),
		(30012, 'Ratwere Tails', 1, 'Shady Swashbuckler', 4, 60, '', '30011', 'EQOA-Data Weres/ratwere/p2 (tools/import_quests.py)'),
		(30013, 'Razeal Has Won', 1, 'Shady Swashbuckler', 5, 60, '', '', 'EQOA-Data Weres/vampire/p1 (tools/import_quests.py)')`)
	f.exec(`INSERT INTO queststeps (questid, step, kind, target, journal) VALUES
		(30011, 1, 'talk', 'Malsis', 'k'), (30012, 1, 'talk', 'Malsis', 'l'), (30013, 1, 'talk', 'Malsis', 'm')`)
	if err := f.qe.Reload(); err != nil {
		t.Fatal(err)
	}
	f.msgs()
	f.tw.p.Level = 5
	names, detail := f.filtered(markFilterWeres)
	if got := strings.Join(names, "|"); got != "Debts and Favors|Razeal Has Won" {
		t.Errorf("weres and vampires at level 5: %q, want the ratwere and vampire lines' openings", got)
	}
	if !strings.HasPrefix(detail["Debts and Favors"], "Starts the ratwere line") ||
		!strings.HasPrefix(detail["Razeal Has Won"], "Starts the vampire line") {
		t.Errorf("the openings' cards %q, %q", detail["Debts and Favors"], detail["Razeal Has Won"])
	}
	// the card says it unfiltered too; a quest of no line says nothing of one
	_, detail = f.filtered(0)
	if !strings.HasPrefix(detail["Debts and Favors"], "Starts the ratwere line") {
		t.Errorf("unfiltered, Debts and Favors' card %q", detail["Debts and Favors"])
	}
	if strings.Contains(detail["Errand"], "line") {
		t.Errorf("Errand's card %q speaks of a line", detail["Errand"])
	}
	f.finish(30011)
	names, detail = f.filtered(markFilterWeres)
	if !strings.Contains(strings.Join(names, "|"), "Ratwere Tails") || !strings.HasPrefix(detail["Ratwere Tails"], "Part of the ratwere line") {
		t.Errorf("after the opening: %v, Ratwere Tails' card %q", names, detail["Ratwere Tails"])
	}
	if names, _ := f.filtered(markFilterSpells); strings.Contains(strings.Join(names, "|"), "Ratwere") {
		t.Errorf("spells: %v holds a were quest", names)
	}
}

// The class masteries' filter marks the quests a mastery of the player's class
// needs finished, and the gear's those that reward anything worn or wielded,
// armour too, each with its chain's earlier quests. The controls: a mastery of
// another class, one turned off and one for a single character bring none; a
// reward nobody wears is no gear; armour's filter leaves a sword out.
func TestQuestMarksFilterMasteriesAndGear(t *testing.T) {
	f := filterFixture(t)
	f.tw.p.Level = 20
	sword, pelt := f.pattern("Trial Blade", 1), f.pattern("A pelt", 1)
	f.exec(`UPDATE itempattern SET equipslot = 18 WHERE patternid = ?`, sword)
	f.exec(`INSERT INTO quests (questid, name, enabled, giver, minlevel, maxlevel, classes, requires, source) VALUES
		(30021, 'Trial', 1, 'Hajyd', 10, 60, '', '30004', ''), (30022, 'Other trial', 1, 'Hajyd', 10, 60, '', '', ''),
		(30023, 'Off trial', 1, 'Hajyd', 10, 60, '', '', ''), (30024, 'Blade', 1, 'Hajyd', 10, 60, '', '', ''),
		(30025, 'Pelt', 1, 'Hajyd', 10, 60, '', '', ''), (30026, 'One trial', 1, 'Hajyd', 10, 60, '', '', '')`)
	f.exec(`INSERT INTO queststeps (questid, step, kind, target, journal, rewarditems) VALUES
		(30021, 1, 'talk', 'Malsis', 'a', ''), (30022, 1, 'talk', 'Malsis', 'b', ''), (30023, 1, 'talk', 'Malsis', 'c', ''),
		(30024, 1, 'talk', 'Malsis', 'd', ?), (30025, 1, 'talk', 'Malsis', 'e', ?), (30026, 1, 'talk', 'Malsis', 'f', '')`, itoa(sword), itoa(pelt))
	f.exec(`INSERT INTO cmcatalog (id, mastery, rank, name, cost, level, classes, races, effects, enabled, require_quests) VALUES
		(91001, 1, 1, 'Arcane Might 1', 5, 1, ?, 2047, 'STR:10', 1, '30021'),
		(91002, 2, 1, 'Bulging Muscles 1', 5, 1, ?, 2047, 'STR:10', 1, '30022'),
		(91003, 3, 1, 'Off 1', 5, 1, 32767, 2047, 'STR:10', 0, '30023'),
		(91004, 4, 1, 'One 1', 5, 1, 32767, 2047, 'STR:10, onlyfor:77', 1, '30026')`, 1<<f.tw.p.Class, 32767&^(1<<f.tw.p.Class))
	if err := f.qe.Reload(); err != nil {
		t.Fatal(err)
	}
	f.msgs()
	names, detail := f.filtered(markFilterMastery)
	if got := strings.Join(names, "|"); got != "Errand" || !strings.HasPrefix(detail["Errand"], "Leads to Trial (level 10)") {
		t.Errorf("masteries: %q (Errand's card %q), want the trial's first quest", got, detail["Errand"])
	}
	f.finish(30004)
	if names, _ = f.filtered(markFilterMastery); strings.Join(names, "|") != "Trial" {
		t.Errorf("masteries, Errand finished: %v, want Trial alone", names)
	}
	if names, _ = f.filtered(markFilterGear); strings.Join(names, "|") != "Blade|Bracer" {
		t.Errorf("gear: %v, want the sword's and the armour's", names)
	}
	if names, _ = f.filtered(markFilterArmour); strings.Join(names, "|") != "Bracer" {
		t.Errorf("armour: %v, want the bracer's alone", names)
	}
}

// Each quest's flags say whose it is: its giver's people's side, else its
// source's ("group-1-good"); the control: a giver of no faction and no side in
// the source has none of the three.
func TestQuestMarksSayTheQuestsSide(t *testing.T) {
	f := filterFixture(t)
	f.tw.p.Level = 29
	f.exec(`DELETE FROM factions`)
	f.exec(`DELETE FROM factionstart`)
	f.exec(`DELETE FROM npcfaction`)
	f.exec(`INSERT INTO factions (name, standing) VALUES ('Citizens of Neriak', -500), ('Citizens of Fayspires', 100), ('Citizens of Freeport', 0)`)
	f.exec(`INSERT INTO factionstart (race, faction, standing) VALUES (2, 'Citizens of Neriak', 200), (2, 'Citizens of Fayspires', -600)`)
	f.exec(`INSERT INTO npcfaction (name, faction) VALUES ('Malsis', 'Citizens of Neriak'), ('Gate Guardian', 'Citizens of Fayspires'), ('Hajyd', 'Citizens of Freeport')`)
	f.exec(`DELETE FROM defaultcharacter`)
	rows, err := f.db.Query(`SELECT name FROM pragma_table_info('defaultcharacter') WHERE "notnull" = 1 AND name NOT IN ('race', 'defaultCharacterID')`)
	if err != nil {
		t.Fatal(err)
	}
	cols, zeros := "race", ""
	for rows.Next() {
		var c string
		if err := rows.Scan(&c); err != nil {
			t.Fatal(err)
		}
		cols, zeros = cols+", "+c, zeros+", 0"
	}
	rows.Close()
	f.exec(`INSERT INTO defaultcharacter (` + cols + `) VALUES (1` + zeros + `), (2` + zeros + `)`)
	if err := f.tw.w.LoadFactions(f.db); err != nil {
		t.Fatal(err)
	}
	f.finish(30001)
	f.finish(30002)
	f.finish(30003)
	byID := map[int]entity.Side{30001: entity.SideEvil, 30008: entity.SideGood, 30007: entity.SideNeutral, 30004: entity.SideUnknown, 30010: entity.SideGood}
	for _, qu := range f.qe.cat.all {
		if want, ok := byID[qu.ID]; ok {
			if got := f.qe.questSide(qu); got != want {
				t.Errorf("%s: side %d, want %d", qu.Name, got, want)
			}
		}
	}
	for side, want := range map[entity.Side]byte{entity.SideGood: 8, entity.SideEvil: 16, entity.SideNeutral: 32, entity.SideUnknown: 0} {
		body := encodeQuestMarks([]questMark{{kind: markTake, npc: "A", quests: []markQuest{{name: "x", ability: true, side: side}}}})
		if got := body[len(body)-1]; got != want|questFlagAbility {
			t.Errorf("side %d: flags %d, want %d", side, got, want|questFlagAbility)
		}
	}
}
