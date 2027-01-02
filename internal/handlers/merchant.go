package handlers

import (
	"fmt"
	"log"
	"strings"
	"sync"
	"time"

	"github.com/eqoa/pkg/pkg/buffer"
	"github.com/eqoa/server/internal/database"
	"github.com/eqoa/server/internal/economy"
	"github.com/eqoa/server/internal/entity"
	"github.com/eqoa/server/internal/protocol"
	"github.com/eqoa/server/internal/session"
)

// The windows an NPC opens: merchant (this file), bank (bank.go) and
// blacksmith (blacksmith.go).
//
// CLIENT's VIClient::InteractWithTarget (0x00BD5B68 [V]) picks the request by
// the target's m_npcFlags (state record bytes 146-147, the low byte of
// npcs.npc_type): 0x004C for a merchant (1), 0x124D for a banker (2), 0x0061
// for a blacksmith (8), and 0x0004 (InteractHandler) for anything else. Each
// request carries the NPC's id, and so does every request made from the
// window, so the server keeps no window state but a merchant's list as last sent
// (buyback.go): it checks the NPC again each time — that it exists, carries the
// flag, and is within InteractRange.
//
// The client holds a request-pending flag per window (+0x1B304 merchant,
// VIBankControl +0x78C8 bank) and sends nothing more until a reply clears it.
// A refused request is answered with 0x00D7 (Msg00D7 [V]), which clears both
// and shows nothing.

// NPC flags as the client reads them (VICreatureEntity m_npcFlags).
const (
	npcFlagMerchant   = 0x01
	npcFlagBank       = 0x02
	npcFlagBlacksmith = 0x08
)

// merchantRate is the percentage 0x00B7 gives the client for selling
// (+0x1B308) and for buying (+0x1B30C). The reference server sends 100 and 100
// (ps2_main_capture), so an item sells and buys at its value.
const merchantRate = 100

// roseNotSold is a merchant's refusal of a Rose of Rehabilitation (ours).
const roseNotSold = "Merchants will not buy a Rose of Rehabilitation."

// wornNotSold is a merchant's refusal of an item the player wears (ours: a
// worn tool, such as a smith's hammer in the tool slot, was refused with no
// word, and the player could not tell why it would not sell).
const wornNotSold = "Take it off before you sell it."

// merchantGreeting is the line 0x00B7 ends with (m_merchantName, at most 127
// UTF-16 characters) for a merchant with no greeting of its own: its own is
// an npcdialog line of use shop (shopGreeting).
const merchantGreeting = "Have a look at my wares."

// shopGreeting is the greeting atop npc's merchant window to player: its
// npcdialog line of use shop, picked as a talk's line is (its own name's rows
// first, then its town's and role's: entity.World.ShopLine), clipped to
// greetingMax characters; merchantGreeting when it has none or the
// table cannot be read (a GM's ask of 2026-11-11: each merchant's own words,
// as live footage shows them).
func (h *NPCWindowHandler) shopGreeting(player *entity.Player, npc *entity.NPC) string {
	if h.gameWorld == nil || h.dialogLines == nil || player == nil || npc == nil {
		return merchantGreeting
	}
	rows, err := h.dialogLines()
	if err != nil {
		log.Printf("Merchant: npcdialog: %v", err)
		return merchantGreeting
	}
	line, ok := h.gameWorld.ShopLine(player, npc, rows)
	if !ok || strings.TrimSpace(line) == "" {
		return merchantGreeting
	}
	if r := []rune(line); len(r) > greetingMax {
		line = string(r[:greetingMax])
	}
	return line
}

