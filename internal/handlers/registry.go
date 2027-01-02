package handlers

import (
	"fmt"
	"github.com/eqoa/server/internal/auth"
	"log"
	"sync"

	"github.com/eqoa/server/internal/database"
	"github.com/eqoa/server/internal/entity"
	"github.com/eqoa/server/internal/polls"
	"github.com/eqoa/server/internal/protocol"
	"github.com/eqoa/server/internal/session"
	"github.com/eqoa/server/internal/shardchat"
	"github.com/eqoa/server/internal/shardpost"
)

// Handler is a function that handles a game message.
type Handler func(sess *session.Session, msg *protocol.Message) error

// Registry maps opcodes to their handlers.
type Registry struct {
	handlers map[protocol.GameOpcode]Handler
	mu       sync.RWMutex

	// authHandler is retained so login tickets can be attached after the
	// handlers are built.
	authHandler *AuthHandler
	chatHandler *ChatHandler
	mailHandler *MailHandler
	memories    *MemoryBoard // nil without a database
	memoryTable memoryTable
	pollStore   *polls.Store
}

// SetPolls supplies the shared account store before RegisterDefaultHandlers.
func (r *Registry) SetPolls(store *polls.Store) { r.pollStore = store }

// SetShardChat binds the registered game handlers to their local panel before serving players.
func (r *Registry) SetShardChat(id string) *shardchat.Chat {
	h := r.chatHandler
	if h == nil {
		return nil
	}
	h.shards = shardchat.New(shardchat.FromConfig(id), h.receiveShardChat)
	return h.shards
}

// SetShardPost joins the mail (mailshard.go) and the Board of Memories (memoryshare.go) to the other server's, before
// serving players. id is this server's gm.shard_id.
func (r *Registry) SetShardPost(id string) *shardpost.Link {
	if r.mailHandler == nil {
		return nil
	}
	post := shardpost.New(shardchat.FromConfig(id))
	r.mailHandler.Share(post)
	if r.memories != nil {
		r.memories.Share(r.memoryTable, post)
		go r.memories.AdoptRows()
	}
	return post
}

// SetPlayerTermsAllowed checks the account at the handshake and at character selection.
func (r *Registry) SetPlayerTermsAllowed(allowed func(int) bool) {
	r.authHandler.playerTermsAllowed = allowed
	if r.authHandler.characterHandler != nil { // the login service has none (RegisterLoginHandlers)
		r.authHandler.characterHandler.playerTermsAllowed = allowed
	}
}

// SetGMOnly keeps everyone but a GM's account out of this server (gmonly.go).
func (r *Registry) SetGMOnly(isGM func(accountID int) bool) {
	r.authHandler.gmOnly = isGM
	r.authHandler.characterHandler.gmOnly = isGM
}

// SetServerListGM says whose accounts a GM-only entry of the server list is
// sent to (ServerHandler.listFor).
func (r *Registry) SetServerListGM(isGM func(accountID int) bool) {
	r.authHandler.serverHandler.isGM = isGM
}

// ResendServerList sends every session signed in its server list again, so an
// entry that just opened shows open on the screen that lists it (CLIENT reads
// a new list there, Msg07B3). Each goes out with the answer to the session's
// next packet. It returns how many were queued one.
func (r *Registry) ResendServerList(sm *session.Manager) int {
	n := 0
	sm.ForEach(func(s *session.Session) bool {
		if s.AccountID() > 0 {
			r.authHandler.serverHandler.SendServerList(s)
			n++
		}
		return true
	})
	return n
}

// SetPasswordChecker lets the UDP handshake sign a username with no ticket in
// by the password its token carries. See AuthHandler.SetPasswordChecker.
func (r *Registry) SetPasswordChecker(c PasswordChecker) {
	if r.authHandler != nil {
		r.authHandler.SetPasswordChecker(c)
	}
}

// SetEmailRefusal has the UDP handshake refuse an account with no verified
// e-mail past the cutoff. See AuthHandler.SetEmailRefusal.
func (r *Registry) SetEmailRefusal(f func(accountID int) bool) {
	if r.authHandler != nil {
		r.authHandler.SetEmailRefusal(f)
	}
}

// SetLoginTickets makes the UDP handshake require a completed TCP login. See
// AuthHandler.SetLoginTickets.
func (r *Registry) SetLoginTickets(t *auth.TicketStore) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.authHandler != nil {
		r.authHandler.SetLoginTickets(t)
	}
}

// SetServers makes the server list clients are sent (ShardList). See
// ServerHandler.SetServers.
func (r *Registry) SetServers(servers []ServerInfo) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.authHandler != nil && r.authHandler.serverHandler != nil {
		r.authHandler.serverHandler.SetServers(servers)
	}
}

// NewRegistry creates a new handler registry.
func NewRegistry() *Registry {
	return &Registry{
		handlers: make(map[protocol.GameOpcode]Handler),
	}
}

// Register adds a handler for an opcode.
func (r *Registry) Register(opcode protocol.GameOpcode, handler Handler) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.handlers[opcode] = handler
}

// RegisterAll registers multiple handlers at once.
func (r *Registry) RegisterAll(handlers map[protocol.GameOpcode]Handler) {
	r.mu.Lock()
	defer r.mu.Unlock()
	for opcode, handler := range handlers {
		r.handlers[opcode] = handler
	}
}

// Get retrieves a handler for an opcode.
func (r *Registry) Get(opcode protocol.GameOpcode) (Handler, bool) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	handler, ok := r.handlers[opcode]
	return handler, ok
}

// Handle dispatches a message to the appropriate handler.
func (r *Registry) Handle(sess *session.Session, msg *protocol.Message) error {
	handler, ok := r.Get(msg.Opcode)
	if !ok {
		// LOG THE PAYLOAD, not just the opcode number.
		//
		// 0x00D8 arrived once from a live PS2, was logged as a bare opcode, and
		// is now unidentifiable: it appears in no capture, no decompilation
		// note and no opcode-verify table, so the one sample we had is gone.
		// An opcode number alone says nothing; the bytes are what let the next
		// occurrence be identified.
		data := msg.Data()
		const maxDump = 128
		dump := data
		truncated := ""
		if len(dump) > maxDump {
			dump = dump[:maxDump]
			truncated = fmt.Sprintf(" (first %d of %d)", maxDump, len(data))
		}
		log.Printf("Unhandled opcode: 0x%04X (%s) from %s len=%d%s hex=%x",
			uint16(msg.Opcode), msg.Opcode.String(), sess.RemoteAddr(),
			len(data), truncated, dump)
		return nil
	}

	if err := handler(sess, msg); err != nil {
		log.Printf("Handler error for opcode 0x%04X: %v", msg.Opcode, err)
		return err
	}

	return nil
}

