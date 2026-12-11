package entity

import (
	"log"
	"slices"
	"time"

	"github.com/eqoa/server/internal/database"
)

// spawnlook.go — a monster shows the weapons and shield its spawn's loot holds
// (jibrish, 2026-12-07: "mobs should set their loot on spawn not death from
// their regular loot tables with regular chances IF that happens to roll a
// weapon, they should equip it, unless hard coded to always display another
// graphic. The graphic should never determine what loot a mob has ... If they
// dont roll anything the mob can display it uses the regular mob model. This
// should in NO WAY generate extra loot, or higher drop chances").
//
// Which creatures: a monster whose kit its spawn rolls (heldgear.go's
// armSpawnLocked). Every other keeps the look it has: its look is hard coded
// (a named one, a loot profile's, a town guard, a rare, an NPC, a pet, a copy, a
// dungeon's creature). And, since 2026-12-11 (Garrak, ticket 4406: "requires something to have been
// set there in that slot as equippable in the base NPC definition for it to appear there. It should
// be equipped for that respawn regardless"), one whose row leaves a hand empty (heldOpenLocked), a
// named one's too when its row holds nothing at all: on a body that holds items on the disc
// (BodySwings' Holds), never wildlife (a wolf never waves a sword). Those are tens of thousands, so
// at a start they are asked for only as a player comes near (askSpawnLootNear), and a roll that
// shows nothing is let go: their corpse rolls it again by the same dice.
//
// When: at each such spawn (ArmNPCs at the start, respawnNPCLocked after a
// death) it asks for its spawn's loot (askSpawnLootLocked). The roll reads the
// database, so it is never made under the World's lock: a roller (RunSpawnLoot,
// one goroutine) takes the asks, rolls each with the roll the handlers give it
// (handlers/spawnloot.go: the very roll a corpse made at its first opening, by
// the same dice of the spawn, spawnloot.go), and keeps it on the creature for
// this spawn (SpawnLootOf): its corpse holds that, whatever the tables say by
// its death. A creature killed before its roll was kept, or made anew since (a
// GM's edit), rolls at its corpse's first opening as before: the same dice,
// the same items. The look is read off the loot and never the other way:
// nothing is added to the loot, taken from it or rolled again for it.
//
// The look: each hand its row holds something in (its kit) shows the first
// piece of the loot that fits that hand (lootHandFits): the primary a melee
// weapon, a two-hander freeing the other hand and the arm; the secondary a
// one-handed weapon, or a bow of its kit's kind where its kit's is a bow; the
// arm a shield. A hand keeps its kit's attack type, the swing its body is known
// to have on a PS2 (a one-handed slash's for a hand its row holds nothing in, as any
// unlisted weapon's: npcHandTypes); only the model changes, as an item's look. A hand the loot
// fills nothing of shows what its kit's roll gave it (heldgear.go): the
// creature's look as it was. A creature that shows a piece swings as one that
// carries one (rounds.go reads what it carries), as with its kit's.
//
// A respawn waits out of view until its roll is kept (at most spawnLootHold,
// while a roller runs), so no client sees it change hands. A keep restart
// carries what each shows (KeptNPC's Loot, keepnpc.go); the roller rolls its
// spawn again with the dice the restart carried (LootSeeds), the same loot.

// SpawnLoot is one spawn's loot: what its corpse holds, its coins too.
type SpawnLoot struct {
	Items []database.CharInventoryEntry
	Tunar int
}

// SpawnLootRoll rolls a spawn's loot (handlers' RollSpawnLoot). npc is a copy
// of the creature as it stands, taken under the World's lock; the roll runs
// without it.
type SpawnLootRoll func(npc *NPC) SpawnLoot

// spawnLootHold is how long a respawn waits out of view for its roll at most.
const spawnLootHold = time.Second

// spawnLootBatch is how many asks the roller takes at a time.
const spawnLootBatch = 8

// spawnLootSaid is how many rolls in a row are said in the log.
const spawnLootSaid = 64

// spawnLootNear is how near a player a creature with an empty hand asks for its loot, and
// spawnLootLook how often the roller looks for them.
const (
	spawnLootNear = 400
	spawnLootLook = 2 * time.Second
)

