package database

import (
	"database/sql"
	"errors"
	"io"
	"math/rand"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"
)

// The kept loot tables give what the queries they replaced gave (until
// 2026-12-27 each roll asked the database for all of it): every category, table
// and item, in the same order, for creatures picked over a real server's
// database (EQOA_REAL_DB, of which a copy is read), at their own levels.
func TestRealKeptLootIsTheQueries(t *testing.T) {
	src := os.Getenv("EQOA_REAL_DB")
	if src == "" {
		t.Skip("EQOA_REAL_DB names a server database")
	}
	path := filepath.Join(t.TempDir(), "loot.db")
	in, err := os.Open(src)
	if err != nil {
		t.Fatal(err)
	}
	defer in.Close()
	out, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := io.Copy(out, in); err != nil {
		t.Fatal(err)
	}
	if err := out.Close(); err != nil {
		t.Fatal(err)
	}
	was := SetInventorySettle(0)
	defer SetInventorySettle(was)
	db, err := NewSQLite(path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	inv := NewInventoryStore(db)
	type npc struct {
		id, level int
		name      string
	}
	var all []npc
	rows, err := db.Query(`SELECT id, npc_name, npc_level FROM npcs`)
	if err != nil {
		t.Fatal(err)
	}
	for rows.Next() {
		var n npc
		if err := rows.Scan(&n.id, &n.name, &n.level); err != nil {
			t.Fatal(err)
		}
		all = append(all, n)
	}
	rows.Close()
	r := rand.New(rand.NewSource(20261227))
	r.Shuffle(len(all), func(i, j int) { all[i], all[j] = all[j], all[i] })
	// the rows' own profiles, the names that need their key made and the
	// merchants, first, then anyone
	pick := all[:0:0]
	for _, n := range all {
		if n.name != NPCClassKey(n.name) && len(pick) < 60 || n.name == "" {
			pick = append(pick, n)
		}
	}
	pick = append(pick, all[:min(len(all), 240)]...)
	for _, q := range []string{`SELECT CAST(SUBSTR(npc_name, 2) AS INTEGER) FROM lootcreature WHERE npc_name LIKE '#%' ORDER BY random() LIMIT 40`,
		`SELECT npcid FROM npcitem GROUP BY npcid ORDER BY random() LIMIT 40`} {
		rows, err := db.Query(q)
		if err != nil {
			t.Fatal(err)
		}
		var ids []int
		for rows.Next() {
			var id int
			rows.Scan(&id)
			ids = append(ids, id)
		}
		rows.Close()
		for _, id := range ids {
			n := npc{id: id}
			if db.QueryRow(`SELECT npc_name, npc_level FROM npcs WHERE id = ?`, id).Scan(&n.name, &n.level) == nil {
				pick = append(pick, n)
			}
		}
	}
	var asked, kept time.Duration
	choices := 0
	for _, n := range pick {
		row := "#" + itoa(n.id)
		at := time.Now()
		wantCats, err := queriedCategoryRolls(inv, row, n.name, n.level)
		if err != nil {
			t.Fatal(err)
		}
		wantTables, err := queriedLootRolls(inv, n.name, n.level)
		if err != nil {
			t.Fatal(err)
		}
		wantItems, err := inv.readNPCItems(n.id)
		if err != nil {
			t.Fatal(err)
		}
		asked += time.Since(at)
		for range 2 {
			at = time.Now()
			cats, err := inv.CategoryRollsOf(row, n.name, n.level)
			if err != nil {
				t.Fatal(err)
			}
			tables, err := inv.NPCLootRolls(n.name, n.level)
			if err != nil {
				t.Fatal(err)
			}
			items, err := inv.GetNPCItems(n.id)
			if err != nil {
				t.Fatal(err)
			}
			kept += time.Since(at)
			if !reflect.DeepEqual(cats, wantCats) {
				t.Fatalf("%q (%s, level %d): its categories differ", n.name, row, n.level)
			}
			if !reflect.DeepEqual(tables, wantTables) {
				t.Fatalf("%q (%s, level %d): its tables differ", n.name, row, n.level)
			}
			if !reflect.DeepEqual(items, wantItems) {
				t.Fatalf("%q (%s, level %d): its own items differ: %d, want %d", n.name, row, n.level, len(items), len(wantItems))
			}
		}
		for _, c := range wantCats {
			choices += len(c.Choices)
		}
	}
	t.Logf("%d creatures, %d choices: %v by the queries, %v kept (each twice)", len(pick), choices, asked, kept)
}

func itoa(n int) string {
	var b [20]byte
	i := len(b)
	for n > 0 || i == len(b) {
		i--
		b[i], n = byte('0'+n%10), n/10
	}
	return string(b[i:])
}

// queriedCategoryRolls is CategoryRollsOf as it asked the database.
func queriedCategoryRolls(s *InventoryStore, row, name string, level int) ([]CategoryRoll, error) {
	key := NPCClassKey(name)
	var rowKey any // NULL matches no row
	if row = strings.TrimSpace(row); row != "" {
		rowKey = row
	}
	region, profile := "", ""
	err := s.db.QueryRow(`SELECT region, profile FROM lootcreature
		WHERE npc_name = ? OR `+RuleKeySQL("npc_name")+` = ?
		ORDER BY npc_name = ? DESC, npc_name = ? DESC LIMIT 1`, rowKey, key, rowKey, key).Scan(&region, &profile)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return nil, err
	}
	if region == NoLootRegion {
		return nil, nil
	}
	if profile == "" {
		profile = DefaultLootProfile
	}
	var preset string
	err = s.db.QueryRow(`SELECT name FROM lootpreset WHERE active <> 0 ORDER BY name LIMIT 1`).Scan(&preset)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	out, err := s.readLootRates(preset, profile)
	if err != nil {
		return nil, err
	}
	if len(out) == 0 && profile != DefaultLootProfile {
		if out, err = s.readLootRates(preset, DefaultLootProfile); err != nil {
			return nil, err
		}
	}
	if len(out) == 0 {
		return nil, nil
	}
	at := map[string]int{}
	for i, r := range out {
		at[r.Category] = i
	}
	pool, err := s.db.Query(`
		SELECT l.category, l.npc_name <> '', 0, 1, p.maxhp, 0, -1, 0, 0,
		`+itemPatternColumns+`, l.weight
		FROM lootpool l
		JOIN itempattern p ON p.patternid = l.patternid
		WHERE l.weight > 0 AND l.minlevel <= ? AND l.maxlevel >= ?
		  AND (l.npc_name = ? OR (l.npc_name = '' AND (l.region = ? OR l.region = ?)))
		ORDER BY l.id`, level, level, key, region, AnyLootRegion)
	if err != nil {
		return nil, err
	}
	defer pool.Close()
	own := map[string][]LootChoice{}
	shared := map[string][]LootChoice{}
	for pool.Next() {
		var cat string
		var mine bool
		var c LootChoice
		e, err := scanItemRow(func(dest ...any) error {
			return pool.Scan(append(append([]any{&cat, &mine}, dest...), &c.Weight)...)
		})
		if err != nil {
			return nil, err
		}
		s.db.bindSpell(&e.Pattern)
		c.Item = e
		if mine {
			own[cat] = append(own[cat], c)
		} else {
			shared[cat] = append(shared[cat], c)
		}
	}
	for cat, i := range at {
		if len(own[cat]) > 0 {
			out[i].Choices = own[cat]
		} else {
			out[i].Choices = shared[cat]
		}
	}
	return out, pool.Err()
}