// NPCWindowHandler runs the merchant, bank and blacksmith windows.
type NPCWindowHandler struct {
	// isGM is the chat handler's (acctlevel 1 or more): a GM is never refused by a
	// merchant (factionrefusal.go; the owner, 2026-11-21)
	isGM           func(*session.Session) bool
	sessionManager *session.Manager
	gameWorld      *entity.World
	inv            *database.InventoryStore
	// links are the item links a loot line names its items by (lootlinks.go): the
	// chat's store, so a click asks for them as for a player's
	links *ItemLinks

	// find and playerOf are the World's FindEntityByObjectID and
	// SessionPlayer, corpseLies and clearCorpse its CorpseLies and
	// ClearCorpse (SetGameWorld); tests stand in for them.
	find     func(*session.Session, uint32) (entity.Entity, bool)
	playerOf func(*session.Session) *entity.Player
	// groupOf is the sessions of a player's group but its own (tellGroupLooted)
	groupOf     func(*entity.Player) []*session.Session
	corpseLies  func(entity.EntityID) (time.Time, bool)
	clearCorpse func(entity.EntityID, time.Time) bool
	// refreshCorpse is the World's RefreshCorpse: a corpse opened lies on
	// (petition 2590)
	refreshCorpse func(entity.EntityID, time.Time) bool
	// workKill is the quests' WorkKill: a corpse's kill still in their queue
	// worked as it opens (questloot.go's workPendingKill); nil, none
	workKill func(entity.EntityID, time.Time)
	// guardsKill is the World's GuardsKill: a corpse the town guards made
	// is no one's to loot (entity/guards.go)
	guardsKill func(entity.EntityID) bool
	// afkLoot is the World's AFKLootRefused: no corpse opens for a player not
	// there (entity/attend.go)
	afkLoot func(p *entity.Player, id entity.EntityID, died, now time.Time) (line string, refused bool)
	// duelLoot is the World's ChallengeLooter: a Metal Moogie's corpse is his
	// challenger's alone to loot (entity/metalmoogie.go)
	duelLoot func(*session.Session, *entity.NPC) (duel, mine bool, line string)
	// takeOff is the EquipHandler's TakeOff: a worn item is taken off before
	// the bank or a trade moves it (nil: a worn item is refused, as before)
	takeOff func(*session.Session, *entity.Player, *database.CharInventoryEntry) bool

	// loot is the corpses (loot.go), made on first use; coinRoll rolls a
	// corpse's tunar (corpsecoins.go) and lootIntn its loot tables (loot.go's
	// rollLoot), rand.Intn when nil; lootFloat its categories' rolls
	// (lootcategory.go's rollCategories), rand.Float64 when nil.
	loot      *lootState
	lootOnce  sync.Once
	coinRoll  func(int) int
	lootIntn  func(int) int
	lootFloat func() float64
	// dropRules are the items' chances by who fought (droprules.go); nil, none
	dropRules *dropRules
	// questItem is whether an item is one a quest step names (QuestEngine.QuestItem): a
	// No Trade stack of one on a corpse is not shared one to a character (lootshare.go);
	// nil, none is
	questItem func(pattern int) bool
	// questNeeds is the quest that still needs what a player offers a merchant, ""
	// none (QuestEngine.NeedsItem, questneeds.go); nil, none does
	questNeeds func(p *entity.Player, pat *database.ItemPatternRecord, n int) string
	// questAsks is what is said the first time a player would sell an item that a
	// quest under way still needs and that trades (QuestEngine.PartingAsks); nil,
	// nothing
	questAsks func(p *entity.Player, pat *database.ItemPatternRecord, n int, how string) string
	// lootSeed is a creature's loot seed for its spawn (entity/spawnloot.go): the
	// corpse's dice where the hooks above are nil; nil: unseeded dice
	lootSeed func(*entity.NPC) uint64
	// spawnLoot is a creature's loot as its spawn rolled it, for its look
	// (entity/spawnlook.go, spawnloot.go): its corpse holds that; nil, none is kept
	spawnLoot func(*entity.NPC) (entity.SpawnLoot, bool)
	// isWild is the World's wildlife test (entity/wildlife.go): an animal's corpse
	// holds no tunar unless npccoins names it (corpsecoins.go); nil, none is wildlife
	isWild func(*entity.NPC) bool

	// auction is the auction house (auction.go): 0x1205, and what it holds
	// for a player filed as its bank opens
	auction *AuctionHouse

	// genie is the lamps' genies (genie.go): a window one opened is theirs
	genie *Genie

	// dialogLines is npcdialog (database.NPCDialog): a refusing merchant's own
	// words (factionrefusal.go). Nil: the chat line alone.
	dialogLines func() ([]database.NPCDialogLine, error)

	// intro asks a new character's merchant question in place of its first
	// window (cityintro.go); nil: none is asked
	intro *CityIntro

	// archivist is the Spell Archivists (archivist.go): a request for one's
	// window is answered with his question; nil, his shop opens at once
	archivist *Archivist

	// raid and raids are a raid's loot rules' World and state (raidloot.go)
	raid  raidHooks
	raids raidState

	// killRights is each corpse's kill group (lootrights.go), by creature:
	// entity.EntityID -> lootRight; groupIDOf is the World's GroupIDOf and
	// lootNow the holds' clock (time.Now when nil)
	killRights sync.Map
	// corpseMoved tells the World a left corpse's loot is its copy's (corpseleft.go)
	corpseMoved func(entity.EntityID)
	groupIDOf   func(*entity.Player) uint32
	// finderJoined is the World's FinderJoinedAt (nil: no one came by the group finder)
	finderJoined func(*entity.Player) time.Time
	lootNow      func() time.Time
}

