package session

import (
	"net"
	"sync"
	"sync/atomic"
	"time"

	"github.com/eqoa/pkg/pkg/buffer"
	"github.com/eqoa/server/internal/protocol"
)

// State represents the session state.
type State int

const (
	StateConnecting State = iota
	StateAuthenticated
	StateCharacterSelect
	StateInGame
	StateDisconnecting
)

// Session represents a client session.
type Session struct {
	mu sync.RWMutex

	// sendMu is held while a packet of this session is built
	// (udp.RDPHandler.PreparePacket) and while the session is promoted
	// (Manager.PromoteSessionToMaster): a packet is all the lobby
	// connection's or all the promoted one's, never the promoted one's
	// header over messages drained from the lobby's queue (LockSend).
	sendMu sync.Mutex

	// Network info
	remoteAddr     *net.UDPAddr
	instanceID     uint32
	sessionID      uint32
	clientEndpoint uint16
	serverEndpoint uint16

	// Session state
	state              State
	hasInstance        bool
	didServerInitiate  bool
	needsNewInstance   bool        // Set true on first packet after promoting to master session
	characterInWorld   atomic.Bool // read by every walk over the sessions: no lock
	inGame             bool
	pendingTermination bool
	ending             bool      // its end is being worked off (BeginEnding)
	replacedAt         time.Time // set when another session took this one's character
	quitAt             time.Time // its client quit (0x09B0) while creatures fought it: it ends when they stop
	charListSent       bool      // Track if character list was actually sent

	// Connection tracking
	conn *ConnectionData

	// Message queue
	queue *MessageQueue

	// shown is what the client was shown lately, for a petition's server
	// view (transcript.go)
	shown transcript

	// Timing
	lastActivity   time.Time
	timeoutTick    time.Time
	pingCount      int32
	preGameTimeout time.Duration // Timeout for pre-game sessions (default 45s)
	inGameTimeout  time.Duration // Timeout for in-game sessions (default 60s)

	// Account/character info
	accountID    int
	charServerID uint32 // Character's database server_id (for dedup on reconnect)
	charName     string // its name, for the log's lines (SetCharacterName)
	// lobbyLate counts the lobby connection's packets that came after the
	// promotion (NoteLobbyLate)
	lobbyLate      int32
	character      interface{} // Will be *entity.Character when implemented
	playerObjectID uint32      // Unique ID for this player in the game world (assigned on enter world)

	// ECS entity reference (stored as any to avoid circular import with ecs package)
	ecsEntity held

	// Visibility state (stored as interface{} to avoid circular import with ecs package)
	visibilityState held

	// inventoryList is the handlers package's copy of the client's inventory
	// list: which record sits at each list index and the key the client files
	// it under. Stored as interface{} for the same reason as visibilityState.
	inventoryList interface{}
	// bankList is the same for the client's bank list (VIBankControl+8),
	// which keeps keys of its own.
	bankList interface{}
	// itemsMu is held by whatever changes the client's item lists and tells
	// it (LockItems): a key looked up, the list changed and the message
	// queued, as one step.
	itemsMu sync.Mutex
	// itemsResync is when the item lists were last sent again for a key the
	// server's copy did not hold (TakeItemsResync), in Unix nanoseconds.
	itemsResync atomic.Int64
	// merchantWindow is the handlers package's note of the list it last sent
	// the client as 0x00B7 (handlers/buyback.go).
	merchantWindow interface{}

	// Send callback - set by UDP listener
	sendFunc func([]byte) error

	// Callback for when client ACKs initial messages (triggers character list)
	onAckCallback     func()
	ackCallbackFired  bool
	ackCallbackTarget uint16 // Message sequence that triggers callback

	// stateChannelsHeldUntil suppresses state channel transmission while the
	// client is loading a world. See HoldStateChannels.
	stateChannelsHeldUntil time.Time

	// selfDown is a death that laid the client's own figure down and nothing
	// has made it anew (entity.StandSelf), and ownClient our own client's (it
	// answered the entity view offer), which stands itself.
	selfDown  bool
	ownClient bool

	// worldLoadPending is true from the teleport until the client is seen to be
	// alive at the destination. See ConsumeWorldLoadPending.
	worldLoadPending bool
	// worldLoadSince is when the last hold began (HoldStateChannels): how
	// long a world load has been under way (WorldLoadUnderway)
	worldLoadSince time.Time

	// lastWorldMismatch is the client-reported world index already logged as
	// disagreeing with the server's. See NoteWorldMismatch.
	lastWorldMismatch   int16
	worldMismatchLogged bool

	// discVersion is the first byte of the client's DiscVersion (0x0000):
	// 0x12 from a Frontiers disc (a retail PS2, eqoa-rust-client-vanilla, the
	// web page), 0x13 from a PS2 running the reference server's S2 patch on its world
	// session, 0 before one arrives. See DiscVersion.
	discVersion byte

	// factionMessagesOff is the client's Faction Messages option off: 0x00C9's
	// first byte 1 (sent at the world entry and when the option changes).
	factionMessagesOff bool
	// lootMessagesOff is the client's Loot Messages option off: 0x00CA's state
	lootMessagesOff bool

	// mailLiveForms is the client's answer to the mail form offer
	// (OpcodeMailForm, handlers/mail.go): it sends SOE's live mail forms.
	mailLiveForms bool
	// mailRealms is the rest of that answer: it keeps the server's mark in a
	// name a gram is for ("v.Bob", shardchat.Address). One that sends the live
	// forms and did not say so drops the dot ("Vbob").
	mailRealms bool
	// mailAttach is the client's answer to the mail attachments' offer
	// (OpcodeMailAttach, handlers/mailattach.go): it shows and takes what a
	// gram carries.
	mailAttach bool
	// memoryBoard is the client's answer to the Board of Memories' offer
	// (OpcodeMemoryBoard, handlers/memoryboard.go): it shows the board's window,
	// and its form to register in.
	memoryBoard, memoryForm bool
	// guildWindow is the client's answer to the guild list's offer
	// (OpcodeGuildFinder, handlers/guildfinder.go): it shows the list in a window.
	guildWindow bool
	// loreBooks is the client's answer to the lore books' offer
	// (OpcodeLoreBooks, handlers/librarian.go): it shows a book in its own window.
	loreBooks bool
	// liveLook: the client asked for SOE's live game's look
	// (protocol.OpcodeLiveLook) and was told it is in force: its entity
	// channels are the live 201 bytes and its character lists the live
	// records (entity/livelook.go). liveLookOffered: the offer went out.
	liveLook        bool
	liveLookOffered bool
	// manyChars: the client's answer to the live look's offer said its select
	// page lists every character and scrolls them (bit 1, vanilla): it is
	// listed and may make the server's world.max_characters, not CLIENT's 8
	// (handlers/charslots.go).
	manyChars bool
	// armorLook: the client's answer to the live look's offer said it draws
	// this server's armour (bit 2, vanilla): set 9, the CHAR.ESF ornate plate
	// no disc table names, and the armour's trim colours after the live
	// channel and record (entity/livelook.go ArmorLook). Only with the live look.
	armorLook bool
	// pieceAuras: its answer also said it draws worn pieces' auras (bit 3,
	// entity/pieceaura.go): every channel 295 bytes, the auras after the trims
	pieceAuras bool
	// bodyAura: it also draws a character's body aura after the pieces'
	// (bit 4, 16: entity.BodyAuraChannel, 305 bytes)
	bodyAura bool
	// capeAura: it also draws a cape's aura after the body's (bit 5, 32:
	// entity.CapeAuraChannel, 315 bytes)
	capeAura bool
	// handAura: it also draws the held items' auras after the cape's (bit 6,
	// 64: entity.HandAuraChannel, 335 bytes)
	handAura bool
	// secondAura: it also draws the held items' second auras after the
	// hands' (bit 7, 128: entity.SecondAuraChannel, 355 bytes)
	secondAura bool
	// hatAura: it also draws the helm's hat apart from the helm's aura, after
	// the hands' seconds (bit 8, 256: entity.HatAuraChannel, 365 bytes)
	hatAura bool
	// creationOffered: the creation offer went out (protocol.OpcodeCreationOffer,
	// handlers/creation.go), once a session as the live look's.
	creationOffered bool
	// serverWorldsOffered: the offer of the server's own worlds went out
	// (protocol.OpcodeServerWorlds, handlers/serverworlds.go), once a session;
	// serverWorldsTaken: the client answered it 1 (it builds them), so it is
	// told which of its characters a login needs them for
	// (protocol.OpcodeServerWorldsChars) and its lists go out on the tick
	// while it chooses; serverWorlds: those the client said it holds, built
	// off its own disc; serverWorldsResend: a kept session whose server's
	// worlds changed across the restart, to be offered them again
	// (TakeServerWorldsResend).
	serverWorldsOffered bool
	serverWorldsTaken   bool
	serverWorlds        []uint8
	serverWorldsResend  bool

	// capes: the client answered the cape offer 1 (protocol.OpcodeCapes,
	// handlers/capes.go): it draws capes, so it is sent a cape's wear slot and
	// a worn one's equip slot, may wear one, and is told who wears which.
	// capesOffered: the offer went out, once a session as the live look's.
	capes        bool
	capesOffered bool
	// petDyes: the client answered the pet dyes' offer 1
	// (protocol.OpcodePetDyesOffer, handlers/petgroomer.go): it draws a pet's
	// two dyed areas, so it is told the dyed pets in its view (entity/petdyes.go).
	petDyes bool
	// petDyesLayout is the layout of OpcodePetDyes it answered (1 the mask
	// alone; 2 a rule byte per pet: entity/petdyes.go), 0 with petDyes off
	petDyesLayout uint8
	// selectInfo: the version of character select info a client asked for
	// (protocol.OpcodeSelectInfo, handlers/selectinfo.go); selectInfoOffered:
	// the offer went out, once a session.
	selectInfo        uint8
	selectInfoOffered bool
	// hardcoreClient: the client answered the Hardcore offer 1
	// (protocol.OpcodeHardcore, handlers/hardcore.go); hardcoreOffered: the
	// offer went out, once a session.
	hardcoreClient  bool
	hardcoreOffered bool
	// ogClient: the client's answer to the Hardcore offer took its [OG] bit
	// (vanilla's create page offers the [OG] choice: handlers/hardcore.go)
	ogClient bool
	// itemListsPack, itemListsBank: the client's answer to the item lists'
	// offer (protocol.OpcodeItemLists, handlers/itemlists.go), the records it
	// holds of the pack and the bank; 0 for a client that never answered (a
	// PS2), which holds CLIENT's 40. itemListsOffered: the offer went out, once
	// a session as the capes'.
	itemListsPack, itemListsBank int
	// boughtPack and boughtBank are SetBoughtSlots'
	boughtPack, boughtBank int
	itemListsOffered       bool
	// raceOptionsOffered: the race options' offer went out
	// (protocol.OpcodeRaceOptions, handlers/raceoptions.go), once a session.
	// raceLooks: the client answered it, so it is sent each race's options
	// (raceCatalogueSent: once) and the looks the characters chose, whenever
	// they differ from raceLooksSent, the list it was last sent.
	raceOptionsOffered bool
	raceLooks          bool
	// raceSkins: the client answered the offer 2 or more, so its create pages
	// show a game race's own rows beside the game's four (the core races' skin:
	// entity/raceoptions.go), and it is sent them; one that answered 1 (vanilla
	// before 2026-11-11) shows a race's rows instead of the four and is sent
	// none of a game race's.
	raceSkins bool
	// raceAnswer is the answer itself: 3, a client that draws the barbarians'
	// tattoo (entity/tattoos.go), is told that row too
	raceAnswer        uint32
	raceCatalogueSent bool
	raceLooksSent     string
	// creationAsked: the client answered creation's offer 1
	// (protocol.OpcodeCreationOffer, handlers/creation.go), so a login's world
	// entry sends it creation's races again (handlers/raceoptions.go)
	creationAsked bool
	// classLabels: the client answered the class labels' offer 1
	// (protocol.OpcodeClassLabels, entity/classlabels.go); classLabelsSent the
	// list it was last sent; classLabelsOffered the offer made
	classLabels, classLabelsOffered bool
	classLabelsSent                 string
	// creationAnswer is the client's answer to creation's offer: 1 the races
	// alone (version 1), 2 the classes too (version 2)
	creationAnswer uint32

	// clock is the game clock the session's client keeps, set by each 0x0013
	// it was sent: its time of day (gameclock.go).
	clock gameClock
	// clockSentAt is when the last 0x0013 was sent (GameTimeDue).
	clockSentAt time.Time

	// bugReports is the client's answer to the bug report offer
	// (protocol.OpcodeBugReportOffer, handlers/bugreport.go): it opens
	// Support's request on Bug Report from a key of its own and sends a note
	// of its own side with what it files. bugNote is that note for the next
	// petition filed, and bugNoteAt when it came. reportNotice: the line on
	// how to report a bug went out. boonNotice: the line on where the towns'
	// boon is went out (handlers/boon.go).
	bugReports bool
	device     string // a hash of its client's device id (handlers/boxdevices.go)
	// silentItemHP: the client understands Repair All's quiet 0x0060 suffix.
	silentItemHP bool
	// og: the session's character is an [OG] one on a shard with
	// world.og_accounts (handlers/ogaccount.go): the game's own UI for it
	og bool
	// ackMasks: the client answered the bug report offer (any answer: a PS2
	// never does), so our acks carry their mask (network/udp/rdp.go); never
	// cleared, as CLIENT refuses a mask taken back (SetAckMasks)
	ackMasks  bool
	bugNote   string
	bugNoteAt time.Time
	// stoppedNoted: its client was said to have stopped in the world
	// (clientstopped.go), and not heard from since
	stoppedNoted bool
	reportNotice bool
	boonNotice   bool

	// flyClient: the client said it flies (protocol.OpcodeFly, handlers/fly.go),
	// so #fly may send it the opcode. A client that never said (a PS2, an older
	// build) is sent none.
	flyClient bool

	// dyePicker is the dyers' colour picker's version the client answered
	// (protocol.OpcodeDyePickerAnswer, handlers/dyepicker.go): 0, a client
	// that never said (a PS2), is offered none.
	dyePicker uint8

	// dialogRoom is the answers the client said it shows in one 0x0034 box
	// (protocol.OpcodeDialogRoom, dialogroom.go): 0, a client that never said
	// (a PS2), is RetailDialogRoom.
	dialogRoom           uint8
	cutscenes            bool
	dungeonAnnouncements bool
	dungeonSacrifice     bool
	icetombFinale        bool

	// numberTags is the tags' layout the client answered the number tags'
	// offer with (protocol.OpcodeNumberTagsAnswer, handlers/numbertags.go): 1
	// or more, each 0x00DB it is sent of a figure its player, its player's pet
	// or (from layout 2) its player's merc made carries a byte more, what made
	// it (entity/numbertags.go). 0, a client that never answered (a PS2, an
	// older build) or stopped, is sent the retail body alone.
	numberTags uint8

	// spellFX is the spell visuals the client said it plays at once
	// (protocol.OpcodeSpellFXAnswer, handlers/extrafx.go): past RetailSpellFX
	// it is sent the extra visuals (entity/extrafx.go), spellFXRoom and
	// spellFXAt the room it has left for them this second (spellfx.go). 0, a
	// client that never answered (a PS2, an older build), is sent none.
	spellFX     uint8
	spellFXRoom float64
	spellFXAt   time.Time

	// npcTints: the client answered the NPC tints' offer 1
	// (protocol.OpcodeNPCTintsAnswer, handlers/npctint.go), so it is sent the
	// NPCs' body tints (entity/npctint.go) whenever they differ from
	// npcTintsSent, what it was last sent ("" none since its answer: it holds
	// none; npcTintsUnknown after a keep restart). A client that never answered
	// (a PS2, an older build) is sent none.
	npcTints     bool
	npcTintsSent string
	// npcTintsLayout is the layout the client answered (1 the tints alone, 2
	// with each name's glow: entity.EncodeNPCTintsLayout); 0 with npcTints off
	npcTintsLayout uint8

	// decorLights is the layout the client answered the decoration lights'
	// offer with (protocol.OpcodeDecorLightsAnswer, handlers/decorlights.go; 0
	// none, a PS2), decorLightsSent what it was last sent ("" none since its
	// answer; npcTintsUnknown after a keep restart): entity/decorlights.go
	decorLights uint8
	// party is the layout the client answered the New Year's show's offer with
	// (protocol.OpcodeParty, handlers/newyear.go; 0 none, a PS2)
	party uint8
	// craps is the layout the client answered the craps tables' offer with
	// (protocol.OpcodeCraps, handlers/crapsshow.go; 0 none, a PS2)
	craps           uint8
	decorLightsSent string

	// mobInfo: the client answered the mob info's offer 1
	// (protocol.OpcodeMobInfoAnswer, handlers/mobinfo.go), so a monster's name
	// and level go to it as OpcodeMobInfo, shown in its target's details box. A
	// client that never answered (a PS2, an older build) is sent a dialogue box.
	// mobInfoLayout is the layout it answered (1 or 2; 0 with mobInfo: 1).
	mobInfo       bool
	mobInfoLayout uint8

	// mercsTold: the client answered the mercs' offer 1
	// (protocol.OpcodeMercsOffer, handlers/mercui.go), so it is sent the
	// mercs it may see (OpcodeMercsData) whenever they differ from mercsSent,
	// what it was last sent ("" none since its answer)
	mercsTold bool
	mercsSent string
	// mercsLayout is the layout of OpcodeMercsData its answer asked for: 1
	// the names, 2 each with its hirer's name (the merc's tag under its
	// name plate)
	mercsLayout uint8

	// mercWindow is the layout of the merc windows' state the client answered
	// their offer with (protocol.OpcodeMercWindowOffer, handlers/mercwin.go):
	// 1, its merc's inventory and spell windows open in place of the boxes
	// and are sent the merc's state after each change. 0, a client that never
	// answered (a PS2, an older build), keeps the boxes.
	mercWindow uint8
	mercMenu   bool
	// mercMenuStats: its menu draws the third page, the stats (offer 2)
	mercMenuStats bool

	// surnames: the client answered the surnames' offer 1
	// (protocol.OpcodeSurnameOffer, handlers/surname.go), so it is sent the
	// characters' surnames for its name plates.
	surnames bool

	// groupReg: the client answered the group search's offer 1
	// (protocol.OpcodeGroupRegOffer, handlers/groupreg.go), so it is sent its
	// standing (OpcodeGroupRegState) whenever it differs from groupRegSent
	groupReg     bool
	groupRegSent string
	// groupFinder: the client has the group finder's window (OpcodeGroupFinder);
	// finderOpen: it is open; what each was last sent (entity/groupfinder.go)
	groupFinder, finderOpen            bool
	finderStandingSent, finderListSent string
	// tutorial: the client's own tutorial is on for this character (OpcodeTutorial);
	// whether it was offered the question, and has answered it
	tutorial, tutorialOffered, tutorialAnswered bool
	// chessWindow: the client has the chess window (OpcodeChess); chessAt: the table it is
	// open on; chessSeen: what of it was last sent (handlers/chess.go)
	chessWindow bool
	chessAt     string
	chessSeen   uint32

	// itemLinks: the client answered the item links' offer 1
	// (protocol.OpcodeItemLinksOffer, handlers/itemlinks.go), so a chat line
	// with links goes to it as OpcodeItemLinkLine. A client that never
	// answered (a PS2, an older build), or answered 0, is sent the retail line.
	itemLinks bool
	// questLinks: it answered with a second byte 1 as well, so the quest
	// links in a line go to it too.
	questLinks bool

	// resume is the MemoryDump a session carried through a restart is due,
	// and resumed whether it was carried through one (keep.go)
	resume  resumeDump
	resumed bool
}

