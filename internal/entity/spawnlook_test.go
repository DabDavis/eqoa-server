package entity

import (
	"slices"
	"testing"
	"time"

	"github.com/eqoa/server/internal/database"
)

// A monster shows the weapons and shield its spawn's loot holds (spawnlook.go):
// each in a hand its row holds something in, a two-hander freeing the others, a
// held item and armour never; the hard-coded looks kept; the loot kept exactly
// as rolled, the look adding or taking nothing; a respawn out of view until its
// roll; a roll of another spawn, or of a creature made anew, thrown away; a keep
// restart carrying the look.

const (
	lootSwordLook  = 0x0A0A0A01
	lootShieldLook = 0x0A0A0A02
	lootAxeLook    = 0x0A0A0A03 // a two-hander
	lootWandLook   = 0x0A0A0A04
	lootHelmLook   = 0x0A0A0A05
	lootBowLook    = 0x0A0A0A06
	lootBigLook    = -0x5A5A5A5A // a model past 2^31, written signed
)

// lootItem is a corpse record of one item worn in slot, of model.
func lootItem(id, slot int, model int64, attack int) database.CharInventoryEntry {
	return database.CharInventoryEntry{StackLeft: 1, Pattern: database.ItemPatternRecord{PatternID: id, ItemName: "item",
		EquipSlot: slot, Model: model, AttackType: attack}}
}

var (
	lootSword  = lootItem(9001, database.ItemSlotPrimary, lootSwordLook, 1)
	lootSword2 = lootItem(9002, database.ItemSlotEitherHand, lootSwordLook+0x10, 1)
	lootShield = lootItem(9003, database.ItemSlotShield, lootShieldLook, 0)
	lootAxe    = lootItem(9004, database.ItemSlotTwoHand, lootAxeLook, 2)
	lootWand   = lootItem(9005, database.ItemSlotHeld, lootWandLook, 0)
	lootHelm   = lootItem(9006, 1, lootHelmLook, 0)
	lootBow    = lootItem(9007, database.ItemSlotRanged, lootBowLook, 7)
	lootBig    = lootItem(9008, database.ItemSlotEitherHand, int64(uint32(0xA5A5A5A6)), 1)
	lootFang   = lootItem(9009, 0, 0, 0)
)

// lootRoll is a roll giving each name its items, counting what it rolled.
type lootRoll struct {
	by    map[string][]database.CharInventoryEntry
	calls map[EntityID]int
}

func (r *lootRoll) roll(npc *NPC) SpawnLoot {
	if r.calls == nil {
		r.calls = map[EntityID]int{}
	}
	r.calls[npc.ServerID]++
	return SpawnLoot{Items: slices.Clone(r.by[npc.Name]), Tunar: 7}
}