// NewNPCWindowHandler creates the handler. inv may be nil (no database): the
// windows then refuse everything.
func NewNPCWindowHandler(sessionMgr *session.Manager, inv *database.InventoryStore) *NPCWindowHandler {
	return &NPCWindowHandler{sessionManager: sessionMgr, inv: inv}
}

// SetGameWorld sets the game world reference.
func (h *NPCWindowHandler) SetGameWorld(gw *entity.World) {
	h.gameWorld = gw
	h.find = gw.FindEntityByObjectID
	h.playerOf = gw.SessionPlayer
	h.groupOf = func(p *entity.Player) []*session.Session {
		var out []*session.Session
		for _, m := range gw.GroupMembers(p) {
			if m == p {
				continue
			}
			if s := gw.FindSessionByEntityID(m.ServerID); s != nil {
				out = append(out, s)
			}
		}
		return out
	}
	h.corpseLies = gw.CorpseLies
	h.clearCorpse = gw.ClearCorpse
	h.refreshCorpse = gw.RefreshCorpse
	h.guardsKill = gw.GuardsKill
	h.afkLoot = gw.AFKLootRefused
	h.duelLoot = gw.ChallengeLooter // a Metal Moogie's corpse is his challenger's (entity/metalmoogie.go)
	h.lootSeed = gw.NPCLootSeed     // loot determined at the spawn (entity/spawnloot.go)
	h.spawnLoot = gw.SpawnLootOf    // and rolled at it where its look shows it (entity/spawnlook.go)
	h.isWild = gw.IsWildlife        // an animal's corpse holds no tunar (corpsecoins.go)
	gw.OnCorpseGone(h.CorpsesGone)
	gw.OnCorpseLeft(h.moveCorpse) // a corpse left to lie 20 minutes (corpseleft.go)
	h.corpseMoved = gw.CorpseMoved
	h.groupIDOf = gw.GroupIDOf
	h.finderJoined = gw.FinderJoinedAt
	gw.OnKill(h.heardKillRight) // the kill group's alone (lootrights.go)
	h.setRaidHooks(gw)          // a raid's loot rules (raidloot.go)
	gw.SetRaidLoot(h.raidLootState)
}

// RegisterHandlers registers the window requests.
func (h *NPCWindowHandler) RegisterHandlers(r *Registry) {
	r.Register(protocol.OpcodeMerchantDiag, h.HandleMerchantOpen)
	r.Register(protocol.OpcodeMerchantBuy, h.HandleMerchantBuy)
	r.Register(protocol.OpcodeMerchantSell, h.HandleMerchantSell)
	r.Register(protocol.OpcodeBankUI, h.HandleBankOpen)
	r.Register(protocol.OpcodeBankItem, h.HandleBankItem)
	r.Register(protocol.OpcodeDepositBankTunar, h.HandleBankTunar)
	r.Register(protocol.OpcodeAuctionRequest, h.HandleAuction)
	r.Register(protocol.OpcodeBlackSmithMenu, h.HandleBlacksmithOpen)
	r.Register(protocol.OpcodeRequestRepair, h.HandleRepair)
	r.Register(protocol.OpcodeRepairAll, h.HandleRepairAll)
	r.Register(protocol.OpcodeCloseBlacksmithMenu, h.HandleBlacksmithClose)
	r.Register(protocol.OpcodeLootCorpse, h.HandleLootCorpse)
	r.Register(protocol.OpcodeClientCloseLoot, h.HandleLootClose)
	r.Register(protocol.OpcodeClientLoot, h.HandleLootItem)
	r.Register(protocol.OpcodeLootTakeAll, h.HandleLootAll)
}

// windowNPC resolves the NPC a window request names: it must be an NPC with
// the flag, within InteractRange of the session's player.
func (h *NPCWindowHandler) windowNPC(sess *session.Session, id uint32, flag int, what string) (*entity.Player, *entity.NPC, bool) {
	if h.find == nil || h.playerOf == nil {
		return nil, nil, false
	}
	player := h.playerOf(sess)
	if player == nil {
		return nil, nil, false
	}
	ent, ok := h.find(sess, id)
	if !ok {
		if npc, ok := h.genie.windowNPC(sess, id, flag); ok {
			return player, npc, true
		}
		log.Printf("%s: %s names object %d, which this session does not see", what, player.Name, id)
		return nil, nil, false
	}
	npc, ok := ent.(*entity.NPC)
	if !ok || npc.NPCType&0xFF&flag == 0 || !entity.InRange(player, npc, entity.InteractRange) {
		// a window the player's genie opened (genie.go): its id, or for the
		// bank any (CLIENT's target, whatever it is), while the window is
		// the player's; a real one in reach goes first
		if g, ok := h.genie.windowNPC(sess, id, flag); ok {
			return player, g, true
		}
	}
	if !ok || npc.NPCType&0xFF&flag == 0 {
		log.Printf("%s: %s names %q (object %d), which is not one", what, player.Name, entity.EntityName(ent), id)
		return nil, nil, false
	}
	if !entity.InRange(player, npc, entity.InteractRange) {
		log.Printf("%s: %s too far from %q (%.1f > %.1f)", what, player.Name, npc.Name,
			entity.DistanceBetween(player, npc), entity.InteractRange)
		return nil, nil, false
	}
	return player, npc, true
}