// SetMailLiveForms records the client's answer to the mail form offer.
func (s *Session) SetMailLiveForms(on bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.mailLiveForms = on
}

// SetMailRealms records whether the client said it keeps the server's mark in
// a name a gram is for.
func (s *Session) SetMailRealms(on bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.mailRealms = on
}

// MailRealms is whether the client said it keeps the server's mark in a name a
// gram is for ("v.Bob").
func (s *Session) MailRealms() bool {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.mailRealms
}

// SetMailAttach records the client's answer to the mail attachments' offer.
func (s *Session) SetMailAttach(on bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.mailAttach = on
}

// MailAttach is whether the client said it shows and takes what a gram
// carries. A client that never answered (a PS2, an older vanilla) did not.
func (s *Session) MailAttach() bool {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.mailAttach
}

// SetMemoryBoard records the client's answer to the Board of Memories' offer:
// whether it shows the board's window, and its form.
func (s *Session) SetMemoryBoard(window, form bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.memoryBoard, s.memoryForm = window, form
}

// SetGuildWindow records the client's answer to the guild list's offer.
func (s *Session) SetGuildWindow(window bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.guildWindow = window
}

// GuildWindow is whether the client said it shows the guild list's window. A
// client that never answered (a PS2, an older vanilla) did not.
func (s *Session) GuildWindow() bool {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.guildWindow
}

