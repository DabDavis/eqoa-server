package handlers

import (
	"bytes"
	"errors"
	"fmt"
	"log"
	"math"
	"math/rand"
	"sync"
	"time"

	"github.com/eqoa/pkg/pkg/buffer"
	"github.com/eqoa/server/internal/database"
	"github.com/eqoa/server/internal/entity"
	"github.com/eqoa/server/internal/protocol"
	"github.com/eqoa/server/internal/session"
)

// Looting a corpse, as CLIENT asks for it:
//
//   - 0x0015 {u32 id}, the attack button on a target whose channel carries
//     the corpse bit (ToggleAutoAttack: byte 26's 2, which a creature's
//     channel takes at its death, entity/visibility.go), is the game's way,
//     as the reference server answers it: the corpse opened (HandleLootCorpse). One out
//     of reach is answered corpseTooFar (ours: no record of the reference server's);
//     one that is no corpse, or gone, 0x0085 2.
//   - 0x0004 (InteractWithTarget's default) on a dead NPC opens its corpse too
//     (InteractWithTarget sends nothing for a creature the game shows as
//     attackable, byte 142 2 or 3, so this is not the game's way for those):
//     0x0018, the corpse as a VIItemList (buildLoot), each record keyed by
//     its position. A client not in play answers 0x0016 at once
//     (LootNoWindow).
//   - 0x0019 {u32 key, u32 count} (LootOne 0x00BCB038 → SendLoot(25,
//     m_corpse.GetSlotId(i), ...): the row's KEY, as 0x0018 gave it, never
//     renumbered; windowSlotLocked): that record into the inventory, answered
//     as the game answers it: 0x0019 {u8 POSITION, zigzag} (Msg0019's
//     VIItemList::Get/Took index the rows; Took moves the rest up, keys and
//     all), the record moved in place, the window and its
//     selection left as they are) when that leaves the client's corpse and
//     inventory as the server's (lootInPlaceLocked); else 0x003B and the corpse
//     sent again (0x0016, then 0x0018 while anything is left). CLIENT's 0x0018
//     asserts no corpse is held, so 0x0016 always goes first.
//   - 0x001A, no payload (RequestLootAll): 0x001A back, and CLIENT moves every
//     record it has room for itself (Msg001A 0x00BD98B0: AddItem, then Took on
//     the corpse); the server mirrors that in the database and the list, then
//     closes (0x0016) or sends what is left.
//   - 0x0016, no payload (LootNoWindow): 0x0016 back, which is what makes
//     CLIENT let go of the corpse (HaveCorpse = 0) and leave the window.
//
// A corpse's items are its NPC's npcitem rows (the same table a merchant's
// wares are in), taken when it is first opened after a death and gone with
// the corpse. A corpse is its kill group's to loot, one looter at a time
// (lootrights.go). One with nothing on it opens too, as
// the game's "Empty" (word 641, CLIENT opens the window whatever the count),
// and a corpse whose window closes with nothing left on it goes at once
// (World.ClearCorpse: out of every view, its creature's respawn time running
// from then; F3 20261025-044229); one left with items lies until it decays
// (entity/corpse.go), and every window open on a corpse that goes is closed.
// A corpse already gone answers 0x0085 2, "That entity is not lootable"
// (word 674): the client may show one for a visibility round after.

// corpse is one dead NPC's loot.
type corpse struct {
	emptyOnly bool      // opened just to clear, even if a quest adds a drop later
	died      time.Time // the death it is the loot of
	items     []database.CharInventoryEntry
	tunar     int // its coins until the first opener takes them (corpsecoins.go)
	// opened is whether anyone has looked into it since the death. One no one has
	// is known here all the same when its kill was rolled (a raid's, a group's under
	// need before greed: raidloot.go), and lies as any other (QuestDropsPlaced)
	opened bool
	// raid is its raid's hold on it: rolls, winners, a master looter (raidloot.go);
	// nil for every other corpse
	raid *raidCorpse
	// shares are its No Trade stacks, one to a character (lootshare.go)
	shares []*lootShare
}

// lootState is the corpses and who has which one open.
type lootState struct {
	mu      sync.Mutex
	corpses map[entity.EntityID]*corpse
	open    map[*session.Session]entity.EntityID
	since   map[*session.Session]time.Time // each open window's last opening or take (lootrights.go)
	// keys are the record keys each open window holds, in its order (sentLocked,
	// windowSlotLocked): what a take's key means on that client
	keys  map[*session.Session][]uint32
	drops map[entity.EntityID]*questDrops // loot steps' drops (questloot.go)
	// pending is the deaths (time.Time, by NPC) whose kill the quests have not
	// worked yet: their loot steps' drops still to come (questloot.go). A
	// sync.Map: marked under the World's lock, never the loot's
	pending sync.Map
	// rolls are a raid's need before greed rolls going on, by id, and nextRoll the
	// last id given (raidloot.go)
	rolls    map[int]*lootRoll
	nextRoll int
	// listed is the corpse each master looter was last listed, by character
	listed map[uint32]entity.EntityID
	// asked is when each character was warned of a loot lockout (lootlockout.go)
	asked map[lootLockoutAsk]time.Time
	// reset is when each looter last put a corpse's decay back (corpseReset)
	reset map[corpseResetKey]time.Time
}

func (h *NPCWindowHandler) loots() *lootState {
	h.lootOnce.Do(func() {
		h.loot = &lootState{corpses: map[entity.EntityID]*corpse{}, open: map[*session.Session]entity.EntityID{},
			since: map[*session.Session]time.Time{}, keys: map[*session.Session][]uint32{},
			drops: map[entity.EntityID]*questDrops{}, rolls: map[int]*lootRoll{}}
	})
	return h.loot
}

// closeLootPayload is 0x0016, no payload: LootClose, and the corpse forgotten.
func closeLootPayload() []byte {
	return build(protocol.OpcodeClientCloseLoot, 2, nil)
}