// refuse answers a request the server will not carry out: 0x00D7 clears the
// client's pending flags so the window takes requests again.
func refuse(sess *session.Session) {
	queueReliable(sess, protocol.OpcodeCancelPending, build(protocol.OpcodeCancelPending, 2, nil))
}

// --- the messages ---

// merchantBoxPayload is 0x00B7 as the dispatcher reads it [V]: the merchant's
// id (+0x1B300), the sell and buy rates (zigzag, +0x1B308 and +0x1B30C), the
// catalog as a VIItemList (VIItemList::Read 0x00BBC8D0: zigzag count, u32 key
// counter, the records), then the greeting (VIMemStream::ReadString16: u32
// characters, UTF-16). lines are finished records (buyback.go) that follow the
// catalog; the two may not pass the client's 40 together.
// capes is whether the client draws capes (readsCapes): to one that does not,
// a cape is a plain item (capes.go).
func merchantBoxPayload(id uint32, catalog []database.CharInventoryEntry, greeting string, capes bool, lines ...database.CharInventoryEntry) []byte {
	n := len(catalog) + len(lines)
	return build(protocol.OpcodeMerchantBox, 64+1024*(n+1), func(w *buffer.Writer) {
		w.WriteUint32(id)
		w.Write7BitEncodedInt64(merchantRate)
		w.Write7BitEncodedInt64(merchantRate)
		w.Write7BitEncodedInt64(int64(n))
		w.WriteUint32(uint32(n))
		for i := range catalog {
			rec := catalogRecord(catalog[i])
			writeSingleItem(w, &rec, i, capes)
		}
		for i := range lines {
			writeSingleItem(w, &lines[i], len(catalog)+i, capes)
		}
		protocol.WriteWideString(w, greeting)
	})
}

// addInvItemPayload is 0x003B: one record, ReadNetItem then
// VIItemList::AddItem(item, maxStack, 40) [V]. The client files it under its
// own counter, whatever key it carries; this sends that counter. capes is
// whether the client draws capes (readsCapes, capes.go).
func addInvItemPayload(e *database.CharInventoryEntry, key uint32, capes bool) []byte {
	return build(protocol.OpcodeAddInvItem, 1024, func(w *buffer.Writer) {
		writeSingleItem(w, e, int(key), capes)
	})
}

// removeInvItemPayload is 0x003C: u8 list index, u8 sound, zigzag count →
// Msg003C [V], VIItemList::Took. With the merchant open, a non-zero sound
// plays and clears the merchant's pending flag; the reference server sends 1 for a sale.
func removeInvItemPayload(index int, sound byte, n int) []byte {
	return build(protocol.OpcodeRemoveInvItem, 16, func(w *buffer.Writer) {
		w.WriteByte(byte(index))
		w.WriteByte(sound)
		w.Write7BitEncodedInt64(int64(n))
	})
}

// tunarPayload is 0x0052: zigzag, the purse (VIPlayer +0x34).
func tunarPayload(tunar int) []byte {
	return build(protocol.OpcodePlayerTunar, 16, func(w *buffer.Writer) {
		w.Write7BitEncodedInt64(int64(tunar))
	})
}

// --- prices, as the client computes them ---

// roundPercent is value × rate / 100, a remainder of 50 or more rounding up
// (GetMerchantPrice 0x00BCC950 [V], GetInvItemSellPrice 0x00BCC818 [A]).
func roundPercent(value, rate int) int {
	v := value * rate
	r := v / 100
	if v%100 >= 50 {
		r++
	}
	return r
}

// merchantPrice is GetMerchantPrice: what one of a catalog item costs.
func merchantPrice(value int) int { return roundPercent(value, merchantRate) }

