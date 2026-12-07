package handlers

import (
	"database/sql"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/eqoa/server/internal/database"
	"github.com/eqoa/server/internal/entity"
	"github.com/eqoa/server/internal/session"
)

// TestRealOffraceChains runs tools/offrace_chains_20261207.py (jib #1241 item 5) on a copy of a server database
// (EQOA_REAL_DB) and holds what the server reads of it: each off-race level 3 quest is now an alternative to its
// chain's level 4 quest's prerequisite and its races are on that quest; its last give step asks a choice whose first
// option gives a one-use draught (lore, no trade, a stack of one) whose item spell is a self gate landing beside the
// chain's level 4 giver; every choice reads with no problem; a second apply refuses; --undo leaves every table it
// touched as it was. Run it on a copy of each shard before applying the tool.
func TestRealOffraceChains(t *testing.T) {
	src := os.Getenv("EQOA_REAL_DB")
	if src == "" {
		t.Skip("EQOA_REAL_DB names a server database")
	}
	dir := t.TempDir()
	path := filepath.Join(dir, "real.db")
	in, err := os.Open(src)
	if err != nil {
		t.Fatal(err)
	}
	out, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := io.Copy(out, in); err != nil {
		t.Fatal(err)
	}
	in.Close()
	out.Close()
	db0, err := database.NewSQLite(path)
	if err != nil {
		t.Fatal(err)
	}
	db0.Close()
	raw, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	before := tableDigest(t, raw)
	raw.Close()
	applied := filepath.Join(dir, "applied.json")
	tool := func(args ...string) (string, error) {
		cmd := exec.Command("python3", append([]string{"-E", "-s", "../../tools/offrace_chains_20261207.py", "--db", path,
			"--shard", "heirloom", "--applied", applied}, args...)...)
		b, err := cmd.CombinedOutput()
		return string(b), err
	}
	if o, err := tool("--apply"); err != nil {
		t.Fatalf("apply: %v\n%s", err, o)
	} else {
		t.Logf("apply: %s", o[strings.LastIndex(strings.TrimRight(o, "\n"), "\n")+1:])
	}
	if o, err := tool("--apply"); err == nil || !strings.Contains(o, "applied already") {
		t.Errorf("a second apply: %v %s", err, o)
	}

	db, err := database.NewSQLite(path)
	if err != nil {
		t.Fatal(err)
	}
	inv := database.NewInventoryStore(db)
	qs, err := database.NewQuestStore(db).LoadQuests()
	if err != nil {
		t.Fatal(err)
	}
	byID := map[int]*database.Quest{}
	for i := range qs {
		byID[qs[i].ID] = &qs[i]
	}
	w := entity.NewWorld()
	w.SessionManager = session.NewManager()
	if n, err := w.LoadSpellGates(db); err != nil || n == 0 {
		t.Fatalf("spell gates: %d %v", n, err)
	}
	rows, err := db.Query(`SELECT questid, races FROM quests WHERE source LIKE 'offrace-20261121%' AND minlevel = 3 AND enabled = 1`)
	if err != nil {
		t.Fatal(err)
	}
	type l3 struct {
		id    int
		races []int
	}
	var all []l3
	for rows.Next() {
		var q l3
		var r string
		rows.Scan(&q.id, &r)
		q.races = database.ParseIntList(r)
		all = append(all, q)
	}
	rows.Close()
	if len(all) == 0 {
		t.Fatal("no off-race level 3 quests")
	}
	for _, q := range all {
		// the chain: a level 4 quest takes it as one alternative of a group, and its races
		var chain *database.Quest
		for i := range qs {
			c := &qs[i]
			if c.MinLevel != 4 {
				continue
			}
			for _, g := range c.RequireGroups {
				for _, id := range g {
					if id == q.id && len(g) > 1 {
						chain = c
					}
				}
			}
		}
		if chain == nil {
			t.Errorf("quest %d: no level 4 quest takes it as an alternative", q.id)
			continue
		}
		done := func(id int) bool { return id == q.id }
		if g, unmet := database.UnmetRequire(chain.RequireGroups, done); unmet {
			t.Errorf("quest %d: chain %d still wants %v", q.id, chain.ID, g)
		}
		for _, r := range q.races {
			ok := len(chain.Races) == 0
			for _, cr := range chain.Races {
				ok = ok || cr == r
			}
			if !ok {
				t.Errorf("quest %d: chain %d races %v lack %d", q.id, chain.ID, chain.Races, r)
			}
		}
		// the option and its draught
		qq := byID[q.id]
		var step *database.QuestStep
		for i := range qq.Steps {
			if qq.Steps[i].Kind == "give" {
				step = &qq.Steps[i]
			}
		}
		if step == nil || len(step.Choices.Options) != 2 || len(step.Choices.Options[0].Reward.Items) != 1 {
			t.Errorf("quest %d: its give step's choice: %+v", q.id, step)
			continue
		}
		var cj string
		db.QueryRow(`SELECT choices FROM queststeps WHERE questid = ? AND step = ?`, q.id, step.Step).Scan(&cj)
		if p := database.ChoiceProblems(cj, step.Kind); len(p) > 0 {
			t.Errorf("quest %d: choice problems %v", q.id, p)
		}
		pid := step.Choices.Options[0].Reward.Items[0].PatternID
		var name string
		var lore, trade, stack, charges int
		db.QueryRow(`SELECT itemname, lore, trade, maxstack FROM itempattern WHERE patternid = ?`, pid).Scan(&name, &lore, &trade, &stack)
		db.QueryRow(`SELECT charges FROM itemeffect WHERE patternid = ?`, pid).Scan(&charges)
		if name != chain.Giver+"'s Draught" || lore != 1 || trade != 0 || stack != 1 || charges != 1 {
			t.Errorf("quest %d: draught %d %q lore %d trade %d stack %d charges %d", q.id, pid, name, lore, trade, stack, charges)
		}
		is, ok, err := inv.ItemSpell(pid)
		if err != nil || !ok {
			t.Errorf("quest %d: draught %d's spell: %v %v", q.id, pid, ok, err)
			continue
		}
		var spell string
		db.QueryRow(`SELECT spellname FROM spellpattern WHERE spellid = ?`, is.SpellID).Scan(&spell)
		g, ok := w.SpellGate(spell)
		if !ok || g.Kind != database.GateSelf {
			t.Errorf("quest %d: %q's gate %+v %v", q.id, spell, g, ok)
			continue
		}
		var world int
		var x, z float64
		if err := db.QueryRow(`SELECT world, x_coord, z_coord FROM npcs WHERE lower(trim(npc_name)) = lower(trim(?)) ORDER BY id LIMIT 1`,
			chain.Giver).Scan(&world, &x, &z); err != nil {
			t.Fatal(err)
		}
		if int(g.World) != world || (float64(g.X)-x)*(float64(g.X)-x)+(float64(g.Z)-z)*(float64(g.Z)-z) > 25 {
			t.Errorf("quest %d: %q lands at %d (%.0f, %.0f), %s stands at %d (%.0f, %.0f)", q.id, spell, g.World, g.X, g.Z,
				chain.Giver, world, x, z)
		}
	}
	db.Close()

	if o, err := tool("--undo"); err != nil {
		t.Fatalf("undo: %v\n%s", err, o)
	}
	raw, err = sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	after := tableDigest(t, raw)
	raw.Close()
	for tbl, d := range before {
		if tbl == "gm_audit" || tbl == "sqlite_sequence" {
			continue
		}
		if after[tbl] != d {
			t.Errorf("after --undo, table %s differs", tbl)
		}
	}
}