// OpenCorpse is 0x0004 on a dead NPC (InteractHandler hands it over): its
// corpse, if it has anything on it, as 0x0018. It reports whether the NPC was
// a corpse.
func (h *NPCWindowHandler) OpenCorpse(sess *session.Session, npc *entity.NPC) bool {
	if !npc.Dead || h.inv == nil {
		return false
	}
	died, lies := h.corpseOf(npc)
	// Do not consume the pending kill or fall back to a free first-open
	// roll if a player skips and reaches the corpse before the others.
	if v, ok := h.raids.kills.Load(npc.ServerID); ok {
		k := v.(entity.KillCredit)
		if k.Died.Equal(died) && !k.LootAfter.IsZero() && k.LootPending(h.raidClock()) {
			queueReliable(sess, protocol.OpcodeLootOptions, buildLootOption(lootNotLootable))
			return true
		}
	}
	// a pet's corpse carries nothing and is no one's to loot (pet.go), nor
	// is a creature's the town guards hit (entity/guards.go: a GM's "no loot
	// or xp should be given to the player if the guards hit it")
	if !lies || npc.Owner != 0 || npc.CorpseBlocked() || (h.guardsKill != nil && h.guardsKill(npc.ServerID)) { // an add's, one dead with its master (entity/masterdeath.go)
		queueReliable(sess, protocol.OpcodeLootOptions, buildLootOption(lootNotLootable))
		return true
	}
	// a Metal Moogie's is his challenger's alone (a GM's petition 1379: "If they defeat
	// it they can loot a single "Moogie Tribute""; entity/metalmoogie.go)
	if h.duelLoot != nil {
		if duel, mine, line := h.duelLoot(sess, npc); duel && !mine {
			SendColoredChat(sess, line, 255, 63, 63)
			queueReliable(sess, protocol.OpcodeLootOptions, buildLootOption(lootNotLootable))
			return true
		}
	}
	// the kill group's alone (lootrights.go)
	var opener *entity.Player
	if h.playerOf != nil {
		opener = h.playerOf(sess)
	}
	if opener != nil && !opener.DiedAt.IsZero() { // the dead take nothing (petition 7157)
		SendColoredChat(sess, corpseWhileDead, 255, 63, 63)
		queueReliable(sess, protocol.OpcodeLootOptions, buildLootOption(lootNotLootable))
		return true
	}
	if !h.mayLoot(opener, npc.ServerID, died) {
		log.Printf("Loot: %s may not open %q's corpse: another's kill", sessName(h, sess), npc.Name)
		queueReliable(sess, protocol.OpcodeLootOptions, buildLootOption(lootAnotherOwner))
		return true
	}
	if h.afkLoot != nil && opener != nil {
		if line, refused := h.afkLoot(opener, npc.ServerID, died, time.Now()); refused { // nobody there (entity/attend.go)
			if line != "" {
				log.Printf("Loot: %s may not open %q's corpse: unattended", sessName(h, sess), npc.Name)
				SendColoredChat(sess, line, 255, 63, 63)
			}
			return true
		}
	}
	ls := h.loots()
	h.workPendingKill(ls, npc.ServerID, died) // its quest drops on it before it opens (questloot.go)
	var won []winTake
	defer func() { tellWinsQuests(won) }() // after the lock: a raid's won items taken (raidloot.go)
	ls.mu.Lock()
	defer ls.mu.Unlock()
	// Quest work and other openers can finish the previous corpse while
	// this click waits. Never roll a new table from that stale click.
	if current, present := h.corpseOf(npc); !present || !current.Equal(died) {
		queueReliable(sess, protocol.OpcodeLootOptions, buildLootOption(lootNotLootable))
		return true
	}
	h.takeRaidKillLocked(ls, npc, died) // a raid's kill, rolled at its death (raidloot.go)
	c := ls.corpses[npc.ServerID]
	if c == nil || !c.died.Equal(died) {
		c = h.rollCorpse(npc, died, npc.LootLevel()) // the spawn's, whoever opens it (entity/spawnloot.go)
		ls.corpses[npc.ServerID] = c
	}
	h.servedHoldersLocked(c, sess, h.charOf(sess), sessionInvList(sess)) // one held already: the next one's (lootshare.go)
	answered := false
	if answered, won = h.raidOpenLocked(sess, ls, npc, c); answered { // its raid's rules first (raidloot.go)
		return true
	}
	now := h.lootClock()
	if holder, held := h.heldByOtherLocked(ls, sess, npc, now); held { // one looter at a time (lootrights.go)
		log.Printf("Loot: %s may not open %q's corpse: %s is looting it", sessName(h, sess), npc.Name, holder)
		queueReliable(sess, protocol.OpcodeLootOptions, buildLootOption(lootBeingLooted))
		return true
	}
	ls.open[sess] = npc.ServerID
	ls.since[sess] = now
	c.opened = true
	coins := c.tunar
	h.giveCorpseCoins(sess, npc, c.tunar)
	c.tunar = 0
	view := ls.viewLocked(npc.ServerID, c, h.charOf(sess))
	h.warnCorpseLootLockouts(sess, h.charOf(sess), view, now)
	ls.sentLocked(sess, view)
	SendLoot(sess, view)
	h.raidOpenedLocked(sess, ls, npc, c)
	// checked: it lies on (petition 2590; outside a raid 10 minutes, ten times: petition 2752),
	// but only for an opening that shows its looter something to take, once a few seconds
	// (Live petition 6259: an open showing nothing put a tree eater's decay back)
	if h.refreshCorpse != nil && (coins > 0 || h.takeableCount(h.charOf(sess), view, now) > 0) &&
		ls.corpseReset(sess, npc.ServerID, died, now) {
		h.refreshCorpse(npc.ServerID, died)
	}
	log.Printf("Loot: %s opened %q: %d items", sessName(h, sess), npc.Name, len(view))
	return true
}

// rollCorpse is a corpse's loot at the death died: what its spawn rolled
// (rollSpawn: its NPC's own items, its loot tables, its categories and its
// coins), then what a death makes of it: the records as the catalog has them,
// the drop triggers fired, and the No Trade stacks shared among the kill's
// characters. A creature that showed its loot (entity/spawnlook.go) holds the
// very roll it showed; any other rolls it now, by the same dice of its spawn
// (corpseDice), so it holds the same items whoever kills it and whoever opens
// it first (the owner, 2026-11-18: "loot drops should be determined at spawn
// not death"). Its gear is judged against level (OpenCorpse and a raid's kill
// give the creature's own, its row's: entity's LootLevel).
func (h *NPCWindowHandler) rollCorpse(npc *entity.NPC, died time.Time, level int) *corpse {
	// Both the raid worker and the first opener roll here.
	if npc.EmptyCorpse {
		return &corpse{died: died, emptyOnly: true}
	}
	var items []database.CharInventoryEntry
	var tunar int
	// a corpse of nothing, a pet's or a charmed one's rolls as it always did (rollsCategories)
	if l, ok := h.spawnLootOf(npc); ok && level == npc.LootLevel() && rollsCategories(npc) {
		items, tunar = openItems(l.Items), l.Tunar // a pack locked since its spawn (contentlock.go)
		log.Printf("Loot: %q (level %d) holds its spawn's roll: %d items", npc.Name, npc.Level, len(items))
	} else {
		items, tunar = h.rollSpawn(npc, level, true)
	}
	items = append(items, h.extraDrops(npc, died, level, items)...) // droprules.go
	for i := range items {
		items[i] = catalogRecord(items[i])
	}
	h.fireDropTriggers(npc, items) // lootdroptrigger.go: Vallon Zek's portal at its rune
	// No Trade stacks shared, one to each character of the kill, but a quest item's
	// (lootshare.go)
	items, shares := splitShares(items, h.questItem)
	c := &corpse{died: died, items: items, tunar: tunar, shares: shares}
	owe(shares, h.killCharsOf(npc.ServerID, c))
	return c
}