func TestASpawnShowsTheWeaponsItsLootRolled(t *testing.T) {
	rules := DefaultHeldGear
	rules.Default = HeldChance{Weapon: 100, Shield: 100} // every kit carried: the loot's alone changes it
	rules.Profiles = map[string]bool{"gnoll boss": true}
	rows := []heldRow{
		{601, "gnoll scout", 0, heldSword, heldAxe, heldShieldModel}, // sword, shield
		{602, "gnoll pawn", 0, heldSword, 0, heldShieldModel},        // a two-hander: frees the arm
		{603, "gnoll runt", 0, heldSword, 0, 0},                      // a shield rolled, no arm to show it
		{604, "gnoll caster", 0, heldSword, 0, 0},                    // a wand and a helm: never shown
		{605, "gnoll pup", 0, heldSword, 0, heldShieldModel},         // nothing it can show: its kit's look
		{606, "Gorvak One-Eye", 0, heldSword, 0, heldShieldModel},    // named: hard coded
		{607, "gnoll boss", 0, heldSword, 0, heldShieldModel},        // a loot profile's: hard coded
		{608, "Merchant Bob", 0x81, heldSword, 0, 0},                 // an NPC: hard coded
		{609, "wolf", 0, 0, 0, 0},                                    // holds nothing: never shows a sword
		{610, "gnoll twin", 0, heldSword, heldAxe, 0},                // two blades: one a hand
		{611, "gnoll archer", 0, heldSword, heldAxe, 0},              // its bow hand takes a bow of its kind
		{612, "gnoll elder", 0, heldSword, 0, 0},                     // a model written past 2^31
	}
	w := heldWorld(t, rules, rows, 3)
	w.mu.Lock()
	w.NPCs[611].kit.SecondaryType, w.NPCs[611].SecondaryType = 7, 7
	w.mu.Unlock()
	r := &lootRoll{by: map[string][]database.CharInventoryEntry{
		"gnoll scout":    {lootFang, lootSword, lootShield},
		"gnoll pawn":     {lootAxe, lootShield},
		"gnoll runt":     {lootShield},
		"gnoll caster":   {lootWand, lootHelm},
		"gnoll pup":      {lootFang},
		"Gorvak One-Eye": {lootSword2, lootShield},
		"gnoll boss":     {lootSword2},
		"Merchant Bob":   {lootSword2},
		"wolf":           {lootSword},
		"gnoll twin":     {lootSword, lootSword2},
		"gnoll archer":   {lootSword2, lootBow},
		"gnoll elder":    {lootBig},
	}}
	if n := w.rollSpawnLoot(r.roll, 100); n != 8 {
		t.Errorf("rolled %d spawns, want the eight monsters that roll their kits (%v)", n, r.calls)
	}
	want := map[EntityID][3]int{
		601: {lootSwordLook, heldAxe, lootShieldLook},
		602: {lootAxeLook, 0, 0},
		603: {heldSword, 0, 0},
		604: {heldSword, 0, 0},
		605: {heldSword, 0, heldShieldModel},
		606: {heldSword, 0, heldShieldModel},
		607: {heldSword, 0, heldShieldModel},
		608: {heldSword, 0, 0},
		609: {0, 0, 0},
		610: {lootSwordLook, lootSwordLook + 0x10, 0},
		611: {lootSwordLook + 0x10, lootBowLook, 0},
		612: {lootBigLook, 0, 0},
	}
	w.mu.RLock()
	defer w.mu.RUnlock()
	for id, look := range want {
		n := w.NPCs[id]
		if got := carried(n); got != look {
			t.Errorf("%s shows %08X, want %08X", n.Name, got, look)
		}
		// a hand keeps its kit's swing: only the model is the loot's
		if n.PrimaryWeapon != 0 && n.PrimaryType != n.kit.PrimaryType {
			t.Errorf("%s swings type %d in its primary, its kit's is %d", n.Name, n.PrimaryType, n.kit.PrimaryType)
		}
		if n.SecondaryWeapon != 0 && n.SecondaryType != n.kit.SecondaryType {
			t.Errorf("%s swings type %d in its secondary, its kit's is %d", n.Name, n.SecondaryType, n.kit.SecondaryType)
		}
		if n.SecondaryWeapon == 0 && n.SecondaryType != 0 {
			t.Errorf("%s holds nothing in its secondary but swings type %d", n.Name, n.SecondaryType)
		}
		// and its loot is the roll, the look adding nothing and taking nothing
		w.mu.RUnlock()
		l, ok := w.SpawnLootOf(n)
		w.mu.RLock()
		if r.calls[id] == 0 {
			if ok {
				t.Errorf("%s keeps a loot it never rolled", n.Name)
			}
			continue
		}
		if !ok || !slices.EqualFunc(l.Items, r.by[n.Name], func(a, b database.CharInventoryEntry) bool { return a.Pattern.PatternID == b.Pattern.PatternID }) || l.Tunar != 7 {
			t.Errorf("%s keeps %+v (%v), want its roll %v", n.Name, l, ok, r.by[n.Name])
		}
	}
}

