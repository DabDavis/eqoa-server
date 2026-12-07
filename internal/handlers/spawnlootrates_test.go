package handlers

import (
	"encoding/json"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/eqoa/server/internal/database"
	"github.com/eqoa/server/internal/entity"
)

// The drop rates of a creature's loot, measured over many spawns, each spawn's
// dice its own seed: the same tables and chances whether its loot is rolled at
// its corpse's opening or at its spawn (spawnloot.go, entity/spawnlook.go). The
// rolls compared are lootRatesRolls' (spawnlootrates_glue_test.go). This file
// builds against the code before the change too, with a glue of its own giving
// the corpse's roll alone: set EQOA_LOOT_RATES to a file and the counts are
// written there, to compare a run on each.

// The rates fixture's creature: a level 20 gnoll scout of row 7001, its own
// item (npcitem) a healing potion.
const (
	ratesRow   = 7001
	ratesNPCID = 77
	ratesLevel = 20
	ratesKills = 20000
)

// The rates fixture's records, and what each looks like.
const (
	ratesSword    = 9101 // a primary's weapon, level 15
	ratesAxe      = 9102 // a two-hander, level 18
	ratesBuckler  = 9103 // a shield, level 15
	ratesFang     = 9104 // a stack of fangs
	ratesPotion   = 9105
	ratesGem      = 9106
	ratesAscended = 9107 // level 40: past a level 20 creature's reach, never dropped

	ratesSwordLook   = 0x5A000001
	ratesAxeLook     = 0x5A000002
	ratesBucklerLook = 0x5A000003
)