// spawnLootOf is npc's loot as its spawn rolled it and kept it (entity's
// SpawnLootOf), false for none.
func (h *NPCWindowHandler) spawnLootOf(npc *entity.NPC) (entity.SpawnLoot, bool) {
	if h.spawnLoot == nil {
		return entity.SpawnLoot{}, false
	}
	return h.spawnLoot(npc)
}

// rollSpawn is what npc's spawn gives its corpse, by its spawn's dice
// (corpseDice), its gear judged against level (0: none left out): its own items
// (npcitem), what its loot tables roll (loottables, npcloot: its name's, its
// row's, then every creature's "*"), what its categories roll (lootcategory.go),
// and its coins (corpsecoins.go), in that order of the dice. What a creature
// holds is no part of it: a look drops nothing (jibrish, 2026-12-07). talk: say
// in the log what each part rolled, as a corpse's opening does.
func (h *NPCWindowHandler) rollSpawn(npc *entity.NPC, level int, talk bool) ([]database.CharInventoryEntry, int) {
	intn, float, coins := h.corpseDice(npc)
	var items []database.CharInventoryEntry
	if !npc.IcetombVictory() { // The recipe boss has no npcitem row. Only roll its private tables.
		var err error
		items, err = h.inv.GetNPCItems(npc.NPCID)
		if err != nil {
			log.Printf("Loot: %q (npc %d): %v", npc.Name, npc.NPCID, err)
		}
	}
	// equipment no more than lootLevelReach above the opener's level
	items, cut := fitItems(openItems(items), level)
	// and what its loot tables roll (loottables, npcloot), then the tables every
	// creature's corpse rolls (npcloot's "*")
	for _, name := range lootNames(npc) {
		if rolls, err := h.inv.NPCLootRolls(name, npc.LootLevel()); err != nil {
			log.Printf("Loot: %q's loot tables (%q): %v", npc.Name, name, err)
		} else if len(rolls) > 0 {
			for i := range rolls {
				var n int
				rolls[i].Choices, n = fitTable(rolls[i], openChoices(rolls[i].Choices), level)
				cut += n
			}
			got := rollLoot(rolls, intn)
			items = append(items, got...)
			if talk {
				log.Printf("Loot: %q (level %d) rolled %d of %q's tables' items", npc.Name, npc.Level, len(got), name)
			}
		}
	}
	// and a roll a category (lootcategory.go), but for a pet's, a
	// charmed creature's or a training dummy's corpse
	if rollsCategories(npc) {
		if rolls, err := h.inv.CategoryRollsOf(entity.RowKey(npc.Row()), npc.Name, npc.LootLevel()); err != nil { // a spawn's own row first (lootcategory.go)
			log.Printf("Loot: %q's loot categories: %v", npc.Name, err)
		} else if len(rolls) > 0 {
			for i := range rolls {
				var n int
				choiceLevel := level
				// This dedicated Heirloom category guarantees raid gear for every
				// opener. Its items retain their normal equip-level requirements.
				if rolls[i].Category == "sky twins ascended" {
					choiceLevel = 0
				}
				rolls[i].Choices, n = fitChoices(openChoices(rolls[i].Choices), choiceLevel)
				cut += n
			}
			got := rollCategories(rolls, float, intn)
			items = append(items, got...)
			if talk {
				log.Printf("Loot: %q (level %d) rolled %d items of its categories", npc.Name, npc.Level, len(got))
			}
		}
	}
	if cut > 0 && talk {
		log.Printf("Loot: %q rolled for a level %d opener: %d pieces of equipment above level %d or spell scrolls below level %d left out",
			npc.Name, level, cut, level+lootLevelReach, min(level, lootSpellCap)-lootScrollReach)
	}
	return items, h.corpseCoinsOf(npc, coins)
}

// corpseDice is the dice npc's corpse rolls with: the handler's own where set (a
// test's), else one source seeded by the creature's spawn (lootSeed), else
// unseeded (nil: the package's).
func (h *NPCWindowHandler) corpseDice(npc *entity.NPC) (intn func(int) int, float func() float64, coins func(int) int) {
	intn, float, coins = h.lootIntn, h.lootFloat, h.coinRoll
	if h.lootSeed == nil {
		return intn, float, coins
	}
	r := rand.New(rand.NewSource(int64(h.lootSeed(npc))))
	if intn == nil {
		intn = r.Intn
	}
	if float == nil {
		float = r.Float64
	}
	if coins == nil {
		coins = r.Intn
	}
	return intn, float, coins
}

// lootEveryCreature is the npcloot name whose tables every creature's corpse
// rolls, after its own: the modifier drops of the tradeskills (content in
// data: a GM's or a tool's rows), and anything else a GM gives every kill.
const lootEveryCreature = "*"

// lootNames is the npcloot names a corpse rolls the tables of, in order: its
// own, then every creature's, which a pet's, a charmed creature's (whose
// corpse is no one's: OpenCorpse) and a training dummy's do not roll.
func lootNames(npc *entity.NPC) []string {
	if npc.IcetombVictory() {
		return []string{entity.IcetombKingLoot}
	}
	if npc.Owner != 0 || npc.Charm != nil || npc.Dummy != entity.NotDummy || npc.DuelSpawn() {
		return []string{npc.Name}
	}
	// a dungeon's creature (entity/dungeons.go) rolls its own row's tables ("#n": its raid tier's and its named
	// drops, tools/dungeons_20261112.py), never those of its namesakes in the open world
	if entity.IsDungeonWorld(npc.World) {
		if r := npc.Row(); r != 0 {
			if key := npc.GukTestLootKey(); key != "" {
				return []string{entity.RowKey(r), key, lootEveryCreature}
			}
			return []string{entity.RowKey(r), lootEveryCreature}
		}
	}
	// an open-world creature rolls its name's tables and its own row's too (work board 1554: Solusek's Eye's
	// kobold slayers, augurs, Primal Spirits and stone spiders share their names with Odus's and Tunaria's;
	// 1599: the Tower of Phantoms' two elder spirits alone drop the Spirit Maker's Robe); a copy (#spawn, a
	// trigger's) rolls its source row's, as npctemplate gives it
	names := []string{npc.Name}
	if r := npc.Row(); r != 0 {
		names = append(names, entity.RowKey(r))
	}
	return append(names, lootEveryCreature)
}