// itemCondition is GetInvItemCondition (0x00BCC9C0 [V]): cur/max, 1 with no max.
func itemCondition(cur, max int) float32 {
	if max == 0 {
		return 1
	}
	return float32(cur) / float32(max)
}

// itemWear is GetInvItemWear (0x00BCC8C0 [V]).
func itemWear(cur, max int) float32 {
	c := itemCondition(cur, max)
	if c == 0 {
		return 0.5
	}
	if c == 1 {
		return 0
	}
	return (1 - c) * 0.5
}

// sellPrice is GetInvItemSellPrice: what one of an inventory item fetches —
// its value at the sell rate, less the share its wear takes.
func sellPrice(value, cur, max int) int {
	r := roundPercent(value, merchantRate)
	return r - int(float32(r)*itemWear(cur, max))
}

// merchantWouldPay is what a merchant would pay for one of a row, the price of
// buying one back after a Destroy (buyback.go): sellPrice, and nothing for what
// merchants do not buy.
func merchantWouldPay(row *database.CharInventoryEntry) int {
	if row.Pattern.PatternID == database.RoseOfRehabilitation || isPartyGood(&row.Pattern) {
		return 0
	}
	return sellPrice(row.Pattern.ItemCost, row.RemainHP, row.Pattern.MaxHP)
}

// --- merchant requests ---

// HandleMerchantOpen is 0x004C, u32 the merchant (InteractWithTarget's
// SendOpU32(76, m_target)): the window opens on 0x00B7 (MerchantOpen).
func (h *NPCWindowHandler) HandleMerchantOpen(sess *session.Session, msg *protocol.Message) error {
	r := buffer.NewReader(msg.Data())
	id, err := r.ReadUint32()
	if err != nil {
		return nil
	}
	player, npc, ok := h.windowNPC(sess, id, npcFlagMerchant, "Merchant")
	if !ok {
		refuse(sess)
		return nil
	}
	// a merchant whose faction holds the player in the red bands opens nothing
	// (factionrefusal.go, board #742)
	if h.merchantRefuses(sess, player, npc, true) {
		refuse(sess)
		return nil
	}
	// a quest's step to do at it is done first (questevents.go: CLIENT
	// never talks to an NPC with a window)
	if questsAtWindow(sess, player, npc) {
		return nil
	}
	// a new character's first window asks the merchant question instead
	// (cityintro.go); the next opens the shop
	if h.intro.MerchantAsk(sess, player) {
		refuse(sess)
		return nil
	}
	// a Spell Archivist asks first (archivist.go): his shop, the class's basic
	// spells or a clear book; the request cleared so his box shows, as a
	// quest's is
	if h.archivist.Ask(sess, player, npc, id) {
		refuse(sess)
		return nil
	}
	h.openMerchant(sess, player, npc, id, h.shopGreeting(player, npc))
	return nil
}

// openMerchant sends npc's catalog (npcitem by its NPCID), then what the player
// may buy back (buyback.go), as 0x00B7 under id, which CLIENT hands back with
// each buy and sale: an NPC's own id, or a genie's window (genie.go).
func (h *NPCWindowHandler) openMerchant(sess *session.Session, player *entity.Player, npc *entity.NPC, id uint32, greeting string) {
	l := h.merchantList(player, npc, readsCapes(sess))
	h.sendMerchantList(sess, id, greeting, l, nil)
	log.Printf("Merchant: %s opened %q (npc %d): %d items for sale, %d to buy back", player.Name, npc.Name, npc.NPCID, len(l.wares), len(l.lines))
}

// merchantNoRoom is a buy with no room for it in the pack: the game's word 823.
const merchantNoRoom = "You have no room in your inventory for that item."

// HandleMerchantBuy is 0x004A: zigzag catalog index, zigzag count, u32 the
// merchant (MerchantRequest 0x00BCCA38 [V]). The reference server answers 0x003B with the
// item, then 0x0052 with the purse.
func (h *NPCWindowHandler) HandleMerchantBuy(sess *session.Session, msg *protocol.Message) error {
	r := buffer.NewReader(msg.Data())
	index, e1 := r.Read7BitEncodedInt64()
	count, e2 := r.Read7BitEncodedInt64()
	id, e3 := r.ReadUint32()
	if e1 != nil || e2 != nil || e3 != nil {
		return nil
	}
	if !h.buy(sess, id, int(index), int(count)) {
		refuse(sess)
	}
	return nil
}

// cantAffordLine is the live game's red answer to a purchase the purse cannot
// cover (filmed at a merchant; CLIENT's words have no line of its own for it).
// The blacksmith's repair says it too: ours, not filmed.
const cantAffordLine = "You can't afford that."

