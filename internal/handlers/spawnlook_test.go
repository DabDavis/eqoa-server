package handlers

import (
	"math"
	"slices"
	"testing"
	"time"

	"github.com/eqoa/server/internal/database"
	"github.com/eqoa/server/internal/entity"
)

// A spawn's loot and its look (spawnloot.go, entity/spawnlook.go): what a
// creature holds never changes what its corpse holds; the roller's roll is the
// corpse's, and the creature shows its weapons and shield; table npcheld's rows
// become loot rows dropping as often as they did.

// The kit of the scouts of the world fixtures: looks no loot record has.
const (
	kitSwordLook  = 0x7E000001
	kitShieldLook = 0x7E000002
)

// A creature's look adds nothing to its loot and takes nothing from it: holding
// the very looks of its loot's records, holding nothing, or holding others, each
// spawn's corpse holds the same.
func TestALookChangesNoLoot(t *testing.T) {
	_, h := ratesDB(t)
	looks := []func() *entity.NPC{
		ratesScout, // the sword's and the buckler's looks in hand
		func() *entity.NPC {
			n := ratesScout()
			n.PrimaryWeapon, n.PrimaryType, n.Shield = 0, 0, 0
			return n
		},
		func() *entity.NPC {
			n := ratesScout()
			n.PrimaryWeapon, n.SecondaryWeapon, n.SecondaryType, n.Shield = kitSwordLook, ratesAxeLook, 1, kitShieldLook
			return n
		},
	}
	var first [][]int
	for i, look := range looks {
		_, each := tally(h, corpseLoot, look, 2000)
		if i == 0 {
			first = each
			continue
		}
		for k := range each {
			if !slices.Equal(each[k], first[k]) {
				t.Fatalf("look %d, spawn %d: the corpse holds %v, holding the loot's looks it held %v", i, k+1, each[k], first[k])
			}
		}
	}
}

// scoutWorld is a world of n gnoll scouts (rows 7001 on, the rates fixture's
// loot, a sword and a shield of looks no record has) and the named Gnoll Chief
// (row 7900, the same kit), every kit always carried, ArmNPCs run, the handler's
// loot hooks the world's.
func scoutWorld(t *testing.T, h *NPCWindowHandler, n int) *entity.World {
	t.Helper()
	w := entity.NewWorld()
	add := func(id int, name string) {
		rec := &database.NPCRecord{ID: id, NPCName: name, NPCID: ratesNPCID, NPCLevel: ratesLevel, ModelID: 0x12345678,
			XCoord: 3000 + float32(id%100)*20, ZCoord: 3000 + float32(id/100)*20, PrimaryWeapon: kitSwordLook, Shield: kitShieldLook}
		if _, err := w.UpsertNPC(rec, 0); err != nil {
			t.Fatal(err)
		}
	}
	for i := 0; i < n; i++ {
		add(ratesRow+i, "gnoll scout")
	}
	add(7900, "Gnoll Chief")
	rules := entity.DefaultHeldGear
	rules.Default = entity.HeldChance{Weapon: 100, Shield: 100}
	w.SetHeldGear(rules)
	w.ArmNPCs()
	h.lootSeed, h.spawnLoot, h.isWild = w.NPCLootSeed, w.SpawnLootOf, w.IsWildlife
	return w
}

// heldLook is what npc holds: primary, secondary, shield.
func heldLook(n *entity.NPC) [3]int { return [3]int{n.PrimaryWeapon, n.SecondaryWeapon, n.Shield} }