// lootLevelReach is how far above its opener's level a piece of equipment a
// corpse rolls may be (the user, 2026-11-07: "equipment drops from mobs for
// players should be within the players level range, with in 10 levels
// higher/lower"). Gear of any level below the opener's stays (a GM, 2026-11-08,
// of Cazic-Thule's Rubicite armour, levels 47-48, which no level 59 or 60 could
// find: "level 60 players should absolutely be able to farm the gear", and the
// choice of no lower bound anywhere). Since loot is determined at the spawn (the
// owner, 2026-11-18, ticket 2366: entity/spawnloot.go), the reach is judged against
// the CREATURE's level, not its opener's: what a corpse holds is the same whoever
// opens it. Equipment is what is worn in the gear's slots, 1 to
// lootGearSlots (armour, jewellery, weapons, bows, held items, gloves) but a
// thrown potion; the fishing pole, bait, the Book of Power and the tradeskill
// tools (slots 20-25) are not, nor is anything else (potions, materials,
// quest items). An item with no level of its own (10 droppable pieces) is not
// judged.
const lootLevelReach = 10

// lootGearSlots is the last equip slot of the gear (19, the gloves).
const lootGearSlots = 19

// lootScrollReach is how far below its creature's level (60 at most) a class's
// spell scroll a corpse rolls may be (the owner, 2026-11-22, petition 2677, a
// level 59 creature's "level 13 rogue spell": "13 spells shouldnt drop at all"):
// a level 59 creature drops scrolls of level 49 and up, a level 70 boss those of
// 50 and up, a level 20 creature those of 10 and up. Above the creature's level is
// not judged (the Ascended scrolls of 60 off a boss), nor is a scroll with no level
// of its own, nor one every class may use (classSpellScroll: the Corroded Giant's
// illusions of every level, a quest's notes and pages in the scroll's art). A
// quest's loot step item (questpreloot.go) is its step's, never judged here.
const lootScrollReach = 10

// lootSpellCap is the highest level a spell scroll asks for: a creature above
// it is judged as one of it.
const lootSpellCap = 60

// classSpellScroll reports a spell scroll of some classes, not every one: the
// scroll's art (isScroll) on a record whose class mask names some of the
// fifteen classes but not all.
func classSpellScroll(p *database.ItemPatternRecord) bool {
	const every = 0x7FFF // entity's allClassesMask
	return isScroll(p) && p.ClassUse&every != 0 && p.ClassUse&every != every
}

// lootFits reports an item a level's opener may find on a corpse (level 0:
// no opener known, anything).
func lootFits(p *database.ItemPatternRecord, level int) bool {
	if level > 0 && p.LevelReq > 0 && classSpellScroll(p) {
		return p.LevelReq >= min(level, lootSpellCap)-lootScrollReach
	}
	if level <= 0 || p.EquipSlot < 1 || p.EquipSlot > lootGearSlots || p.AttackType == 10 || p.LevelReq <= 0 {
		return true
	}
	return p.LevelReq <= level+lootLevelReach
}

// fitChoices is a roll's choices a level's opener may find, and how many it
// left out: a roll then lands only on these, by their weights (none left: the
// table gives nothing).
func fitChoices(cs []database.LootChoice, level int) ([]database.LootChoice, int) {
	out := make([]database.LootChoice, 0, len(cs))
	for _, c := range cs {
		if lootFits(&c.Item.Pattern, level) {
			out = append(out, c)
		}
	}
	return out, len(cs) - len(out)
}

// fitTable is fitChoices for a creature's loot table: one bound with
// npcloot.anylevel 1 keeps its equipment however far above the level (a level 28
// spectre's level 39 robe; jibrish, 2026-12-29). Its spell scrolls are judged as
// any table's.
func fitTable(r database.LootRoll, cs []database.LootChoice, level int) ([]database.LootChoice, int) {
	if !r.AnyLevel {
		return fitChoices(cs, level)
	}
	out := make([]database.LootChoice, 0, len(cs))
	for _, c := range cs {
		if !classSpellScroll(&c.Item.Pattern) || lootFits(&c.Item.Pattern, level) {
			out = append(out, c)
		}
	}
	return out, len(cs) - len(out)
}

// fitItems is a creature's own items a level's opener may find, and how many
// it left out.
func fitItems(items []database.CharInventoryEntry, level int) ([]database.CharInventoryEntry, int) {
	out := items[:0:0]
	for _, it := range items {
		if lootFits(&it.Pattern, level) {
			out = append(out, it)
		}
	}
	return out, len(items) - len(out)
}

// rollLoot is what a creature's loot tables give its corpse at a death: each
// table rolled its rolls times, each roll at its chance (percent), or a roll
// each at its own chances in turn (npcloot.chances), a roll that lands taking
// one of the table's items for the creature's level by weight. intn is the
// dice (rand.Intn when nil).
func rollLoot(rolls []database.LootRoll, intn func(int) int) []database.CharInventoryEntry {
	if intn == nil {
		intn = rand.Intn
	}
	var out []database.CharInventoryEntry
	for _, r := range rolls {
		total := 0
		for _, c := range r.Choices {
			total += max(c.Weight, 0)
		}
		if total == 0 {
			continue
		}
		for n := range r.RollCount() {
			if !lootChanceHits(r.RollChance(n), intn) {
				continue
			}
			pick := intn(total)
			for _, c := range r.Choices {
				if pick -= max(c.Weight, 0); pick < 0 {
					out = append(out, c.Item)
					break
				}
			}
		}
	}
	return out
}

// lootChancePer is the finer die a fractional chance rolls on: thousandths of
// a percent.
const lootChancePer = 1000

// lootChanceHits is a roll at chance percent: a whole chance on intn(100), as
// it always rolled; a fractional one (npcloot.chance 0.1: work board 1310 item
// 2, 1599) on a float in [0, 100) to a thousandth of a percent.
func lootChanceHits(chance float64, intn func(int) int) bool {
	if chance == math.Trunc(chance) {
		return float64(intn(100)) < chance
	}
	return float64(intn(100*lootChancePer))/lootChancePer < chance
}

// corpseOf is whether the NPC's corpse lies to be looted, and the death it
// is the corpse of (the World's CorpseLies; without a world, its death).
func (h *NPCWindowHandler) corpseOf(npc *entity.NPC) (time.Time, bool) {
	if h.corpseLies != nil {
		return h.corpseLies(npc.ServerID)
	}
	return npc.DeathTime, npc.Dead
}

