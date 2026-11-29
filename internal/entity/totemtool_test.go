package entity

import (
	"os/exec"
	"strconv"
	"strings"
	"testing"

	"github.com/eqoa/server/internal/database"
)

// tools/totemcaller_20261128.py on the Go schema's database: it refuses one with
// no heirloom records (the Live Server); on one with them its report writes
// nothing, --apply writes the Totemcaller's row and its seventeen totems, every
// pulse a spell the server reads with nothing it leaves unread, a second
// --apply finds nothing to do, and --undo puts the tables back as they were.
func TestTheTotemcallerTool(t *testing.T) {
	if _, err := exec.LookPath("python3"); err != nil {
		t.Skip("no python3")
	}
	path := t.TempDir() + "/heirloom.db"
	db, err := database.NewSQLite(path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	run := func(args ...string) (string, error) {
		out, err := exec.Command("python3", append([]string{"-E", "-s", "../../tools/totemcaller_20261128.py", "--db", path}, args...)...).CombinedOutput()
		return string(out), err
	}
	count := func(q string) int {
		var n int
		if err := db.QueryRow(q).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	if out, err := run("--apply"); err == nil || !strings.Contains(out, "not Heirloom") {
		t.Fatalf("a database with no heirlooms: %v\n%s", err, out)
	}
	for _, q := range []string{
		`INSERT INTO heirlooms (patternid, class, role) VALUES (1, 0, 'tank')`,
		// a homeland: the hill giant's Shaman start, its elder a few steps off,
		// a farther quest giver; the froglok's start (an eastern human's) and its giver
		`INSERT INTO racedefs (id, name, short_name, wire_race, body_male, body_female) VALUES (11, 'Hill Giant', 'HGT', 9, 1, 1)`,
		`INSERT INTO defaultcharacter (tclass, race, humType, level, tunar, bankTunar, unusedTP, totalTP, x, y, z, facing, world)
		 VALUES (8, 11, 0, 1, 0, 0, 0, 0, 6938.5, 57.7, 3356.6, 0, 10), (0, 0, 1, 1, 0, 0, 0, 0, 25486.5, 50, 15547, 0, 0)`,
		`INSERT INTO npcs (id, npc_name, zone, x_coord, y_coord, z_coord, facing, world, modelid, size, npc_level, npc_type, npc_id)
		 VALUES (165278, 'Elder Hrolmog', 61, 6947.5, 57.7, 3356.6, 192, 10, -5117396, 1, 30, 128, 165278),
		        (165279, 'Far Giver', 61, 7947.5, 57.7, 3356.6, 0, 10, 1, 1, 30, 128, 165279),
		        (900, 'Freeport Giver', 3, 25490, 50, 15550, 0, 0, 2, 1, 30, 128, 900)`,
		`INSERT INTO quests (questid, name, giver) VALUES (1, 'a', 'Elder Hrolmog'), (2, 'b', 'Far Giver'), (3, 'c', 'Freeport Giver')`,
	} {
		if _, err := db.Exec(q); err != nil {
			t.Fatal(err)
		}
	}
	snapshot := func() string {
		var b strings.Builder
		for _, q := range []string{`SELECT COUNT(*) FROM classdefs`, `SELECT COUNT(*) FROM totems`, `SELECT COUNT(*) FROM spellpattern`,
			`SELECT COUNT(*) FROM spelleffect`, `SELECT COUNT(*) FROM classspells`, `SELECT COUNT(*) FROM npctint`,
			`SELECT COUNT(*) FROM cmcatalog`, `SELECT COUNT(*) FROM npcs`, `SELECT COUNT(*) FROM npcdialog`} {
			b.WriteString(strconv.Itoa(count(q)))
			b.WriteByte('|')
		}
		return b.String()
	}
	before := snapshot()
	if out, err := run(); err != nil || !strings.Contains(out, "report only") {
		t.Fatalf("the report: %v\n%s", err, out)
	}
	if snapshot() != before {
		t.Fatal("the report wrote")
	}
	if out, err := run("--apply"); err != nil {
		t.Fatalf("--apply: %v\n%s", err, out)
	}
	if n := count(`SELECT COUNT(*) FROM totems`); n != 17 {
		t.Fatalf("%d totems", n)
	}
	if n := count(`SELECT COUNT(*) FROM classspells WHERE class = 15`); n != 17 {
		t.Fatalf("%d class spells", n)
	}
	if err := LoadClassDefs(db); err != nil {
		t.Fatal(err)
	}
	if err := LoadTotems(db); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { SetClassDefs(nil); SetTotemDefs(nil) })
	if WireClass(15) != 8 || ClassName(15) != "Totemcaller" || !ClassRaceAllowed(15, 10) || !ClassRaceAllowed(15, 33) || ClassRaceAllowed(15, 9) {
		t.Fatalf("the row: wire %d name %q", WireClass(15), ClassName(15))
	}
	rows, err := db.TotemRows()
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range rows {
		d := TotemDefOf(r.SpellID)
		if d == nil || d.Pulse == nil {
			t.Errorf("%s: not loaded, or no pulse", r.Name)
			continue
		}
		var raw string
		if err := db.QueryRow(`SELECT effects FROM spelleffect WHERE spellid = ?`, r.PulseSpell).Scan(&raw); err != nil {
			t.Fatal(err)
		}
		if want := strings.Count(raw, `"kind":`); raw != "" && len(d.Pulse.Def.Effects) != want {
			t.Errorf("%s's pulse read %d of its %d effects: %+v", r.Name, len(d.Pulse.Def.Effects), want, d.Pulse.Def.Effects)
		}
		if len(d.Pulse.Def.Effects) == 0 || len(d.Pulse.Def.Unsupported) > 0 {
			t.Errorf("%s's pulse %q: effects %+v, unsupported %v, unread %v", r.Name, d.Pulse.Name, d.Pulse.Def.Effects, d.Pulse.Def.Unsupported, d.Pulse.Def.Unread)
		}
		if harmfulWant := r.Targets == database.TotemCreatures; d.Pulse.Def.Harmful != harmfulWant {
			t.Errorf("%s's pulse harmful %v, its targets %d", r.Name, d.Pulse.Def.Harmful, r.Targets)
		}
	}
	red := TotemDefOf(913005)
	if red == nil || red.Name != "Spirit of Red" || red.Every.Seconds() != 60 || red.HP/red.Drain*6 != 300 {
		t.Fatalf("Spirit of Red: %+v", red)
	}
	var lvl, power int
	if err := db.QueryRow(`SELECT abilitylvl, power FROM spellpattern WHERE spellid = 913005`).Scan(&lvl, &power); err != nil || lvl != 16 || power != 350 {
		t.Fatalf("Spirit of Red at level %d for %d power (%v), want 16 and 350", lvl, power, err)
	}
	// the masteries: twenty ranks of the class's alone, read as the totem masteries
	cms, err := db.CMCatalog()
	if err != nil {
		t.Fatal(err)
	}
	var sum [totemMasteries]int
	ranks := 0
	for _, row := range cms {
		if row.ID >= 913201 && row.ID <= 913245 {
			ranks++
			r := ParseCMRank(row)
			if r.Classes != 1<<15 || ClassInMask(r.Classes, 8) || !ClassInMask(r.Classes, 15) {
				t.Errorf("rank %d: classes %d", row.ID, r.Classes)
			}
			for i, v := range r.Totem {
				sum[i] += v
			}
		}
	}
	var lines int
	if err := db.QueryRow(`SELECT COUNT(*) FROM npcdialog WHERE name = 'Spiritcaller'`).Scan(&lines); err != nil || lines != 10 {
		t.Fatalf("%d Spiritcaller lines (%v)", lines, err)
	}
	if ranks != 20 || sum != [totemMasteries]int{50, 25, 25, 50} {
		t.Fatalf("%d ranks, their totals %v", ranks, sum)
	}
	// the Spiritcallers: beside the hill giant's elder (not the far giver) and
	// the froglok's Freeport giver, each its own npc_id
	type sc struct {
		x, z    float64
		world   int
		id, npc int
		model   int64
	}
	var got []sc
	rs, err := db.Query(`SELECT x_coord, z_coord, world, id, npc_id, modelid FROM npcs WHERE npc_name = 'Spiritcaller' ORDER BY world DESC`)
	if err != nil {
		t.Fatal(err)
	}
	for rs.Next() {
		var s sc
		if err := rs.Scan(&s.x, &s.z, &s.world, &s.id, &s.npc, &s.model); err != nil {
			t.Fatal(err)
		}
		got = append(got, s)
	}
	rs.Close()
	if len(got) != 2 || got[0].world != 10 || got[0].x != 6950.5 || got[0].z != 3356.6 || got[0].model != -5117396 || got[0].npc != got[0].id ||
		got[1].world != 0 || got[1].x != 25493 {
		t.Fatalf("Spiritcallers: %+v", got)
	}
	if out, err := run("--apply"); err != nil || !strings.Contains(out, "nothing to do") {
		t.Fatalf("a second --apply: %v\n%s", err, out)
	}
	if out, err := run("--undo"); err != nil {
		t.Fatalf("--undo: %v\n%s", err, out)
	}
	if snapshot() != before {
		t.Fatalf("after --undo: %s, before %s", snapshot(), before)
	}
}