// SetLoreBooks records the client's answer to the lore books' offer.
func (s *Session) SetLoreBooks(window bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.loreBooks = window
}

// LoreBooks is whether the client said it shows the lore books' window. A
// client that never answered (a PS2, an older vanilla) did not: it reads a book
// in the librarian's boxes.
func (s *Session) LoreBooks() bool {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.loreBooks
}

// MemoryBoard is whether the client said it shows the Board of Memories'
// window. A client that never answered (a PS2, an older vanilla) did not.
func (s *Session) MemoryBoard() bool {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.memoryBoard
}

// MemoryForm is whether the client said it shows the Board of Memories' form to
// register in. One that did not (a PS2, an older vanilla) is asked in boxes.
func (s *Session) MemoryForm() bool {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.memoryForm
}

// SetDevice keeps the hash of the client's device id.
func (s *Session) SetDevice(d string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.device = d
}

// Device is the hash of the client's device id, "" when it sent none.
func (s *Session) Device() string {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.device
}

// SetBugReports records the client's answer to the bug report offer.
func (s *Session) SetBugReports(on bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.bugReports = on
}

// AcceptSilentItemHP records support for quiet condition updates for this connection.
func (s *Session) AcceptSilentItemHP() {
	s.mu.Lock()
	s.silentItemHP = true
	s.mu.Unlock()
}

func (s *Session) SilentItemHP() bool {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.silentItemHP
}

// SetAckMasks marks the session's client as one of ours (it answered the bug
// report offer, whatever it answered): our acks of its messages carry their
// mask from now on. Once set it stays, through a restart too: a mask stopped
// while its bits are out would read to CLIENT as acks taken back ("some of
// the previously acked packets have become un-acked"), every segment refused.
func (s *Session) SetAckMasks() {
	s.mu.Lock()
	s.ackMasks = true
	s.mu.Unlock()
}

// AckMasks is whether our acks to the client carry their mask (SetAckMasks).
func (s *Session) AckMasks() bool {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.ackMasks
}

// BugReports is whether the client said it reports bugs from a key of its own
// with a note of its side. A client that never answered (a PS2) did not.
func (s *Session) BugReports() bool {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.bugReports
}

// SetBoughtSlots is the pack and bank records the session's character has
// bought past the server's (handlers/slotupgrade.go), read as it is chosen.
func (s *Session) SetBoughtSlots(pack, bank int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.boughtPack, s.boughtBank = pack, bank
}

// BoughtSlots is what SetBoughtSlots set.
func (s *Session) BoughtSlots() (pack, bank int) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.boughtPack, s.boughtBank
}

// SetOG marks the session's character as an [OG] one where world.og_accounts is
// on (handlers/ogaccount.go), read at each character's entry.
func (s *Session) SetOG(on bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.og = on
}

// OG reports whether the session has the game's own UI as an [OG] character's.
func (s *Session) OG() bool {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.og
}

// SetFlyClient records that the client said it flies.
func (s *Session) SetFlyClient(on bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.flyClient = on
}

// FlyClient is whether the client said it flies: only then is it sent
// protocol.OpcodeFly. A client that never said (a PS2) did not.
func (s *Session) FlyClient() bool {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.flyClient
}

// SetNumberTags records the client's answer to the number tags' offer: on, its
// own and its pet's figures are told with what made them (layout 1).
func (s *Session) SetNumberTags(on bool) {
	var layout uint8
	if on {
		layout = 1
	}
	s.SetNumberTagsLayout(layout)
}

// SetNumberTagsLayout records the client's answer to the number tags' offer
// as the tags' layout it reads: 0 none, 1 the kinds and the pet's bit, 2 the
// merc's bit as well, 3 both on a merc's own pet's damage
// (entity/numbertags.go).
func (s *Session) SetNumberTagsLayout(layout uint8) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.numberTags = layout
}

// NumberTags is whether the client asked for its figures' tags
// (SetNumberTags). A client that never answered (a PS2) did not.
func (s *Session) NumberTags() bool {
	return s.NumberTagsLayout() != 0
}

// NumberTagsLayout is the tags' layout the client asked for, 0 none
// (SetNumberTagsLayout).
func (s *Session) NumberTagsLayout() uint8 {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.numberTags
}

// npcTintsUnknown is what a session restored through a keep restart was last
// sent of the NPC tints, for all the new image knows: no body, so the next one
// goes whatever it is.
const npcTintsUnknown = "\xff"

// SetNPCTints records the client's answer to the NPC tints' offer: on, it is
// sent the tints there are; either way it holds none now (a client that
// answers drops what it held), so nothing has been sent since.
func (s *Session) SetNPCTints(on bool) {
	var layout uint8
	if on {
		layout = 1
	}
	s.SetNPCTintsLayout(layout)
}

// SetNPCTintsLayout is SetNPCTints with the layout the client answered: 0 off,
// 1 the tints alone, 2 with each name's glow (petition 1893).
func (s *Session) SetNPCTintsLayout(layout uint8) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.npcTints = layout > 0
	s.npcTintsLayout = layout
	s.npcTintsSent = ""
}

// NPCTintsLayout is the layout of the tints the client is sent (0: none).
func (s *Session) NPCTintsLayout() uint8 {
	s.mu.RLock()
	defer s.mu.RUnlock()
	if !s.npcTints {
		return 0
	}
	return max(s.npcTintsLayout, 1)
}

// NPCTints is whether the client asked for the NPCs' body tints
// (SetNPCTints). A client that never answered (a PS2) did not.
func (s *Session) NPCTints() bool {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.npcTints
}

// TakeNPCTints reports whether the tints' message body is to go to the
// client now, and if so takes it as what the client holds: only to a client
// that asked, only when it differs from what it was last sent, and an empty
// set (empty) never to one that holds none.
func (s *Session) TakeNPCTints(body string, empty bool) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.npcTints || body == s.npcTintsSent || (empty && s.npcTintsSent == "") {
		return false
	}
	s.npcTintsSent = body
	return true
}

// SetCraps records the client's answer to the craps tables' offer
// (protocol.OpcodeCraps): the layout it reads, 0 none.
func (s *Session) SetCraps(layout uint8) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.craps = layout
}

// CrapsLayout is the layout of the dice the client is shown (0: none).
func (s *Session) CrapsLayout() uint8 {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.craps
}

// SetParty records the client's answer to the New Year's show's offer
// (protocol.OpcodeParty): the layout it reads, 0 none.
func (s *Session) SetParty(layout uint8) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.party = layout
}

// PartyLayout is the layout of the show the client is sent (0: none).
func (s *Session) PartyLayout() uint8 {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.party
}

// SetDecorLights records the client's answer to the decoration lights' offer:
// the layout it reads (0 none). Either way it holds none now.
func (s *Session) SetDecorLights(layout uint8) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.decorLights = layout
	s.decorLightsSent = ""
}

// DecorLightsLayout is the layout of the decoration lights the client is sent
// (0: none).
func (s *Session) DecorLightsLayout() uint8 {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.decorLights
}

// TakeDecorLights reports whether the lights' message body is to go to the
// client now, and if so takes it as what the client holds: only to a client
// that asked, only when it differs from what it was last sent, and an empty
// set (empty) never to one that holds none.
func (s *Session) TakeDecorLights(body string, empty bool) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.decorLights == 0 || body == s.decorLightsSent || (empty && s.decorLightsSent == "") {
		return false
	}
	s.decorLightsSent = body
	return true
}