// emptiedLocked is a corpse whose window closed with nothing left on it:
// the World takes it away (ClearCorpse) and every other window open on it
// is closed. Must be called with ls.mu held.
func (h *NPCWindowHandler) emptiedLocked(ls *lootState, id entity.EntityID, c *corpse) {
	if h.clearCorpse == nil || !h.clearCorpse(id, c.died) {
		return
	}
	h.corpseGoneLocked(ls, id)
}

// corpseGoneLocked forgets a corpse that went and closes every window open
// on it. Must be called with ls.mu held.
func (h *NPCWindowHandler) corpseGoneLocked(ls *lootState, id entity.EntityID) {
	for s, open := range ls.open {
		if open == id {
			delete(ls.open, s)
			delete(ls.since, s)
			delete(ls.keys, s)
			queueReliable(s, protocol.OpcodeClientCloseLoot, closeLootPayload())
		}
	}
	h.raidCorpseGoneLocked(ls, id) // its rolls end with it (raidloot.go)
	delete(ls.corpses, id)
	delete(ls.drops, id)
	ls.pending.Delete(id)
	h.killRights.Delete(id) // its kill group with it (lootrights.go)
}

// CorpsesGone is the World's hook for corpses that decayed (OnCorpseGone):
// each forgotten, and the windows open on it closed. It is told beside the turn
// (entity/beside.go), so a creature may be back and dead again when it comes:
// the corpse that lies there now is another, and keeps its loot.
func (h *NPCWindowHandler) CorpsesGone(ids []entity.EntityID) {
	ls := h.loots()
	ls.mu.Lock()
	defer ls.mu.Unlock()
	for _, id := range ids {
		if h.corpseLies != nil {
			if _, lies := h.corpseLies(id); lies {
				continue
			}
		}
		h.corpseGoneLocked(ls, id)
	}
}

func sessName(h *NPCWindowHandler, sess *session.Session) string {
	if h.playerOf != nil {
		if p := h.playerOf(sess); p != nil {
			return p.Name
		}
	}
	return sess.RemoteAddr().String()
}

// resend is the corpse again after a change: 0x0016, then 0x0018 while
// anything is left; else the corpse is closed for this session, and emptied
// and closed it goes (emptiedLocked).
func (h *NPCWindowHandler) resendCorpse(sess *session.Session, ls *lootState, c *corpse) {
	queueReliable(sess, protocol.OpcodeClientCloseLoot, closeLootPayload())
	id, open := ls.open[sess]
	h.servedHoldersLocked(c, sess, h.charOf(sess), sessionInvList(sess))
	view := ls.viewLocked(id, c, h.charOf(sess))
	if len(view) == 0 {
		delete(ls.open, sess) // the 0x0016 above closed CLIENT's window: nothing to send again later
		delete(ls.since, sess)
		delete(ls.keys, sess)
		if now := h.lootClock(); open && ls.pendingLocked(id, c, now) {
			// the kill's quest drops still to come: the corpse lies on for them
			// (emptyLocked), for its looter to open again, but no window is kept
			// to be opened on them when placed (Heirloom petition 2980: a window
			// emptied by Take all came back seconds later on a player gone)
			return
		}
		if now := h.lootClock(); open && ls.emptyLocked(id, c, now) {
			h.emptiedLocked(ls, id, c)
		} else if open {
			h.keepAheadLocked(ls, id, c, now) // others' drops ahead: a while (questloot.go)
		}
		return
	}
	if open {
		ls.since[sess] = h.lootClock() // a take: still looting (lootrights.go)
	}
	ls.sentLocked(sess, view)
	SendLoot(sess, view)
	h.masterListLocked(sess, c) // after every 0x0018 to its master looter (raidloot.go)
}

// HandleLootCorpse is 0x0015 {u32 id}: the attack button on a corpse
// (CLIENT's ToggleAutoAttack). The corpse opens as talking to it does
// (OpenCorpse) when it lies within reach: InteractRange from its centre, and a
// large or huge creature's allowance beyond (entity.NPC.ReachExtra), so a
// dragon's corpse is reached where its body was fought.
func (h *NPCWindowHandler) HandleLootCorpse(sess *session.Session, msg *protocol.Message) error {
	data := msg.Data()
	if len(data) < 4 || h.find == nil || h.playerOf == nil {
		return nil
	}
	id, _ := buffer.NewReader(data).ReadUint32()
	player := h.playerOf(sess)
	if player == nil {
		return nil
	}
	ent, found := h.find(sess, id)
	npc, isNPC := ent.(*entity.NPC)
	if !found || !isNPC || !npc.Dead {
		queueReliable(sess, protocol.OpcodeLootOptions, buildLootOption(lootNotLootable))
		return nil
	}
	if reach := entity.InteractRange + npc.ReachExtra(); !entity.InRange(player, npc, reach) {
		log.Printf("Loot: %s too far from %q's corpse (%.1f > %.1f)", player.Name, npc.Name,
			entity.DistanceBetween(player, npc), reach)
		SendColoredChat(sess, corpseTooFar, 255, 63, 63)
		return nil
	}
	h.OpenCorpse(sess, npc)
	return nil
}

// corpseTooFar is what a looter out of a corpse's reach is told, by the attack
// button or by talking to it (interact.go): its own words, not the spells' and
// the melee's "Out of range." (Live petition 5348: a player read the corpse's
// refusal as nothing said).
const corpseTooFar = "You are too far away to loot that corpse."

// corpseWhileDead is what a dead player is told on opening a corpse (petition 7157).
const corpseWhileDead = "You cannot loot while you are dead."

// HandleLootClose is 0x0016 (LootNoWindow): answered with 0x0016. A corpse
// closed with nothing left on it goes (emptiedLocked).
func (h *NPCWindowHandler) HandleLootClose(sess *session.Session, msg *protocol.Message) error {
	h.closeLoot(sess)
	return nil
}

// closeLoot is LootNoWindow's answer, the session's corpse let go: 0x0016,
// which closes CLIENT's window whatever it holds, and the corpse gone when
// nothing is left on it.
func (h *NPCWindowHandler) closeLoot(sess *session.Session) {
	ls := h.loots()
	ls.mu.Lock()
	id, open := ls.open[sess]
	delete(ls.open, sess)
	delete(ls.since, sess)
	delete(ls.keys, sess)
	queueReliable(sess, protocol.OpcodeClientCloseLoot, closeLootPayload())
	if c := ls.corpses[id]; open && c != nil {
		h.servedHoldersLocked(c, nil, 0, nil) // the kill's characters that need no copy (lootshare.go)
		if now := h.lootClock(); ls.emptyLocked(id, c, now) {
			h.emptiedLocked(ls, id, c)
		} else {
			h.keepAheadLocked(ls, id, c, now) // drops ahead left: a while (questloot.go)
		}
	}
	ls.mu.Unlock()
}