// spawnLootAsk is a creature's ask for this spawn's loot, kept on it (NPC's
// lootAsk): one made anew or asked again answers to no older roll.
type spawnLootAsk struct {
	// gen is the spawn the roll is of (its spawnGen as the roller took it)
	gen uint32
	// loot is the roll, nil until kept
	loot *SpawnLoot
	// held: the ask holds the creature out of view until hold, its HiddenUntil
	// before being before
	held         bool
	hold, before time.Time
}

// spawnLootState is the creatures waiting for their roll and the roller.
type spawnLootState struct {
	// asks are the creatures waiting, true for a respawn held out of view: those
	// are rolled first, ahead of a start's every monster
	asks map[EntityID]bool
	wake chan struct{}
	on   bool // a roller runs: a respawn waits out of view for it
}

// wakeLocked is the roller's bell, made at its first use. Must be called with
// the lock held (write).
func (s *spawnLootState) wakeLocked() chan struct{} {
	if s.wake == nil {
		s.wake = make(chan struct{}, 1)
	}
	return s.wake
}

// askSpawnLootLocked asks for npc's spawn's loot (the file's doc), held out of
// view meanwhile when hold and a roller runs. Must be called with the lock held.
func (w *World) askSpawnLootLocked(npc *NPC, hold bool) {
	a := &spawnLootAsk{gen: npc.spawnGen}
	if hold && w.spawnLoot.on {
		now := time.Now()
		if until := now.Add(spawnLootHold); until.After(npc.HiddenUntil) {
			a.held, a.hold, a.before = true, until, npc.HiddenUntil
			npc.HiddenUntil = until
		}
	}
	npc.lootAsk = a
	if w.spawnLoot.asks == nil {
		w.spawnLoot.asks = map[EntityID]bool{}
	}
	w.spawnLoot.asks[npc.ServerID] = a.held
	select {
	case w.spawnLoot.wakeLocked() <- struct{}{}:
	default:
	}
}

// RunSpawnLoot is the roller (the file's doc): it rolls the asks with roll
// until stop closes. Start it once the world is whole and a keep restart's file
// read (RestoreNPCs, RestoreLootSeeds), the asks of ArmNPCs waiting.
func (w *World) RunSpawnLoot(roll SpawnLootRoll, stop <-chan struct{}) {
	w.mu.Lock()
	w.spawnLoot.on = true
	wake := w.spawnLoot.wakeLocked()
	w.mu.Unlock()
	defer func() {
		w.mu.Lock()
		w.spawnLoot.on = false
		w.mu.Unlock()
	}()
	// a run of many (a start's every monster) is said once in the log, as it ends
	rolled, since := 0, time.Now()
	look := time.NewTicker(spawnLootLook)
	defer look.Stop()
	for {
		select {
		case <-stop:
			return
		case <-look.C:
			w.askSpawnLootNear()
		default:
		}
		if n := w.rollSpawnLoot(roll, spawnLootBatch); n > 0 {
			if rolled == 0 {
				since = time.Now()
			}
			rolled += n
			continue // more may wait
		}
		if rolled >= spawnLootSaid {
			log.Printf("Loot: rolled %d spawns' loot for their looks in %v", rolled, time.Since(since).Round(time.Millisecond))
		}
		rolled = 0
		select {
		case <-stop:
			return
		case <-wake:
		case <-look.C:
			w.askSpawnLootNear()
		}
	}
}

// askSpawnLootNear asks for the loot of each creature near a player whose hands its row leaves
// empty and whose spawn has not asked (the file's doc).
func (w *World) askSpawnLootNear() {
	w.mu.Lock()
	defer w.mu.Unlock()
	for _, p := range w.Players {
		for _, id := range w.SpatialIndex.QueryRadius(p.X, p.Z, spawnLootNear) {
			npc := w.NPCs[id]
			if npc != nil && npc.lootAsk == nil && !npc.Dead && npc.World == p.World && w.heldOpenLocked(npc) != 0 {
				w.askSpawnLootLocked(npc, false)
			}
		}
	}
}