// SetMercsTold records the client's answer to the mercs' offer: on, it is
// sent the mercs it may see (TakeMercs); either way what it was sent is
// forgotten.
func (s *Session) SetMercsTold(on bool) {
	var layout uint8
	if on {
		layout = 1
	}
	s.SetMercsLayout(layout)
}

// SetMercsLayout records the client's answer to the mercs' offer as the
// layout of OpcodeMercsData it reads (0 none: it is sent nothing); either
// way what it was sent is forgotten.
func (s *Session) SetMercsLayout(layout uint8) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.mercsTold, s.mercsLayout, s.mercsSent = layout != 0, layout, ""
}

// MercsLayout is the layout of OpcodeMercsData the client reads, 0 for a
// client that never asked.
func (s *Session) MercsLayout() uint8 {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.mercsLayout
}

// SetSurnames records the client's answer to the surnames' offer.
func (s *Session) SetSurnames(on bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.surnames = on
}

// Surnames reports a client that answered the surnames' offer 1.
func (s *Session) Surnames() bool {
	if s == nil {
		return false
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.surnames
}

// SetMercMenuStats keeps whether the client's mercenary menu has the stats page.
func (s *Session) SetMercMenuStats(on bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.mercMenuStats = on
}

// MercMenuStats reports a mercenary menu with the stats page.
func (s *Session) MercMenuStats() bool {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.mercMenuStats
}

// SetMercMenu keeps the native mercenary menu's negotiated capability.
func (s *Session) SetMercMenu(on bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.mercMenu = on
}

func (s *Session) MercMenu() bool {
	if s == nil {
		return false
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.mercMenu
}

// SetMercWindow records the client's answer to the merc windows' offer (0
// none).
func (s *Session) SetMercWindow(layout uint8) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.mercWindow = layout
}

// MercWindow is the layout of the merc windows' state the client reads, 0
// for a client that never answered (it is sent the boxes).
func (s *Session) MercWindow() uint8 {
	if s == nil {
		return 0
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.mercWindow
}

// MercsTold is whether the client asked for the mercs it may see.
func (s *Session) MercsTold() bool {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.mercsTold
}

// TakeMercs reports whether body (OpcodeMercsData's) is to go to the client
// now, and if so takes it as what the client holds: only to a client that
// asked, only when it differs from what it was last sent.
func (s *Session) TakeMercs(body string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.mercsTold || body == s.mercsSent {
		return false
	}
	s.mercsSent = body
	return true
}

// SetGroupReg records the client's answer to the group search's offer: on,
// it is sent its standing (TakeGroupReg); either way what it was sent is
// forgotten.
func (s *Session) SetGroupReg(on bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.groupReg, s.groupRegSent = on, ""
}

// GroupReg is whether the client asked for its group search standing.
func (s *Session) GroupReg() bool {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.groupReg
}

// TakeGroupReg is TakeMercs for OpcodeGroupRegState's body.
func (s *Session) TakeGroupReg(body string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.groupReg || body == s.groupRegSent {
		return false
	}
	s.groupRegSent = body
	return true
}

// SetChess records the client's answer to the chess window's offer.
func (s *Session) SetChess(on bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.chessWindow, s.chessAt = on, ""
}

// Chess is whether the client has the chess window, and the table it is open on, ""
// none. A client that never answered (a PS2) has none.
func (s *Session) Chess() (has bool, at string) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.chessWindow, s.chessAt
}

// SetChessAt is the window opened on a table, or closed ("").
func (s *Session) SetChessAt(table string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.chessWindow {
		s.chessAt, s.chessSeen = table, 0
	}
}

// TakeChess is whether version of its table is news to the client, which is told it now.
func (s *Session) TakeChess(version uint32) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.chessAt == "" || s.chessSeen == version {
		return false
	}
	s.chessSeen = version
	return true
}

// SetTutorial records whether the client's own tutorial is on for its character.
func (s *Session) SetTutorial(on bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.tutorial, s.tutorialAnswered = on, true
}

// SetTutorialOffered records the question about its tutorial sent to the client.
func (s *Session) SetTutorialOffered() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.tutorialOffered = true
}

// TutorialUnanswered is whether the client was asked about its tutorial and has
// not answered (a PS2 never does); unread, that it has not even taken the
// question yet, as one loading its first world has not.
func (s *Session) TutorialUnanswered() (unanswered, unread bool) {
	s.mu.RLock()
	unanswered = s.tutorialOffered && !s.tutorialAnswered
	s.mu.RUnlock()
	return unanswered, unanswered && s.queue.Waits(protocol.OpcodeTutorial)
}

// Tutorial is whether the client said its own tutorial is on (a PS2 never does).
func (s *Session) Tutorial() bool {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.tutorial
}

// SetGroupFinder records the client's answer to the group finder's offer.
func (s *Session) SetGroupFinder(on bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.groupFinder, s.finderOpen = on, false
	s.finderStandingSent, s.finderListSent = "", ""
}

// GroupFinder is whether the client has the group finder's window, and
// whether it is open. A client that never answered (a PS2) has none.
func (s *Session) GroupFinder() (has, open bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.groupFinder, s.finderOpen
}

// SetFinderOpen is the window opened or closed: opened, it is sent the list
// whole again.
func (s *Session) SetFinderOpen(open bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.finderOpen, s.finderListSent = open && s.groupFinder, ""
}

// TakeFinderStanding is TakeMercs for the group finder's standing.
func (s *Session) TakeFinderStanding(body string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.groupFinder || body == s.finderStandingSent {
		return false
	}
	s.finderStandingSent = body
	return true
}

// ForgetFinderStanding has the client told its standing again, the same or not: what it
// asked for may have been refused.
func (s *Session) ForgetFinderStanding() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.finderStandingSent = ""
}

// TakeFinderList is TakeMercs for the group finder's list, while its window is
// open.
func (s *Session) TakeFinderList(body string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.finderOpen || body == s.finderListSent {
		return false
	}
	s.finderListSent = body
	return true
}

// SetMobInfo records the client's answer to the mob info's offer: on, a
// monster's name and level go to it as protocol.OpcodeMobInfo.
func (s *Session) SetMobInfo(on bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.mobInfo, s.mobInfoLayout = on, 0
	if on {
		s.mobInfoLayout = 1
	}
}

// SetMobInfoLayout records the layout of OpcodeMobInfo the client answered
// (0: the dialogue box; 1 or 2).
func (s *Session) SetMobInfoLayout(layout uint8) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.mobInfo, s.mobInfoLayout = layout != 0, layout
}

// MobInfoLayout is the layout of OpcodeMobInfo the client reads, 0 for none
// (the dialogue box).
func (s *Session) MobInfoLayout() uint8 {
	s.mu.RLock()
	defer s.mu.RUnlock()
	if !s.mobInfo {
		return 0
	}
	return max(s.mobInfoLayout, 1)
}

// MobInfo is whether the client shows a monster's name and level in its own
// details box (SetMobInfo). A client that never answered (a PS2) does not.
func (s *Session) MobInfo() bool {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.mobInfo
}

// SetItemLinks records the client's answer to the item links' offer: on, a
// chat line with links goes to it as protocol.OpcodeItemLinkLine.
func (s *Session) SetItemLinks(on bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.itemLinks = on
}

// SetQuestLinks records whether the client takes quest links as well.
func (s *Session) SetQuestLinks(on bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.questLinks = on
}

// QuestLinks is whether the client takes quest links (SetQuestLinks).
func (s *Session) QuestLinks() bool {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.questLinks
}

// ItemLinks is whether the client takes chat lines with links (SetItemLinks).
// A client that never answered (a PS2) does not.
func (s *Session) ItemLinks() bool {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.itemLinks
}

// SetBugNote keeps the client's note for the next petition it files.
func (s *Session) SetBugNote(note string, at time.Time) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.bugNote, s.bugNoteAt = note, at
}

// TakeBugNote is the client's note for a petition filed at now, when it came
// within the minute before (and none after: it goes with one petition), else
// "".
func (s *Session) TakeBugNote(now time.Time) string {
	s.mu.Lock()
	defer s.mu.Unlock()
	note, at := s.bugNote, s.bugNoteAt
	s.bugNote, s.bugNoteAt = "", time.Time{}
	if note == "" || now.Sub(at) > time.Minute || at.After(now.Add(time.Second)) {
		return ""
	}
	return note
}

// TakeBoonNotice is true the first time it is asked: the line on where the
// towns' boon is goes out once a session.
func (s *Session) TakeBoonNotice() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.boonNotice {
		return false
	}
	s.boonNotice = true
	return true
}

// TakeReportNotice is true the first time it is asked: the line on how to
// report a bug is sent once a session.
func (s *Session) TakeReportNotice() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.reportNotice {
		return false
	}
	s.reportNotice = true
	return true
}

// ReportNoticeSent is whether the line on how to report a bug went out this
// session (TakeReportNotice was asked): the login's announcement waits for it
// (handlers/loginannounce.go).
func (s *Session) ReportNoticeSent() bool {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.reportNotice
}

// MailLiveForms is whether the client said it sends the live mail forms. A
// client that never answered (a PS2) did not.
func (s *Session) MailLiveForms() bool {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.mailLiveForms
}

// SetLiveLook records whether the session's client reads the live game's
// look (entity channels and character lists).
func (s *Session) SetLiveLook(on bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.liveLook = on
}

// LiveLook is whether the session's client reads the live game's look.
func (s *Session) LiveLook() bool {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.liveLook
}

// SetManyChars records whether the session's client lists every character
// (its select page scrolls).
func (s *Session) SetManyChars(on bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.manyChars = on
}