// What a spawn shows is its own loot's: the next spawn puts it away and rolls
// anew; a roll come back for a spawn gone, or for a creature made anew, is
// thrown away; a creature killed before its roll keeps no loot (its corpse rolls
// at its opening, by the same dice).
func TestASpawnsLookIsItsOwnLoots(t *testing.T) {
	rules := DefaultHeldGear
	rules.Default = HeldChance{Weapon: 100, Shield: 100}
	w := heldWorld(t, rules, []heldRow{{701, "gnoll scout", 0, heldSword, 0, heldShieldModel}}, 5)
	r := &lootRoll{by: map[string][]database.CharInventoryEntry{"gnoll scout": {lootSword}}}
	w.rollSpawnLoot(r.roll, 10)
	npc := w.NPCs[701]
	if got := carried(npc); got != [3]int{lootSwordLook, 0, heldShieldModel} {
		t.Fatalf("first spawn shows %08X", got)
	}
	// it dies and comes back: its kit's look again, out of view until its new roll
	w.spawnLoot.on = true
	w.mu.Lock()
	npc.Dead, npc.HP, npc.DeathTime = true, 0, time.Now()
	w.respawnNPCLocked(npc)
	w.mu.Unlock()
	if got := carried(npc); got != [3]int{heldSword, 0, heldShieldModel} {
		t.Errorf("a new spawn before its roll shows %08X, want its kit's look", got)
	}
	if !npc.hiddenAt(time.Now()) || npc.HiddenUntil.After(time.Now().Add(spawnLootHold+time.Second)) {
		t.Errorf("a new spawn waiting for its roll is held until %v, want out of view at most %v", npc.HiddenUntil, spawnLootHold)
	}
	if _, ok := w.SpawnLootOf(npc); ok {
		t.Error("a new spawn keeps its last spawn's loot")
	}
	r.by["gnoll scout"] = []database.CharInventoryEntry{lootShield}
	w.rollSpawnLoot(r.roll, 10)
	if got := carried(npc); got != [3]int{heldSword, 0, lootShieldLook} {
		t.Errorf("second spawn shows %08X, want its own loot's shield and its kit's sword", got)
	}
	if npc.hiddenAt(time.Now()) {
		t.Errorf("rolled, it is still out of view until %v", npc.HiddenUntil)
	}
	// a roll taken, then the creature made anew (a GM's edit) before it came back
	w.mu.Lock()
	npc.Dead, npc.DeathTime = true, time.Now()
	w.respawnNPCLocked(npc)
	ask := npc.lootAsk
	w.mu.Unlock()
	stale := func(n *NPC) SpawnLoot {
		w.mu.Lock()
		npc.lootAsk = nil // made anew meanwhile
		npc.unshowLoot()
		w.mu.Unlock()
		return SpawnLoot{Items: []database.CharInventoryEntry{lootSword}}
	}
	w.rollSpawnLoot(stale, 10)
	if got := carried(npc); got != [3]int{heldSword, 0, heldShieldModel} || ask.loot != nil {
		t.Errorf("a roll for a creature made anew was kept: shows %08X", got)
	}
	// killed before its roll: nothing kept, nothing shown
	w.mu.Lock()
	w.askSpawnLootLocked(npc, false)
	npc.Dead = true
	w.mu.Unlock()
	before := r.calls[701]
	w.rollSpawnLoot(r.roll, 10)
	if r.calls[701] != before {
		t.Error("a dead creature's spawn was rolled for its look")
	}
	if _, ok := w.SpawnLootOf(npc); ok {
		t.Error("a creature killed before its roll keeps a loot")
	}
}