// heldOpenLocked is the hands npc's row holds nothing in that its spawn's loot may fill (the file's
// doc). Must be called with the lock held.
func (w *World) heldOpenLocked(npc *NPC) uint8 {
	open := (heldPrimary | heldSecondary | heldShield) &^ npc.kitPieces()
	if open == 0 || !npc.bodyHolds() {
		return 0
	}
	r := w.heldRulesLocked()
	if w.heldExemptLocked(npc, r) || npc.kit.any() && w.heldFixedLocked(npc, r) {
		return 0
	}
	if _, wild := w.wildlifeLocked(npc); wild {
		return 0
	}
	switch npc.kit.PrimaryType {
	case 2, 4, 6: // both hands on its own
		return 0
	}
	return open
}

// bodyHolds reports npc's body one that holds items, off the disc (critswing.go).
func (n *NPC) bodyHolds() bool {
	m := bodySwings.Load()
	return m != nil && (*m)[uint32(n.ModelID)].Holds
}

// lootHandType is the attack type of a hand that shows a piece of loot: its kit's, or a one-handed
// slash's where its kit holds nothing.
func lootHandType(kit int, t byte) byte {
	if kit == 0 {
		return 1
	}
	return t
}

// spawnLootJob is one ask the roller took: the creature, its ask and its copy.
type spawnLootJob struct {
	id   EntityID
	ask  *spawnLootAsk
	npc  NPC
	loot SpawnLoot
}