// ManyChars is whether the session's client lists every character; false
// for a PS2, whose page holds 8.
func (s *Session) ManyChars() bool {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.manyChars
}

// SetArmorLook records whether the session's client draws this server's
// armour: set 9 and the trim colours (entity/livelook.go ArmorLook).
func (s *Session) SetArmorLook(on bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.armorLook = on
}

// ArmorLook is whether the session's client draws set 9 and the trim colours;
// false for a PS2 and for every client not of the live look.
func (s *Session) ArmorLook() bool {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.armorLook && s.liveLook
}

// SetPieceAuras records whether the session's client draws worn pieces'
// auras after the trims (entity/pieceaura.go).
func (s *Session) SetPieceAuras(on bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.pieceAuras = on
}

// PieceAuras is whether the session's client is sent the pieces' auras: it
// asked, and draws this server's armour in the live look (ArmorLook).
func (s *Session) PieceAuras() bool {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.pieceAuras && s.armorLook && s.liveLook
}

// SetBodyAura records whether the session's client draws a character's body
// aura after the pieces' (entity.BodyAuraChannel).
func (s *Session) SetBodyAura(on bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.bodyAura = on
}

// BodyAura is whether the session's client is sent the body's aura: it asked,
// with the pieces' (PieceAuras).
func (s *Session) BodyAura() bool {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.bodyAura && s.pieceAuras && s.armorLook && s.liveLook
}

// SetCapeAura records whether the session's client draws a cape's aura after
// the body's (entity.CapeAuraChannel).
func (s *Session) SetCapeAura(on bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.capeAura = on
}

// CapeAura is whether the session's client is sent the cape's aura: it asked,
// with the body's (BodyAura).
func (s *Session) CapeAura() bool {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.capeAura && s.bodyAura && s.pieceAuras && s.armorLook && s.liveLook
}

// SetHandAura records whether the session's client draws the held items'
// auras after the cape's (entity.HandAuraChannel).
func (s *Session) SetHandAura(on bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.handAura = on
}

// HandAura is whether the session's client is sent the held items' auras: it
// asked, with the cape's (CapeAura).
func (s *Session) HandAura() bool {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.handAura && s.capeAura && s.bodyAura && s.pieceAuras && s.armorLook && s.liveLook
}

// SetSecondAura records whether the session's client draws the held items'
// second auras after the hands' (entity.SecondAuraChannel).
func (s *Session) SetSecondAura(on bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.secondAura = on
}

// SecondAura is whether the session's client is sent the held items' second
// auras: it asked, with the hands' (HandAura).
func (s *Session) SecondAura() bool {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.secondAura && s.handAura && s.capeAura && s.bodyAura && s.pieceAuras && s.armorLook && s.liveLook
}

// SetHatAura records whether the session's client draws the helm's hat apart
// from the helm's aura (entity.HatAuraChannel).
func (s *Session) SetHatAura(on bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.hatAura = on
}

// HatAura is whether the session's client is sent the helm's hat apart from
// the helm's aura: it asked, with the seconds' (SecondAura).
func (s *Session) HatAura() bool {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.hatAura && s.secondAura && s.handAura && s.capeAura && s.bodyAura && s.pieceAuras && s.armorLook && s.liveLook
}

// ChannelLook is everything a record on an entity's channel takes of what the
// session's client asked for (the looks above, the decorations' layout) and
// its own player's object id: two looks alike give one entity's record alike.
type ChannelLook struct {
	Aura   uint8 // 0 none (LiveLook's or the disc's), then PieceAuras, BodyAura, CapeAura, HandAura, SecondAura, HatAura
	Live   bool  // LiveLook
	Armor  bool  // ArmorLook
	Decor  uint8 // DecorLightsLayout
	Player uint32
}

// Hat reports the look of a client that has asked for everything (HatAura).
func (l ChannelLook) Hat() bool { return l.Aura == 6 }

// ChannelLook is the session's, all of it read at once.
func (s *Session) ChannelLook() ChannelLook {
	s.mu.RLock()
	defer s.mu.RUnlock()
	l := ChannelLook{Live: s.liveLook, Armor: s.armorLook && s.liveLook, Decor: s.decorLights, Player: s.playerObjectID}
	for _, on := range [...]bool{s.pieceAuras && l.Armor, s.bodyAura, s.capeAura, s.handAura, s.secondAura, s.hatAura} {
		if !on {
			break // each asks for the one before it too
		}
		l.Aura++
	}
	return l
}

// OfferLiveLookOnce reports whether the live look's offer is still to be
// made on this session, and marks it made.
func (s *Session) OfferLiveLookOnce() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	first := !s.liveLookOffered
	s.liveLookOffered = true
	return first
}

// OfferRaceOptionsOnce reports whether the race options' offer is still to be
// made to this session, and marks it made.
func (s *Session) OfferRaceOptionsOnce() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	first := !s.raceOptionsOffered
	s.raceOptionsOffered = true
	return first
}

// SetRaceLooks records the client's answer to the race options' offer: on, it
// is sent the options and the looks; off, nothing more.
func (s *Session) SetRaceLooks(on bool) {
	s.SetRaceLooksLevel(map[bool]uint32{true: 1}[on])
}

// SetRaceLooksLevel records the client's answer to the race options' offer as
// it gave it: 0 nothing more, 1 the options and the looks, 2 or more a game
// race's rows too (RaceSkins).
func (s *Session) SetRaceLooksLevel(level uint32) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.raceLooks = level != 0
	s.raceSkins = level >= 2
	s.raceAnswer = level
	if !s.raceLooks {
		s.raceLooksSent = ""
	}
}

// RaceSkins is whether the client answered the race options' offer 2 or more:
// it shows a game race's rows (the skin) beside the game's four.
func (s *Session) RaceSkins() bool {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.raceSkins
}

// RaceLooksLevel is the client's answer to the race options' offer: 0 none
// (a PS2), 1 the options and looks, 2 a game race's rows too, 3 the barbarians'
// tattoo too.
func (s *Session) RaceLooksLevel() uint32 {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.raceAnswer
}

// RaceLooks is whether the client asked for the races' options and looks. A
// client that never answered (a PS2) did not.
func (s *Session) RaceLooks() bool {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.raceLooks
}

// TakeRaceCatalogue is true the first time it is asked of a session that asked
// for the races' options: their list goes out once a session.
func (s *Session) TakeRaceCatalogue() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.raceLooks || s.raceCatalogueSent {
		return false
	}
	s.raceCatalogueSent = true
	return true
}

// RaceDataAgain forgets that the races' options and the looks went out, so the
// next SendRaceOptions and RefreshRaceLooks send them again: a login's world
// entry, as they went on the lobby's connection (handlers/raceoptions.go).
func (s *Session) RaceDataAgain() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.raceCatalogueSent = false
	s.raceLooksSent = ""
}

// SetCreationAsked records that the client answered creation's offer 1.
func (s *Session) SetCreationAsked() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.creationAsked = true
}

// CreationAsked is whether the client answered creation's offer 1.
func (s *Session) CreationAsked() bool {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.creationAsked
}

// TakeRaceLooks reports whether body, a list of the looks, is to go to this
// session (it asked, and was last sent another), and records it as sent.
func (s *Session) TakeRaceLooks(body string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.raceLooks || s.raceLooksSent == body {
		return false
	}
	s.raceLooksSent = body
	return true
}

// OfferCreationOnce reports whether creation's offer is still to be made to
// this session, and marks it made.
func (s *Session) OfferCreationOnce() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	first := !s.creationOffered
	s.creationOffered = true
	return first
}

// OfferServerWorldsOnce reports whether the offer of the server's own worlds
// is still to be made to this session, and marks it made.
func (s *Session) OfferServerWorldsOnce() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	first := !s.serverWorldsOffered
	s.serverWorldsOffered = true
	return first
}

// LockSend holds the session's packets still: until UnlockSend none is built
// (udp.RDPHandler.PreparePacket takes it for each) and the session is not
// promoted (Manager.PromoteSessionToMaster takes it). Packets are built on the
// tick's goroutine and on each arriving packet's, a pick promotes on its own
// packet's: without it a packet being built as the pick came could carry
// messages drained from the lobby connection's queue under the promoted
// connection's header and numbers, where the client files them under the
// numbers of messages still to come (a MemoryDump's fragments) and drops
// those when they come. Nothing that holds it takes it again.
func (s *Session) LockSend() { s.sendMu.Lock() }

// UnlockSend lets the session's packets go again (LockSend).
func (s *Session) UnlockSend() { s.sendMu.Unlock() }

// TakeServerWorlds records that the client took the offer of the server's
// own worlds (it answered protocol.OpcodeServerWorlds 1: it builds them).
func (s *Session) TakeServerWorlds() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.serverWorldsTaken = true
}

// TakeServerWorldsResend reports whether a session carried through a restart
// is to be offered the server's own worlds again (the restart added or rebuilt
// one: servedChanged), once: it is cleared.
func (s *Session) TakeServerWorldsResend() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	again := s.serverWorldsResend
	s.serverWorldsResend = false
	return again
}

// ServerWorldsTaken is whether the client took the offer of the server's own
// worlds. A client that never answered (a PS2, a page that cannot keep one)
// did not.
func (s *Session) ServerWorldsTaken() bool {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.serverWorldsTaken
}

// SetServerWorlds records the server's own worlds the client said it holds
// (protocol.OpcodeServerWorldsData), replacing what it said before.
func (s *Session) SetServerWorlds(ids []uint8) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.serverWorlds = append([]uint8(nil), ids...)
}

