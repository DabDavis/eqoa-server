package database

import (
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

func raidRows(t *testing.T, db *SQLiteDB) string {
	t.Helper()
	var s string
	if err := db.QueryRow(`SELECT (SELECT COALESCE(group_concat(npc_row || note), '') FROM (SELECT * FROM npchidden ORDER BY npc_row)) || '|' ||
		(SELECT group_concat(questid || ':' || enabled) FROM (SELECT * FROM quests ORDER BY questid)) || '|' ||
		(SELECT group_concat(slot || ':' || enabled) FROM (SELECT * FROM gmtriggers ORDER BY slot))`).Scan(&s); err != nil {
		t.Fatal(err)
	}
	return s
}

// Closing every stage and opening them again leaves all as it was, what was
// hidden or off before included; one opened leaves the others closed.
func TestRaidStagesOpenOneAtATime(t *testing.T) {
	db, err := NewSQLite(filepath.Join(t.TempDir(), "raids.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	do := func(q string, a ...any) {
		t.Helper()
		if _, err := db.Exec(q, a...); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}
	do(`DELETE FROM quests`)
	do(`DELETE FROM gmtriggers`)
	cols, err := db.Query(`SELECT name FROM pragma_table_info('npcs') WHERE "notnull" = 1 AND dflt_value IS NULL AND pk = 0`)
	if err != nil {
		t.Fatal(err)
	}
	var need []string
	for cols.Next() {
		var c string
		cols.Scan(&c)
		if !strings.Contains(" npc_name world x_coord z_coord ", " "+c+" ") {
			need = append(need, c)
		}
	}
	cols.Close()
	npc := func(id int, name string, world int, x, z float64) {
		q, v := `INSERT INTO npcs (id, npc_name, world, x_coord, z_coord`, `) VALUES (?, ?, ?, ?, ?`
		for _, c := range need {
			q, v = q+", "+c, v+", 0"
		}
		do(q+v+`)`, id, name, world, x, z)
	}
	npc(1, "dreadnaught", 0, 24800, 2500)      // the isle
	npc(2, "Guard Lando", 0, 25000, 15000)     // Freeport
	npc(3, "Granavik", 4, 4318, 4700)          // the sky
	npc(4, "plague rat", 5, 5000, 3000)        // disease
	npc(5, "Zek initiate", 5, 5000, 6500)      // the plateau
	npc(6, "Lord Nagafen", 3, 4841, 4369)      // his lair
	npc(7, "fire basilisk", 3, 7300, 4500)     // the ordinary lands there
	npc(8, "Khal Conscript", 0, 5000, 5743)    // khal
	npc(9, "Khal Viceroy", 5, 5000, 6100)      // the plateau's, by place
	npc(10, "old isle ghost", 0, 25000, 3000)  // hidden by a GM before
	npc(16, "CazicThule", 0, 25421, 3095)      // on the isle, a later stage's
	npc(17, "Vallon Zek", 5, 4370, 7104)       // on the plateau, a later stage's
	npc(18, "Bertoxxulous", 0, 9826, 19677)    // a GM's copy far from the disease
	npc(11, "Lady Vox", 0, 4852, 4410)         // in no stage
	npc(14, "Avatar of Hate2", 0, 9823, 19672) // an epic's
	npc(15, "goblin assassin", 0, 10199, 6753) // an epic names it, and so do hunters
	do(`INSERT INTO npchidden (npc_row, by, at, note) VALUES (10, 'gm', '', 'a GM''s')`)
	for id, on := range map[int]int{101309: 1, 101310: 0, 101300: 1, 101257: 1, 101251: 1, 101471: 1, 101040: 1, 101269: 1} {
		do(`INSERT INTO quests (questid, name, enabled, giver) VALUES (?, ?, ?, 'x')`, id, fmt.Sprint("q", id), on)
	}
	for slot, on := range map[int]int{201: 1, 315: 1, 9: 1} {
		do(`INSERT INTO gmtriggers (slot, name, enabled) VALUES (?, ?, ?)`, slot, fmt.Sprint("t", slot), on)
	}
	was := raidRows(t, db)
	now := time.Unix(1797800000, 0)
	set := func(name string, open bool) {
		t.Helper()
		if err := db.SetRaidStage(name, open, "tester", now); err != nil {
			t.Fatal(err)
		}
	}
	set("all", false)
	in := func() string {
		store := NewNPCStore(db)
		recs, err := store.GetAllNPCs()
		if err != nil {
			t.Fatal(err)
		}
		var ids []string
		for _, r := range recs {
			ids = append(ids, r.NPCName)
		}
		return strings.Join(ids, ",")
	}
	if got := in(); got != "Guard Lando,fire basilisk,Lady Vox,goblin assassin" {
		t.Fatalf("closed, the world has %s", got)
	}
	closed := raidRows(t, db)
	if !strings.HasSuffix(closed, "|101040:0,101251:1,101257:0,101269:0,101300:0,101309:0,101310:0,101471:0|9:1,201:0,315:0") {
		t.Fatalf("closed: %s", closed)
	}
	set("all", false) // again: nothing more
	if raidRows(t, db) != closed {
		t.Fatal("closing twice changed something")
	}
	set("isle", true)
	if got := in(); got != "dreadnaught,Guard Lando,fire basilisk,Lady Vox,goblin assassin" {
		t.Fatalf("the isle open, the world has %s", got)
	}
	st, err := db.RaidStageStates()
	if err != nil || len(st) != len(RaidStages) || !st[0].Open || st[1].Open || st[1].Name != "sky" || st[1].Creatures != 1 || st[1].Quests != 1 || st[1].Triggers != 1 {
		t.Fatalf("states: %+v %v", st, err)
	}
	if err := db.SetRaidStage("plateau", true, "tester", now); err == nil || !strings.Contains(err.Error(), "pickclaw") {
		t.Fatalf("the plateau opened before the way into it: %v", err)
	}
	if got := in(); got != "dreadnaught,Guard Lando,fire basilisk,Lady Vox,goblin assassin" {
		t.Fatalf("a refused opening changed the world: %s", got)
	}
	set("trials", true)
	if !strings.Contains(in(), "CazicThule") {
		t.Fatal("the trials open, he is not there")
	}
	set("trials", false)
	set("pickclaw", true)
	set("plateau", true)
	if got := in(); !strings.Contains(got, "Zek initiate") || strings.Contains(got, "Vallon Zek") {
		t.Fatalf("the plateau open: %s", got)
	}
	npc(12, "new sky drake", 4, 5000, 5000)
	set("sky", false) // a creature added since goes too
	if strings.Contains(in(), "drake") {
		t.Fatal("a creature added to a closed stage stands")
	}
	set("all", true)
	if got := raidRows(t, db); got != was {
		t.Fatalf("opened again:\n%s\nwas\n%s", got, was)
	}
	open := []string{"Kratas", "Siliskor", "Skahyir", "Toxxulia", "Overlord Xrag", "Avatar of Fear", "Enraged Lady Vox", "Frostborn II", "Parathior", "Lord Chardith"}
	for i, n := range open {
		npc(100+i, n, 0, 14000, 25000)
	}
	set("all", false)
	for _, n := range open {
		if !strings.Contains(in(), n) {
			t.Errorf("%s, no staged raid, was closed", n)
		}
	}
	set("all", true)
	for i := range open {
		do(`DELETE FROM npcs WHERE id = ?`, 100+i)
	}
	if err := db.SetRaidStage("atlantis", true, "tester", now); err == nil {
		t.Fatal("a stage that is not one was opened")
	}
}

// A quest that needs several stages stays off until the last of them opens, in
// any order, and comes back only then.
func TestRaidStageQuestWaitsForAll(t *testing.T) {
	const quest = 101326
	var need []string
	for _, s := range RaidStages {
		if slices.Contains(s.Quests, quest) {
			need = append(need, s.Name)
		}
	}
	if len(need) < 3 {
		t.Fatalf("needs %v", need)
	}
	for turn := range need {
		order := append(append([]string(nil), need[turn:]...), need[:turn]...)
		for _, s := range RaidStages { // the way into a stage opens before it
			for _, before := range s.After {
				at, first := slices.Index(order, s.Name), slices.Index(order, before)
				if at >= 0 && first > at {
					order[at], order[first] = order[first], order[at]
				}
			}
		}
		db, err := NewSQLite(filepath.Join(t.TempDir(), "raids.db"))
		if err != nil {
			t.Fatal(err)
		}
		defer db.Close()
		if _, err := db.Exec(`INSERT OR REPLACE INTO quests (questid, name, enabled, giver) VALUES (?, 'q', 1, 'x')`, quest); err != nil {
			t.Fatal(err)
		}
		now := time.Unix(1797800000, 0)
		if err := db.SetRaidStage("all", false, "tester", now); err != nil {
			t.Fatal(err)
		}
		for i, name := range order {
			if err := db.SetRaidStage(name, true, "tester", now); err != nil {
				t.Fatal(err)
			}
			var on int
			if err := db.QueryRow(`SELECT enabled FROM quests WHERE questid = ?`, quest).Scan(&on); err != nil {
				t.Fatal(err)
			}
			if want := i == len(order)-1; (on == 1) != want {
				t.Fatalf("%v open: enabled %d", order[:i+1], on)
			}
		}
	}
}

// A trigger is one stage's, and a stage names nothing twice.
func TestRaidStagesNameOnce(t *testing.T) {
	seen := map[string]string{}
	for _, s := range RaidStages {
		for kind, ids := range map[string][]int{"quest": s.Quests, "trigger": s.Triggers} {
			for _, id := range ids {
				k := fmt.Sprint(kind, id)
				if seen[k] == s.Name || kind == "trigger" && seen[k] != "" {
					t.Errorf("%s is in %s and %s", k, seen[k], s.Name)
				}
				seen[k] = s.Name
			}
		}
	}
}

// What a stage waits for is a stage, earlier in the order; opened one by one
// in the order, each opens, and at the end everything is as it was.
func TestRaidStagesOpenInOrder(t *testing.T) {
	db, err := NewSQLite(filepath.Join(t.TempDir(), "raids.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	for _, s := range RaidStages {
		for _, id := range s.Quests {
			if _, err := db.Exec(`INSERT OR REPLACE INTO quests (questid, name, enabled, giver) VALUES (?, 'q', 1, 'x')`, id); err != nil {
				t.Fatal(err)
			}
		}
	}
	if _, err := db.Exec(`INSERT OR REPLACE INTO gmtriggers (slot, name, enabled) VALUES (315, 't', 1)`); err != nil {
		t.Fatal(err)
	}
	was, now := raidRows(t, db), time.Unix(1797800000, 0)
	if err := db.SetRaidStage("all", false, "tester", now); err != nil {
		t.Fatal(err)
	}
	var open []string
	for _, s := range RaidStages {
		for _, before := range s.After {
			if !slices.Contains(open, before) {
				t.Errorf("%s waits for %s, which comes later or is no stage", s.Name, before)
			}
		}
		if err := db.SetRaidStage(s.Name, true, "tester", now); err != nil {
			t.Fatal(err)
		}
		open = append(open, s.Name)
		for _, r := range RaidStages {
			for _, id := range r.Quests {
				var on int
				if err := db.QueryRow(`SELECT enabled FROM quests WHERE questid = ?`, id).Scan(&on); err != nil {
					t.Fatal(err)
				}
				held := false
				for _, o := range RaidStages {
					held = held || slices.Contains(o.Quests, id) && !slices.Contains(open, o.Name)
				}
				if held == (on == 1) {
					t.Fatalf("open %v: quest %d enabled %d", open, id, on)
				}
			}
		}
	}
	if got := raidRows(t, db); got != was {
		t.Fatal("opened one by one, it is not as it was")
	}
}

// The vampires' quests are the Plateau's while the Sanctuary stands there, and no longer
// once it is moved: another stage's opening, which closes the closed ones again, leaves
// them on. The closed areas are the closed stages' alone.
func TestTheSanctuarysQuestsGoWithIt(t *testing.T) {
	db, err := NewSQLite(filepath.Join(t.TempDir(), "sanctuary.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	do := func(q string, a ...any) {
		t.Helper()
		if _, err := db.Exec(q, a...); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}
	on := func(id int) (n int) {
		t.Helper()
		if err := db.QueryRow(`SELECT enabled FROM quests WHERE questid = ?`, id).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	set := func(name string, open bool) {
		t.Helper()
		if err := db.SetRaidStage(name, open, "tester", time.Unix(1797800000, 0)); err != nil {
			t.Fatal(err)
		}
	}
	do(`DELETE FROM quests`)
	do(`INSERT INTO quests (questid, name, enabled, giver) VALUES (101394, 'v', 1, 'x'), (101471, 'p', 1, 'x')`)
	set("plateau", false) // no such coffin at all: held
	if on(101394) != 0 || on(101471) != 0 {
		t.Fatal("the closed Plateau's quests are on")
	}
	set("plateau", false)
	do(`INSERT INTO npcs (id, npc_name, world, x_coord, y_coord, z_coord) VALUES (1, 'Sanctuary coffin', 5, 4323, 273, 6183)`)
	do(`UPDATE quests SET enabled = 1`)
	set("isle", true)
	if on(101394) != 0 {
		t.Error("the Sanctuary in the closed Plateau, its quest is on")
	}
	do(`UPDATE npcs SET world = 0, x_coord = 12954, z_coord = 11250 WHERE id = 1`)
	do(`UPDATE quests SET enabled = 1`)
	set("sky", true)
	if on(101394) != 1 || on(101471) != 0 {
		t.Errorf("the Sanctuary moved: its quest %d, the Plateau's %d, want 1 and 0", on(101394), on(101471))
	}
	areas, err := NewNPCStore(db).ClosedRaidAreas()
	if err != nil || len(areas) != 1 || !areas.Holds(5, 4322, 6180) || areas.Holds(5, 4322, 4000) || areas.Holds(0, 12954, 11250) {
		t.Errorf("the closed areas: %v %v", areas, err)
	}
}