// A keep restart carries what each creature's hands show of its loot: the
// restored creature shows it at once, before the roller rolls it again.
func TestASpawnsLootLookKeptOverARestart(t *testing.T) {
	rules := DefaultHeldGear
	rules.Default = HeldChance{Weapon: 100, Shield: 100}
	rows := []heldRow{
		{801, "gnoll scout", 0, heldSword, 0, heldShieldModel},
		{802, "gnoll pawn", 0, heldSword, 0, heldShieldModel},
		{803, "gnoll pup", 0, heldSword, 0, heldShieldModel},
	}
	w := heldWorld(t, rules, rows, 11)
	r := &lootRoll{by: map[string][]database.CharInventoryEntry{
		"gnoll scout": {lootSword}, "gnoll pawn": {lootAxe}, "gnoll pup": {lootFang}}}
	w.rollSpawnLoot(r.roll, 10)
	kept := w.KeepNPCs()
	byID := map[uint32]KeptNPC{}
	for _, k := range kept {
		byID[k.ID] = k
	}
	if k := byID[801]; k.Loot == nil || k.Loot.Hands != heldPrimary || k.Loot.Models[0] != lootSwordLook {
		t.Errorf("801's file: %+v", k.Loot)
	}
	if k := byID[802]; k.Loot == nil || k.Loot.Hands != heldPrimary|heldShield || k.Loot.Models != [3]int{lootAxeLook, 0, 0} {
		t.Errorf("802's file: %+v", k.Loot)
	}
	if _, ok := byID[803]; ok {
		t.Errorf("803 shows nothing of its loot and differs in nothing from its row, but is kept: %+v", byID[803])
	}
	w2 := heldWorld(t, rules, rows, 99)
	res := w2.RestoreNPCs(kept)
	if res.LootLook != 2 {
		t.Errorf("%d restored showing their loot, want 2 (%s)", res.LootLook, res)
	}
	for id, want := range map[EntityID][3]int{801: {lootSwordLook, 0, heldShieldModel}, 802: {lootAxeLook, 0, 0}, 803: {heldSword, 0, heldShieldModel}} {
		if got := carried(w2.NPCs[id]); got != want {
			t.Errorf("%d after the restart shows %08X, want %08X", id, got, want)
		}
	}
	// the roller rolls the same spawn again (the same dice carried): the same look
	w2.rollSpawnLoot(r.roll, 10)
	for id, want := range map[EntityID][3]int{801: {lootSwordLook, 0, heldShieldModel}, 802: {lootAxeLook, 0, 0}} {
		if got := carried(w2.NPCs[id]); got != want {
			t.Errorf("%d rolled again shows %08X, want %08X", id, got, want)
		}
	}
}

// What table npcheld's drop of a hand came to a spawn: always for a creature
// whose look is fixed, at the monster's roll's chance else, nothing for a row
// holding nothing there; with held gear off, nothing (no corpse dropped one).
func TestHeldCarriesAreTheSpawnRollsChances(t *testing.T) {
	rules := DefaultHeldGear // 50 a weapon, 40 a shield
	rows := []heldRow{
		{901, "Vallon Zek", 0x80, heldSword, 0, 0},
		{902, "rustel minotaur scout", 0, heldSword, 0, heldShieldModel},
		{903, "rustel minotaur scout", 0, 0, 0, 0},
		{904, "rustel minotaur scout", 0, heldSword, 0, 0},
	}
	w := heldWorld(t, rules, rows, 1)
	names := map[string]bool{"vallon zek": true, "rustel minotaur scout": true}
	all := w.HeldCarries(names)
	if len(all) != 2 {
		t.Errorf("carries of %d names, want the two asked", len(all))
	}
	if got := all["vallon zek"][database.NPCHeldPrimary]; len(got) != 1 || !got[0].Holds || got[0].Chance != 100 {
		t.Errorf("Vallon's primary: %+v", got)
	}
	if got := all["vallon zek"][database.NPCHeldShield]; len(got) != 1 || got[0].Holds {
		t.Errorf("Vallon's shield: %+v, want his row holding none", got)
	}
	got := all["rustel minotaur scout"][database.NPCHeldPrimary]
	want := []HeldCarry{{Row: 902, Holds: true, Chance: 50}, {Row: 903}, {Row: 904, Holds: true, Chance: 50}}
	if !slices.Equal(got, want) {
		t.Errorf("the scouts' primaries: %+v, want %+v", got, want)
	}
	if got := all["rustel minotaur scout"][database.NPCHeldShield]; got[0].Chance != 40 || got[1].Holds || got[2].Holds {
		t.Errorf("the scouts' shields: %+v", got)
	}
	off := rules
	off.On = false
	w.SetHeldGear(off)
	if got := w.HeldCarries(names)["vallon zek"][database.NPCHeldPrimary]; got[0].Chance != 0 {
		t.Errorf("held gear off: Vallon's primary %+v, want no chance", got)
	}
}