// HoldsServerWorld is whether the client said it holds the server's world.
func (s *Session) HoldsServerWorld(world uint8) bool {
	s.mu.RLock()
	defer s.mu.RUnlock()
	for _, w := range s.serverWorlds {
		if w == world {
			return true
		}
	}
	return false
}

// ServerWorlds are the server's own worlds the client said it holds.
func (s *Session) ServerWorlds() []uint8 {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return append([]uint8(nil), s.serverWorlds...)
}

// SetPetDyes records the client's answer to the pet dyes' offer: on, layout 1.
func (s *Session) SetPetDyes(on bool) {
	s.SetPetDyesLayout(map[bool]uint8{false: 0, true: 1}[on])
}

// SetPetDyesLayout records the layout the client answered the pet dyes' offer
// with: 0 off.
func (s *Session) SetPetDyesLayout(layout uint8) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.petDyes, s.petDyesLayout = layout > 0, layout
}

// PetDyes is whether the client said it draws pets' dyes. A client that
// never answered (a PS2) did not.
func (s *Session) PetDyes() bool {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.petDyes
}

// PetDyesLayout is the layout of the pet dyes the client is sent (0 none).
func (s *Session) PetDyesLayout() uint8 {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.petDyesLayout
}

// Cutscenes reports whether this client accepted the camera protocol.
func (s *Session) Cutscenes() bool {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.cutscenes
}

// AcceptCutscenes returns true for the first offer accepted on this connection.
func (s *Session) AcceptCutscenes() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	first := !s.cutscenes
	s.cutscenes = true
	return first
}

func (s *Session) AcceptDungeonAnnouncements() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.dungeonAnnouncements = s.cutscenes
}

func (s *Session) DungeonAnnouncements() bool {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.dungeonAnnouncements
}

func (s *Session) AcceptDungeonSacrifice() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.dungeonSacrifice = s.cutscenes
}

func (s *Session) DungeonSacrifice() bool {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.dungeonSacrifice
}

// SetCapes records the client's answer to the cape offer: it draws capes.
func (s *Session) SetCapes(on bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.capes = on
}

// Capes is whether the client said it draws capes. A client that never
// answered (a PS2) did not.
func (s *Session) Capes() bool {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.capes
}

// CapesOffered is whether the cape offer went out on this session: only then
// is a client's answer taken.
func (s *Session) CapesOffered() bool {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.capesOffered
}

// OfferCapesOnce reports whether the cape offer is still to be made to this
// session, and marks it made.
func (s *Session) OfferCapesOnce() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	first := !s.capesOffered
	s.capesOffered = true
	return first
}

// SetSelectInfo records the negotiated select info version. Zero turns it off.
func (s *Session) SetSelectInfo(version uint8) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.selectInfo = version
}

// SelectInfo is whether the client asked for the select info. A client that
// never answered (a PS2) did not.
func (s *Session) SelectInfo() bool {
	return s.SelectInfoVersion() != 0
}

// SelectInfoVersion is the version the client asked to receive.
func (s *Session) SelectInfoVersion() uint8 {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.selectInfo
}

// SelectInfoOffered is whether the select info's offer went out on this
// session: only then is an answer taken.
func (s *Session) SelectInfoOffered() bool {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.selectInfoOffered
}

// OfferSelectInfoOnce reports whether the select info's offer is still to be
// made to this session, and marks it made.
func (s *Session) OfferSelectInfoOnce() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	first := !s.selectInfoOffered
	s.selectInfoOffered = true
	return first
}

// SetHardcoreClient records the client's answer to the Hardcore offer.
func (s *Session) SetHardcoreClient(on bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.hardcoreClient = on
}

// HardcoreClient is whether the client took the Hardcore offer (vanilla); a
// PS2 never does.
func (s *Session) HardcoreClient() bool {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.hardcoreClient
}

// SetOGClient records whether the client's answer to the Hardcore offer took
// its [OG] bit.
func (s *Session) SetOGClient(on bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.ogClient = on
}

// OGClient is whether the client offers the [OG] choice on its create page
// (vanilla, answering the offer's [OG] bit); a PS2 and an older vanilla do not.
func (s *Session) OGClient() bool {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.ogClient
}

// HardcoreOffered is whether the Hardcore offer went out on this session.
func (s *Session) HardcoreOffered() bool {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.hardcoreOffered
}

// OfferHardcoreOnce reports whether the Hardcore offer is still to be made to
// this session, and marks it made.
func (s *Session) OfferHardcoreOnce() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	first := !s.hardcoreOffered
	s.hardcoreOffered = true
	return first
}

// SetItemLists records the client's answer to the item lists' offer: the
// records it holds of the pack and the bank (0, 0: it stopped, CLIENT's 40).
func (s *Session) SetItemLists(pack, bank int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.itemListsPack, s.itemListsBank = pack, bank
}

// ItemLists is what the client said it holds of the pack and the bank: 0, 0
// for one that never answered (a PS2), which holds CLIENT's 40.
func (s *Session) ItemLists() (pack, bank int) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.itemListsPack, s.itemListsBank
}

// ItemListsOffered is whether the item lists' offer went out on this session:
// only then is a client's answer taken.
func (s *Session) ItemListsOffered() bool {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.itemListsOffered
}

// OfferItemListsOnce reports whether the item lists' offer is still to be made
// to this session, and marks it made.
func (s *Session) OfferItemListsOnce() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	first := !s.itemListsOffered
	s.itemListsOffered = true
	return first
}

// SetFactionMessagesOff records the client's Faction Messages option (0x00C9):
// off, the server sends no faction line to this session.
func (s *Session) SetFactionMessagesOff(off bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.factionMessagesOff = off
}

// SetLootMessagesOff records the client's Loot Messages option (0x00CA): off,
// the server sends no line of what a corpse gave to this session.
func (s *Session) SetLootMessagesOff(off bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.lootMessagesOff = off
}

// LootMessagesOff is whether the client asked for no loot lines.
func (s *Session) LootMessagesOff() bool {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.lootMessagesOff
}

// FactionMessagesOff is whether the client asked for no faction lines.
func (s *Session) FactionMessagesOff() bool {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.factionMessagesOff
}

// SetDiscVersion records the version byte the client's DiscVersion carried.
func (s *Session) SetDiscVersion(v byte) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.discVersion = v
}

// DiscVersion is the version byte the client's DiscVersion carried, 0 when
// none has arrived. It tells which world table the client loads from: a
// Frontiers disc has six worlds, and only a PS2 running a patch (S2, and our
// hard-disk loader after it) has more.
func (s *Session) DiscVersion() byte {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.discVersion
}

// SetSelfDown records whether a death has laid the client's own figure down.
func (s *Session) SetSelfDown(down bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.selfDown = down
}

// SelfDown reports a figure a death laid down and nothing has made anew.
func (s *Session) SelfDown() bool {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.selfDown
}

// SetOwnClient records that the client is our own: it answered an offer a PS2
// ignores.
func (s *Session) SetOwnClient() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.ownClient = true
}

// OwnClient reports our own client (SetOwnClient).
func (s *Session) OwnClient() bool {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.ownClient
}

// HoldStateChannels stops state channel updates from going out until the client
// says it is ready (reliable opcode 0x0049) or until d elapses, whichever comes
// first.
//
// A teleport makes the PS2 tear its scene down and load a world, which takes
// seconds. Retail sends NOTHING on any state channel for that whole window —
// measured at 4.4 s in pcaps/sandstorm-worldchange-20260807.pcap and 3.5 s in
// pcaps/ps2_sandstorm.pcap — and resumes only after the client's 0x0049.
// Updates sent into that window are consumed by a scene that is about to be
// destroyed, and worse, the client ACKs them, so the server's baseXOR advances
// and it then believes the client already holds a state it threw away.
//
// Nothing is lost by holding: the channel buffers keep being written, their
// dirty flags are only cleared by GenerateXORDelta, and that is exactly what is
// being deferred. The deadline exists because a teleport the client can service
// without a reload sends no 0x0049 at all, and a hold with no way out would
// freeze every entity on the screen.
func (s *Session) HoldStateChannels(d time.Duration) {
	s.mu.Lock()
	defer s.mu.Unlock()
	now := time.Now()
	s.stateChannelsHeldUntil = now.Add(d)
	s.worldLoadPending = true
	s.worldLoadSince = now
}

// WorldLoadUnderway reports a teleport's world load begun less than most ago
// whose client has not yet been seen at the destination (no 0x40 of its new
// world since: ConsumeWorldLoadPending). A restart's resume dump waits for it
// (udp/keep.go): a dump in the middle of a world load sets the client on a
// second one (petition 1748).
func (s *Session) WorldLoadUnderway(now time.Time, most time.Duration) bool {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.worldLoadPending && now.Sub(s.worldLoadSince) < most
}

// ConsumeWorldLoadPending reports — once — that a teleport is still waiting for
// the client to turn up at the destination, and clears the wait.
//
// The caller is the 0x40 position handler, and a position update is the
// strongest evidence there is that the client is alive in the new scene: it
// sends none at all while a world loads. Retail's own resync rides in the same
// packet as the first one.
//
// This exists because 0x0049 alone is not a reliable "load finished" edge on our
// client. Warping to world 9 on 2026-08-10 produced one 0x0049 a SECOND after
// the teleport — far too fast for a world load — and the real one six seconds
// later. Re-arming on the early one and then falling silent would put the
// original bug straight back; re-arming on both, plus on the first 0x40, cannot.
// Re-arming is idempotent: two marks in one packet collapse into one send,
// because the transmit happens on the tick.
func (s *Session) ConsumeWorldLoadPending() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	pending := s.worldLoadPending
	s.worldLoadPending = false
	if pending {
		s.stateChannelsHeldUntil = time.Time{}
	}
	return pending
}