// The roller rolls each scout's spawn with the corpse's own roll: the scout
// shows the first weapon and the shield of its loot (its kit's where it rolled
// none), and its corpse holds exactly that loot, which its corpse's own roll
// would have given too. A named creature keeps its look and rolls at its
// corpse, as before.
func TestTheRollerShowsWhatTheCorpseHolds(t *testing.T) {
	_, h := ratesDB(t)
	const scouts = 300
	w := scoutWorld(t, h, scouts)
	stop := make(chan struct{})
	go w.RunSpawnLoot(h.RollSpawnLoot, stop)
	defer close(stop)
	deadline := time.Now().Add(60 * time.Second)
	for id := entity.EntityID(ratesRow); id < ratesRow+scouts; id++ {
		for {
			if _, ok := w.SpawnLootOf(w.NPCByID(id)); ok {
				break
			}
			if time.Now().After(deadline) {
				t.Fatalf("scout %d's spawn never rolled", id)
			}
			time.Sleep(5 * time.Millisecond)
		}
	}
	shown := 0
	for id := entity.EntityID(ratesRow); id < ratesRow+scouts; id++ {
		npc := w.NPCByID(id)
		loot, _ := w.SpawnLootOf(npc)
		// what it shows is its loot's
		wantP, wantS := kitSwordLook, kitShieldLook
		for _, it := range loot.Items {
			if it.Pattern.PatternID == ratesSword || it.Pattern.PatternID == ratesAxe {
				wantP = int(int32(uint32(it.Pattern.Model)))
				if it.Pattern.PatternID == ratesAxe {
					wantS = 0 // both hands on it
				}
				break
			}
		}
		if wantS != 0 && slices.ContainsFunc(loot.Items, func(e database.CharInventoryEntry) bool { return e.Pattern.PatternID == ratesBuckler }) {
			wantS = ratesBucklerLook
		}
		look := heldLook(npc)
		if look[0] != wantP || look[2] != wantS {
			t.Errorf("scout %d shows %08X, its loot %v", id, look, lootNamesOf(loot.Items))
		}
		if look != [3]int{kitSwordLook, 0, kitShieldLook} {
			shown++
		}
		// its corpse holds that loot; its corpse's own roll, the same dice, gives the same
		c := h.rollCorpse(npc, npcDiedForRates, npc.Level)
		if got, want := lootNamesOf(c.items), lootNamesOf(loot.Items); !slices.Equal(got, want) || c.tunar != loot.Tunar {
			t.Errorf("scout %d's corpse holds %v (%d tunar), its spawn rolled %v (%d)", id, got, c.tunar, want, loot.Tunar)
		}
		h.spawnLoot = nil
		again := h.rollCorpse(npc, npcDiedForRates, npc.Level)
		h.spawnLoot = w.SpawnLootOf
		if got, want := lootNamesOf(again.items), lootNamesOf(loot.Items); !slices.Equal(got, want) || again.tunar != loot.Tunar {
			t.Errorf("scout %d rolled at its corpse holds %v, at its spawn %v", id, got, want)
		}
	}
	// a piece of its loot shows: the gear table's sword, axe or buckler (25%: the level 40 sword is left out
	// of a level 20's table), the category's sword (30% x 1/2); scout 7001's own row's buckler (10%) aside
	p := 1 - (1-0.25)*(1-0.3/2)
	if sd := math.Sqrt(scouts * p * (1 - p)); math.Abs(float64(shown)-scouts*p) > 5*sd+2 {
		t.Errorf("%d of %d scouts show a piece of their loot, want about %.0f", shown, scouts, scouts*p)
	}
	chief := w.NPCByID(7900)
	if _, ok := w.SpawnLootOf(chief); ok {
		t.Error("the named chief rolled its loot for a look it never shows")
	}
	if look := heldLook(chief); look != [3]int{kitSwordLook, 0, kitShieldLook} {
		t.Errorf("the named chief shows %08X, want its own look", look)
	}
}

// lootNamesOf is the records' names, in order.
func lootNamesOf(items []database.CharInventoryEntry) []string {
	out := make([]string, 0, len(items))
	for _, it := range items {
		out = append(out, it.Pattern.ItemName)
	}
	return out
}