// sentLocked is a 0x0018 of view to sess: the window CLIENT then holds keys
// its records 0, 1, 2... (buildLoot's), at most maxCorpseItems of them.
func (ls *lootState) sentLocked(sess *session.Session, view []database.CharInventoryEntry) {
	keys := make([]uint32, min(len(view), maxCorpseItems))
	for i := range keys {
		keys[i] = uint32(i)
	}
	ls.keys[sess] = keys
}

// windowSlotLocked is the position in sess's window of the record a take's key
// names, or -1. CLIENT's LootOne sends a row's key, not its row
// (m_corpse.GetSlotId(i), the record's m_invIndex as 0x0018 gave it), and a
// 0x0019 answered in place moves the rows under it down without renumbering a
// key (VIItemList::Took), so after one such take key and row part.
func (ls *lootState) windowSlotLocked(sess *session.Session, key uint32) int {
	keys, held := ls.keys[sess]
	if !held { // no 0x0018 on record (a window from before a restart): it was sent keyed by position
		return int(key)
	}
	for i, k := range keys {
		if k == key {
			return i
		}
	}
	return -1
}

// tookFromWindowLocked is a 0x0019 answered in place that left nothing of the
// record at position i: CLIENT's Took drops that row and the rows after it move
// up, keeping their keys.
func (ls *lootState) tookFromWindowLocked(sess *session.Session, i int) {
	if keys := ls.keys[sess]; i >= 0 && i < len(keys) {
		ls.keys[sess] = append(keys[:i], keys[i+1:]...)
	}
}

// HandleLootItem is 0x0019 {u32 key, u32 count} (SendLoot): the record with
// that key (windowSlotLocked) into the inventory, as many as it holds.
func (h *NPCWindowHandler) HandleLootItem(sess *session.Session, msg *protocol.Message) error {
	r := buffer.NewReader(msg.Data())
	key, e1 := r.ReadUint32()
	n, e2 := r.ReadUint32()
	if e1 != nil || e2 != nil {
		return nil
	}
	var looted []lootTake
	var player *entity.Player
	defer func() { tellQuestsLooted(sess, player, looted) }() // after the lock (questloot.go)
	ls := h.loots()
	ls.mu.Lock()
	defer ls.mu.Unlock()
	c, player, inv := h.openCorpse(sess, ls)
	if c == nil {
		queueReliable(sess, protocol.OpcodeClientCloseLoot, closeLootPayload())
		return nil
	}
	id, char := ls.open[sess], player.CharServerID
	view := ls.viewLocked(id, c, char)
	i := ls.windowSlotLocked(sess, key)
	if i < 0 || i >= len(view) || n == 0 {
		h.resendCorpse(sess, ls, c)
		return nil
	}
	// the corpse as the client holds it (the 0x0018 it was sent): a take that
	// leaves the server's view as CLIENT's own Msg0019 leaves the client's is
	// answered with 0x0019 (lootInPlaceLocked)
	before := append([]database.CharInventoryEntry(nil), view[:min(len(view), maxCorpseItems)]...)
	rec := view[i]
	lock, now := lootLockoutFor(rec.Pattern.PatternID), h.lootClock()
	if why := h.lootLockoutRefusal(char, lock, now); why != "" {
		tellLootLockoutRefusal(sess, why)
		return nil
	}
	count := min(int(n), rec.StackLeft)
	room := inv.wouldAdd(rec.Pattern.PatternID, count, rec.Pattern.MaxStack)
	took := inv.loreRoom(&rec.Pattern, room)
	if took == 0 && room > 0 { // a Lore item held already (itemlist.go)
		SendClientMessage(sess, fmt.Sprintf(loreLine, rec.Pattern.ItemName))
		log.Printf("Loot: %s holds a %q already (Lore)", player.Name, rec.Pattern.ItemName)
		return nil
	}
	if took == 0 {
		// no room: said, and the window left as it is (resent, it closed
		// and opened again and said nothing: petition 1030)
		SendClientMessage(sess, lootNoRoom)
		log.Printf("Loot: %s has no room for %q", player.Name, rec.Pattern.ItemName)
		return nil
	}
	if took < count {
		SendClientMessage(sess, lootNoRoom) // the rest of the stack stays
	}
	if took > 0 && !ls.lootLockoutAgreedLocked(sess, char, id, lock, now) {
		return nil
	}
	if took > 0 {
		out, k, err := h.giveItemWithLockout(player, inv, rec, took, 0, lock, now)
		if err != nil {
			log.Printf("Loot: %s: %v", player.Name, err)
			if errors.Is(err, database.ErrLootLocked) {
				tellLootLockoutRefusal(sess, h.lootLockoutRefusal(char, lock, now))
			}
		} else {
			ls.tookLocked(id, c, char, i, took)
			inPlace := count == rec.StackLeft && took == room &&
				h.lootInPlaceLocked(sess, ls, id, c, char, before, i, took, out, k)
			if inPlace {
				queueReliable(sess, protocol.OpcodeClientLoot, lootTookPayload(i, took))
				if took == rec.StackLeft {
					ls.tookFromWindowLocked(sess, i) // Msg0019's Took, as the client's list moves
				}
			} else {
				queueReliable(sess, protocol.OpcodeAddInvItem, addInvItemPayload(out, k, readsCapes(sess)))
			}
			looted = append(looted, lootTake{rec.Pattern.PatternID, took})
			h.tellLooted(sess, player.Name, rec, took)
			h.tellGroupLooted(player, rec, took)
			log.Printf("Loot: %s took %d %q", player.Name, took, rec.Pattern.ItemName)
			if inPlace {
				ls.since[sess] = h.lootClock() // a take: still looting (lootrights.go)
				return nil
			}
		}
	}
	h.resendCorpse(sess, ls, c)
	return nil
}

// lootTookPayload is 0x0019 to the client: u8 the corpse record's slot, zigzag
// a count CLIENT does not read (Msg0019: VIItemList::Get(slot), the
// record into the inventory by AddItem, then Took on the corpse). It is the
// game's own answer to LootOne: the window stays open as it is, its selection
// where the player left it. The close and resend (resendCorpse) reopen the
// window, and VIWndLoot::Open's ResetScroll puts the selection back on the top
// row at every take (Heirloom petition 2616: "it refreshes, flashes and moves
// your cursor").
func lootTookPayload(slot, n int) []byte {
	return build(protocol.OpcodeClientLoot, 16, func(w *buffer.Writer) {
		w.WriteByte(byte(slot))
		w.Write7BitEncodedInt64(int64(n))
	})
}