// A copy of a creature showing its loot (a GM's, a trigger's, a quest's) has
// none of it: its row's whole kit in its hands, no loot kept for its corpse;
// the original keeps its own. A corpse left to lie (corpselinger.go) is the
// creature's: its loot and its look go with it.
func TestACopyHasNoneOfItsOriginalsLoot(t *testing.T) {
	rules := DefaultHeldGear
	rules.Default = HeldChance{Weapon: 100, Shield: 0} // the shield never carried
	w := heldWorld(t, rules, []heldRow{{1001, "gnoll scout", 0, heldSword, 0, heldShieldModel}}, 2)
	r := &lootRoll{by: map[string][]database.CharInventoryEntry{"gnoll scout": {lootSword, lootShield}}}
	w.rollSpawnLoot(r.roll, 10)
	orig := w.NPCs[1001]
	if got := carried(orig); got != [3]int{lootSwordLook, 0, lootShieldLook} {
		t.Fatalf("the original shows %08X", got)
	}
	w.mu.Lock()
	c := w.spawnCopyLocked(orig, 2100, 0, 2100, 0, 0)
	w.mu.Unlock()
	if got := carried(c); got != [3]int{heldSword, 0, heldShieldModel} {
		t.Errorf("a copy shows %08X, want its row's whole kit", got)
	}
	if _, ok := w.SpawnLootOf(c); ok {
		t.Error("a copy keeps its original's loot for its corpse")
	}
	if _, ok := w.SpawnLootOf(orig); !ok {
		t.Error("the original lost its loot to its copy")
	}
	// it dies, and its corpse is left to lie as a copy
	w.mu.Lock()
	orig.Dead, orig.HP, orig.DeathTime = true, 0, time.Now()
	left := w.leaveCorpseLocked(orig)
	w.mu.Unlock()
	if got := carried(left); got != [3]int{lootSwordLook, 0, lootShieldLook} {
		t.Errorf("the corpse left shows %08X, want what its creature showed", got)
	}
	if l, ok := w.SpawnLootOf(left); !ok || len(l.Items) != 2 {
		t.Errorf("the corpse left holds %+v (%v), want its creature's spawn's loot", l, ok)
	}
}

// A creature charmed when its roll is taken (a keep restart puts charms back
// before the roller runs) is rolled as its own spawn: no pet's cut-down roll.
func TestACharmedSpawnRollsAsItself(t *testing.T) {
	rules := DefaultHeldGear
	rules.Default = HeldChance{Weapon: 100, Shield: 100}
	w := heldWorld(t, rules, []heldRow{{1101, "gnoll scout", 0, heldSword, 0, 0}}, 2)
	w.mu.Lock()
	w.NPCs[1101].Owner, w.NPCs[1101].Charm = 77, &charmHold{}
	w.mu.Unlock()
	var owner EntityID
	var charmed bool
	w.rollSpawnLoot(func(n *NPC) SpawnLoot {
		owner, charmed = EntityID(n.Owner), n.Charm != nil
		return SpawnLoot{}
	}, 10)
	if owner != 0 || charmed {
		t.Errorf("rolled with owner %d, charmed %v: want the creature's own spawn", owner, charmed)
	}
	if n := w.NPCs[1101]; n.Owner != 77 || n.Charm == nil {
		t.Error("the roll took the creature's charm away")
	}
}