func (h *NPCWindowHandler) buy(sess *session.Session, id uint32, index, count int) bool {
	player, npc, ok := h.windowNPC(sess, id, npcFlagMerchant, "MerchantBuy")
	inv := sessionInvList(sess)
	if !ok || h.inv == nil || inv == nil || count < 1 {
		return false
	}
	if h.merchantRefuses(sess, player, npc, false) { // a standing fallen with the window open (factionrefusal.go)
		return false
	}
	// the list last sent: past its wares a line to buy back (buyback.go), of
	// which the whole comes whatever the count
	if w := sessionMerchantWindow(sess); w != nil && w.id == id && index >= w.wares {
		return h.buyBack(sess, player, npc, inv, w, id, index)
	}
	catalog, err := h.waresFor(player, npc, readsCapes(sess)) // the list it was sent (buyback.go)
	if err != nil || index < 0 || index >= len(catalog) {
		log.Printf("MerchantBuy: %s asked %q for item %d of %d (%v)", player.Name, npc.Name, index, len(catalog), err)
		return false
	}
	item := catalog[index]
	p := &item.Pattern
	h.inv.ViewPattern(player.CharServerID, p) // the buyer's own view (heirloom.go)
	if h.noFoodFor(sess, player, npc, p) {    // the vampires' grocer feeds the living alone (mortalsnub.go)
		return false
	}
	price := merchantPrice(p.ItemCost)

	// A stack goes out as one record of count; anything else one at a time.
	// At most one stack, or one pack of records, per buy.
	qty, records := min(count, p.MaxStack), 1
	if p.MaxStack < 2 {
		qty, records = 1, min(count, inv.capacity())
	}
	bought := 0
	unlock := lockPurse(player.CharServerID) // the purchases and the purse after them (purse.go)
	for ; bought < records; bought++ {
		room := inv.wouldAdd(p.PatternID, qty, p.MaxStack)
		took := inv.loreRoom(p, room)
		if took == 0 {
			switch {
			case room > 0: // a Lore item held already (itemlist.go)
				SendClientMessage(sess, fmt.Sprintf(loreLine, p.ItemName))
				log.Printf("MerchantBuy: %s holds the Lore %q already", player.Name, p.ItemName)
			case bought == 0:
				// the list is full, or the stack is: said, where it was silent (the user,
				// 2026-11-08: "[a player] is having issues with buying staff of faykind and
				// heirloom weapon from vendor": a pack of 40, nothing told)
				SendClientMessage(sess, merchantNoRoom)
				log.Printf("MerchantBuy: %s has no room for %q", player.Name, p.ItemName)
			}
			break
		}
		cost := price * took
		if purse, ok := changePurse(h.gameWorld, player, -cost); !ok {
			log.Printf("MerchantBuy: %s cannot afford %d %q (%d > %d)", player.Name, took, p.ItemName, cost, purse)
			SendColoredChat(sess, cantAffordLine, 255, 63, 63)
			break
		}
		// A bought item comes new (the reference server's 0x003B carries the full
		// condition where its catalog record does not).
		fresh := item
		fresh.RemainHP = p.MaxHP
		rec, key, err := h.giveItem(player, inv, fresh, took, 0)
		if err != nil {
			log.Printf("MerchantBuy: %s: %v", player.Name, err)
			changePurse(h.gameWorld, player, cost)
			break
		}
		economy.Spent(economy.MerchantBuy, player.CharServerID, player.Name, cost)
		queueReliable(sess, protocol.OpcodeAddInvItem, addInvItemPayload(rec, key, readsCapes(sess)))
		log.Printf("MerchantBuy: %s bought %d %q from %q for %d", player.Name, took, p.ItemName, npc.Name, cost)
	}
	if bought > 0 {
		savePurseLocked(h.inv, h.gameWorld, player)
	}
	unlock()
	if bought == 0 {
		return false
	}
	sendPurse(sess, h.gameWorld, player)
	return true
}

// giveItem files n of rec's item into a list the way the client's AddItem
// will (onto the first record of the same item when it stacks, else a new
// record at the end), in the database and in the mirror. location is 0 for
// the inventory, 1 for the bank. rec carries the condition and charges the
// item arrives with. It returns the record to send and the key the client
// files it under.
func (h *NPCWindowHandler) giveItem(player *entity.Player, l *invList, rec database.CharInventoryEntry, n, location int) (*database.CharInventoryEntry, uint32, error) {
	return h.giveItemWithLockout(player, l, rec, n, location, database.LootLockout{}, time.Time{})
}