// lootInPlaceLocked is whether a take of n from slot i of before (the corpse as
// the client holds it) can be answered with 0x0019: the client's Msg0019 then
// leaves its corpse (Took: n off the record, the record gone at none) as the
// server's view now stands, byte for byte as a resend would send it, and its
// inventory as 0x003B would (AddItem of the corpse's record, unequipped, against
// the record given). Anything else (a raid's corpse and its master looter's
// list, a corpse emptied, another's share served, a drop come in, a record the
// give changed) is the close and resend as before.
func (h *NPCWindowHandler) lootInPlaceLocked(sess *session.Session, ls *lootState, id entity.EntityID, c *corpse,
	char uint32, before []database.CharInventoryEntry, i, n int, out *database.CharInventoryEntry, k uint32) bool {
	if c.raid != nil || i >= len(before) || i > 255 || out == nil {
		return false
	}
	capes := readsCapes(sess)
	held := before[i]
	held.StackLeft, held.EquipLoc = n, -1
	if !bytes.Equal(addInvItemPayload(&held, k, capes), addInvItemPayload(out, k, capes)) {
		return false
	}
	want := append([]database.CharInventoryEntry(nil), before...)
	if want[i].StackLeft -= n; want[i].StackLeft <= 0 {
		want = append(want[:i], want[i+1:]...)
	}
	h.servedHoldersLocked(c, sess, char, sessionInvList(sess))
	after := ls.viewLocked(id, c, char)
	return len(after) > 0 && bytes.Equal(buildLoot(want, capes), buildLoot(after, capes))
}

// HandleLootAll is 0x001A (RequestLootAll): 0x001A back, and the server does
// what Msg001A does on the client, record by record.
func (h *NPCWindowHandler) HandleLootAll(sess *session.Session, msg *protocol.Message) error {
	var looted []lootTake
	var player *entity.Player
	defer func() { tellQuestsLooted(sess, player, looted) }() // after the lock (questloot.go)
	ls := h.loots()
	ls.mu.Lock()
	defer ls.mu.Unlock()
	c, player, inv := h.openCorpse(sess, ls)
	if c == nil {
		queueReliable(sess, protocol.OpcodeClientCloseLoot, closeLootPayload())
		return nil
	}
	id, char := ls.open[sess], player.CharServerID
	view := ls.viewLocked(id, c, char)
	if lootLockoutStopsTakeAll(view) || loreStopsTakeAll(inv, view) {
		looted = h.lootAllByOne(sess, ls, c, player, inv)
		return nil
	}
	queueReliable(sess, protocol.OpcodeLootTakeAll, buildLootTakeAll())
	left := false // a record or part of one stays for want of room
	for i := 0; ; {
		view := ls.viewLocked(id, c, char)
		if i >= len(view) {
			break
		}
		rec := view[i]
		took := inv.loreRoom(&rec.Pattern, inv.wouldAdd(rec.Pattern.PatternID, rec.StackLeft, rec.Pattern.MaxStack))
		if took > 0 {
			if _, _, err := h.giveItem(player, inv, rec, took, 0); err != nil {
				log.Printf("Loot: %s: %v", player.Name, err)
				took = 0
			}
		}
		if took > 0 {
			ls.tookLocked(id, c, char, i, took)
			looted = append(looted, lootTake{rec.Pattern.PatternID, took})
			h.tellLooted(sess, player.Name, rec, took)
			h.tellGroupLooted(player, rec, took)
		}
		if took != rec.StackLeft {
			left = true
			i++
		}
	}
	log.Printf("Loot: %s took everything; %d records left", player.Name, len(ls.viewLocked(id, c, char)))
	if left {
		SendClientMessage(sess, lootNoRoom)
	}
	if len(looted) == 0 {
		// nothing taken: Msg001A took nothing either (the same rule), so
		// the window is as it was; resent, it only blinked
		return nil
	}
	h.resendCorpse(sess, ls, c)
	return nil
}

// loreStopsTakeAll is whether a take-all of these records would leave one on
// the corpse under its Lore flag: one held already, or a second of the same on
// the corpse. CLIENT's Msg001A knows no Lore (VIItemList::AddItem keeps every
// record it has room for), so a 0x001A back would put the refused item in the
// client's list, not the server's, and leave it on the corpse to be "taken"
// again (petition 1498: "it still puts that item in your inventory
// and also leaves it on the corpse").
func loreStopsTakeAll(inv *invList, view []database.CharInventoryEntry) bool {
	seen := map[int]bool{}
	for i := range view {
		p := &view[i].Pattern
		if p.Lore == 0 {
			continue
		}
		if seen[p.PatternID] || inv.loreHeld(p.PatternID) {
			return true
		}
		seen[p.PatternID] = true
	}
	return false
}

// lootAllByOne is a take-all with no 0x001A back: each record the character may
// take comes as a single take's does (0x0016), a Lore one held already stays
// and is said once, and the window is sent again with what is left. Must be
// called with the loot lock held; what was taken is returned for the quests.
func (h *NPCWindowHandler) lootAllByOne(sess *session.Session, ls *lootState, c *corpse, player *entity.Player, inv *invList) []lootTake {
	var looted []lootTake
	id, char := ls.open[sess], player.CharServerID
	left, said := false, map[int]bool{}
	locked := map[string]bool{}
	now := h.lootClock()
	for i := 0; ; {
		view := ls.viewLocked(id, c, char)
		if i >= len(view) {
			break
		}
		rec := view[i]
		lock := lootLockoutFor(rec.Pattern.PatternID)
		if locked[lock.Key] {
			i++
			continue
		}
		if why := h.lootLockoutRefusal(char, lock, now); why != "" {
			locked[lock.Key] = true
			tellLootLockoutRefusal(sess, why)
			i++
			continue
		}
		room := inv.wouldAdd(rec.Pattern.PatternID, rec.StackLeft, rec.Pattern.MaxStack)
		took := inv.loreRoom(&rec.Pattern, room)
		switch {
		case took == 0 && room > 0:
			if !said[rec.Pattern.PatternID] {
				said[rec.Pattern.PatternID] = true
				SendClientMessage(sess, fmt.Sprintf(loreLine, rec.Pattern.ItemName))
			}
		case took < rec.StackLeft:
			left = true
		}
		if took > 0 && !ls.lootLockoutAgreedLocked(sess, char, id, lock, now) {
			locked[lock.Key] = true // warned: its other loot waits for the next try too
			i++
			continue
		}
		if took > 0 {
			out, k, err := h.giveItemWithLockout(player, inv, rec, took, 0, lock, now)
			if err != nil {
				log.Printf("Loot: %s: %v", player.Name, err)
				if errors.Is(err, database.ErrLootLocked) {
					tellLootLockoutRefusal(sess, h.lootLockoutRefusal(char, lock, now))
					locked[lock.Key] = true
				}
				took = 0
			} else {
				queueReliable(sess, protocol.OpcodeAddInvItem, addInvItemPayload(out, k, readsCapes(sess)))
				ls.tookLocked(id, c, char, i, took)
				looted = append(looted, lootTake{rec.Pattern.PatternID, took})
				h.tellLooted(sess, player.Name, rec, took)
				h.tellGroupLooted(player, rec, took)
			}
		}
		if took != rec.StackLeft {
			i++
		}
	}
	log.Printf("Loot: %s took %d records individually; %d records left", player.Name, len(looted), len(ls.viewLocked(id, c, char)))
	if left {
		SendClientMessage(sess, lootNoRoom)
	}
	h.resendCorpse(sess, ls, c)
	return looted
}