// NoteWorldMismatch reports whether a client-reported world of w is worth
// logging, and records it so the next one is not.
//
// The 0x40 arrives several times a second, so an unfiltered log would bury the
// session. One line per distinct disagreement is what makes it readable: the
// interesting events are the transitions, and a mismatch that persists is one
// event, not a stream of them. A return to agreement resets the filter, so a
// second failure later in the session logs again.
func (s *Session) NoteWorldMismatch(w byte) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.worldMismatchLogged && s.lastWorldMismatch == int16(w) {
		return false
	}
	s.lastWorldMismatch = int16(w)
	s.worldMismatchLogged = true
	return true
}

// ClearWorldMismatch forgets any logged disagreement, so that the next one is
// reported. Called when the client and server agree on the world again.
func (s *Session) ClearWorldMismatch() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.worldMismatchLogged = false
}

// ReleaseStateChannels lifts a hold set by HoldStateChannels.
func (s *Session) ReleaseStateChannels() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.stateChannelsHeldUntil = time.Time{}
}

// StateChannelsHeld reports whether state channel output is currently suppressed.
func (s *Session) StateChannelsHeld() bool {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return !s.stateChannelsHeldUntil.IsZero() && time.Now().Before(s.stateChannelsHeldUntil)
}

// NewSession creates a new session.
func NewSession(addr *net.UDPAddr, instanceID, sessionID uint32, clientEndpoint, serverEndpoint uint16, serverInitiated bool) *Session {
	now := time.Now()

	s := &Session{
		remoteAddr:        addr,
		instanceID:        instanceID,
		sessionID:         sessionID,
		clientEndpoint:    clientEndpoint,
		serverEndpoint:    serverEndpoint,
		state:             StateConnecting,
		hasInstance:       true,
		didServerInitiate: serverInitiated,
		lastActivity:      now,
		preGameTimeout:    45 * time.Second, // Default, overridden by Manager
		inGameTimeout:     60 * time.Second, // Default, overridden by Manager
	}
	s.timeoutTick = now.Add(s.preGameTimeout)

	s.conn = NewConnectionData(s, clientEndpoint, serverEndpoint)
	s.queue = NewMessageQueue(s)

	return s
}

// RemoteAddr returns the session's remote address.
func (s *Session) RemoteAddr() *net.UDPAddr {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.remoteAddr
}

// InstanceID returns the session instance ID.
func (s *Session) InstanceID() uint32 {
	return s.instanceID
}

// SessionID returns the session ID.
func (s *Session) SessionID() uint32 {
	return s.sessionID
}

// ClientEndpoint returns the client endpoint ID.
func (s *Session) ClientEndpoint() uint16 {
	return s.clientEndpoint
}

// ServerEndpoint returns the server endpoint ID.
func (s *Session) ServerEndpoint() uint16 {
	return s.serverEndpoint
}

// SetServerEndpoint updates the server endpoint ID.
// Called when client targets a specific endpoint (e.g., game server 0xB991).
func (s *Session) SetServerEndpoint(endpoint uint16) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.serverEndpoint = endpoint
}

// State returns the current session state.
func (s *Session) State() State {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.state
}

// SetState sets the session state.
func (s *Session) SetState(state State) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.state = state

	// Update timeout based on state
	if state == StateInGame {
		s.inGame = true
		s.timeoutTick = time.Now().Add(s.inGameTimeout)
	}
}

// HasInstance returns whether the session has an instance.
func (s *Session) HasInstance() bool {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.hasInstance
}

// SetHasInstance sets whether the session has an instance.
func (s *Session) SetHasInstance(has bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.hasInstance = has
}

// DidServerInitiate returns whether the server initiated the session.
func (s *Session) DidServerInitiate() bool {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.didServerInitiate
}

// SetDidServerInitiate sets whether the server initiated the session.
// Called when client connects to game server (0xB991) after selecting a server.
func (s *Session) SetDidServerInitiate(initiated bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.didServerInitiate = initiated
}

// NeedsNewInstance returns whether the next packet should have the NewInstance flag.
func (s *Session) NeedsNewInstance() bool {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.needsNewInstance
}

// SetNeedsNewInstance sets whether the next packet should have the NewInstance flag.
func (s *Session) SetNeedsNewInstance(needs bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.needsNewInstance = needs
}

// PromoteToMaster transitions this session into a "master session" for game world communication.
// This matches C#'s CreateMasterSession behavior:
// - New instance ID (so client recognizes a new session)
// - didServerInitiate = true (SessionID written in packet header)
// - needsNewInstance = true (NewInstance flag on first packet)
// - sessionID = playerObjectID (client reads this as ObjectID)
func (s *Session) PromoteToMaster(newInstanceID uint32, playerObjectID uint32) uint32 {
	s.mu.Lock()
	defer s.mu.Unlock()

	oldInstanceID := s.instanceID

	s.instanceID = newInstanceID
	s.sessionID = playerObjectID
	s.playerObjectID = playerObjectID
	s.didServerInitiate = true
	s.needsNewInstance = true
	s.hasInstance = true

	return oldInstanceID
}

// InGame returns whether the session is in-game.
func (s *Session) InGame() bool {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.inGame
}

// SetInGame sets whether the session is in-game.
func (s *Session) SetInGame(inGame bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.inGame = inGame
	if inGame {
		s.timeoutTick = time.Now().Add(s.inGameTimeout)
	} else {
		s.timeoutTick = time.Now().Add(s.preGameTimeout)
	}
}

// CharacterInWorld returns whether the character is in the world.
func (s *Session) CharacterInWorld() bool {
	return s.characterInWorld.Load()
}

// SetCharacterInWorld sets whether the character is in the world.
func (s *Session) SetCharacterInWorld(inWorld bool) {
	s.characterInWorld.Store(inWorld)
}

// CharListSent returns whether the character list was sent.
func (s *Session) CharListSent() bool {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.charListSent
}

// SetCharListSent sets whether the character list was sent.
func (s *Session) SetCharListSent(sent bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.charListSent = sent
}

// PendingTermination returns whether the session is pending termination.
func (s *Session) PendingTermination() bool {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.pendingTermination
}

// SetPendingTermination sets whether the session is pending termination.
func (s *Session) SetPendingTermination(pending bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.pendingTermination = pending
}

// BeginEnding marks the session as one whose end is being worked off (its
// character's saves, its leaving the world), beside the tick (entity/beside.go).
// It reports whether it was not: the end is one, however many ticks it takes.
func (s *Session) BeginEnding() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.ending {
		return false
	}
	s.ending = true
	return true
}

// Ending is whether the session's end is being worked off: it is sent nothing more.
func (s *Session) Ending() bool {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.ending
}

// SetQuitting records that the client quit (0x09B0) while creatures fought
// its character: the session stays, link-dead, until they stop
// (entity/linkdead.go). The first quit counts.
func (s *Session) SetQuitting(at time.Time) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.quitAt.IsZero() {
		s.quitAt = at
	}
}

// QuittingSince is when the client quit in a fight, and false if it did not.
func (s *Session) QuittingSince() (time.Time, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.quitAt, !s.quitAt.IsZero()
}

// MarkReplaced records that another session took this one's character. The
// session is kept only long enough to deliver the disconnect it was sent; see
// Manager.ReplaceSession.
func (s *Session) MarkReplaced() {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.replacedAt.IsZero() {
		s.replacedAt = time.Now()
	}
}

// ReplacedFor returns how long ago the session was replaced, and false if it
// never was.
func (s *Session) ReplacedFor() (time.Duration, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	if s.replacedAt.IsZero() {
		return 0, false
	}
	return time.Since(s.replacedAt), true
}

// AccountID returns the account ID.
func (s *Session) AccountID() int {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.accountID
}

// SetAccountID sets the account ID.
func (s *Session) SetAccountID(id int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.accountID = id
}

// CharacterServerID returns the character's database server_id.
func (s *Session) CharacterServerID() uint32 {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.charServerID
}

// SetCharacterServerID sets the character's database server_id.
func (s *Session) SetCharacterServerID(id uint32) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.charServerID = id
}

// SetCharacterName names the session's character, for the log's lines
// (netstats.go's "Net:").
func (s *Session) SetCharacterName(name string) {
	s.mu.Lock()
	s.charName = name
	s.mu.Unlock()
}

// CharacterName is the session's character's name, "" before one is picked.
func (s *Session) CharacterName() string {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.charName
}

// NoteLobbyLate counts one more of the lobby connection's packets come to
// this promoted session (PromotedOwn), and says how many so far.
func (s *Session) NoteLobbyLate() int {
	return int(atomic.AddInt32(&s.lobbyLate, 1))
}

// Label names the session in a log line: its address and its character's
// name when it has one.
func (s *Session) Label() string {
	if s == nil {
		return "<none>"
	}
	addr := "?"
	if a := s.RemoteAddr(); a != nil {
		addr = a.String()
	}
	if n := s.CharacterName(); n != "" {
		return addr + " '" + n + "'"
	}
	return addr
}

// PlayerObjectID returns the player's unique object ID in the game world.
// This is assigned when the player enters the world and is used in state channel 0.
func (s *Session) PlayerObjectID() uint32 {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.playerObjectID
}

// SetPlayerObjectID sets the player's object ID.
func (s *Session) SetPlayerObjectID(id uint32) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.playerObjectID = id
}