func (h *NPCWindowHandler) giveItemWithLockout(player *entity.Player, l *invList, rec database.CharInventoryEntry, n, location int,
	lock database.LootLockout, now time.Time) (*database.CharInventoryEntry, uint32, error) {
	p := &rec.Pattern
	if rec.Charges == 0 {
		rec.Charges = h.inv.ItemCharges(p.PatternID) // a new one holds them all
	}
	out := wireRecord(rec)
	out.StackLeft = n
	i := l.stackOnto(p.PatternID, p.MaxStack)
	var itemID, stack int
	if i >= 0 {
		have, _ := l.at(i)
		itemID, stack = have.itemID, have.qty+n
	}
	var err error
	switch {
	case lock.Key != "":
		itemID, err = h.inv.GrantLockedLoot(player.CharServerID, rec, n, itemID, stack, location, lock, now)
	case i >= 0:
		err = h.inv.AddToStack(player.CharServerID, itemID, n)
	default:
		itemID, err = h.inv.AddCharItem(player.CharServerID, p.PatternID, n, rec.RemainHP, rec.Charges, location)
	}
	if err != nil {
		return nil, 0, err
	}
	out.ItemID = itemID
	key, _ := l.add(itemID, p.PatternID, n, p.MaxStack)
	return &out, key, nil
}

// carryInstanceAura moves a copy's own aura (database/instanceaura.go) from
// the row it left to the row it became, when a whole record crossed as a new
// row (a trade, the bank's part path); logged, never refusing the move.
func (h *NPCWindowHandler) carryInstanceAura(from, to int) {
	if h.inv == nil || from == to {
		return
	}
	if err := h.inv.CarryInstanceAura(from, to); err != nil {
		log.Printf("instanceaura: carrying item %d's aura to %d: %v", from, to, err)
	}
}

// wireRecord is a row as a record the server sends outside the MemoryDump:
// not equipped and on no quick slot — the record's fifth field is the quick
// slot (VINetItem +0x10; QuickSlot in the client's parser), not the database's
// location, and the reference server sends -1 for both in 0x00B7 and 0x003B.
func wireRecord(e database.CharInventoryEntry) database.CharInventoryEntry {
	e.EquipLoc = -1
	e.Location = -1
	return e
}

// catalogRecord is a catalog row as 0x00B7 lists it: at least one, and new
// when npcitem gives no condition.
func catalogRecord(e database.CharInventoryEntry) database.CharInventoryEntry {
	e = wireRecord(e)
	if e.StackLeft < 1 {
		e.StackLeft = 1
	}
	if e.RemainHP <= 0 {
		e.RemainHP = e.Pattern.MaxHP
	}
	return e
}

// HandleMerchantSell is 0x004B: u32 the item's key, zigzag count, u32 the
// merchant (SellItem 0x00BCCA80 [V]). The reference server answers 0x003C (the list
// index, sound 1, the count) and 0x0052.
func (h *NPCWindowHandler) HandleMerchantSell(sess *session.Session, msg *protocol.Message) error {
	r := buffer.NewReader(msg.Data())
	key, e1 := r.ReadUint32()
	count, e2 := r.Read7BitEncodedInt64()
	id, e3 := r.ReadUint32()
	if e1 != nil || e2 != nil || e3 != nil {
		return nil
	}
	if !h.sell(sess, id, key, int(count)) {
		refuse(sess)
	}
	return nil
}