// ratesDB is a database whose gnoll scout rolls (by name) a gear table at 25%
// (the sword 2, the axe 1, the buckler 1, the level 40 sword 1) and a junk table
// twice at 60% (fangs 3, a potion 1); by its row the buckler at 10%; every
// creature's table ("*") a gem at 0.5%; its region's uncommon category at 30%
// (the sword or the gem); and its own potion every kill.
func ratesDB(t *testing.T) (*database.SQLiteDB, *NPCWindowHandler) {
	t.Helper()
	db, err := database.NewSQLite(filepath.Join(t.TempDir(), "rates.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	for _, r := range []struct {
		id                         int
		name                       string
		slot, level, stack, attack int
		model                      int64
	}{
		{ratesSword, "Gnoll Short Sword", 14, 15, 1, 1, ratesSwordLook},
		{ratesAxe, "Gnoll Great Axe", 15, 18, 1, 2, ratesAxeLook},
		{ratesBuckler, "Gnoll Buckler", 13, 15, 1, 0, ratesBucklerLook},
		{ratesFang, "Gnoll Fang", 0, 0, 20, 0, 0},
		{ratesPotion, "Minor Healing Potion", 0, 0, 5, 0, 0},
		{ratesGem, "Rough Gem", 0, 0, 1, 0, 0},
		{ratesAscended, "Ascended Gnoll Sword", 14, 40, 1, 1, ratesSwordLook},
	} {
		if _, err := db.Exec(`INSERT INTO itempattern (patternid, itemcost, unk1, itemicon, unk2, equipslot, unk3, trade, rent, unk4,
			attacktype, weapondamage, unk5, levelreq, maxstack, maxhp, duration, classuse, raceuse, procanim, lore, unk6, craft,
			itemname, itemdesc, model, color) VALUES (?, 10, 0, 1, 0, ?, 0, 0, 1, 0, ?, 5, 0, ?, ?, 100, 0, 32767, 1023, 0, 0, 0, 0, ?, '', ?, 0)`,
			r.id, r.slot, r.attack, r.level, r.stack, r.name, r.model); err != nil {
			t.Fatal(err)
		}
	}
	for _, q := range []struct {
		sql  string
		args []any
	}{
		{`INSERT INTO npcitem (npcid, stackleft, remainHP, patternid, listnumber) VALUES (?, 1, 100, ?, 0)`, []any{ratesNPCID, ratesPotion}},
		{`INSERT INTO loottables (tablename, patternid, weight) VALUES ('gnoll gear', ?, 2), ('gnoll gear', ?, 1), ('gnoll gear', ?, 1), ('gnoll gear', ?, 1)`,
			[]any{ratesSword, ratesAxe, ratesBuckler, ratesAscended}},
		{`INSERT INTO loottables (tablename, patternid, weight) VALUES ('gnoll junk', ?, 3), ('gnoll junk', ?, 1)`, []any{ratesFang, ratesPotion}},
		{`INSERT INTO loottables (tablename, patternid, weight) VALUES ('scout row', ?, 1), ('every kill', ?, 1)`, []any{ratesBuckler, ratesGem}},
		{`INSERT INTO npcloot (npc_name, tablename, chance, rolls) VALUES ('gnoll scout', 'gnoll gear', 25, 1), ('gnoll scout', 'gnoll junk', 60, 2),
			('#7001', 'scout row', 10, 1), ('*', 'every kill', 0.5, 1)`, nil},
		{`INSERT INTO lootpreset (name, active) VALUES ('rates', 1)`, nil},
		{`INSERT INTO lootrate (preset, profile, category, rate, position) VALUES ('rates', 'xp', 'uncommon', 0.3, 1)`, nil},
		{`INSERT INTO lootpool (category, region, patternid, minlevel, maxlevel) VALUES ('uncommon', 'plains', ?, 1, 60), ('uncommon', 'plains', ?, 1, 60)`,
			[]any{ratesSword, ratesGem}},
		{`INSERT INTO lootcreature (npc_name, region) VALUES ('gnoll scout', 'plains')`, nil},
	} {
		if _, err := db.Exec(q.sql, q.args...); err != nil {
			t.Fatalf("%v\n%s", err, q.sql)
		}
	}
	return db, NewNPCWindowHandler(nil, database.NewInventoryStore(db))
}

// ratesScout is the fixture's gnoll scout holding its kit: a sword and a buckler
// of the looks its loot's records have.
func ratesScout() *entity.NPC {
	return &entity.NPC{ServerID: ratesRow, Name: "gnoll scout", NPCID: ratesNPCID, Level: ratesLevel,
		PrimaryWeapon: ratesSwordLook, PrimaryType: 1, Shield: ratesBucklerLook}
}

// npcDiedForRates is the death every corpse of the rates is of.
var npcDiedForRates = time.Unix(1_800_000_000, 0)

// ratesRoll is one way a spawn's corpse comes to hold its loot: its items and
// coins at the spawn whose dice seed gives.
type ratesRoll func(h *NPCWindowHandler, npc *entity.NPC, seed uint64) ([]database.CharInventoryEntry, int)

// corpseLoot is what h's corpse of npc holds at its first opening, its dice
// seed's: its items and shares, and its coins.
func corpseLoot(h *NPCWindowHandler, npc *entity.NPC, seed uint64) ([]database.CharInventoryEntry, int) {
	h.lootSeed = func(*entity.NPC) uint64 { return seed }
	defer func() { h.lootSeed = nil }()
	c := h.rollCorpse(npc, npcDiedForRates, npc.Level)
	items := slices.Clone(c.items)
	for _, s := range c.shares {
		items = append(items, s.rec)
	}
	return items, c.tunar
}

// lootTally is a roll's counts over the kills: per record, the kills it
// dropped on and how many it dropped; the coins.
type lootTally struct {
	Kills int            `json:"kills"`
	On    map[string]int `json:"kills_with"`
	Count map[string]int `json:"count"`
	Tunar int            `json:"tunar"`
}

func tally(h *NPCWindowHandler, roll ratesRoll, npc func() *entity.NPC, kills int) (lootTally, [][]int) {
	t := lootTally{Kills: kills, On: map[string]int{}, Count: map[string]int{}}
	var each [][]int
	for seed := uint64(1); seed <= uint64(kills); seed++ {
		items, tunar := roll(h, npc(), seed)
		t.Tunar += tunar
		seen := map[string]bool{}
		ids := []int{tunar}
		for _, it := range items {
			n := it.Pattern.ItemName
			t.Count[n] += max(it.StackLeft, 1)
			if !seen[n] {
				seen[n] = true
				t.On[n]++
			}
			ids = append(ids, it.Pattern.PatternID, it.StackLeft)
		}
		each = append(each, ids)
	}
	return t, each
}

// TestLootRatesBeforeAndAfter is the rates of each of lootRatesRolls' ways
// over the same spawns: each spawn's loot the same, item for item, every way,
// and each table's rate its chance's.
func TestLootRatesBeforeAndAfter(t *testing.T) {
	_, h := ratesDB(t)
	rolls := lootRatesRolls()
	names := make([]string, 0, len(rolls))
	for name := range rolls {
		names = append(names, name)
	}
	sort.Strings(names)
	out := map[string]lootTally{}
	var first [][]int
	for i, name := range names {
		got, each := tally(h, rolls[name], ratesScout, ratesKills)
		out[name] = got
		if i == 0 {
			first = each
			continue
		}
		for k := range each {
			if !slices.Equal(each[k], first[k]) {
				t.Errorf("spawn %d: %s's loot %v, %s's %v", k+1, name, each[k], names[0], first[k])
				break
			}
		}
	}
	// the rates the tables give (a level 20 opener's: the level 40 sword left out)
	n := float64(ratesKills)
	for _, name := range names {
		got := out[name]
		var b strings.Builder
		fmt.Fprintf(&b, "%s over %d kills:", name, got.Kills)
		items := make([]string, 0, len(got.On))
		for it := range got.On {
			items = append(items, it)
		}
		sort.Strings(items)
		for _, it := range items {
			fmt.Fprintf(&b, "\n  %-22s on %6.3f%% of kills, %d in all", it, 100*float64(got.On[it])/n, got.Count[it])
		}
		fmt.Fprintf(&b, "\n  tunar %.3f a kill", float64(got.Tunar)/n)
		t.Log(b.String())
		near := func(what string, count int, p float64) {
			sd := math.Sqrt(n * p * (1 - p))
			if math.Abs(float64(count)-n*p) > 5*sd+1 {
				t.Errorf("%s: %s %d of %d, want about %.0f (%.4f)", name, what, count, ratesKills, n*p, p)
			}
		}
		near("the axe (gear 25% x 1/4)", got.On["Gnoll Great Axe"], 0.25/4)
		near("the buckler (gear 25% x 1/4, its row's 10%)", got.On["Gnoll Buckler"], 1-(1-0.25/4)*(1-0.10))
		near("the potion (its own, every kill)", got.On["Minor Healing Potion"], 1)
		near("fangs, rolls at 60% x 3/4", got.Count["Gnoll Fang"], 2*0.6*0.75)
		if got.On["Ascended Gnoll Sword"] != 0 {
			t.Errorf("%s: the level 40 sword dropped off a level 20 creature %d times", name, got.On["Ascended Gnoll Sword"])
		}
	}
	if path := os.Getenv("EQOA_LOOT_RATES"); path != "" {
		data, _ := json.MarshalIndent(out, "", " ")
		if err := os.WriteFile(path, data, 0o644); err != nil {
			t.Fatal(err)
		}
	}
}