// HandleMessage processes a message based on its type.
func (r *Registry) HandleMessage(sess *session.Session, msg *protocol.Message) error {
	switch msg.Type {
	case protocol.MessageTypePing:
		return r.handlePing(sess, msg)
	case protocol.MessageTypeReliable, protocol.MessageTypeSegmentReliable:
		return r.Handle(sess, msg)
	case protocol.MessageTypeUnreliable:
		return r.handleUnreliable(sess, msg)
	default:
		if msg.Type.IsStateChannel() {
			return r.handleStateChannel(sess, msg)
		}
		log.Printf("Unknown message type: 0x%02X", msg.Type)
		return nil
	}
}

// handlePing processes a ping message.
func (r *Registry) handlePing(sess *session.Session, msg *protocol.Message) error {
	// Ping messages update activity and may trigger a pong response
	sess.UpdateActivity()

	// Queue acknowledgment flags
	sess.Queue().SetBodyFlags(protocol.BodyFlagGuaranteedAck | protocol.BodyFlagFlushAck)

	return nil
}

// handleUnreliable processes an unreliable message.
func (r *Registry) handleUnreliable(sess *session.Session, msg *protocol.Message) error {
	// Dispatch to handler if registered
	return r.Handle(sess, msg)
}

// handleStateChannel processes a state channel message.
func (r *Registry) handleStateChannel(sess *session.Session, msg *protocol.Message) error {
	// State channel messages contain client state updates (position, camera, etc.)
	conn := sess.Connection()

	// Update client state
	clientState := conn.GetClientState()
	clientState.SeqNum = msg.Sequence

	// Store the data for processing
	// This would be parsed for position updates, etc.

	// Flag that we need to ack this
	sess.Queue().SetBodyFlags(protocol.BodyFlagClientUpdateAck)

	return nil
}