func (h *NPCWindowHandler) sell(sess *session.Session, id, key uint32, n int) bool {
	player, npc, ok := h.windowNPC(sess, id, npcFlagMerchant, "MerchantSell")
	inv := sessionInvList(sess)
	if !ok || h.inv == nil || inv == nil || n < 1 {
		return false
	}
	if h.merchantRefuses(sess, player, npc, false) { // a standing fallen with the window open (factionrefusal.go)
		return false
	}
	i := inv.index(key)
	rec, found := inv.at(i)
	if !found || rec.qty < n {
		log.Printf("MerchantSell: %s sells %d of key %d, which the inventory does not hold", player.Name, n, key)
		if !found {
			resyncItems(sess, player.Name, fmt.Sprintf("MerchantSell: the client holds no record with key %d", key)) // itemsync.go
		}
		return false
	}
	row, err := h.inv.GetCharItem(player.CharServerID, rec.itemID)
	if err != nil {
		log.Printf("MerchantSell: %s: %v", player.Name, err)
		return false
	}
	// a worn cape, which a client that does not draw capes holds as a plain
	// item (capes.go), comes off first, as the bank and a trade take one off
	if row.EquipLoc == equipCape && !readsCapes(sess) && h.takeOff != nil && !h.takeOff(sess, player, &row) {
		return false
	}
	if row.EquipLoc != -1 {
		SendColoredChat(sess, wornNotSold, scribeRefusalRGB[0], scribeRefusalRGB[1], scribeRefusalRGB[2])
		log.Printf("MerchantSell: %s tried to sell %q while wearing it", player.Name, row.Pattern.ItemName)
		return false
	}
	if row.Pattern.PatternID == database.RoseOfRehabilitation {
		// its worth is a path chosen again at a rehabilitator (rehab.go), not
		// tunar: a merchant paying its value would make each epic's rose
		// ten million tunar
		SendColoredChat(sess, roseNotSold, scribeRefusalRGB[0], scribeRefusalRGB[1], scribeRefusalRGB[2])
		log.Printf("MerchantSell: %s offered %q to %q, which merchants do not buy", player.Name, row.Pattern.ItemName, npc.Name)
		return false
	}
	if isPartyGood(&row.Pattern) {
		// given away at the New Year's party: tunar for it would be tunar for nothing (partypopper.go)
		SendColoredChat(sess, partyNotSold, scribeRefusalRGB[0], scribeRefusalRGB[1], scribeRefusalRGB[2])
		return false
	}
	if h.questNeeds != nil {
		// a No Trade item a quest still needs (questneeds.go; petitions 6527, 6773)
		if quest := h.questNeeds(player, &row.Pattern, n); quest != "" {
			SendColoredChat(sess, questNotSold(row.Pattern.ItemName, quest), scribeRefusalRGB[0], scribeRefusalRGB[1], scribeRefusalRGB[2])
			log.Printf("MerchantSell: %s offered %d %q to %q, which %q still needs", player.Name, n, row.Pattern.ItemName, npc.Name, quest)
			return false
		}
	}
	if h.questAsks != nil {
		if line := h.questAsks(player, &row.Pattern, n, partSell); line != "" {
			SendColoredChat(sess, line, scribeRefusalRGB[0], scribeRefusalRGB[1], scribeRefusalRGB[2])
			log.Printf("MerchantSell: %s asked before selling %d %q to %q", player.Name, n, row.Pattern.ItemName, npc.Name)
			return false
		}
	}
	paid := n * sellPrice(row.Pattern.ItemCost, row.RemainHP, row.Pattern.MaxHP)
	unlock := lockPurse(player.CharServerID) // purse.go
	_, ok = changePurse(h.gameWorld, player, paid)
	if ok {
		if err = h.takeItem(player, inv, i, rec, n); err != nil {
			changePurse(h.gameWorld, player, -paid)
		} else {
			savePurseLocked(h.inv, h.gameWorld, player)
		}
	}
	unlock()
	if !ok || err != nil {
		log.Printf("MerchantSell: %s: %v", player.Name, err)
		return false
	}
	economy.Made(economy.MerchantSell, player.CharServerID, player.Name, paid)
	keepBuyBack(h.inv, player, &row, n, paid, database.BuyBackSold)
	h.refreshMerchant(sess, player, npc, id) // the line it makes, before the answer (buyback.go)
	queueReliable(sess, protocol.OpcodeRemoveInvItem, removeInvItemPayload(i, 1, n))
	sendPurse(sess, h.gameWorld, player)
	log.Printf("MerchantSell: %s sold %d %q to %q for %d", player.Name, n, row.Pattern.ItemName, npc.Name, paid)
	return true
}

// takeItem takes n off the record at list index i, in the database and in
// the mirror (VIItemList::Took: the record leaves the list when none is left).
func (h *NPCWindowHandler) takeItem(player *entity.Player, l *invList, i int, rec invRec, n int) error {
	err := h.inv.TakeItems(player.CharServerID, rec.itemID, n)
	if err != nil {
		return err
	}
	l.took(i, n)
	return nil
}

// spendTunar takes amount tunar from the player, kept and shown, when it has
// that much (a waysender's fee: interact.go's travel).
func (h *NPCWindowHandler) spendTunar(sess *session.Session, player *entity.Player, amount int) bool {
	if _, ok := movePurse(h.inv, h.gameWorld, player, -amount); !ok {
		return false
	}
	sendPurse(sess, h.gameWorld, player)
	return true
}

// saveTunar stores the purse. It writes the purse alone: the bank's tunar
// moves only under bankMu (the bank's own moves, the auction house), and a
// purse's save from a copy of the Player read before an auction paid into the
// bank wrote the bank back as it was (the payment lost).
func (h *NPCWindowHandler) saveTunar(player *entity.Player) {
	savePurse(h.inv, h.gameWorld, player)
}