// queriedLootRolls is NPCLootRolls as it asked the database.
func queriedLootRolls(s *InventoryStore, name string, level int) ([]LootRoll, error) {
	rows, err := s.db.Query(`SELECT tablename, chance, rolls, chances, anylevel != 0 FROM npcloot WHERE npc_name = ? ORDER BY tablename`, NPCClassKey(name))
	if err != nil {
		return nil, err
	}
	var out []LootRoll
	for rows.Next() {
		var r LootRoll
		var chances string
		if err := rows.Scan(&r.Table, &r.Chance, &r.Rolls, &chances, &r.AnyLevel); err != nil {
			return nil, err
		}
		if r.Chances, err = ParseLootChances(chances); err != nil {
			continue
		}
		out = append(out, r)
	}
	rows.Close()
	for i := range out {
		rows, err := s.db.Query(`
			SELECT 0, 1, p.maxhp, 0, -1, 0, 0,
			`+itemPatternColumns+`, t.weight
			FROM loottables t
			JOIN itempattern p ON t.patternid = p.patternid
			WHERE t.tablename = ? AND t.minlevel <= ? AND t.maxlevel >= ? AND t.weight > 0
			ORDER BY t.id`, out[i].Table, level, level)
		if err != nil {
			return nil, err
		}
		for rows.Next() {
			var c LootChoice
			e, err := scanItemRow(func(dest ...any) error { return rows.Scan(append(dest, &c.Weight)...) })
			if err != nil {
				return nil, err
			}
			s.db.bindSpell(&e.Pattern)
			c.Item = e
			out[i].Choices = append(out[i].Choices, c)
		}
		rows.Close()
	}
	return out, nil
}