// A hand its kit's roll left empty is empty again when the loot shown in it is
// put away (the next spawn, a roll again after a keep restart), and a keep
// restart carries it so.
func TestAHandLeftEmptyStaysEmptyUnderItsLoot(t *testing.T) {
	rules := DefaultHeldGear
	rules.Default = HeldChance{Weapon: 100, Shield: 0} // the shield never carried
	w := heldWorld(t, rules, []heldRow{{1201, "gnoll scout", 0, heldSword, 0, heldShieldModel}}, 2)
	npc := w.NPCs[1201]
	if got := carried(npc); got != [3]int{heldSword, 0, 0} {
		t.Fatalf("setup: carries %08X", got)
	}
	w.rollSpawnLoot((&lootRoll{by: map[string][]database.CharInventoryEntry{"gnoll scout": {lootShield}}}).roll, 10)
	if got := carried(npc); got != [3]int{heldSword, 0, lootShieldLook} {
		t.Fatalf("shows %08X, want its loot's shield", got)
	}
	k := w.KeepNPCs()
	if len(k) != 1 || k[0].Unarmed != heldShield || k[0].Loot == nil || k[0].Loot.Hands != heldShield {
		t.Errorf("the file: %+v", k)
	}
	w.mu.Lock()
	npc.unshowLoot()
	w.mu.Unlock()
	if got := carried(npc); got != [3]int{heldSword, 0, 0} {
		t.Errorf("its loot put away, it carries %08X, want its roll's empty arm", got)
	}
	// after a restart: the loot's shield, and under it the empty arm
	w2 := heldWorld(t, rules, []heldRow{{1201, "gnoll scout", 0, heldSword, 0, heldShieldModel}}, 3)
	w2.RestoreNPCs(k)
	n2 := w2.NPCs[1201]
	if got := carried(n2); got != [3]int{heldSword, 0, lootShieldLook} {
		t.Errorf("restored, it shows %08X", got)
	}
	w2.mu.Lock()
	n2.unshowLoot()
	w2.mu.Unlock()
	if got := carried(n2); got != [3]int{heldSword, 0, 0} {
		t.Errorf("restored, its loot put away it carries %08X, want the empty arm", got)
	}
}

// A respawn waiting out of view is rolled before a start's every monster.
func TestARespawnIsRolledFirst(t *testing.T) {
	rules := DefaultHeldGear
	rules.Default = HeldChance{Weapon: 100, Shield: 100}
	var rows []heldRow
	for i := 0; i < 50; i++ {
		rows = append(rows, heldRow{EntityID(1300 + i), "gnoll scout", 0, heldSword, 0, 0})
	}
	w := heldWorld(t, rules, rows, 2) // 50 asks of the start waiting
	w.spawnLoot.on = true
	w.mu.Lock()
	n := w.NPCs[1342]
	n.Dead, n.DeathTime = true, time.Now()
	w.respawnNPCLocked(n)
	w.mu.Unlock()
	r := &lootRoll{by: map[string][]database.CharInventoryEntry{}}
	if got := w.rollSpawnLoot(r.roll, 1); got != 1 || r.calls[1342] != 1 {
		t.Errorf("the first roll took %v, want the respawn 1342", r.calls)
	}
}

// Every pop of a placeholder is a spawn of its own: as its rare or as itself,
// its loot's dice are new each time (a pop of another kind made it with the
// count at 0, so the rare rolled the same loot at every pop).
func TestEachPopOfARareRollsItsOwnLoot(t *testing.T) {
	db := rareDB(t, 40)
	w := rareProcess(t, db)
	w.SetCorpseTimes(time.Millisecond, time.Millisecond)
	hit := false
	rareRand = func(*World) float64 { // a hit, a miss, a hit...: a new kind at every pop
		hit = !hit
		if hit {
			return 0
		}
		return 99
	}
	t.Cleanup(func() { rareRand = func(w *World) float64 { return w.campRand().Float64() * 100 } })
	seeds := map[uint64]string{}
	for i := 0; i < 8; i++ {
		w.mu.Lock()
		w.NPCs[rarePH1].HiddenUntil = time.Time{}
		w.mu.Unlock()
		killAndBack(t, w, rarePH1)
		n := w.NPCs[rarePH1]
		s := w.NPCLootSeed(n)
		if was, seen := seeds[s]; seen {
			t.Fatalf("pop %d (%s) rolls with the dice of an earlier pop (%s)", i+1, n.Name, was)
		}
		seeds[s] = n.Name
	}
}