// SetECSEntity stores the ECS entity reference.
// Stored as interface{} to avoid circular import with ecs package.
func (s *Session) SetECSEntity(entity interface{}) {
	s.ecsEntity.store(entity)
	indexChanges.Add(1) // after the write (index.go)
}

// ECSEntity returns the stored ECS entity reference.
func (s *Session) ECSEntity() interface{} {
	return s.ecsEntity.load()
}

// SetVisibilityState stores the visibility state.
func (s *Session) SetVisibilityState(v interface{}) {
	s.visibilityState.store(v)
}

// VisibilityState returns the stored visibility state.
func (s *Session) VisibilityState() interface{} {
	return s.visibilityState.load()
}

// SetInventoryList stores the copy of the client's inventory list.
func (s *Session) SetInventoryList(v interface{}) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.inventoryList = v
}

// InventoryList returns the stored copy of the client's inventory list.
func (s *Session) InventoryList() interface{} {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.inventoryList
}

// LockItems holds the session's item lists (the handlers package's copies of
// the client's pack and bank lists, inventoryList and bankList) until
// UnlockItems: every message of the session is handled under it (the UDP
// listener's HandlerRegistry), and so is everything else that changes the
// lists outside a handler (a spell's summoned items, a thrown potion, an
// arrow spent). Each packet is handled in a goroutine of its own, and the
// World's hooks run in theirs, so without it two of them interleaved: one
// looked up a record's list index, the other took a record before it, and the
// first took the record after the one asked for, or queued its message after
// the other's while its change came first; the client, which applies the
// messages in the order they come, then held records under keys the server's
// copy did not (Live petition 5401, 2026-11-21: Cloth Pants that could be
// neither sold nor destroyed). Not reentrant: what holds it never takes it
// again.
func (s *Session) LockItems() { s.itemsMu.Lock() }

// UnlockItems lets LockItems' hold go.
func (s *Session) UnlockItems() { s.itemsMu.Unlock() }

// TakeItemsResync reports whether the item lists may be sent again now: not
// within every of the last time it said so (which it notes as now).
func (s *Session) TakeItemsResync(now time.Time, every time.Duration) bool {
	for {
		last := s.itemsResync.Load()
		if last != 0 && now.Sub(time.Unix(0, last)) < every {
			return false
		}
		if s.itemsResync.CompareAndSwap(last, now.UnixNano()) {
			return true
		}
	}
}

// SetMerchantWindow stores the note of the merchant list last sent.
func (s *Session) SetMerchantWindow(v interface{}) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.merchantWindow = v
}

// MerchantWindow returns the note of the merchant list last sent.
func (s *Session) MerchantWindow() interface{} {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.merchantWindow
}

// SetBankList stores the copy of the client's bank list.
func (s *Session) SetBankList(v interface{}) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.bankList = v
}

// BankList returns the stored copy of the client's bank list.
func (s *Session) BankList() interface{} {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.bankList
}

// Connection returns the connection data.
func (s *Session) Connection() *ConnectionData {
	return s.conn
}

// Queue returns the message queue.
func (s *Session) Queue() *MessageQueue {
	return s.queue
}

// SetSendFunc sets the function used to send packets.
func (s *Session) SetSendFunc(fn func([]byte) error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.sendFunc = fn
}

// Send sends data using the send function.
func (s *Session) Send(data []byte) error {
	s.mu.RLock()
	fn := s.sendFunc
	s.mu.RUnlock()

	if fn == nil {
		return nil
	}
	return fn(data)
}

// UpdateActivity updates the last activity time and resets ping count.
// Called when a real packet is received from the client.
func (s *Session) UpdateActivity() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.lastActivity = time.Now()
	atomic.StoreInt32(&s.pingCount, 0)

	if s.inGame {
		s.timeoutTick = time.Now().Add(s.inGameTimeout)
	} else {
		s.timeoutTick = time.Now().Add(s.preGameTimeout)
	}
}

// ResetTimeout resets the timeout timer without resetting ping count.
// Used after sending a server-initiated ping so IsTimedOut() stops firing every tick,
// while still allowing ping count to accumulate for disconnect detection.
func (s *Session) ResetTimeout() {
	s.mu.Lock()
	defer s.mu.Unlock()

	if s.inGame {
		s.timeoutTick = time.Now().Add(s.inGameTimeout)
	} else {
		s.timeoutTick = time.Now().Add(s.preGameTimeout)
	}
}

// SetLastActivity sets when the client was last heard from (a test's silence).
func (s *Session) SetLastActivity(t time.Time) {
	s.mu.Lock()
	s.lastActivity = t
	s.mu.Unlock()
}

// LastActivity is when the client last sent a real packet (UpdateActivity).
func (s *Session) LastActivity() time.Time {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.lastActivity
}

// IsTimedOut returns whether the session has timed out.
func (s *Session) IsTimedOut() bool {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return time.Now().After(s.timeoutTick)
}

// IncrementPingCount increments and returns the ping count.
func (s *Session) IncrementPingCount() int32 {
	return atomic.AddInt32(&s.pingCount, 1)
}

// PingCount returns the current ping count.
func (s *Session) PingCount() int32 {
	return atomic.LoadInt32(&s.pingCount)
}

// CheckPingTimeout returns true if too many pings have been missed.
func (s *Session) CheckPingTimeout() bool {
	count := s.PingCount()
	if s.InGame() {
		return count >= 50
	}
	return count >= 10
}

// ProcessIncoming processes an incoming packet.
func (s *Session) ProcessIncoming(packet interface{}) {
	// This will be implemented in rdp.go
	// For now, delegate to connection data
	s.conn.ProcessPacket(packet)
}

// QueueMessage adds a message to the outbound queue.
func (s *Session) QueueMessage(msg *protocol.Message) {
	s.queue.Add(msg)
}

// SendPing sends a DRDP keepalive: a 0xF9 Ping message carrying the disc
// version byte.
//
// This used to be an unreliable BestEffortPing (0x07D0) opcode. No real server
// sends that opcode — 0 occurrences across all five PS2 captures. Retail keeps
// the link alive with the DRDP message type instead, and its payload is always
// the single byte 0x12 (120 identical pings across three captures), the same
// disc version carried by DiscVersion.
func (s *Session) SendPing() {
	msg := protocol.NewMessage(protocol.MessageTypePing, 0)
	writer := buffer.NewWriter(msg.Span())
	writer.WriteByte(discVersionByte)
	msg.SetSize(writer.Position())
	s.queue.AddWithSequence(msg)
	s.IncrementPingCount()
}

// discVersionByte is the payload every retail server ping carries.
const discVersionByte = 0x12

// SetTimeouts configures the pre-game and in-game timeout durations.
func (s *Session) SetTimeouts(preGame, inGame time.Duration) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.preGameTimeout = preGame
	s.inGameTimeout = inGame
}

// Key returns a unique key for the session.
func (s *Session) Key() SessionKey {
	return SessionKey{
		Addr:       s.remoteAddr.String(),
		InstanceID: s.instanceID,
	}
}

// SessionKey is a unique identifier for a session.
type SessionKey struct {
	Addr       string
	InstanceID uint32
}

// SetAckCallback sets a callback to be triggered when client ACKs the target message sequence.
// Used for sending character list after client ACKs initial messages (sequence 2).
func (s *Session) SetAckCallback(target uint16, callback func()) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.onAckCallback = callback
	s.ackCallbackTarget = target
	s.ackCallbackFired = false
}

// DebugAckCallback returns debug info about the callback state.
func (s *Session) DebugAckCallback() (hasCallback bool, target uint16, fired bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.onAckCallback != nil, s.ackCallbackTarget, s.ackCallbackFired
}

// CheckAckCallback checks if the ACK callback should be triggered and fires it if so.
// Returns true if callback was fired.
func (s *Session) CheckAckCallback(clientAck uint16) bool {
	s.mu.Lock()

	if s.onAckCallback == nil || s.ackCallbackFired {
		s.mu.Unlock()
		return false
	}

	// Fire callback when client has ACKed at least up to our target sequence
	if clientAck >= s.ackCallbackTarget {
		s.ackCallbackFired = true
		callback := s.onAckCallback
		s.mu.Unlock()
		// Call callback without holding the lock to avoid deadlock
		callback()
		return true
	}

	s.mu.Unlock()
	return false
}

// SetClassLabels records the client's answer to the class labels' offer: on, it
// is sent the list (from then on, and again now: the list it holds is none).
func (s *Session) SetClassLabels(on bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.classLabels, s.classLabelsSent = on, ""
}

// ClassLabels is whether the client asked for the class labels.
func (s *Session) ClassLabels() bool {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.classLabels
}

// TakeClassLabels reports whether body, a list of the labels, is to go to this
// session (it asked, and was last sent another), and records it as sent.
func (s *Session) TakeClassLabels(body string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.classLabels || s.classLabelsSent == body {
		return false
	}
	s.classLabelsSent = body
	return true
}

// ClassLabelsAgain forgets the list last sent: the next refresh sends it again
// (a login's world entry: it went on the lobby's connection).
func (s *Session) ClassLabelsAgain() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.classLabelsSent = ""
}

// OfferClassLabelsOnce reports whether the class labels' offer is still to be
// made to this session, and marks it made.
func (s *Session) OfferClassLabelsOnce() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	first := !s.classLabelsOffered
	s.classLabelsOffered = true
	return first
}

// SetCreationAnswer records the client's answer to creation's offer (1 the
// races, 2 the classes too).
func (s *Session) SetCreationAnswer(v uint32) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.creationAnswer = v
}

// CreationAnswer is the client's answer to creation's offer, 0 none.
func (s *Session) CreationAnswer() uint32 {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.creationAnswer
}