// rollSpawnLoot rolls at most limit asks, the lock let go meanwhile, and keeps
// each roll on its creature while it is still that spawn's: it reports how many
// it took.
func (w *World) rollSpawnLoot(roll SpawnLootRoll, limit int) int {
	w.mu.Lock()
	jobs := make([]spawnLootJob, 0, min(limit, len(w.spawnLoot.asks)))
	for _, held := range []bool{true, false} { // the respawns waiting out of view first
		for id, h := range w.spawnLoot.asks {
			if len(jobs) == limit {
				break
			}
			if h != held {
				continue
			}
			delete(w.spawnLoot.asks, id)
			npc := w.NPCs[id]
			if npc == nil || npc.lootAsk == nil || npc.lootAsk.loot != nil || npc.Dead {
				continue // gone, made anew, rolled, or dead: its corpse rolls at its opening
			}
			npc.lootAsk.gen = npc.spawnGen // the spawn it stands as now (a keep restart's file read since)
			j := spawnLootJob{id: id, ask: npc.lootAsk, npc: *npc}
			// rolled as its own spawn's: a charm (a keep restart's, put back before the roller
			// starts) is no part of its loot, which its corpse holds once the charm is gone
			j.npc.Owner, j.npc.Charm = 0, nil
			jobs = append(jobs, j)
		}
	}
	w.mu.Unlock()
	if len(jobs) == 0 {
		return 0
	}
	for i := range jobs {
		jobs[i].loot = roll(&jobs[i].npc)
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	for i := range jobs {
		j := &jobs[i]
		npc := w.NPCs[j.id]
		if npc == nil || npc.lootAsk != j.ask || npc.spawnGen != j.ask.gen {
			continue // another spawn by now, or made anew
		}
		loot := j.loot
		j.ask.loot = &loot
		if !npc.Dead {
			w.showSpawnLootLocked(npc, loot.Items)
			if npc.lootShown == 0 && !npc.kit.any() {
				j.ask.loot = nil // nothing to show: its corpse rolls the same
			}
		}
		if j.ask.held && npc.HiddenUntil.Equal(j.ask.hold) {
			npc.HiddenUntil = j.ask.before // in view now, as it would have been
		}
		j.ask.held = false
	}
	return len(jobs)
}

// SpawnLootOf is npc's loot as its spawn rolled it (the file's doc), a copy;
// false when it has none kept for the spawn it is (none asked, not rolled yet,
// or made anew since).
func (w *World) SpawnLootOf(npc *NPC) (SpawnLoot, bool) {
	if npc == nil {
		return SpawnLoot{}, false
	}
	w.mu.RLock()
	defer w.mu.RUnlock()
	a := npc.lootAsk
	if a == nil || a.loot == nil || a.gen != npc.spawnGen {
		return SpawnLoot{}, false
	}
	return SpawnLoot{Items: slices.Clone(a.loot.Items), Tunar: a.loot.Tunar}, true
}

// showSpawnLootLocked shows on npc's hands the pieces of items that fit them
// (the file's doc), a hand the loot fills nothing of as its kit's roll left
// it. Must be called with the lock held.
func (w *World) showSpawnLootLocked(npc *NPC, items []database.CharInventoryEntry) {
	npc.unshowLoot() // what it showed of a roll before (a keep restart's file): rolled again
	if !npc.carriesOfKit() {
		return // something else set its hands (a pet's look): not the loot's
	}
	mine := npc.kitPieces() | w.heldOpenLocked(npc)
	under := npc.unarmed() // its kit's roll's empty hands, put back when the loot is put away
	defer func() { npc.lootWithout = under & npc.lootShown }()
	used := make([]bool, len(items))
	pick := func(fits func(p *database.ItemPatternRecord) bool) *database.ItemPatternRecord {
		for i := range items {
			if p := &items[i].Pattern; !used[i] && p.Model != 0 && fits(p) {
				used[i] = true
				return p
			}
		}
		return nil
	}
	twoHanded := false
	if mine&heldPrimary != 0 {
		t := lootHandType(npc.kit.Primary, npc.kit.PrimaryType)
		if p := pick(func(p *database.ItemPatternRecord) bool { return lootHandFits(p, t, true) }); p != nil {
			npc.PrimaryWeapon, npc.PrimaryType = heldModel(p), t
			npc.lootShown |= heldPrimary
			twoHanded = p.EquipSlot == database.ItemSlotTwoHand
		}
	}
	if twoHanded {
		// both hands on it: nothing else held
		if npc.kit.Secondary != 0 {
			npc.SecondaryWeapon, npc.SecondaryType = 0, 0
			npc.lootShown |= heldSecondary
		}
		if npc.kit.Shield != 0 {
			npc.Shield = 0
			npc.lootShown |= heldShield
		}
		return
	}
	if mine&heldSecondary != 0 {
		t := lootHandType(npc.kit.Secondary, npc.kit.SecondaryType)
		if p := pick(func(p *database.ItemPatternRecord) bool { return lootHandFits(p, t, false) }); p != nil {
			npc.SecondaryWeapon, npc.SecondaryType = heldModel(p), t
			npc.lootShown |= heldSecondary
		}
	}
	if mine&heldShield != 0 && (npc.kit.Shield != 0 || npc.SecondaryWeapon == 0) {
		if p := pick(func(p *database.ItemPatternRecord) bool { return p.EquipSlot == database.ItemSlotShield }); p != nil {
			npc.Shield = heldModel(p)
			npc.lootShown |= heldShield
		}
	}
}

// heldModel is a record's look as an npcs row holds one (a DictID written
// signed: npcs.primary_weapon), whichever way the catalog wrote it.
func heldModel(p *database.ItemPatternRecord) int { return int(int32(uint32(p.Model))) }

// unshowLoot puts back in the hands a spawn's loot set what its kit's roll
// gave them: its kit's piece, or nothing where the roll left the hand empty.
func (n *NPC) unshowLoot() {
	if n.lootShown == 0 {
		return
	}
	n.carryKit((n.unarmed() &^ n.lootShown) | n.lootWithout)
	n.lootShown, n.lootWithout = 0, 0
}

// keptUnarmed is the pieces of its kit npc's spawn's roll left it without, as
// a keep restart carries them (KeptNPC's Unarmed): a hand its loot shows
// something in, or emptied, counted as that roll left it.
func (n *NPC) keptUnarmed() uint8 {
	return (n.unarmed() &^ n.lootShown) | n.lootWithout
}

// lootHandFits reports a piece of loot a hand whose kit swings kitType may
// show: where the kit's is a bow, a crossbow or a thrown weapon, a ranged one
// of that kind; else, in the primary any melee weapon (either hand's, the
// primary's, a two-hander), in the secondary one either hand may hold. A held
// item (a wand, a book), a shield, armour and the rest never.
func lootHandFits(p *database.ItemPatternRecord, kitType byte, primary bool) bool {
	switch kitType {
	case 7, 9, 10:
		return p.EquipSlot == database.ItemSlotRanged && byte(p.AttackType) == kitType
	}
	if primary {
		switch p.EquipSlot {
		case database.ItemSlotEitherHand, database.ItemSlotPrimary, database.ItemSlotTwoHand:
			return true
		}
		return false
	}
	return p.EquipSlot == database.ItemSlotEitherHand
}

// KeptLootLook is what a creature's hands show of its spawn's loot, as a keep
// restart carries it: the hands it set (heldPrimary ...) and the models of the
// primary, the secondary and the shield.
type KeptLootLook struct {
	Hands  uint8  `json:"hands"`
	Models [3]int `json:"models"`
}

// keptLootLook is what npc's hands show of its loot, nil for nothing.
func (n *NPC) keptLootLook() *KeptLootLook {
	if n.lootShown == 0 {
		return nil
	}
	return &KeptLootLook{Hands: n.lootShown, Models: [3]int{n.PrimaryWeapon, n.SecondaryWeapon, n.Shield}}
}

// restoreLootLook shows on npc what a keep restart's file says its hands showed
// of its loot, each hand its kit's attack type (lootHandType's where it holds nothing); unarmed is the file's Unarmed (what its kit's roll left empty).
func (n *NPC) restoreLootLook(k *KeptLootLook, unarmed uint8) bool {
	if k == nil || k.Hands == 0 {
		return false
	}
	n.unshowLoot()
	if !n.carriesOfKit() {
		return false
	}
	hand := k.Hands
	if !n.bodyHolds() {
		hand &= n.kitPieces()
	}
	if hand&heldPrimary != 0 {
		n.PrimaryWeapon, n.PrimaryType = k.Models[0], lootHandType(n.kit.Primary, n.kit.PrimaryType)
		if k.Models[0] == 0 {
			n.PrimaryType = 0
		}
	}
	if hand&heldSecondary != 0 {
		n.SecondaryWeapon, n.SecondaryType = k.Models[1], lootHandType(n.kit.Secondary, n.kit.SecondaryType)
		if k.Models[1] == 0 {
			n.SecondaryType = 0
		}
	}
	if hand&heldShield != 0 {
		n.Shield = k.Models[2]
	}
	n.lootShown, n.lootWithout = hand, unarmed&hand
	return hand != 0
}

// HeldCarry is a row standing as a creature of a name: whether its row holds
// something in a hand, and its chance (percent) a spawn carries it (100: it
// always does; heldgear.go; 0 with held gear off, when no corpse dropped
// anything it held).
type HeldCarry struct {
	Row     EntityID
	Holds   bool
	Chance  float64
	Dungeon bool // it stands in an instanced dungeon's world (lootNames rolls its row's tables alone there)
}

// HeldCarries is, for each name whose key (database.NPCClassKey) keys names,
// every row standing as a creature of it, by row, for each hand
// (database.NPCHeldPrimary, NPCHeldSecondary, NPCHeldShield): what table
// npcheld's drop of that hand came to, a spawn at a time (handlers/spawnloot.go
// moves those rows into loot rows at the same chances). One pass over the
// world. Call it after ArmNPCs.
func (w *World) HeldCarries(names map[string]bool) map[string][3][]HeldCarry {
	w.mu.Lock() // not RLock: a guard's test notes its verdict on it
	defer w.mu.Unlock()
	r := w.heldRulesLocked()
	out := map[string][3][]HeldCarry{}
	for _, npc := range w.NPCs {
		if npc.Temporary || npc.Owner != 0 {
			continue
		}
		key := database.NPCClassKey(npc.Name)
		if !names[key] {
			continue
		}
		hands := out[key]
		whole, ch := true, HeldChance{}
		if r.On {
			whole, ch = w.heldKeepsWholeLocked(npc, r)
		}
		for hand, model := range [3]int{npc.kit.Primary, npc.kit.Secondary, npc.kit.Shield} {
			c := HeldCarry{Row: npc.ServerID, Holds: model != 0, Dungeon: IsDungeonWorld(npc.World)}
			if c.Holds && r.On { // held gear off: no corpse dropped what it held
				c.Chance = 100
				if !whole {
					c.Chance = ch.Weapon
					if hand == database.NPCHeldShield {
						c.Chance = ch.Shield
					}
				}
				c.Chance = min(max(c.Chance, 0), 100)
			}
			hands[hand] = append(hands[hand], c)
		}
		out[key] = hands
	}
	for key, hands := range out {
		for i := range hands {
			slices.SortFunc(hands[i], func(a, b HeldCarry) int { return int(a.Row) - int(b.Row) })
		}
		out[key] = hands
	}
	return out
}