// RegisterDefaultHandlers registers the default set of handlers.
func RegisterDefaultHandlers(r *Registry, charStore *database.SQLiteCharacterStore, accountStore *database.SQLiteAccountStore, sessionMgr *session.Manager, serverIP string, gameWorld *entity.World, invStore *database.InventoryStore, spellStore *database.SpellbookStore) *ServerHandler {
	// Create handler instances
	serverHandler := NewServerHandler(serverIP)
	charHandler := NewCharacterHandler(charStore, sessionMgr, invStore, spellStore)
	keepChars.Store(charHandler) // a restart's resumed sessions (keep.go)
	if gameWorld != nil {
		charHandler.SetGameWorld(gameWorld)
		// A dead player's respawn: the login spawn and a MemoryDump (respawn.go)
		gameWorld.OnPlayerRespawn(charHandler.respawnPlayer)
		// a rez's offer, its kind before its caster's name (entity.RezPrompt), and its answer
		// (petition 1051; jibrish, 2026-12-07)
		gameWorld.OnRezOffer(func(sess *session.Session, prompt string) { SendSummonPrompt(sess, prompt, true) })
		r.Register(protocol.OpcodeSummonAnswer, charHandler.handleRezAnswer)
		// CLIENT's answer to 0x077A, the "outmatched" refusal (Mr. Moogie's: entity/moogie.go): nothing
		// to do, only kept off the "Unhandled opcode" lines
		r.Register(protocol.OpcodeOutMatchedAck, func(*session.Session, *protocol.Message) error { return nil })
		// Return Home's landing: a teleport there (cast.go)
		gameWorld.OnGate(charHandler.gatePlayer)
		// the gates, portals, circles and evacuations (gates.go)
		gameWorld.OnTravel(charHandler.travelPlayer)
		gameWorld.SetLoadableWorlds(LoadableWorlds)
	}
	authHandler := NewAuthHandlerFull(serverHandler, charHandler, accountStore)
	r.mu.Lock()
	r.authHandler = authHandler
	r.mu.Unlock()
	chatHandler := NewChatHandler(sessionMgr)
	r.chatHandler = chatHandler
	keepChat.Store(chatHandler) // what a restart carries of its GM channel (keepgm.go)
	if gameWorld != nil {
		chatHandler.SetGameWorld(gameWorld)
	}
	// item links in chat (itemlinks.go): the records read as a client is sent
	// them, the links a keep restart carries
	if invStore != nil {
		chatHandler.linkRows = invStore
	}
	keepLinks.Store(chatHandler.links)
	if accountStore != nil {
		chatHandler.SetAccessLevels(accountStore)
	}
	// a GM's level and purse kept, and #template (devcmds.go, template.go)
	var progress progressStore
	if charStore != nil {
		progress = charStore
	}
	var purse purseStore
	if invStore != nil {
		purse = invStore
	}
	chatHandler.SetStores(progress, purse)
	if charStore != nil {
		chatHandler.SetMasteryStore(charStore)
		// the live client's resets and #banktunar (gmresets.go)
		chatHandler.SetResetStore(charStore)
	}
	chatHandler.SetTemplate(charHandler.ApplyTemplate)
	// #fx and #spellfx: the spells and their visuals (spellfx.go)
	if spellStore != nil {
		chatHandler.SetSpellVisuals(spellStore)
	}
	targetHandler := NewTargetHandler(sessionMgr)
	if gameWorld != nil {
		targetHandler.SetGameWorld(gameWorld)
	}
	targetHandler.SetInventoryStore(invStore)
	combatHandler := NewCombatHandler(sessionMgr)
	if gameWorld != nil {
		combatHandler.SetGameWorld(gameWorld)
	}
	combatHandler.SetInventoryStore(invStore)
	equipHandler := NewEquipHandler(sessionMgr, invStore, spellStore, charHandler)
	equipHandler.dice = chatHandler.RollTheDice
	if gameWorld != nil {
		equipHandler.SetGameWorld(gameWorld)
		// No Rent that lasts its hours (norent.go): the sweep that takes the copies whose hours are up
		if charStore != nil {
			equipHandler.StartNoRentSweep(charStore.DB())
		}
	}
	charHandler.gearSets = equipHandler.SendGearSets
	// potions: every item's use, the spells that give them, the throws that
	// take them (potion.go, entity/potion.go)
	if gameWorld != nil {
		equipHandler.LoadPotions()
		// the World runs each in a goroutine of its own: under the session's
		// item lists' hold, as a handler is (session.LockItems; itemsync.go)
		gameWorld.OnSummonItem(func(sess *session.Session, char uint32, item string, count int, spell string) {
			withItems(sess, func() { equipHandler.summonItem(sess, char, item, count, spell) })
		})
		gameWorld.OnPotionThrown(func(sess *session.Session, char uint32, pattern int) {
			withItems(sess, func() { equipHandler.potionThrown(sess, char, pattern) })
		})
		gameWorld.OnAmmoSpent(func(sess *session.Session, char uint32, kind int) { // a bow's arrow, a crossbow's bolt (ammo.go)
			withItems(sess, func() { equipHandler.ammoSpent(sess, char, kind) })
		})
		// worn items' wear in combat (itemwear.go, entity/durability.go): not under the
		// item hold, which a repair holds as it waits on these
		gameWorld.OnItemWear(equipHandler.itemWear)
		gameWorld.OnPlayerLeaving(gameWorld.FlushWearOf) // the last of it as a player leaves
	}
	interactHandler := NewInteractHandler(sessionMgr)
	if gameWorld != nil {
		interactHandler.SetGameWorld(gameWorld)
		if charStore != nil && invStore != nil {
			interactHandler.icetombChest = equipHandler.claimIcetombRelic
			gameWorld.OnIcetombRelicReturn(equipHandler.returnIcetombRelic)
		}
	}
	whoHandler := NewWhoHandler(sessionMgr)
	if gameWorld != nil {
		whoHandler.SetGameWorld(gameWorld)
	}
	classMasteryHandler := NewClassMasteryHandler(sessionMgr)
	// the share of experience going to mastery points, kept (entity/mastery.go)
	if gameWorld != nil {
		classMasteryHandler.SetGameWorld(gameWorld)
	}
	if charStore != nil {
		classMasteryHandler.SetStore(charStore)
	}
	if spellStore != nil {
		classMasteryHandler.SetSpellbook(spellStore)
		classMasteryHandler.legacyMastery = spellStore.IsLegacyMastery // an older form's rank (legacyforms.go)
	}
	chatHandler.SetClassMastery(classMasteryHandler)
	interactHandler.cm = classMasteryHandler // a /mastery run's box (cmrun.go)
	connStatsHandler := NewConnStatsHandler()
	// the GM's channel (gmchannel.go): sent at world entry, its items and
	// renames kept, a player's counters relayed, chat gated, a leaver forgotten
	var names nameStore
	if charStore != nil {
		names = charStore
	}
	chatHandler.SetGMStores(invStore, names)
	charHandler.gmChannel = chatHandler.SendGMChannel
	connStatsHandler.relay = chatHandler.gmNetStats
	if gameWorld != nil {
		gameWorld.OnPlayerLeaving(chatHandler.gmLeft)
		gameWorld.OnPlayerLeaving(chatHandler.campfixLeft) // a logout discards its camp report (campfix.go)
	}
	trainingHandler := NewTrainingHandler(sessionMgr, charStore)
	if gameWorld != nil {
		trainingHandler.SetGameWorld(gameWorld)
	}
	factionHandler := NewFactionHandler(sessionMgr)
	if gameWorld != nil {
		factionHandler.SetGameWorld(gameWorld)
	}

	// Register auth handlers
	authHandler.RegisterHandlers(r)

	// Register character handlers
	charHandler.RegisterHandlers(r)

	// Register chat handlers
	chatHandler.RegisterHandlers(r)
	chatHandler.RegisterGMChannel(r)

	// Register target handlers
	targetHandler.RegisterHandlers(r)

	// Register combat handlers
	combatHandler.RegisterHandlers(r)

	// Register equip handlers (InteractItem 0x003E). Without this, equipping
	// anything in game fell through to "Unhandled opcode".
	equipHandler.RegisterHandlers(r)

	// Register interact handlers
	interactHandler.RegisterHandlers(r)

	// The merchant, bank and blacksmith windows (merchant.go, bank.go,
	// blacksmith.go): the requests InteractWithTarget sends instead of 0x0004.
	npcWindowHandler := NewNPCWindowHandler(sessionMgr, invStore)
	targetHandler.corpseCon = npcWindowHandler.ConsideredCorpse // a corpse's lock said on a con (lootrights.go)
	npcWindowHandler.isGM = chatHandler.isGM                    // GMs are served by every merchant (factionrefusal.go)
	npcWindowHandler.links = chatHandler.links                  // loot lines' item links (lootlinks.go)
	keepWindows.Store(npcWindowHandler)                         // what a restart carries of the corpses (keep.go)
	acctBankWindows.Store(npcWindowHandler)                     // the account bank's sessions kept in step (accountbank.go)
	npcWindowHandler.takeOff = equipHandler.TakeOff             // a worn item banked or traded comes off first
	if gameWorld != nil {
		npcWindowHandler.SetGameWorld(gameWorld)
		// a purse the World changes (entity/workbookmore.go: a pickpocket's take)
		gameWorld.OnPurse(func(p *entity.Player) { savePurse(invStore, gameWorld, p) }) // purse.go
	}
	npcWindowHandler.RegisterHandlers(r)
	// The raid's windows and commands (raidcmds.go, raidloot.go): vanilla's rolls and
	// menu, and the typed commands the chat hands over
	raidHandler := NewRaidHandler(gameWorld, npcWindowHandler)
	raidHandler.RegisterHandlers(r)
	chatHandler.raid = raidHandler
	// The auction house (auction.go, database/auction.go): 0x1205 on its
	// tables, the sweep that closes lots at their time (at once at a start:
	// what ended while the server was down), and a player's bank made right
	// as it logs in
	if charStore != nil {
		house := NewAuctionHouse(charStore.DB(), npcWindowHandler)
		house.isGM = chatHandler.isGM
		charHandler.auction = house
		// the live forms' answer (livefeatures.go offers them)
		r.Register(protocol.OpcodeAuctionForm, house.HandleForm)
		if gameWorld != nil {
			house.SetGameWorld(gameWorld)
			house.Start()
		}
	}
	// heirlooms (heirloom.go): each character's figures on its records, the
	// worn gear refreshed at a level up
	if charStore != nil {
		itemOwners.Store(charStore.DB()) // records one character alone may wear (itemowner.go)
		heirlooms := NewHeirlooms(charStore.DB())
		charHandler.heirlooms = heirlooms
		heirlooms.Start(gameWorld, func(p *entity.Player) {
			charHandler.applyEquipmentFromDB(p, p.CharServerID, false)
		})
	}
	interactHandler.corpse = npcWindowHandler.OpenCorpse
	// a waysender's fee, and the bind points spiritmasters give
	interactHandler.spend = npcWindowHandler.spendTunar
	// the coachmen's GMs, offered every coach town (coachledger.go)
	interactHandler.isGM = chatHandler.isGM
	interactHandler.dabrishLevel, interactHandler.dabrishMastery = chatHandler.applyLevel, chatHandler.giveMastery // dabrish.go
	interactHandler.dabrishEpic = newDabrishEpics(invStore)                                                        // his epic exchange (dabrishepic.go)
	interactHandler.favor = NewMoogieFavor(invStore, spellStore)                                                   // Mr. Moogie's favor (metalmoogie.go)
	interactHandler.buffer = NewBuffer(gameWorld, spellStore)                                                      // Buffer's casts (buffer.go)
	interactHandler.heroicMarkInventory = invStore
	if invStore != nil {
		interactHandler.recharge = invStore // Master Lizzlen's recharge (lizzlen.go)
	}
	if charStore != nil {
		// the Testing Heroes Vendor (heroes.go): his stock for the faction's
		// standing, kept at each purchase; and the training points an item's
		// use gives, kept at once (potion.go)
		interactHandler.heroes = NewHeroes(gameWorld, charStore.DB(), invStore, charStore)
		if interactHandler.heroes != nil {
			interactHandler.heroes.links = chatHandler.links // a ware shown as an item link (heroes.go, petition 1876)
		}
		// the shops paid in an item, the Toy Shoppe's (tokenshop.go)
		interactHandler.tokenShop = NewTokenShop(gameWorld, charStore.DB(), invStore)
		if interactHandler.tokenShop != nil {
			interactHandler.tokenShop.links = chatHandler.links
			interactHandler.tokenShop.chars = charStore // a standing spent is kept at once
		}
		interactHandler.bugBoard = NewBugBoard(charStore.DB())   // the Bug Finder Leaderboard (bugboard.go)
		interactHandler.ideaBoard = NewIdeaBoard(charStore.DB()) // the Idea Contributors board (ideaboard.go)
		memorialDB.Store(charStore.DB())                         // the Memorial of the Fallen, the Hardcore Leaderboard (memorial.go)
		equipHandler.training = charStore
		interactHandler.binds = charStore
		// the stables' ledgers (coachledger.go)
		interactHandler.ledger = charStore
		// what a town's people and the guards say (entity/dialog.go)
		interactHandler.SetDialogLines(charStore.DB().NPCDialog)
		interactHandler.recentDuels = charStore.DB().RecentArenaDuels
		interactHandler.SetTalkTrees(charStore.DB().NPCTalk)      // npctalk.go: NPC talk trees (work board 883)
		npcWindowHandler.SetDialogLines(charStore.DB().NPCDialog) // a refusing merchant's own words (factionrefusal.go), a shop's greeting (merchant.go)
		// the librarians' lore books (librarian.go, petition 3831) and their window's 0x7EA8/0x7EA9
		interactHandler.library = NewLibrarian(gameWorld, charStore.DB().LoreBooks)
		interactHandler.library.RegisterHandlers(r)
		if gameWorld != nil {
			gameWorld.SetAmbientLines(charStore.DB().NPCDialog) // the NPCs' unprompted lines (entity/ambient.go)
		}
		// what the signs and boards say (signs.go)
		interactHandler.SetSignTexts(charStore.DB().SignTexts)
		interactHandler.SetLightSpheres(charStore.DB().LightSpheres) // lightsphere.go: spheres known by their place
		// who says which bosses are up (overseer.go)
		interactHandler.overseers = charStore.DB().NPCOverseers
		boardSpells := database.NewSpellbookStore(charStore.DB())
		interactHandler.SetBoardInvis(func() (entity.CastSpell, bool) { return BoardInvisSpell(boardSpells) })
	}

	// Trading between players (trade.go): 0x0057 and 0x0056.
	tradeHandler := NewTradeHandler(sessionMgr, npcWindowHandler)
	keepTrades.Store(tradeHandler) // a restart calls its trades off (keep.go)
	if gameWorld != nil {
		tradeHandler.SetGameWorld(gameWorld)
	}
	tradeHandler.RegisterHandlers(r)

	// Tradeskills (craft.go): 0x1101, the Recipe Book and the Experiment;
	// the dump's six skill slots, a recipe scroll used, #craftskill and
	// #craftlearn
	var craftDB *database.SQLiteDB
	if charStore != nil {
		craftDB = charStore.DB()
	}
	craft := NewCraftHandler(craftDB, invStore)
	craft.SetGameWorld(gameWorld)
	craft.RegisterHandlers(r)
	charHandler.craftSlots = craft.DumpSlots
	equipHandler.craft = craft
	chatHandler.craft = craft

	// Fishing (fishing.go): 0x0F01, and the sessions a fishing pole used from
	// the HUD, a gear set holding one and /fish start
	var fishDB *database.SQLiteDB
	if charStore != nil {
		fishDB = charStore.DB()
	}
	fishing := NewFishingHandler(fishDB, charStore, invStore)
	fishing.SetGameWorld(gameWorld)
	fishing.RegisterHandlers(r)
	if gameWorld != nil {
		fishing.Start()
	}
	equipHandler.fishing = fishing
	chatHandler.fishing = fishing

	// Register who handlers
	whoHandler.RegisterHandlers(r)

	// Register training point handlers
	trainingHandler.RegisterHandlers(r)
	classMasteryHandler.RegisterHandlers(r)
	connStatsHandler.RegisterHandlers(r)

	// Register faction handlers
	factionHandler.RegisterHandlers(r)

	// Register guild handlers
	guildHandler := NewGuildHandler(sessionMgr)
	if gameWorld != nil {
		guildHandler.SetGameWorld(gameWorld)
	}
	guildHandler.chatGate = chatHandler.gmChatGate
	guildHandler.RegisterHandlers(r)
	// a line with links said to the guild (itemlinks.go: OpcodeItemLinkSay's route 2)
	chatHandler.guildChat = guildHandler.chatLine
	chatHandler.SetGuildGM(guildHandler, nil) // #makeguild (guildgm.go); its audit log below

	// Register group handlers (the group is the World's: entity/group.go)
	NewGroupHandler(gameWorld).RegisterHandlers(r)
	// The live client's group search and the Group menu's Show/Hide Chat
	// (0x0801, the disc's 0x0B01; lfg.go, entity/lfg.go)
	NewLFGHandler(gameWorld).RegisterHandlers(r)
	NewGroupFinderHandler(gameWorld, chatHandler.gmChatGate).RegisterHandlers(r) // groupfinder.go
	r.Register(protocol.OpcodeTutorial, HandleTutorial)                          // tutorial.go
	// and its standing told and "Allow anyone in my group to invite" (groupreg.go)
	var groupRegDB *database.SQLiteDB
	if charStore != nil {
		groupRegDB = charStore.DB()
	}
	NewGroupRegHandler(gameWorld, groupRegDB).RegisterHandlers(r)

	// A GM's flight: a client's word that it flies (fly.go)
	NewFlyHandler().RegisterHandlers(r)
	// A player's jump: a client's answer to the offer (jump.go, world.jump)
	NewJumpHandler(gameWorld).RegisterHandlers(r)

	// Register the buddy and ignore lists (entity/social.go)
	NewSocialHandler(gameWorld).RegisterHandlers(r)

	// Register the pet commands (0x0041; entity/pet.go)
	NewPetHandler(gameWorld).RegisterHandlers(r)

	// Register the tell-gram mail (0x0D01 in, 0x0D41 out; mail.go)
	mailHandler := NewMailHandler(gameWorld, charStore)
	mailHandler.SetItems(npcWindowHandler) // what a gram carries moves through its lists (mailattach.go)
	mailHandler.muted = chatHandler.mailMuted
	mailHandler.RegisterHandlers(r)
	r.mailHandler = mailHandler

	// Register the Board of Memories (0x7ED8, 0x7ED9 both ways; memoryboard.go):
	// its letters go through the mail
	if charStore != nil && charStore.DB() != nil {
		memories := NewMemoryBoard(gameWorld, charStore.DB(), mailHandler.deliverToAccount)
		memories.RegisterHandlers(r)
		r.memories, r.memoryTable = memories, charStore.DB()
		// a line for it comes in any chat mode, the guild's by its own message
		interactHandler.memories, chatHandler.memories, guildHandler.memories = memories, memories, memories
	}

	// Register customer service (0x0AA1 in, 0x07B0 out; support.go): the
	// petitions table, which the GM panel's Petitions page answers
	var petitions petitionStore
	if charStore != nil {
		petitions = charStore.DB()
	}
	supportHandler := NewSupportHandler(gameWorld, petitions)
	supportHandler.SetSessions(sessionMgr)
	if accountStore != nil {
		supportHandler.SetAccessLevels(accountStore)
	}
	supportHandler.RegisterHandlers(r)
	chatHandler.support = supportHandler // /bug (bugreport.go)
	// /mark, /camp and /path, and a GM's marks in its petitions (gmcamps.go)
	if charStore != nil {
		chatHandler.SetCampStore(charStore.DB())
		if gameWorld != nil {
			// rows another shard's GM mirrored here, into the world (npcmirror.go)
			chatHandler.watchNPCMirrorInbox()
		}
		supportHandler.SetMarks(charStore.DB())
		// /markportal and the portals it makes (gmportal.go)
		portals := NewGMPortals(charStore.DB())
		chatHandler.portals, interactHandler.portals = portals, portals
	}
	// a character transfer applied at the login is told once in the world
	// (transfers.go)
	if gameWorld != nil && charStore != nil {
		transferDB := charStore.DB()
		gameWorld.OnPlayerEntered(func(sess *session.Session, p *entity.Player) { tellTransfers(transferDB, sess, p) })
		gameWorld.OnPlayerEntered(tellVanished) // norent.go
		gameWorld.OnPlayerEntered(tellRockOwed) // rockfreeport.go: a login with no room for the stone
		gameWorld.OnPlayerEntered(tellKept)     // itemlists.go

		// a login in safe mode, /testinvis (safemode.go)
		gameWorld.OnPlayerEntered(tellSafeMode(gameWorld))
		// and one with other players' mercenaries hidden, /hide mercs (hidemercs.go)
		gameWorld.OnPlayerEntered(tellMercsHidden(gameWorld))
		// a GM's chat mutes by the hour (chatmute.go): kept per shard, told at entry
		chatHandler.SetChatMuteStore(charStore.DB())
		// and its suspensions (suspend.go), at the handshake and at character selection
		chatHandler.SetSuspendStore(charStore.DB())
		if r.authHandler != nil {
			r.authHandler.suspended = chatHandler.Suspended
		}
		charHandler.suspended = chatHandler.Suspended
		// the player wiki's sign-in codes, /wiki (wikicode.go)
		wikiIssuer.Store(newWikiCodes(charStore.DB()))
		gameWorld.OnPlayerEntered(chatHandler.muteEntered)

		// the welcome guide (welcome.go): the box a character's first world entry
		// of a UTC day asks, its answers, and /tutorial
		welcome := NewWelcomeGuide(gameWorld, charStore.DB())
		interactHandler.welcome, chatHandler.welcome = welcome, welcome
		gameWorld.OnPlayerEntered(welcome.Entered)
		// a new character's first-login welcome and merchant question (cityintro.go)
		intro := NewCityIntro(gameWorld, charStore.DB())
		interactHandler.intro, npcWindowHandler.intro = intro, intro
		gameWorld.OnPlayerEntered(intro.Entered)

		// [HC] Hardcore (hardcore.go): a fall's record, announcement and
		// logout; the time played; the choice a new character's first entry
		// asks (hardcoreask.go) and its answers, /hardcore
		gameWorld.OnHardcoreFall(charHandler.hardcoreFell)
		gameWorld.OnPlayerLeaving(hardcoreLeft(charStore.DB()))
		NewPlayTime(charStore.DB(), gameWorld).Start() // /played (playtime.go)
		hcAsk := NewHardcoreAsk(gameWorld, charStore.DB())
		hardcoreAsker.Store(hcAsk)
		gameWorld.OnPlayerEntered(hcAsk.Entered)

		if r.pollStore != nil {
			interactHandler.enablePolls(r.pollStore, hcAsk)
		}

		// the GMs' announcement at login, the login's last line, and
		// #announce (loginannounce.go; petition 2120)
		announces := NewLoginAnnounces(charStore.DB())
		chatHandler.announces = announces
		chatHandler.contentDB = charStore.DB()
		gameWorld.OnPlayerEntered(announces.Entered)
	}

	// Register the spell book's requests (0x0033, 0x003A, 0x00FE), and the
	// casts' reagents (reagent.go)
	spellbookHandler := NewSpellbookHandler(gameWorld, spellStore)
	spellbookHandler.SetInventory(invStore)
	// (an art whose required equipment the hands do not hold is refused; the
	// player switches by hand, entity/workbookmore.go equipRefusal, or asks
	// for Auto Weapon Swap's own weapon sets: gearauto.go)
	spellbookHandler.SetAutoWeaponSwap(equipHandler.AutoSetFor)
	spellbookHandler.RegisterHandlers(r)

	// Register the world-load handler (0x0049). This is what re-describes the
	// scene after a teleport; without it a world change lands the player in an
	// empty world. See worldload.go.
	NewWorldLoadHandler(gameWorld).RegisterHandlers(r)
	registerCutscenes(r, gameWorld)

	// Register the client's entity view (0x7E00; entityslots.go): a client
	// that keeps more than CLIENT's 24 says how many, and how far
	NewEntityViewHandler().RegisterHandlers(r)
	// and the answers it shows in an NPC's box (0x7E71; dialogroom.go)
	NewDialogRoomHandler().RegisterHandlers(r)

	// A creature's details and loot chart (0x7EFB; mobdetails.go): a client that
	// opens them on a right click asks; the quests' loot step items join below
	mobDetails := NewMobDetailsHandler(gameWorld, npcWindowHandler)
	mobDetails.RegisterHandlers(r)

	// The quests (quests.go): an NPC talked to asks them first, their boxes'
	// answers, the kills and places that do steps, the journal and the
	// player's own delete (0x007D); the GM panel edits them (questgm.go)
	if charStore != nil && gameWorld != nil {
		if qe, err := NewQuestEngine(charStore.DB(), gameWorld, sessionMgr, invStore, spellStore); err != nil {
			log.Printf("Quests: not running: %v", err)
		} else {
			qe.drop = npcWindowHandler.AddCorpseQuestDrop // a loot step's drops, once a corpse, for whoever loots it (questpreloot.go)
			npcWindowHandler.dropRules = qe.dropRules
			npcWindowHandler.questItem = qe.QuestItem  // quest items are no No Trade share (lootshare.go)
			npcWindowHandler.questNeeds = qe.NeedsItem // nor does a merchant buy one a quest still needs (questneeds.go)
			// one that trades sold, or any destroyed, while a quest needs it: asked first
			npcWindowHandler.questAsks, equipHandler.questAsks = qe.PartingAsks, qe.PartingAsks
			qe.takeOff = equipHandler.TakeOff   // a worn item a give step takes comes off first
			qe.links = chatHandler.links        // reward choices' item links (questrewardlinks.go)
			supportHandler.SetQuests(qe)        // a petition's quests (petitionview.go)
			tradeHandler.received = qe.Received // a traded item on a loot step (petition 5248)
			// a kill's corpse kept for its loot steps' drops (questloot.go)
			qe.pending, qe.placed = npcWindowHandler.QuestDropsPending, npcWindowHandler.QuestDropsPlaced
			npcWindowHandler.workKill = qe.WorkKill // a corpse opens with its quest drops on it (petition 2980)
			mobDetails.questRows = qe.LootChartRows // a creature's chart lists its loot steps' items (mobdetails.go)
			qe.Start()
			r.Register(protocol.OpcodeDeleteQuest, qe.HandleDrop)
		}
	}

	// The rehabilitators (rehab.go): a character's masteries and stat points
	// reset and paths chosen again, the Rose of Rehabilitation sold, on tables
	// rehabsettings and charresets
	if charStore != nil && gameWorld != nil {
		interactHandler.rehab = NewRehab(charStore.DB(), gameWorld, invStore, spellStore, classMasteryHandler, charStore)
	}

	// The poker tables NPCs run (poker.go), on tables pokertables and pokerseats: before anyone is in the world
	if charStore != nil && gameWorld != nil {
		NewPoker(charStore.DB(), invStore, gameWorld).Start()
	}

	// The games of dice NPCs run (dice.go), on tables dicetables and dicepots
	if charStore != nil && gameWorld != nil {
		NewDice(charStore.DB(), invStore, gameWorld).Start()
	}

	// The craps tables NPCs run (craps.go), on tables crapstables and crapsrounds
	if charStore != nil && gameWorld != nil {
		NewCraps(charStore.DB(), gameWorld).Start()
	}

	// The chess tables (chess.go), on tables chesstables, chessgames and chessratings
	if charStore != nil && gameWorld != nil {
		c := NewChess(charStore.DB(), invStore, gameWorld)
		c.RegisterHandlers(r)
		c.Start()
	}

	// Heirloom Marks (marks.go, work board 1927; world.heirloom_marks): the awards, the Hot zones,
	// the Heirloom Keeper, the Ring of Guises, the Mastery Tome and Relive
	if charStore != nil && gameWorld != nil {
		marks := NewHeirloomMarks(charStore.DB(), gameWorld, charHandler.heirlooms, invStore, spellStore)
		marks.dump = charHandler.dumpHere
		marks.refresh = func(p *entity.Player) { charHandler.applyEquipmentFromDB(p, p.CharServerID, false) }
		marks.travel = interactHandler.travel
		interactHandler.marks, chatHandler.marks, equipHandler.marks = marks, marks, marks
		if interactHandler.rehab != nil {
			interactHandler.rehab.marks = marks
		}
		SetHeirloomMarksService(marks)
		marks.Start()
	}

	// The GMs' triggers (gmtriggers.go): scripted events the TEST menu's
	// TRIGGER lines, #trigger and the GM panel fire
	if charStore != nil && gameWorld != nil {
		NewTriggerEngine(charStore.DB(), gameWorld, sessionMgr, invStore).Start()
	}
	// A season's currency (seasonrewards.go): drops, the gift of the day and
	// the playtime's tokens while its season is on
	if charStore != nil && gameWorld != nil {
		sr := NewSeasonRewards(charStore.DB(), gameWorld, sessionMgr, invStore)
		sr.drop = npcWindowHandler.AddSharedDrop // anyone who may loot the corpse (questloot.go)
		sr.Start()
		// the New Year's ball drop in Freeport (newyear.go), while its season is on
		NewNewYear(charStore.DB(), gameWorld, sessionMgr).Start()
	}

	// Register others' power (0x7E01; powerbars.go): a client that draws
	// power bars under its group's, its target's and their target's health
	NewPowerBarsHandler(gameWorld).RegisterHandlers(r)
	// The regional weather's timelines (0x7E93; weather.go): a client that
	// draws the server's sandstorms and whiteouts
	NewWeatherHandler(gameWorld).RegisterHandlers(r)
	// The pet's effects (0x7E32; peteffects.go): a client that draws them
	// under its pet's bar
	NewPetEffectsHandler(gameWorld).RegisterHandlers(r)
	// The members' effects (0x7EC0; groupeffects.go): a client that draws them
	// beside its group's bars
	NewGroupEffectsHandler(gameWorld).RegisterHandlers(r)
	NewNPCDebuffsHandler(gameWorld).RegisterHandlers(r)
	NewNPCOverheadHandler(gameWorld).RegisterHandlers(r)
	NewBuffWindowHandler(gameWorld).RegisterHandlers(r)
	// What made each figure (0x7E39; numbertags.go): a client that colours
	// its numbers by it
	NewNumberTagsHandler().RegisterHandlers(r)
	// The spell visuals a client plays at once (0x7EE9; extrafx.go): a client
	// past the game's 24 is sent the extra visuals
	NewSpellFXHandler().RegisterHandlers(r)
	// The NPCs' body tints (0x7E3F; npctint.go): a client that draws them
	NewNPCTintsHandler(gameWorld).RegisterHandlers(r)
	NewDecorLightsHandler(gameWorld).RegisterHandlers(r)
	NewCrapsShowHandler().RegisterHandlers(r)          // the craps tables' dice (0x7EE6; crapsshow.go)
	NewPartyHandler().RegisterHandlers(r)              // the New Year's show (0x7EE1; newyear.go)
	(&PetDyesHandler{}).RegisterHandlers(r)            // the pets' dyes (petgroomer.go)
	NewDyePickerHandler(gameWorld).RegisterHandlers(r) // the dyers' colour picker (dyepicker.go)
	// A damage meter (0x7E3B, 0x7E3D; dpsmeter.go): a client that draws one
	NewDPSMeterHandler(gameWorld).RegisterHandlers(r)
	// One faction on the HUD (0x7E87; factiontrack.go, petition 3216)
	NewFactionTrackHandler(gameWorld).RegisterHandlers(r)
	// The characters' surnames (0x7EF8; surname.go, Live petition 5648): /surname,
	// /who's, and a client that draws them on its name plates
	if charStore != nil {
		NewSurnames(gameWorld, charStore.DB(), sessionMgr).RegisterHandlers(r)
	}
	// The real offence and defence figures (0x7E84; statfigures.go): a client
	// whose stat window is open
	NewStatFiguresHandler(gameWorld).RegisterHandlers(r)
	// The worn looks a character hides (0x7E6D; hidelook.go)
	NewHideLookHandler(charHandler).RegisterHandlers(r)
	// A monster's name and level in the details box (0x7E4D; mobinfo.go): a
	// client that shows them there
	NewMobInfoHandler().RegisterHandlers(r)
	// A race the game does not have, by its own words (0x7E1C; racelabels.go)
	if charStore != nil {
		NewRaceLabelsHandler(gameWorld, charStore.DB()).RegisterHandlers(r)
	} else {
		NewRaceLabelsHandler(gameWorld, nil).RegisterHandlers(r)
	}
	// A class the game does not have, by its own words (0x7E98; classlabels.go)
	if charStore != nil {
		NewClassLabelsHandler(gameWorld, charStore.DB()).RegisterHandlers(r)
		RegisterClassGrants(gameWorld, charStore) // a class of classdefs' spells by level (classgrant.go)
	} else {
		NewClassLabelsHandler(gameWorld, nil).RegisterHandlers(r)
	}
	// Each character's combat record, PvP and duels (combatrecord.go): its counts
	// written, /record, the target window's lines, and a window's 0x7E20/0x7E21
	if charStore != nil && charStore.DB() != nil {
		NewCombatRecordHandler(gameWorld, charStore.DB()).RegisterHandlers(r)
	}
	// Each character's bestiary, the creatures met by zone (bestiary.go): its notes
	// written, a window's 0x7EC0/0x7EC1
	if charStore != nil && charStore.DB() != nil {
		NewBestiaryHandler(gameWorld, charStore.DB()).RegisterHandlers(r)
	}
	NewQuestMarkersHandler(gameWorld).RegisterHandlers(r)
	NewQuestHeadMarksHandler(gameWorld).RegisterHandlers(r) // questheadmarks.go
	NewQuestProgressHandler(gameWorld).RegisterHandlers(r)
	// Duels (duel.go): the live window's 0x1501 and its offer's answer, and
	// their wagers held in duel_stakes (stakes a stopped server held go back)
	NewDuelHandler(gameWorld).RegisterHandlers(r)
	// The live game's look (0x7E0C; livelook.go): the answer to its offer,
	// and #dye's table (dye.go)
	NewLiveLookHandler(charHandler).RegisterHandlers(r)
	// what creation takes past the game's, to a client that can show it (creation.go)
	NewCreationHandler().RegisterHandlers(r)
	NewServerWorldsHandler(charHandler).RegisterHandlers(r)

	// the cape slot (0x7E25; capes.go): the answer to its offer, on a server with world.capes
	NewCapesHandler(charHandler).RegisterHandlers(r)
	// more of each character at select (0x7E67; selectinfo.go): the answer to its offer
	NewSelectInfoHandler(charHandler).RegisterHandlers(r)
	// [HC] Hardcore (hardcore.go): the offer's answer
	NewHardcoreHandler(charHandler).RegisterHandlers(r)
	// a pack and a bank past CLIENT's 40 (0x7E29; itemlists.go): the answer to
	// their offer, on a server with world.pack_slots or world.bank_slots
	NewItemListsHandler().RegisterHandlers(r)
	// a custom race's own options and the looks chosen, to a client that can
	// show them (0x7E22; raceoptions.go)
	if charStore != nil {
		NewRaceOptionsHandler(gameWorld, charStore.DB()).RegisterHandlers(r)
	} else {
		NewRaceOptionsHandler(gameWorld, nil).RegisterHandlers(r)
	}
	if charStore != nil && charStore.DB() != nil {
		chatHandler.SetDyeStore(charStore.DB())
		// the Armor Dyers (dyer.go) dye as #dye does
		interactHandler.dyer = NewDyer(gameWorld, charStore.DB())
		// the Weapon Enchanters (enchanter.go): a held copy's own auras
		interactHandler.enchanter = NewEnchanter(gameWorld, charStore.DB())
		// Hogarth Bartholomew sets the Gems of Khalimet (gemsetter.go)
		interactHandler.gemSetter = NewGemSetter(gameWorld, charStore.DB())
		// the Pet Groomers (petgroomer.go) dye a pet's two areas as the dyers dye armour
		interactHandler.groomer = NewGroomer(gameWorld, charStore.DB())
		// the lamps' genies (genie.go): the bank, an outfitter's wares, the forge
		genie := NewGenie(gameWorld, charStore.DB(), npcWindowHandler)
		interactHandler.genie, equipHandler.genie = genie, genie
		genie.rehab = interactHandler.rehab              // its fourth answer (genie.go)
		genie.dyer = interactHandler.dyer                // its fifth (genie.go)
		chatHandler.SetVampireStore(charStore.DB())      // #vampire (vampirecmd.go)
		chatHandler.SetRaidBossListStore(charStore.DB()) // #raidboss (raidbosscmd.go)
		if spellStore != nil {
			chatHandler.SetRewardStore(spellStore, charStore.DB()) // #reward (reward.go)
		}
		// #makeguild's audit lines (guildgm.go)
		chatHandler.SetGuildGM(guildHandler, charStore.DB())
		guildHandler.SetFinder(charStore.DB()) // /guilds, /apply ... (guildfinder.go)

		// /testinvis's safe mode (safemode.go)
		chatHandler.SetSafeModeStore(charStore.DB())
		chatHandler.SetQuickChatStore(charStore.DB()) // /quickchat reset (quickchat.go)
		// /hide mercs, kept (hidemercs.go)
		chatHandler.SetMercsHiddenStore(charStore.DB())
		chatHandler.SetGMTagHiddenStore(charStore.DB())
		chatHandler.SetPrefarmStore(charStore.DB())    // /prefarm, kept (prefarm.go)
		chatHandler.SetLFGClosedStore(charStore.DB())  // /l off, kept (lfgchannel.go)
		chatHandler.SetZoneClosedStore(charStore.DB()) // /zone off, kept (zonechat.go)
		chatHandler.SetGMNoAggroStore(charStore.DB())  // a GM's Safe Mode, kept (gmnoaggro.go)

		// the mercenaries (merc.go): the liaisons, /merc, the hires kept; and
		// the familiars (familiar.go): their items' Use, /familiar
		if gameWorld != nil {
			mercs := NewMercs(gameWorld, charStore.DB(), charHandler.heirlooms)
			mercs.lootH, mercs.sm = npcWindowHandler, sessionMgr // mercs looting their owners' kills (mercloot.go)
			interactHandler.mercs, chatHandler.mercs = mercs, mercs
			tradeHandler.mercs = mercs // a trade with one's own merc (merctrade.go)
			guildHandler.mercs = mercs // a saved team's name typed in guild chat's mode (mercteam.go)
			mercs.Start()
			// their names told and Group > Dismiss Mercenary (mercui.go)
			NewMercUIHandler(gameWorld, mercs).RegisterHandlers(r)
			NewMercWindowHandler(gameWorld, mercs).RegisterHandlers(r) // vanilla's merc windows (mercwin.go)
			familiars := NewFamiliars(gameWorld, charStore.DB())
			equipHandler.familiars, chatHandler.familiars = familiars, familiars
			familiars.Start()
		}
	}
	// the Spell Archivists (archivist.go): a request for one's shop asks first,
	// his shop, the class's basic spells or a clear book
	if spellStore != nil {
		interactHandler.archivist = NewArchivist(spellStore, npcWindowHandler)
	}
	if charStore != nil && gameWorld != nil {
		StartDuelPurse(gameWorld, charStore.DB())
	}
	if gameWorld != nil {
		// the Summoning Portals (summonportal.go): the item, the talk, the name typed
		portal := NewPortal(gameWorld)
		interactHandler.portal, equipHandler.portal, chatHandler.portal, guildHandler.portal = portal, portal, portal, portal
		portal.Start()
		// Call of the Hero's question to the far group (callhero.go)
		heroCalls := NewHeroCalls(gameWorld)
		interactHandler.heroCalls = heroCalls
		gameWorld.OnHeroCall(heroCalls.Ask)
		heroCalls.Start()
	}

	// Register server handlers
	serverHandler.RegisterHandlers(r)

	return serverHandler
}