// tellLooted says what a corpse gave, unless the client's Loot Messages option
// is off (faction.go). The words are ours, after the coins' the reference server line
// (corpsecoins.go): no recording shows an item's.
//
// The item is a link to a client that takes links (lootlinks.go), the line otherwise as
// it was.
func (h *NPCWindowHandler) tellLooted(sess *session.Session, who string, rec database.CharInventoryEntry, n int) {
	if !sess.LootMessagesOff() {
		h.lootStackLinked(who, rec, n).client(sess)
	}
}

// tellGroupLooted tells the looter's group what it took, each member by its own Loot
// Messages option (petition 1145: "i cant see what my other grp is loooting
// could be uber rare gear oooo no").
func (h *NPCWindowHandler) tellGroupLooted(looter *entity.Player, rec database.CharInventoryEntry, n int) {
	if h.groupOf == nil || looter == nil {
		return
	}
	var line *serverLine // one line, its link made once, for the whole group
	for _, s := range h.groupOf(looter) {
		if !s.LootMessagesOff() {
			if line == nil {
				line = h.groupLootLinked(looter.Name, rec, n)
			}
			line.client(s)
		}
	}
}

// groupLootLinked is groupLootLine with the item linked (lootlinks.go).
func (h *NPCWindowHandler) groupLootLinked(name string, rec database.CharInventoryEntry, n int) *serverLine {
	if n > 1 {
		return h.linkedf(name, "%s receives %d %s from the corpse.", name, n, lootItem(rec, n))
	}
	return h.linkedf(name, "%s receives %s from the corpse.", name, lootItem(rec, n))
}

// lootStackLinked is lootStackLine with the item linked (lootlinks.go).
func (h *NPCWindowHandler) lootStackLinked(who string, rec database.CharInventoryEntry, n int) *serverLine {
	if n > 1 {
		return h.linkedf(who, "You receive %d %s from the corpse.", n, lootItem(rec, n))
	}
	return h.linkedf(who, "You receive %s from the corpse.", lootItem(rec, n))
}

// groupLootLine is a group member's line for what another took.
func groupLootLine(name string, n int, item string) string {
	if n > 1 {
		return fmt.Sprintf("%s receives %d %s from the corpse.", name, n, item)
	}
	return fmt.Sprintf("%s receives %s from the corpse.", name, item)
}

// lootStackLine is the line for n of an item.
func lootStackLine(n int, item string) string {
	if n > 1 {
		return fmt.Sprintf("You receive %d %s from the corpse.", n, item)
	}
	return fmt.Sprintf("You receive %s from the corpse.", item)
}

// lootNoRoom is what a take the pack has no room for is answered: CLIENT's own
// word 823, the line it shows itself when an item will not go in its list
// (StatWithItem, 0x00BCA2E8); its Msg001A takes what fits and says nothing,
// and its LootOne only sends the 0x0019, so the server says it.
const lootNoRoom = "You have no room in your inventory for that item."

// openCorpse is the session's open corpse, its player and inventory list, or
// nils (with the session's corpse forgotten).
func (h *NPCWindowHandler) openCorpse(sess *session.Session, ls *lootState) (*corpse, *entity.Player, *invList) {
	id, ok := ls.open[sess]
	if !ok || h.playerOf == nil || h.inv == nil {
		return nil, nil, nil
	}
	c := ls.corpses[id]
	player := h.playerOf(sess)
	inv := sessionInvList(sess)
	if c == nil || player == nil || inv == nil || !player.DiedAt.IsZero() { // died with the window open: nothing taken
		delete(ls.open, sess)
		delete(ls.since, sess)
		delete(ls.keys, sess)
		return nil, nil, nil
	}
	if h.gameWorld != nil {
		if npc := h.gameWorld.NPCByID(id); npc != nil {
			if d := entity.DistanceBetween(player, npc); d > entity.InteractRange+npc.ReachExtra() {
				log.Printf("Loot: %s takes from %q's corpse, %.0f away", player.Name, npc.Name, d)
			}
		}
	}
	return c, player, inv
}

// corpseResetEvery is how long after a looter's opening of a corpse put its decay back
// another opening of it by the same looter does not again: a client sends two to four
// openings a click (Live petition 6259, the Phantoms' corpses' "reset 1 of 10" and
// "reset 2 of 10" in the same second).
const corpseResetEvery = 10 * time.Second

// corpseResetKey is a looter's opening of a corpse of one death.
type corpseResetKey struct {
	sess *session.Session
	npc  entity.EntityID
	died time.Time
}

// corpseReset reports whether sess's opening of npc's corpse of the death died at now
// puts its decay back: not when the same looter's did less than corpseResetEvery ago.
// Under ls.mu.
func (ls *lootState) corpseReset(sess *session.Session, npc entity.EntityID, died, now time.Time) bool {
	if ls.reset == nil {
		ls.reset = map[corpseResetKey]time.Time{}
	}
	k := corpseResetKey{sess, npc, died}
	if last, ok := ls.reset[k]; ok && now.Sub(last) < corpseResetEvery && !now.Before(last) {
		return false
	}
	if len(ls.reset) > 512 { // old openings forgotten
		for key, at := range ls.reset {
			if now.Sub(at) >= corpseResetEvery {
				delete(ls.reset, key)
			}
		}
	}
	ls.reset[k] = now
	return true
}

// takeableCount is how many of a corpse's records shown to char it may take now: all but
// those a loot lockout refuses it (lootlockout.go).
func (h *NPCWindowHandler) takeableCount(char uint32, view []database.CharInventoryEntry, now time.Time) int {
	n := 0
	for _, rec := range view {
		if lock := lootLockoutFor(rec.Pattern.PatternID); lock.Key != "" && h.lootLockoutRefusal(char, lock, now) != "" {
			continue
		}
		n++
	}
	return n
}