// Table npcheld's rows become loot rows at the start, each at the chance its
// creatures carried that hand: Vallon Zek's sword (an NPC: always), a guard's
// weapon and shield (named: always), the Rustel scouts' hammer only on the rows
// holding one, at the monsters' 50%; Tak Frostbiter's orb, of a hand none of his
// rows holds anything in, never dropped and binds nothing. Each drops as often
// as it did; npcheld is emptied into npcheld_moved, and a second start does
// nothing.
func TestNPCHeldRowsBecomeLootAtTheirChances(t *testing.T) {
	db, h := ratesDB(t)
	inv := database.NewInventoryStore(db)
	w := entity.NewWorld()
	for _, r := range []database.NPCRecord{
		{ID: 8001, NPCName: "Vallon Zek", NPCType: 0x80, NPCLevel: 68, PrimaryWeapon: ratesSwordLook},
		{ID: 8002, NPCName: "rustel minotaur scout", NPCLevel: 20, PrimaryWeapon: ratesSwordLook},
		{ID: 8003, NPCName: "rustel minotaur scout", NPCLevel: 20},
		{ID: 8004, NPCName: "rustel minotaur scout", NPCLevel: 20, PrimaryWeapon: ratesSwordLook},
		{ID: 8005, NPCName: "Tak Frostbiter", NPCLevel: 21, PrimaryWeapon: ratesSwordLook},
		{ID: 8006, NPCName: "Guard Zlan", NPCLevel: 20, PrimaryWeapon: ratesSwordLook, Shield: ratesBucklerLook},
	} {
		r.XCoord, r.ZCoord, r.ModelID = 1000+float32(r.ID%100)*30, 1000, 0x12345678
		if _, err := w.UpsertNPC(&r, 0); err != nil {
			t.Fatal(err)
		}
	}
	w.SetHeldGear(entity.DefaultHeldGear)
	w.ArmNPCs()
	if _, err := db.Exec(`INSERT INTO npcheld (npc_name, hand, patternid) VALUES ('vallon zek', 0, ?), ('rustel minotaur scout', 0, ?),
		('tak frostbiter', 1, ?), ('guard zlan', 0, ?), ('guard zlan', 2, ?)`, ratesSword, ratesSword, ratesFang, ratesSword, ratesBuckler); err != nil {
		t.Fatal(err)
	}
	m, err := MoveHeldDropsToLoot(inv, w)
	if err != nil {
		t.Fatal(err)
	}
	if m != (database.HeldMoved{Rows: 5, Tables: 2, Binds: 5}) {
		t.Errorf("moved %+v, want 5 rows, the sword's and the shield's tables, 5 bindings", m)
	}
	type bind struct {
		name, table string
		chance      float64
	}
	var got []bind
	rows, err := db.Query(`SELECT npc_name, tablename, chance FROM npcloot WHERE source = 'npcheld' ORDER BY npc_name, tablename`)
	if err != nil {
		t.Fatal(err)
	}
	for rows.Next() {
		var b bind
		if err := rows.Scan(&b.name, &b.table, &b.chance); err != nil {
			t.Fatal(err)
		}
		got = append(got, b)
	}
	rows.Close()
	sword, shield := database.HeldLootTable(ratesSword, database.NPCHeldPrimary), database.HeldLootTable(ratesBuckler, database.NPCHeldShield)
	want := []bind{{"#8002", sword, 50}, {"#8004", sword, 50}, {"guard zlan", sword, 100}, {"guard zlan", shield, 100}, {"vallon zek", sword, 100}}
	if !slices.Equal(got, want) {
		t.Errorf("npcloot %+v, want %+v", got, want)
	}
	var left, moved int
	db.QueryRow(`SELECT COUNT(*) FROM npcheld`).Scan(&left)
	db.QueryRow(`SELECT COUNT(*) FROM npcheld_moved`).Scan(&moved)
	if left != 0 || moved != 5 {
		t.Errorf("npcheld %d rows left, %d moved; want 0 and 5", left, moved)
	}
	if again, err := MoveHeldDropsToLoot(inv, w); err != nil || again != (database.HeldMoved{}) {
		t.Errorf("a second start moved %+v (%v)", again, err)
	}
	// and they drop as often as they did: always off Vallon and the guard, half the time off a scout
	// holding a hammer, never off one holding nothing nor off Tak
	rate := func(id entity.EntityID, item int, kills int) float64 {
		npc := w.NPCByID(id)
		hits := 0
		for seed := uint64(1); seed <= uint64(kills); seed++ {
			items, _ := corpseLoot(h, npc, seed)
			if slices.ContainsFunc(items, func(e database.CharInventoryEntry) bool { return e.Pattern.PatternID == item }) {
				hits++
			}
		}
		return float64(hits) / float64(kills)
	}
	for _, c := range []struct {
		id         entity.EntityID
		item       int
		want, slop float64
	}{
		{8001, ratesSword, 1, 0}, {8006, ratesSword, 1, 0}, {8006, ratesBuckler, 1, 0},
		{8002, ratesSword, 0.5, 0.04}, {8004, ratesSword, 0.5, 0.04},
		{8003, ratesSword, 0, 0}, {8005, ratesFang, 0, 0},
	} {
		if got := rate(c.id, c.item, 2000); math.Abs(got-c.want) > c.slop {
			t.Errorf("row %d drops record %d on %.3f of kills, want %.2f", c.id, c.item, got, c.want)
		}
	}
}
