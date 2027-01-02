package handlers

import (
	"encoding/binary"
	"fmt"
	"log"
	"math"
	"math/rand"
	"os"
	"sort"
	"strings"
	"time"

	"github.com/eqoa/pkg/pkg/buffer"
	"github.com/eqoa/server/internal/content"
	"github.com/eqoa/server/internal/database"
	"github.com/eqoa/server/internal/economy"
	"github.com/eqoa/server/internal/entity"
	"github.com/eqoa/server/internal/protocol"
	"github.com/eqoa/server/internal/session"
)

// Random name components for name generation
var (
	namePrefixes = []string{
		"Al", "Ar", "Bel", "Car", "Dal", "El", "Fen", "Gar", "Hal", "Ith",
		"Jor", "Kel", "Lor", "Mal", "Nar", "Or", "Pel", "Quin", "Ral", "Sel",
		"Tal", "Ul", "Val", "Wil", "Xan", "Yor", "Zan",
	}
	nameSuffixes = []string{
		"ador", "anus", "ard", "ath", "dor", "eon", "eth", "ian", "iel", "ion",
		"ius", "las", "lin", "mon", "nar", "or", "ric", "ron", "thas", "wen",
	}
)

// Race constants (matching PS2 client values)
// Note: eqoa.live uses different ordering (Erudite=5, Troll=6, Barbarian=8)
// but we keep the client's ordering for compatibility
type Race int

const (
	RaceHuman     Race = 0
	RaceElf       Race = 1
	RaceDarkElf   Race = 2
	RaceGnome     Race = 3
	RaceDwarf     Race = 4
	RaceTroll     Race = 5 // Client ordering
	RaceBarbarian Race = 6 // Client ordering
	RaceHalfling  Race = 7
	RaceErudite   Race = 8 // Client ordering
	RaceOgre      Race = 9
	// RaceFroglok occupies gRaces[10], the first of the eleven race slots retail
	// declares but never fills. Requires the S2 race patch on the client
	// (re-tools/extend_s2_race.py); an unpatched client has no menu row for it
	// and reads slot 10 as all -1.
	RaceFroglok Race = 10
)

// allShippedRacesMask is the "any race" idiom in the item data: bits 0-9, one
// per race SOE shipped. itempattern.raceuse is a bitmask indexed by race id —
// 7329 of the 7874 patterns in the C# reference dump (EQOA_Master.sql) carry
// exactly this value, and the single-bit values elsewhere in that dump read
// correctly by race (1 = Human "Spiritrend", 4 = DarkElf "dark cloth pants",
// 64 = Barbarian "shepherd's mantle", 256 = Erudite "recruit's belt").
const allShippedRacesMask = 0x3FF

// addedRacesMask is one bit per race added past SOE's ten. Extend it when a new
// race lands; nothing else about the widening below has to change.
const addedRacesMask = 1 << uint(RaceFroglok)

// raceUseForWire widens an item's race mask to cover the races we add.
//
// A pattern that names every shipped race means "any race", so a character of a
// race that did not exist when the data was authored must be able to use it.
// Without this, 38 of the 81 patterns currently in eqoa.db — and 7329 of the
// 7874 in the reference dump — are closed to every race past 9, which reads
// in-game as an item the character inexplicably cannot equip.
//
// Deliberately NOT a blanket `mask | addedRacesMask`: a mask that omits even one
// shipped race is a genuine restriction and must stay closed (991 omits Troll,
// 271 is a caster-only set, 1 is Human-only), and widening those would hand out
// items SOE gated on purpose. Masks that already carry the added bits, and the
// 31 patterns at 0, pass through untouched.
//
// Applied at the wire write rather than in the table so it survives a re-import
// of the reference data, where all 7329 rows come back as 1023.
func raceUseForWire(mask int) int {
	if mask&allShippedRacesMask == allShippedRacesMask {
		return mask | addedRacesMask
	}
	return mask
}

// FrogloklModelID is the CHAR.ESF CSprite the froglok renders as in-world. There
// is no female froglok, so both sexes use it. It is deliberately NOT in any
// CHARSEL container, so the character create/select screens cannot draw it —
// stage 1 accepts a human stand-in on those two screens. See
// claude-notes/playable-race-system.md.
const FrogloklModelID int64 = 0x141BFE0C

// Class constants (matching eqoa.live scp.js)
type Class int

const (
	ClassWarrior      Class = 0
	ClassRanger       Class = 1
	ClassPaladin      Class = 2
	ClassShadowKnight Class = 3
	ClassMonk         Class = 4
	ClassBard         Class = 5
	ClassRogue        Class = 6
	ClassDruid        Class = 7
	ClassShaman       Class = 8
	ClassCleric       Class = 9
	ClassMagician     Class = 10
	ClassNecromancer  Class = 11
	ClassEnchanter    Class = 12
	ClassWizard       Class = 13
	ClassAlchemist    Class = 14
)

// Gender constants
type Gender int

const (
	GenderMale   Gender = 0
	GenderFemale Gender = 1
)

// swapBytes swaps the byte order of a uint32 (for big-endian color values)
func swapBytes(val uint32) uint32 {
	return ((val & 0xFF) << 24) | ((val & 0xFF00) << 8) | ((val & 0xFF0000) >> 8) | ((val & 0xFF000000) >> 24)
}

// CharacterHandler handles character-related messages.
type CharacterHandler struct {
	playerTermsAllowed func(int) bool
	gmOnly             func(accountID int) bool // gmonly.go: nil, anyone may play
	suspended          func(accountID int) bool // a GM's suspension (suspend.go)
	// heirlooms is told each character's level as its gear is put on
	// (heirloom.go); nil: no heirlooms
	heirlooms      *Heirlooms
	store          *database.SQLiteCharacterStore
	sessionManager *session.Manager
	gameWorld      *entity.World
	inventoryStore *database.InventoryStore
	spellbookStore *database.SpellbookStore
	// gearSets sends the session's weapon sets at world entry
	// (EquipHandler.SendGearSets, gearsets.go)
	gearSets func(*session.Session)
	// gmChannel gives a GM's client the GM's channel at world entry
	// (ChatHandler.SendGMChannel, gmchannel.go)
	gmChannel func(*session.Session)
	// craftSlots is a character's six tradeskill slots for the dump
	// (CraftHandler.DumpSlots, craft.go); nil: the reference server's defaults
	craftSlots func(charID uint32) [database.CraftSkills][4]uint32
	// auction is the auction house (auction.go): a login's bank made right
	// before its dump, and the dump's lots and bids; nil: none, two empty
	// lists
	auction *AuctionHouse
}

// NewCharacterHandler creates a new character handler with SQLite persistence.
func NewCharacterHandler(store *database.SQLiteCharacterStore, sessionManager *session.Manager, invStore *database.InventoryStore, spellStore *database.SpellbookStore) *CharacterHandler {
	h := &CharacterHandler{
		store:          store,
		sessionManager: sessionManager,
		inventoryStore: invStore,
		spellbookStore: spellStore,
	}

	// Log existing characters
	count, err := store.Count()
	if err != nil {
		log.Printf("CharacterHandler: failed to count characters: %v", err)
	} else {
		log.Printf("CharacterHandler initialized with SQLite database (%d existing characters)", count)
	}

	return h
}

// SetGameWorld sets the game world for entity management.
//
// No OnEntityEnter callback is registered: entities are created purely by the
// state channels. FullEntityCreate (0x00B3) used to be sent for every entity
// coming into range, but no real server sends it — 0 occurrences across all
// five PS2 captures, against 173 in one session of ours. The retail client
// spawns everything it sees from the 28 state channels alone, and the Go client
// does too (it has only ever been tested against a server that never sends
// 0x00B3).
func (h *CharacterHandler) SetGameWorld(gw *entity.World) {
	h.gameWorld = gw
}

// CharacterCount returns the number of characters stored
func (h *CharacterHandler) CharacterCount() int {
	count, _ := h.store.Count()
	return count
}

// ListCharacters logs all stored characters (for debugging)
func (h *CharacterHandler) ListCharacters() {
	chars, err := h.store.GetAll()
	if err != nil {
		log.Printf("=== Error listing characters: %v ===", err)
		return
	}
	log.Printf("=== Stored Characters (%d) ===", len(chars))
	for _, c := range chars {
		log.Printf("  ServerID=%d: '%s' Level %d Race=%d Class=%d", c.ServerID, c.CharName, c.Level, c.Race, c.TClass)
	}
}

// RegisterHandlers registers character handlers with the registry.
func (h *CharacterHandler) RegisterHandlers(r *Registry) {
	r.Register(protocol.OpcodeCreateCharacter, h.HandleCreateCharacter)
	// the L2 menu's quick chat, kept for each character (hotkeys.go)
	r.Register(protocol.OpcodeHotkeyChoice, h.HandleHotkeyChoice)
	r.Register(protocol.OpcodeHotkeySet, h.HandleHotkeySet)
	r.Register(protocol.OpcodeHotkeyDrop, h.HandleHotkeyDrop)
	r.Register(protocol.OpcodeSelectedChar, h.HandleSelectedChar)
	r.Register(protocol.OpcodeRandomName, h.HandleRandomName)
	r.Register(protocol.OpcodeCharacterInWorld, h.HandleCharacterInWorld)
	r.Register(protocol.OpcodeDelCharacter, h.HandleDelCharacter)
	r.Register(protocol.OpcodeDisconnectClient, h.HandleLogout)
}

// HandleLogout is a client's Quit (opcode 0x09B0, no payload). CLIENT's
// Process sends it when Quit is answered yes (m_p2EC28, "LOGOUT!") and then
// disconnects itself (Disconnect(9, 1)), so nothing more comes from this
// session. It ends now rather than at the in-game timeout: the next tick
// saves where the character stood and takes it out of the world, so the
// account can log in again at once (one login at a time counts a session
// heard from in the last minute as live).
//
// A Quit while creatures fight the character does not end the session: the
// character stays in the world, link-dead, until they stop (or a minute
// passes), as a dropped client's does (entity/linkdead.go; the user,
// 2026-10-31: a quit was a way out of any fight).
func (h *CharacterHandler) HandleLogout(sess *session.Session, msg *protocol.Message) error {
	log.Printf("Logout: %s quit the game (0x09B0)", sess.RemoteAddr())
	if h.gameWorld != nil && sess.CharacterInWorld() && h.gameWorld.QuitInFight(sess) > 0 {
		sess.SetQuitting(time.Now())
		return nil
	}
	sess.SetPendingTermination(true)
	return nil
}

// HandleCreateCharacter handles character creation requests (opcode 0x2B).
func (h *CharacterHandler) HandleCreateCharacter(sess *session.Session, msg *protocol.Message) error {
	if gmOnlyRefused(h.gmOnly, sess, "CreateCharacter", int(sess.AccountID())) {
		return nil
	}
	data := msg.Data()
	log.Printf("CreateCharacter: received %d bytes from %s", len(data), sess.RemoteAddr())
	log.Printf("CreateCharacter: hex dump: %x", data)

	if len(data) < 4 {
		log.Printf("CreateCharacter: insufficient data from %s", sess.RemoteAddr())
		return nil
	}

	reader := buffer.NewReader(data)

	// Read name length (int32)
	nameLen, err := reader.ReadInt32()
	if err != nil {
		log.Printf("CreateCharacter: failed to read name length: %v", err)
		return nil
	}

	if nameLen <= 0 || nameLen > 24 {
		log.Printf("CreateCharacter: invalid name length %d", nameLen)
		h.sendCreateRefusal(sess, protocol.OpcodeCreateCharBadName)
		return nil
	}

	// Read character name
	name, err := reader.ReadStringUTF8(int(nameLen))
	if err != nil {
		log.Printf("CreateCharacter: failed to read name: %v", err)
		return nil
	}

	log.Printf("CreateCharacter: name='%s' (len=%d)", name, nameLen)

	// Validate name
	if !h.isValidName(name) {
		log.Printf("CreateCharacter: invalid name '%s'", name)
		h.sendCreateRefusal(sess, protocol.OpcodeCreateCharBadName)
		return nil
	}

	// Check if name is already taken (in database)
	exists, err := h.store.NameExists(name)
	if err != nil {
		log.Printf("CreateCharacter: database error checking name: %v", err)
		h.sendCreateRefusal(sess, protocol.OpcodeCreateCharFailed)
		return nil
	}
	if exists {
		count, _ := h.store.Count()
		log.Printf("CreateCharacter: name '%s' already taken (database has %d characters)", name, count)
		h.SendNameTaken(sess)
		return nil
	}

	// Read character attributes with ZIGZAG decoding (client sends zigzag)
	// Race indices now match eqoa.live (no mapping needed)
	level, _ := reader.Read7BitEncodedInt64()
	race, _ := reader.Read7BitEncodedInt64()
	class, _ := reader.Read7BitEncodedInt64()
	gender, _ := reader.Read7BitEncodedInt64()
	hairColor, _ := reader.Read7BitEncodedInt64()
	hairLength, _ := reader.Read7BitEncodedInt64()
	hairStyle, _ := reader.Read7BitEncodedInt64()
	faceOption, _ := reader.Read7BitEncodedInt64()
	humanType, _ := reader.Read7BitEncodedInt64()

	log.Printf("CreateCharacter: level=%d race=%d class=%d gender=%d", level, race, class, gender)
	log.Printf("CreateCharacter: hair(color=%d len=%d style=%d) face=%d humanType=%d",
		hairColor, hairLength, hairStyle, faceOption, humanType)

	// Read stats (int32 each)
	strength, _ := reader.ReadInt32()
	stamina, _ := reader.ReadInt32()
	agility, _ := reader.ReadInt32()
	dexterity, _ := reader.ReadInt32()
	wisdom, _ := reader.ReadInt32()
	intelligence, _ := reader.ReadInt32()
	charisma, _ := reader.ReadInt32()

	log.Printf("CreateCharacter: stats STR=%d STA=%d AGI=%d DEX=%d WIS=%d INT=%d CHA=%d",
		strength, stamina, agility, dexterity, wisdom, intelligence, charisma)

	if why := checkNewChar(race, class, gender, hairColor, hairLength, hairStyle, faceOption, humanType,
		[]int32{strength, stamina, agility, dexterity, wisdom, intelligence, charisma}); why != "" {
		log.Printf("CreateCharacter: refused '%s': %s", name, why)
		h.sendCreateRefusal(sess, protocol.OpcodeCreateCharFailed)
		return nil
	}

	if why := content.NewCharLocked(int64(sess.AccountID()), int(race), int(class)); why != "" { // contentlock.go
		log.Printf("CreateCharacter: refused '%s': %s", name, why)
		h.sendCreateRefusal(sess, protocol.OpcodeCreateCharFailed)
		return nil
	}

	// a custom race's own options, chosen on a page of a client that was
	// offered them (raceoptions.go): its body, and the looks its parts take
	rest, _ := reader.ReadBytes(reader.Remaining())
	// the Hardcore choice first, from a client that took its offer (hardcore.go)
	hardcore, hcPresent, hcOK, rest := hardcoreBlock(rest)
	if hcPresent && (!hcOK || !sess.HardcoreClient() || !HardcoreOn()) {
		if !hcOK {
			log.Printf("CreateCharacter: refused '%s': its Hardcore block (%d bytes)", name, len(rest))
			h.sendCreateRefusal(sess, protocol.OpcodeCreateCharFailed)
			return nil
		}
		hcPresent = false // not offered: a normal character, its choice asked as a PS2's
	}
	// then the [OG] choice, from a client that took the offer's [OG] bit
	// (hardcore.go; database/ogchar.go)
	ogChosen, ogPresent, ogOK, rest := ogBlock(rest)
	if ogPresent && (!ogOK || !sess.OGClient() || !OGAccounts()) {
		if !ogOK {
			log.Printf("CreateCharacter: refused '%s': its [OG] block (%d bytes)", name, len(rest))
			h.sendCreateRefusal(sess, protocol.OpcodeCreateCharFailed)
			return nil
		}
		ogPresent = false // not offered: a standard character, its choice asked as a PS2's
	}
	choices, present, ok := raceOptionsBlock(rest)
	var chosenBody int64
	var looks []database.CharLook
	if present {
		var err error
		if ok {
			chosenBody, looks, err = entity.ResolveOptions(int(race), int(gender), choices)
		}
		if !ok || err != nil {
			log.Printf("CreateCharacter: refused '%s': its race options (%d bytes): %v", name, len(rest), err)
			h.sendCreateRefusal(sess, protocol.OpcodeCreateCharFailed)
			return nil
		}
		log.Printf("CreateCharacter: '%s' chose %v: body %#x, %d looks", name, choices, uint32(chosenBody), len(looks))
	} else if _, always, err := entity.ResolveOptions(int(race), int(gender), nil); err == nil && len(always) > 0 {
		// no block (a PS2, the account page, an older client): the rows laid
		// always all the same (the Wisp's wisp)
		looks = always
	}

	// Create character record for database
	accountID := sess.AccountID()
	if accountID == 0 {
		// a session with no account makes no character (F3 20261026-103415:
		// "account 1" got one a player's client made on a session the server
		// had dropped and made anew): the client goes back to its login
		log.Printf("CreateCharacter: REJECTED '%s' from %s: no account on the session; told to log in again (0x%04X)", name, sess.RemoteAddr(), uint16(protocol.OpcodeBadLoginPassword))
		SendDisconnect(sess, protocol.OpcodeBadLoginPassword)
		return nil
	}

	// the characters an account may hold (world.max_characters), CLIENT's 8 on
	// a client whose page holds 8 (a PS2's; charslots.go)
	charCount, _ := h.store.CountByAccount(uint32(accountID))
	if most := charCap(sess); charCount >= most {
		log.Printf("CreateCharacter: REFUSED '%s': account %d already has %d characters (its client makes %d at most, the server's %d)", name, accountID, charCount, most, entity.CharSlots())
		h.sendCreateRefusal(sess, protocol.OpcodeCreateCharFailed)
		return nil
	}
	record := &database.CharacterRecord{
		AccountID:    accountID,
		CharName:     name,
		Level:        int(level),
		Race:         int(race),
		TClass:       int(class),
		Sex:          int(gender),
		HairColor:    int(hairColor),
		HairLength:   int(hairLength),
		HairStyle:    int(hairStyle),
		FaceOption:   int(faceOption),
		HumType:      int(humanType),
		ModelID:      h.getModelID(Race(race), Gender(gender)),
		TPStrength:   int(strength),
		TPStamina:    int(stamina),
		TPAgility:    int(agility),
		TPDexterity:  int(dexterity),
		TPWisdom:     int(wisdom),
		TPIntel:      int(intelligence),
		TPCharisma:   int(charisma),
		CurrentHP:    100,
		CurrentPower: 100,
		Breath:       255,
		Speed:        8.0,
		UnusedTP:     20 - int(strength+stamina+agility+dexterity+wisdom+intelligence+charisma),
		TotalTP:      20,
	}

	if chosenBody != 0 {
		record.ModelID = chosenBody
	}

	// Save to database, at the start level, in the home city (a froglok in
	// a human of the east's) and with its class's first abilities or, when
	// the server gives them, all its class's spells (database/newchar.go):
	// the level the message carried is not taken
	spells, err := h.store.CreateNew(record)
	if err != nil && record.ServerID == 0 {
		if err == database.ErrCharacterExists {
			log.Printf("CreateCharacter: name '%s' already exists in database", name)
			h.SendNameTaken(sess)
			return nil
		}
		log.Printf("CreateCharacter: failed to save character: %v", err)
		h.sendCreateRefusal(sess, protocol.OpcodeCreateCharFailed)
		return nil
	}
	if record.ServerID != 0 && record.Tunar > 0 {
		economy.StartedPurse(record.ServerID, record.CharName, record.Tunar) // counted as made
	}
	if err != nil {
		log.Printf("CreateCharacter: %v", err)
	}

	if hcPresent && record.ServerID != 0 {
		h.chooseAtCreation(uint32(record.ServerID), name, hardcore) // hardcore.go
	}
	if ogPresent && record.ServerID != 0 {
		h.chooseOGAtCreation(uint32(record.ServerID), name, ogChosen) // hardcore.go
	}

	count, _ := h.store.Count()
	log.Printf("*** CHARACTER CREATED: '%s' (ServerID=%d, Level %d Race=%d Class=%d, %d spells; the message asked level %d) - Total chars: %d ***",
		name, record.ServerID, record.Level, record.Race, record.TClass, spells, level, count)

	// the look it chose (charlook.go), told the clients that show looks
	if len(looks) > 0 && h.store.DB() != nil {
		if err := h.store.DB().SetCharLooks(uint32(record.ServerID), looks); err != nil {
			log.Printf("CreateCharacter: '%s' made, its look not: %v", name, err)
		}
	}

	// Don't create entity here — player entities are created when entering the world
	// (CreatePlayer in HandleSelectedChar). Creating them at character creation would
	// leave ghost entities in the spatial index that consume NPC render slots.

	// Send updated character list
	sess.Queue().SetBodyFlags(protocol.BodyFlagGuaranteedAck)
	h.SendCharacterSelectEQOA(sess)
	if len(looks) > 0 {
		h.gameWorld.RefreshRaceLooks(h.store.DB())
	}

	return nil
}

// getModelID returns the model ID for a race/gender combination
// Values from eqoa.live charactermodel table (already uses client race values)
func (h *CharacterHandler) getModelID(race Race, gender Gender) int64 {
	// Male model IDs (from charactermodel table: sex=0)
	// Stored as int64 to match C# bigint column
	maleModels := map[Race]int64{
		RaceHuman:     1893243078,  // 0x70D898C6
		RaceElf:       -657100808,  // 0xD8D56FF8
		RaceDarkElf:   2128125354,  // 0x7ED89DAA
		RaceGnome:     -1449366763, // 0xA99C6B15
		RaceDwarf:     -1436875705, // 0xAA5B0447
		RaceTroll:     1282385202,  // 0x4C6FA532
		RaceBarbarian: 1640644319,  // 0x61CA3EDF
		RaceHalfling:  -1545912350, // 0xA3DB3FE2
		RaceErudite:   839650119,   // 0x320C0B47
		RaceOgre:      -2071956336, // 0x84807490
		RaceFroglok:   FrogloklModelID,
	}

	// Female model IDs (from charactermodel table: sex=1)
	femaleModels := map[Race]int64{
		RaceHuman:     223572789,       // 0x0D537335
		RaceElf:       -511108617,      // 0xE18919F7
		RaceDarkElf:   -1935979719,     // 0x8C9B4B39
		RaceGnome:     1279296764,      // 0x4C4084FC
		RaceDwarf:     889978302,       // 0x350BFDBE
		RaceTroll:     1306732289,      // 0x4DE32701
		RaceBarbarian: -1001728746,     // 0xC44AD516
		RaceHalfling:  -1977112783,     // 0x8A27A731
		RaceErudite:   1327119550,      // 0x4F1A3CBE
		RaceOgre:      -1396700337,     // 0xACC00B4F
		RaceFroglok:   FrogloklModelID, // no female froglok exists
	}

	if gender == GenderFemale {
		if model, ok := femaleModels[race]; ok {
			return model
		}
	} else {
		if model, ok := maleModels[race]; ok {
			return model
		}
	}
	// a race of racedefs wears its row's body (entity/creation.go)
	if body := entity.CreationBody(int(race), int(gender)); body != 0 {
		return body
	}
	return 1893243078 // Default: male human model (0x70D898C6)
}

// HandleSelectedChar handles character selection (opcode 0x2A).
func (h *CharacterHandler) HandleSelectedChar(sess *session.Session, msg *protocol.Message) error {
	if h.playerTermsAllowed != nil && !h.playerTermsAllowed(int(sess.AccountID())) {
		SendDisconnect(sess, protocol.OpcodeBadLoginPassword)
		return nil
	}
	if gmOnlyRefused(h.gmOnly, sess, "SelectedChar", int(sess.AccountID())) {
		return nil
	}
	if refuseSuspended(sess, h.suspended, int(sess.AccountID())) {
		return nil
	}
	data := msg.Data()
	log.Printf("SelectedChar: received %d bytes from %s", len(data), sess.RemoteAddr())

	// Prevent duplicate processing - only send MemoryDump once
	if sess.InGame() {
		log.Printf("SelectedChar: already in game, just ACKing (duplicate packet)")
		sess.Queue().SetBodyFlags(protocol.BodyFlagGuaranteedAck)
		return nil
	}

	if len(data) < 4 {
		log.Printf("SelectedChar: insufficient data from %s", sess.RemoteAddr())
		return nil
	}

	reader := buffer.NewReader(data)
	charID, _ := reader.ReadUint32()

	log.Printf("SelectedChar: serverID=%d from %s", charID, sess.RemoteAddr())

	// Look up character by server_id (client sends server_id, not database id)
	record, err := h.store.GetByServerID(charID)
	if err != nil {
		log.Printf("SelectedChar: character with server_id %d not found: %v", charID, err)
		sess.Queue().SetBodyFlags(protocol.BodyFlagGuaranteedAck)
		return nil
	}

	// Only a character of the session's own account (F3 20261026-103415: a
	// pre-game session the server had dropped was made anew by the client's
	// next packet with no account, and nothing here asked whose a character
	// was: any session could enter the world as anyone's). A refusal is the
	// login's: the client goes back to STATION's login.
	if acct := sess.AccountID(); acct == 0 || record.AccountID != int(acct) {
		log.Printf("SelectedChar: REJECTED serverID=%d ('%s', account %d) from %s: the session's account is %d; told to log in again (0x%04X)",
			charID, record.CharName, record.AccountID, sess.RemoteAddr(), acct, uint16(protocol.OpcodeBadLoginPassword))
		SendDisconnect(sess, protocol.OpcodeBadLoginPassword)
		return nil
	}

	// A fallen Hardcore character never enters the world again (hardcore.go)
	if h.hardcoreSelectRefused(sess, record) {
		return nil
	}
	// nor one of a race or class a content pack locks (contentlock.go)
	if h.contentRefused(sess, record) {
		return nil
	}

	// One window a character: an account may have several in the game, each
	// on its own character. A character still in the world in another
	// session of this account (its client dropped, or another window has it)
	// is taken over below, as it stands. One a live session of ANOTHER
	// account holds (a character moved between accounts while it played) is
	// refused as CLIENT tells a character it cannot enter (CharSelectMsg, word
	// 676 "That character is in an area of the world that is currently
	// unavailable.  Please try again later."), and this window stays at
	// character select to choose another.
	if h.sessionManager != nil {
		if other := h.sessionManager.LiveHolder(uint32(record.ServerID), sess); other != nil && other.AccountID() != sess.AccountID() {
			log.Printf("SelectedChar: REFUSED '%s' (serverID=%d) from %s: in the game in account %d's session; told so (0x%04X)",
				record.CharName, charID, sess.RemoteAddr(), other.AccountID(), uint16(protocol.OpcodeCharSelectAreaUnavailable))
			SendCharSelectNotice(sess, protocol.OpcodeCharSelectAreaUnavailable)
			sess.Queue().SetBodyFlags(protocol.BodyFlagGuaranteedAck)
			return nil
		}
	}

	// A browser's characters (browserlimit.go): for a window that came past the
	// login's count while the others were still choosing
	if browserFull(h.sessionManager, sess, uint32(record.ServerID)) {
		log.Printf("SelectedChar: REFUSED '%s' (serverID=%d) from %s: account %d has %d characters in a browser", record.CharName, charID, sess.RemoteAddr(), sess.AccountID(), browserLimit.most)
		SendCharSelectNotice(sess, protocol.OpcodeCharSelectAreaUnavailable)
		sess.Queue().SetBodyFlags(protocol.BodyFlagGuaranteedAck)
		return nil
	}

	// An account's characters, whatever their clients (browserlimit.go)
	if accountFull(h.sessionManager, sess, uint32(record.ServerID)) {
		log.Printf("SelectedChar: REFUSED '%s' (serverID=%d) from %s: account %d has %d characters in the game", record.CharName, charID, sess.RemoteAddr(), sess.AccountID(), accountMost.Load())
		SendCharSelectNotice(sess, protocol.OpcodeCharSelectAreaUnavailable)
		sess.Queue().SetBodyFlags(protocol.BodyFlagGuaranteedAck)
		return nil
	}

	// A GM's approved character transfer applies now, before this login reads
	// the character (transfers.go): no logout save can write over it here.
	// An [OG] character's lists are its own sizes (entity/itemslots.go): the
	// session knows it before the gifts below fill them (applyOG says it again)
	h.readOG(sess, uint32(record.ServerID))
	readBoughtSlots(h.store.DB(), sess, uint32(record.ServerID)) // slotupgrade.go: its lists' sizes too
	if h.applyTransfer(uint32(record.ServerID), sessionListSizes(sess)) {
		if again, err := h.store.GetByServerID(charID); err == nil {
			record = again
		}
	}
	// the No Rent items that vanish at logout go, before its items are read
	// (norent.go)
	if _, err := h.store.DB().ReturnIcetombRelic(uint32(record.ServerID), 0); err != nil {
		log.Printf("Icetomb: could not restore character %d's original equipment: %v", record.ServerID, err)
	}
	h.vanishNoRent(uint32(record.ServerID))
	// the kept items a character holds none of, before its items are read, in
	// the room its client's lists have (itemlists.go)
	h.giveKeptItems(uint32(record.ServerID), sessionListSizes(sess))

	// the look it plays in, before anything reads the character
	h.keepSelectedLook(record, data)
	pickedModel := h.keepSelectedOptions(sess, record, data)
	// the Rock of Freeport, on a server that gives it, before its items are
	// read (rockfreeport.go)
	h.giveRockOfFreeport(uint32(record.ServerID), sessionListSizes(sess))

	log.Printf("SelectedChar: selected '%s' (level %d race=%d class=%d)", record.CharName, record.Level, record.Race, record.TClass)
	// when it was last played: the order a PS2's 8 are listed in (charslots.go)
	h.stampPlayed(uint32(record.ServerID))

	// Promote to a master session HERE, not when the character list was sent.
	// The reference server's order (pcaps/ps2_sandstorm.pcap): character list at t=1.14s on
	// the still-ClientInit session, then ServerInit|NewInstance + sessionID at
	// t=4.61s — after a character is chosen — immediately followed by Camera1,
	// Time, and the MemoryDump fragments.
	//
	// Promotion clears the message queue and resets the sequence space, so it
	// must happen before anything for this world entry is queued.
	if h.sessionManager != nil && sess.PlayerObjectID() == 0 {
		playerObjectID := h.sessionManager.GeneratePlayerObjectID()
		log.Printf("SelectedChar: generated playerObjectID=%d (0x%X)", playerObjectID, playerObjectID)
		h.sessionManager.PromoteSessionToMaster(sess, playerObjectID)
		// Camera1 + Time are sent by SendMemoryDump below — queueing them here
		// too duplicated them, and with the wrong Camera1 value.
	}

	// Mark as in-game FIRST to prevent duplicate processing (matching working version)
	sess.SetState(session.StateInGame)
	sess.SetInGame(true)
	// Note: CharacterInWorld is set later in HandleCharacterInWorld after client confirms
	sess.Queue().SetBodyFlags(protocol.BodyFlagGuaranteedAck)

	// The character still in the world (its client dropped and it lingers,
	// or another window of the account plays it): this login TAKES IT OVER
	// as it stands, the live Player handed to this session with its hit
	// points, power, effects and their times, lockouts, fights, group and
	// pet, nothing saved or read back (entity/takeover.go; a GM's F3
	// 20261029-212855). The session that had it is told it logged in
	// elsewhere (0x07A4); the account's other windows play on.
	if h.gameWorld != nil {
		if player, took := h.gameWorld.TakeOverPlayer(sess, uint32(record.ServerID)); player != nil {
			h.applyOG(sess, player)       // the session's own, an [OG] character's (ogaccount.go)
			h.applyHardcore(sess, player) // a Hardcore character's (hardcore.go)
			playTimeEntered(player)       // /played's count (playtime.go)
			h.gameWorld.SetSelectedPlayerLook(record, pickedModel)
			h.placeTakenOver(sess, player, record)
			log.Printf("SelectedChar: '%s' (serverID=%d) TAKEN OVER by %s as it stands: %s",
				record.CharName, charID, sess.RemoteAddr(), took)
			h.saveTakenOver(player, record)
			h.SendMemoryDump(sess)
			if n := h.gameWorld.SendTakenOver(sess, time.Now()); n > 0 {
				log.Printf("SelectedChar: '%s' told its %d lockouts", record.CharName, n)
			}
			return nil
		}
	}

	// Here the character has no Player in the world (one that has is taken
	// over above): it is built from its row, which its last session's end, or
	// the takeover that last had it (saveTakenOver), saved.
	h.enterFromRecord(sess, record)

	// NOT sent: WorldEntry (0x002E). The reference server never sends it — zero
	// occurrences across all three PS2 captures. Its promoted session goes
	// straight from Camera1 + Time into the MemoryDump fragments.

	// Send memory dump reading all data from player struct (single source of truth)
	h.SendMemoryDump(sess)
	// and each ability still locked out from its last session, after the
	// dump that built the client's ability bar with none on (as a takeover's,
	// a respawn's and a kept session's are told: entity/takeover.go)
	if h.gameWorld != nil {
		if n := h.gameWorld.SendLockouts(sess, time.Now()); n > 0 {
			log.Printf("SelectedChar: '%s' told its %d lockouts", record.CharName, n)
		}
	}

	return nil
}

// keepSelectedLook keeps the look a 0x002A carries after its character's id:
// the record's face, hair style, hair length and hair colour as the select
// screen holds them, four raw ints (VIClient::SelectCharacter). Customize
// Character's Accept changes them there (SetCharLook, Frontiers' only) and this
// message is the only time a server hears of it. This server read the id alone
// until 2026-11-07, so a look chosen there lasted until the world was entered
// (players: "hair color, style, etc. is not saving"). A look the creation pages
// could not make is left unkept; so is the look of a message with none.
func (h *CharacterHandler) keepSelectedLook(record *database.CharacterRecord, data []byte) {
	if len(data) < 20 {
		return
	}
	look := func(at int) int64 { return int64(int32(binary.LittleEndian.Uint32(data[at:]))) }
	face, style, length, color := look(4), look(8), look(12), look(16)
	if face == int64(record.FaceOption) && style == int64(record.HairStyle) && length == int64(record.HairLength) && color == int64(record.HairColor) {
		return
	}
	if !lookInRange(face, style, length, color) {
		log.Printf("SelectedChar: '%s' sent an impossible look, face %d hair %d/%d/%d: not kept", record.CharName, face, style, length, color)
		return
	}
	if err := h.store.SetLook(uint32(record.ServerID), int(face), int(style), int(length), int(color)); err != nil {
		log.Printf("SelectedChar: '%s' look not kept: %v", record.CharName, err)
		return
	}
	log.Printf("SelectedChar: '%s' restyled: face %d -> %d, hair style %d -> %d, length %d -> %d, colour %d -> %d",
		record.CharName, record.FaceOption, face, record.HairStyle, style, record.HairLength, length, record.HairColor, color)
	record.FaceOption, record.HairStyle, record.HairLength, record.HairColor = int(face), int(style), int(length), int(color)
}

// keepSelectedOptions saves the choices carried after 0x002A's five ints and
// returns the selected body for a live player taken over by this session.
func (h *CharacterHandler) keepSelectedOptions(sess *session.Session, record *database.CharacterRecord, data []byte) int64 {
	if len(data) <= 20 || h.store == nil || h.store.DB() == nil {
		return 0
	}
	choices, present, ok := raceOptionsBlock(data[20:])
	if !present || (ok && len(choices) == 0) {
		return 0
	}
	if !ok || !sess.RaceSkins() {
		log.Printf("SelectedChar: '%s' sent race options (%d bytes) its client was not offered or that do not read: not kept", record.CharName, len(data)-20)
		return 0
	}
	db := h.store.DB()
	model, reset, looks, err := entity.ReselectOptions(record.Race, record.Sex, sess.RaceLooksLevel(), sess.SelectInfoVersion() >= selectInfoAppearanceVersion, choices)
	if err != nil {
		log.Printf("SelectedChar: '%s' race options %v not kept: %v", record.CharName, choices, err)
		return 0
	}
	changed, err := db.SetSelectedRaceLook(uint32(record.ServerID), model, reset, looks)
	if err != nil {
		log.Printf("SelectedChar: '%s' race options not kept: %v", record.CharName, err)
		return 0
	}
	if model != 0 {
		record.ModelID = model
	}
	if changed {
		log.Printf("SelectedChar: '%s' re-chose %v", record.CharName, choices)
		if h.gameWorld != nil {
			h.gameWorld.RefreshRaceLooks(db)
		}
	}
	return model
}

// enterFromRecord builds the character's Player from its row, as a login
// does: where it starts (loginSpawn), the training points its level is due,
// the Player in the world (CreatePlayer), then what its last session kept:
// its spell effects, its abilities' lockouts, standings, mastery points, a
// rez's share, the masteries it bought, its bind point, whether it is a
// vampire, its worn items and dyes, its hit points and power. HandleSelectedChar's
// login and a session carried through a restart (keep.go) build it the same
// way (the kept session's lockouts are then its own: RestoreKeptPlayer). nil
// with no World.
func (h *CharacterHandler) enterFromRecord(sess *session.Session, record *database.CharacterRecord) *entity.Player {
	// Where the session starts (loginSpawn): where the character logged out,
	// or beside Archivist Vaal. Decided here, before CreatePlayer reads it.
	h.loginPlace(sess, record)

	// The training points its level is due and it has not been given (a
	// character made at a level, or one from before levels gave any;
	// entity/training.go), kept at once. What an item gave it past its levels'
	// (table charbonustp) is no level's: the levels are made up beside it.
	bonus := 0
	if h.store != nil {
		n, err := h.store.BonusTP(record.ServerID)
		if err != nil {
			log.Printf("SelectedChar: '%s' bonus training points: %v", record.CharName, err)
		}
		bonus = n
	}
	if unused, total, give := entity.TopUpTrainingBonus(record.Level, record.UnusedTP, record.TotalTP, bonus); give > 0 || total != record.TotalTP {
		record.UnusedTP, record.TotalTP = unused, total
		if err := h.store.SetTrainingPoints(record.ServerID, unused, total); err != nil {
			log.Printf("SelectedChar: '%s' training points not kept: %v", record.CharName, err)
		} else if give > 0 {
			log.Printf("SelectedChar: '%s' (level %d) given %d training points its level is due (%d unspent, %d in all)",
				record.CharName, record.Level, give, unused, total)
		}
	}

	// Create player entity directly (replaces QueueCommandSync + CmdEnterWorld)
	var player *entity.Player
	if h.gameWorld != nil {
		player = h.gameWorld.CreatePlayer(sess, record)
		h.readPurse(player, record) // purse.go
		// an [OG] character's: the game's own UI, its name drawn with the tag
		// (ogaccount.go), before anything is sent of it
		h.applyOG(sess, player)
		// a Hardcore character's: its tag and its final death (hardcore.go)
		h.applyHardcore(sess, player)
		playTimeEntered(player) // /played's count (playtime.go)
		if player != nil && bonus > 0 {
			h.gameWorld.RestoreBonusTraining(sess, bonus) // a level it leaves tops up beside them
		}
	}

	// The spell effects it logged out with, their time running again
	// (the reference server keeps them over a logout; entity/buffsave.go)
	if player != nil && h.store != nil {
		if rows, err := h.store.LoadBuffs(record.ServerID); err != nil {
			log.Printf("SelectedChar: '%s' kept effects: %v", record.CharName, err)
		} else if n := h.gameWorld.RestoreEffects(sess, rows, time.Now()); n > 0 {
			log.Printf("SelectedChar: '%s' keeps %d spell effects from its last session", record.CharName, n)
		}
		// and its were infection, to its end (wereinfect.go)
		Quests().InfectionLogin(sess, player)
		// and its abilities still locked out, the time it was away counted
		// (entity/lockoutsave.go): a logout made every recast ready until
		// 2026-11-09
		h.restoreLockouts(sess, record)
		// and its safe mode, /testinvis (safemode.go)
		h.restoreSafeMode(sess, record)
		// and its /hide mercs (hidemercs.go)
		h.restoreMercsHidden(sess, record)
		// and its standings with the factions (entity/faction.go)
		if m, err := h.store.LoadFactions(record.ServerID); err != nil {
			log.Printf("SelectedChar: '%s' standings: %v", record.CharName, err)
		} else if n := h.gameWorld.RestoreFactions(sess, m); n > 0 {
			log.Printf("SelectedChar: '%s' keeps its standing with %d factions", record.CharName, n)
		}
		// and its mastery points and their share (entity/mastery.go)
		if m, err := h.store.LoadMastery(record.ServerID); err != nil {
			log.Printf("SelectedChar: '%s' mastery points: %v", record.CharName, err)
		} else {
			h.gameWorld.RestoreMastery(sess, PlayerMastery(m))
		}
		// and what a rez may still give back of its last death's debt, its
		// time running again (entity/resurrect.go)
		if row, err := h.store.LoadRez(record.ServerID); err != nil {
			log.Printf("SelectedChar: '%s' chance of a rez: %v", record.CharName, err)
		} else if h.gameWorld.RestoreRez(sess, row, time.Now()) {
			log.Printf("SelectedChar: '%s' may still be rezzed for a share of %d", record.CharName, row.Debt)
		}
		// and the masteries it bought (entity/cmbuy.go), before its gear,
		// whose RecalcStats counts them
		if owned, err := h.store.LoadOwnedCMs(record.ServerID); err != nil {
			log.Printf("SelectedChar: '%s' masteries: %v", record.CharName, err)
		} else {
			h.gameWorld.RestoreCMs(sess, owned)
		}
		// and a Relive it logged out in, before its gear (relive.go)
		heirloomMarks.Load().restoreRelive(sess, record.ServerID)
		// and where a spiritmaster bound it (spiritmaster.go)
		if b, ok, err := h.store.LoadBind(record.ServerID); err != nil {
			log.Printf("SelectedChar: '%s' bind point: %v", record.CharName, err)
		} else if ok {
			h.gameWorld.SetBind(player.ServerID, bindOfRow(b))
		}
		// and whether it is a vampire, whom the sun burns by day
		// (entity/vampire.go)
		if db := h.store.DB(); db != nil {
			if v, err := db.IsVampire(record.ServerID); err != nil {
				log.Printf("SelectedChar: '%s' vampire: %v", record.CharName, err)
			} else if v {
				h.gameWorld.SetVampire(record.ServerID, true)
				log.Printf("SelectedChar: '%s' is a vampire", record.CharName)
			}
		}
	}

	// Load equipped items from DB and apply visual equipment to player
	if player != nil && h.inventoryStore != nil {
		h.stowOffHandWeapon(player, record.ServerID) // a second weapon its class may not hold (equip.go)
		h.applyEquipmentFromDB(player, record.ServerID, true)
	}
	// and its dyes, drawn by a client of the live game's look (livelook.go)
	h.loadDyes(player, record.ServerID)
	// and its pets' dyes, the Pet Groomers' (petgroomer.go)
	h.loadPetDyes(record.ServerID)
	h.loadPetNames(record.ServerID) // petrename.go: before a keep restart's pet is summoned again
	// and the hit points and power it left the world with, and what its HoT
	// and PoT gave back while it was away, within the maxima its gear gives
	// it now (entity/linkdead.go): until 2026-10-31 every login filled them
	if player != nil && h.store != nil {
		if hp, power, saved, ok, err := h.store.TakeVitals(record.ServerID); err != nil {
			log.Printf("SelectedChar: '%s' hit points kept: %v", record.CharName, err)
		} else if ok {
			// what its HoT and PoT gave back while it was away (it rested);
			// a row that says no time comes back as it was left
			var away time.Duration
			if !saved.IsZero() {
				away = time.Since(saved)
			}
			if got, gotPower, set := h.gameWorld.RestoreVitals(sess, hp, power, away); set {
				log.Printf("SelectedChar: '%s' left with %d HP and %d power %v ago, back with %d and %d",
					record.CharName, hp, power, away.Round(time.Second), got, gotPower)
			}
		}
	}
	// and its items' cooldowns still running (itemeffect.cooldown; a
	// takeover's Player keeps its own)
	if player != nil && h.inventoryStore != nil && h.gameWorld != nil {
		if ready, err := h.inventoryStore.PotionCooldowns(int(record.ServerID), time.Now()); err != nil {
			log.Printf("SelectedChar: '%s' item cooldowns: %v", record.CharName, err)
		} else if len(ready) > 0 {
			h.gameWorld.SetPotionCooldowns(sess, ready)
			log.Printf("SelectedChar: '%s' has %d item cooldowns running", record.CharName, len(ready))
		}
	}
	return player
}

// HandleRandomName handles random name generation requests (opcode 0x12).
func (h *CharacterHandler) HandleRandomName(sess *session.Session, msg *protocol.Message) error {
	log.Printf("RandomName: request from %s", sess.RemoteAddr())

	// Generate random name
	name := h.generateRandomName()

	// Send response with same opcode
	response := protocol.NewMessage(protocol.MessageTypeReliable, protocol.OpcodeRandomName)
	writer := buffer.NewWriter(response.Span())

	// The name page reads it with VIMemStream::ReadString(name, 24): a u32
	// length, then the bytes (decomp viclient.cpp, case 0x0012). The C#
	// reference's 7-bit length made the client read four bytes of length.
	writer.WriteUint16(uint16(protocol.OpcodeRandomName))
	writer.WriteStringUTF8(name)
	response.SetSize(writer.Position())

	sess.Queue().AddWithSequence(response)
	log.Printf("RandomName: sent '%s' to %s", name, sess.RemoteAddr())

	return nil
}

// HandleCharacterInWorld handles the character entering the world (opcode 0x14).
func (h *CharacterHandler) HandleCharacterInWorld(sess *session.Session, msg *protocol.Message) error {
	// Only process fully once - subsequent calls just need ACK
	if sess.CharacterInWorld() {
		// A respawn's MemoryDump is answered with 0x0014 too (respawn.go);
		// when it moved the player to another world, the world is loaded
		// now, so the held state channels go out again in full, as on 0x0049.
		if sess.ConsumeWorldLoadPending() {
			if conn := sess.Connection(); conn != nil {
				log.Printf("CharacterInWorld: world loaded after a respawn, re-arming %d state channels for %s",
					conn.ResendAll(), sess.RemoteAddr())
			}
		}
		// A death laid the figure down, and only a new one stands: the dump
		// this answers has the client back in the world (entity.StandSelf)
		if h.gameWorld != nil && sess.SelfDown() {
			h.gameWorld.StandSelf(sess)
		}
		// The weather's byte again, at once (0x00C7), and its timelines:
		// the MemoryDump this answers reset the client's atmosphere
		if h.gameWorld != nil {
			h.gameWorld.WeatherResend(sess)
		}
		// Client keeps sending this while waiting - just ACK
		sess.Queue().SetBodyFlags(protocol.BodyFlagGuaranteedAck)
		return nil
	}

	log.Printf("CharacterInWorld: first call from %s - entering world", sess.RemoteAddr())

	// Mark session as in-game
	sess.SetSelfDown(false) // a new world, a new figure
	sess.SetCharacterInWorld(true)
	sess.SetInGame(true)
	sess.SetState(session.StateInGame)

	// ACK the message
	sess.Queue().SetBodyFlags(protocol.BodyFlagGuaranteedAck)

	// Send another time sync now that we're in world
	h.SendTime(sess)

	// Send player speed (needed for movement): a speed effect kept over the
	// logout makes it more (the reference server's dump carried the plain speed and its
	// 0x00F8 the buffed one)
	speed := entity.RunSpeed
	if h.gameWorld != nil {
		speed = h.gameWorld.PlayerSpeed(sess, speed)
	}
	h.SendPlayerSpeed(sess, speed)

	// Send server ready signal (the reference server sends this after world entry)
	SendServerReady(sess)

	// Offer more entity slots than CLIENT's 24, and farther (entityslots.go):
	// a PS2 ignores it, a client that keeps more says how many and how far
	SendEntityViewOffer(sess)

	// Offer more answers in an NPC's box than CLIENT's six (dialogroom.go):
	// a PS2 ignores it, a client that shows more says how many
	SendDialogRoomOffer(sess)

	// Offer others' power (powerbars.go): a client that draws power bars
	// asks for it, a PS2 ignores it
	SendPowerBarsOffer(sess)
	// and the weather's timelines (weather.go): a client that draws the
	// server's sandstorms and whiteouts asks, a PS2 ignores it
	if h.gameWorld != nil && h.gameWorld.Weather != nil {
		SendWeatherOffer(sess)
	}
	// and the pet's effects (peteffects.go): a client that draws them under
	// its pet's bar asks for them, a PS2 ignores it
	SendPetEffectsOffer(sess)
	// and the group members' effects (groupeffects.go): a client that draws
	// them beside its group's bars asks for them, a PS2 ignores it
	SendGroupEffectsOffer(sess)
	// and the player's harmful effects on creatures (npcdebuffs.go, petition 2997): a
	// client that draws them under the creatures' plates asks for them, a PS2 ignores it
	SendNPCDebuffsOffer(sess)
	SendNPCOverheadOffer(sess)
	// and the buff window (buffwindow.go, petition 1761): a client that draws its own
	// asks for the set, a PS2 ignores it and keeps channel 0x43's window
	SendBuffWindowOffer(sess)
	// and what made each figure (numbertags.go): a client that colours its
	// numbers by it asks, a PS2 ignores it
	SendNumberTagsOffer(sess)
	// and the spell visuals it plays at once (extrafx.go): a client that plays
	// more than the game's 24 says how many, a PS2 ignores it
	SendSpellFXOffer(sess)
	// and one faction's standing on the HUD (factiontrack.go, petition 3216):
	// a client that draws a tracker names its faction, a PS2 ignores it
	SendFactionTrackOffer(sess)
	// and the characters' surnames (surname.go, Live petition 5648): a client
	// that draws them on its name plates asks, a PS2 ignores it
	SendSurnameOffer(sess)
	// and the NPCs' body tints (npctint.go): a client that draws them asks,
	// a PS2 ignores it
	SendNPCTintsOffer(sess)
	// and the decoration lights (decorlights.go): a client that draws them
	// asks, a PS2 ignores it
	SendDecorLightsOffer(sess)
	// and the New Year's show (newyear.go): a client that draws it asks, a PS2
	// ignores it
	SendPartyOffer(sess)
	SendCrapsOffer(sess)
	// and the pets' dyes (petgroomer.go): a client that draws them asks, a
	// PS2 ignores it
	SendPetDyesOffer(sess)
	// and the dyers' colour picker (dyepicker.go): a client with a picker
	// window answers, a PS2 ignores it and keeps the dyers' palettes
	SendDyePickerOffer(sess)
	// and a damage meter (dpsmeter.go): a client that draws one asks, a PS2
	// ignores it
	SendDPSMeterOffer(sess)
	// and the real offence and defence figures (statfigures.go): a client
	// whose stat window is open asks, a PS2 ignores it
	SendStatFiguresOffer(sess)
	// and a monster's name and level in the details box (mobinfo.go), where
	// world.mob_info is on: a client that shows them there asks, a PS2
	// ignores it and is shown them in a dialogue box
	SendMobInfoOffer(sess)
	// and a creature's details and loot chart (mobdetails.go), where
	// world.mob_details is on: a client that opens them on a right click asks,
	// a PS2 ignores it
	SendMobDetailsOffer(sess)
	// and a target's level in the target box (conlevel.go), where
	// world.con_level is on: a client that draws it shows it, a PS2 ignores
	// it (its players type /con)
	SendConLevelOffer(sess)
	// and links to items in chat lines (itemlinks.go): a client that takes
	// them answers, a PS2 ignores it and is sent the item's name in the line
	SendItemLinksOffer(sess)
	// and a look at others' gear through those links (inspect.go): the same
	// clients, the same rule
	SendInspectOffer(sess)
	// and the profanity filter set from the client's own setting
	// (profanity.go, petition 1490): a PS2 ignores it, its filter on
	SendProfanityChoiceOffer(sess)
	// and the worn looks it hides (hidelook.go): a client that sets them
	// answers, a PS2 ignores it
	h.SendHideLookOffer(sess)

	// Offer quest marks for the map (questmarks.go): a client that draws them
	// asks, a PS2 ignores it
	SendQuestMarkersOffer(sess)
	// and the quest tracker for the HUD (questprogress.go)
	SendQuestProgressOffer(sess)
	// and the marks over quest NPCs' heads (questheadmarks.go, petition
	// 1813): a client that draws them asks, a PS2 ignores it
	SendQuestHeadMarksOffer(sess)
	// SOE's live client's feature word, every feature this server has
	// (0x07F5, livefeatures.go), and the live auction forms' offer: a PS2
	// ignores both
	SendLiveFeatures(sess)
	// Offer the live game's duel messages (duel.go): a client with the live
	// duel window asks for them, a PS2 ignores it and duels by boxes
	SendDuelOffer(sess)

	// Offer the live mail forms (mail.go): a client that sends them says so,
	// a PS2 ignores it
	SendMailOffer(sess)

	// Offer the bug report key and note (bugreport.go): vanilla shows F3 and
	// sends its note with each petition, a PS2 ignores it
	SendBugReportOffer(sess)
	SendRepairAllOffer(sess)
	// and to take its crash reports (crashreport.go): vanilla sends the one it
	// kept of its last crash, a PS2 ignores it
	SendCrashReportOffer(sess)
	// and to say which device it is on, a random id of its own (boxdevices.go):
	// a PS2 ignores it
	SendDeviceOffer(sess)
	// and to keep its settings for the account (accountsettings.go): vanilla
	// saves and loads them from its settings page, a PS2 ignores it
	SendAccountSettingsOffer(sess)

	// Any member invites into its group here (group.go): vanilla drops the
	// leader-only rule, a PS2 ignores the offer
	SendMemberInvitesOffer(sess)
	// and the group search's standing (groupreg.go): a client that shows it
	// asks, a PS2 ignores it
	SendGroupRegOffer(sess)
	// and the mercs' names (mercui.go, world.mercs): a client that tints them
	// and dismisses one from its menu asks, a PS2 ignores it
	SendMercsOffer(sess)
	SendMercWindowOffer(sess) // vanilla's merc windows (mercwin.go)
	// and the whole of a raid group (entity/raidroster.go): a client that shows it
	// asks, a PS2 ignores it
	SendRaidRosterOffer(sess)
	// and the raid's windows (raidcmds.go): the leader's mark and the loot rules' rolls
	// and lists; a PS2 ignores it and is told in chat lines
	SendRaidOffer(sess)
	// and the ready check's window (readycheck.go): a PS2 ignores it and is told in a line
	SendReadyCheckOffer(sess)

	// Offer the race labels (racelabels.go): vanilla shows a race the game does
	// not have by its own words, a PS2 ignores the offer
	SendRaceLabelsOffer(sess)

	// Offer the combat record's window (combatrecord.go): vanilla's Character >
	// Combat Record asks for it, a PS2 ignores the offer
	SendCombatRecordOffer(sess)

	// Negotiate instance introductions after the character is in the world.
	sendCutsceneOffer(h.gameWorld, sess)

	// Offer the bestiary (bestiary.go): vanilla's Character > Bestiary asks for its
	// pages, a PS2 ignores the offer; none where the QoL additions are off for it
	SendBestiaryOffer(sess)

	// Offer the Board of Memories' window (memoryboard.go): a client without one, a PS2
	// among them, ignores it and is asked in the board's boxes
	SendMemoryBoardOffer(sess)

	// Offer the guild list's window (guildfinder.go): a client without one, a PS2
	// among them, ignores it and /guilds lists in chat
	SendGuildFinderOffer(sess)

	// Offer the group finder's window (groupfinder.go): a client without one, a PS2
	// among them, ignores it
	SendGroupFinderOffer(sess)
	SendTutorialOffer(sess) // its own tutorial on: no welcome boxes (tutorial.go)

	// Offer the chess tables' window (chess.go): a client without one, a PS2 among them,
	// ignores it and is told so at a table
	SendChessOffer(sess)

	// Offer the lore books' window (librarian.go): a client without one, a PS2
	// among them, ignores it and reads a book in the librarian's boxes
	SendLoreBooksOffer(sess)

	// The four weapon sets (gearsets.go): SOE's live client reads them, a PS2
	// skips them
	if h.gearSets != nil {
		h.gearSets(sess)
	}

	AutoHDD(h.gameWorld, sess)

	if h.gameWorld != nil {
		h.gameWorld.PlayerEntered(sess)
	}

	return nil
}

// loginSpawnDest is the #tele shortcut every login lands on. Naming the
// shortcut rather than three floats means the NPC row is the single source of
// truth for where players start, the same way it already is for #tele: moving
// Archivist Vaal moves the spawn with him, and `#tele vaal` and logging in
// cannot disagree about where "beside Vaal" is.
const loginSpawnDest = "vaal"

// loginSpawnOffset stands the player a few units off the anchor NPC rather than
// inside him. X and Z only: the ground around Freeport's plaza is flat at
// y=54.1 (Coachman Ronks sits at the same height 112 units away), so moving
// the height is how you get a spawn that falls.
const loginSpawnOffset = 8.0

// loginSpawn decides where a session starts, in place, before the player
// entity is built from the record: where the character logged out when that
// is a place every client can stand, else beside Archivist Vaal.
//
// A saved position resumes when (resumable) it was ever saved (a character
// that never logged out holds the origin), it is in one of the six worlds
// CLIENT's gWorldInfo names on the Frontiers disc (a world a server's S2 or a
// hard disk adds may not be on the next console that logs in, or in a page),
// and ValidateTeleport takes it (above the world floor, inside its world).
// savePlayerPosition already refuses to write a fall or a world that does not
// contain the position, and does not write a death's place (the respawn would
// have moved the player to Vaal).
//
// Until 2026-10-20 every login started at Vaal: a saved position could strand
// a session under terrain, in a world whose ESF was not on that console's disk,
// or at coordinates a PNACH wrote (claude-notes/position-spoofing-fix.md).
// The world rule and the save-side guards answer the first two; the third
// was never the login's to stop (a client that writes its position writes it
// all session long); and `#tele vaal` is the way back from anything else.
// Testers asked to come back where they left (F3 20261020-195202).
//
// When the spawn is Vaal's the record is NOT saved back: this changes where a
// session starts, not what the database holds.
//
// A server's own world (serverworlds.go: a homeland) resumes too, for a
// client that holds it (held); for one that does not (a PS2, a page), a
// character there starts on its race's spot on the disc's worlds (mainland:
// its wire race's city, as before the homelands), else beside Vaal.
func loginSpawn(gw *entity.World, record *database.CharacterRecord, held func(world uint8) bool, mainland func(*database.CharacterRecord) bool) {
	if record == nil {
		return
	}
	// the arena (entity/ctf.go): no match is kept over a logout, so a character saved there starts beside
	// the herald, as its match's end would have sent it
	if gw != nil && arenaLogin(gw, record) {
		return
	}
	// a home (homes.go): back in the home it stood in while it may stand there, else where it came from
	if homeLogin(gw, record, held) {
		return
	}
	// a dungeon (dungeons.go): back in its party's instance while one is open, else where it came from
	if dungeonLogin(gw, record, held) {
		return
	}
	why, resume := resumable(record, held)
	if resume {
		log.Printf("loginSpawn: '%s' resumes where it logged out (%.1f, %.1f, %.1f) world=%d",
			record.CharName, record.X, record.Y, record.Z, record.World)
		return
	}
	log.Printf("loginSpawn: '%s' does not resume at (%.1f, %.1f, %.1f) world=%d: %s",
		record.CharName, record.X, record.Y, record.Z, record.World, why)
	if _, server := ServerWorld(uint8(record.World)); server && record.World >= discWorlds && record.World < WorldCount && mainland != nil {
		at := *record
		if mainland(&at) {
			if w, err := ValidateTeleport(at.X, at.Y, at.Z, byte(at.World)); err == nil && DiscWorld(w) {
				log.Printf("loginSpawn: '%s' starts on its race's spot (%.1f, %.1f, %.1f) world=%d: its game does not hold %s",
					record.CharName, at.X, at.Y, at.Z, at.World, serverWorldLabel(uint8(record.World)))
				record.X, record.Y, record.Z, record.Facing, record.World = at.X, at.Y, at.Z, at.Facing, at.World
				return
			}
		}
	}
	x, y, z, world, via, ok := ResolveTeleDest(gw, loginSpawnDest)
	if !ok {
		// Only reachable if the shortcut is renamed out from under this, which
		// would otherwise spawn everyone at the origin — 25,000 units from
		// Freeport, under no terrain at all. Leave the saved position alone.
		log.Printf("loginSpawn: no %q destination; '%s' keeps its saved position "+
			"(%.1f, %.1f, %.1f) world=%d", loginSpawnDest, record.CharName,
			record.X, record.Y, record.Z, record.World)
		return
	}
	x += loginSpawnOffset
	z += loginSpawnOffset

	w, err := ValidateTeleport(x, y, z, world)
	if err != nil {
		log.Printf("loginSpawn: %s is not a placeable spawn (%v); '%s' keeps its "+
			"saved position", via, err, record.CharName)
		return
	}
	world = w

	log.Printf("loginSpawn: '%s' starts at %s (%.1f, %.1f, %.1f) world=%d "+
		"(saved was %.1f, %.1f, %.1f world=%d)", record.CharName, via,
		x, y, z, world, record.X, record.Y, record.Z, record.World)

	record.X, record.Y, record.Z = x, y, z
	record.World = int(world)
}

// arenaLogin starts a character saved in the arena's world beside the herald (entity/ctf.go: no match is kept
// over a logout), and reports whether it did.
func arenaLogin(gw *entity.World, record *database.CharacterRecord) bool {
	at, w, ok := arenaStart(gw, record)
	if !ok {
		return false
	}
	log.Printf("loginSpawn: '%s' was saved in the arena (world %d): starts %s (%.1f, %.1f, %.1f) world=%d",
		record.CharName, record.World, at.Place, at.X, at.Y, at.Z, w)
	record.X, record.Y, record.Z, record.World = at.X, at.Y, at.Z, int(w)
	return true
}

// arenaStart is where a login of a character saved in the arena's world starts, beside the herald, and in which
// world; false for a character saved anywhere else, and while there is no arena or no such spot. arenaLogin's
// rule, changing nothing: loginServerWorld asks it too, since such a login is placed the same whatever the
// client holds.
func arenaStart(gw *entity.World, record *database.CharacterRecord) (entity.GateSpot, uint8, bool) {
	if record.World < 0 || record.World > 255 {
		return entity.GateSpot{}, 0, false
	}
	at, ok := gw.ArenaReturnSpot(uint8(record.World)) // capture the flag's arena, or the siege's (entity/ctfgames.go)
	if !ok {
		return entity.GateSpot{}, 0, false
	}
	w, err := ValidateTeleport(at.X, at.Y, at.Z, at.World)
	if err != nil {
		return entity.GateSpot{}, 0, false
	}
	return at, w, true
}

// saveTakenOver writes the row of a character just taken over from the live
// player (its place, level and experience, training points, effects,
// standings, mastery points, chance of a rez), as the old session's end will
// not (its player is this session's now) and this session may never reach
// the world to save it at its own end: the row is right whatever becomes of
// the new client. Nothing is read back; the player plays on as it stands.
func (h *CharacterHandler) saveTakenOver(p *entity.Player, record *database.CharacterRecord) {
	gw, id := h.gameWorld, p.ServerID
	if h.store == nil {
		return
	}
	// its level and experience, dead or alive (savePlayerPosition)
	level, xp, debt, live := gw.LiveProgress(id)
	if live {
		record.Level, record.TotalXP, record.Debt = level, xp, debt
	}
	// and its training points (entity/training.go)
	if unused, total, ok := gw.LiveTrainingPoints(id); ok {
		record.UnusedTP, record.TotalTP = unused, total
		if err := h.store.SetTrainingPoints(record.ServerID, unused, total); err != nil {
			log.Printf("SelectedChar: could not save '%s' taken over's training points: %v", record.CharName, err)
		}
	}
	// its place, alive (a death's is not where a login starts)
	if x, y, z, facing, world, ok := gw.LivePosition(id, record.Y); ok {
		record.X, record.Y, record.Z, record.Facing, record.World = x, y, z, facing, int(world)
		if err := h.store.Update(record); err != nil {
			log.Printf("SelectedChar: could not save '%s' taken over's place: %v", record.CharName, err)
		}
	} else if live {
		if err := h.store.SetProgress(record.ServerID, record.Level, record.TotalXP); err != nil {
			log.Printf("SelectedChar: could not save '%s' taken over's level: %v", record.CharName, err)
		}
	}
	// its spell effects, lockouts, standings, mastery points and chance of a
	// rez (entity/buffsave.go, lockoutsave.go, faction.go, mastery.go,
	// resurrect.go)
	now := time.Now()
	if rows, ok := gw.SavedEffects(id, now); ok {
		if err := h.store.SaveBuffs(record.ServerID, rows); err != nil {
			log.Printf("SelectedChar: could not keep '%s' taken over's %d effects: %v", record.CharName, len(rows), err)
		}
	}
	if rows, ok := gw.SavedLockouts(id, now); ok {
		if err := h.store.SaveLockouts(record.ServerID, rows); err != nil {
			log.Printf("SelectedChar: could not keep '%s' taken over's %d lockouts: %v", record.CharName, len(rows), err)
		}
	}
	if m, ok := gw.SavedFactions(id); ok {
		if err := h.store.SaveFactions(record.ServerID, m); err != nil {
			log.Printf("SelectedChar: could not keep '%s' taken over's standings: %v", record.CharName, err)
		}
	}
	if m, ok := gw.MasteryOf(id); ok {
		if err := h.store.SaveMastery(record.ServerID, MasteryRow(m)); err != nil {
			log.Printf("SelectedChar: could not keep '%s' taken over's mastery points: %v", record.CharName, err)
		}
	}
	if row, ok := gw.SavedRez(id, now); ok {
		if err := h.store.SaveRez(record.ServerID, row); err != nil {
			log.Printf("SelectedChar: could not keep '%s' taken over's chance of a rez: %v", record.CharName, err)
		}
	}
}

// placeTakenOver keeps a character taken over where it stands when a login
// could start there (resumable: a world on every disc, above the floor,
// inside its world), else moves it where a login would start (loginSpawn):
// the window taking it over may lack the world the old one was in (a PS2's
// S2 or hard-disk world, a page), and a client told to load a world it does
// not have stays where it was.
func (h *CharacterHandler) placeTakenOver(sess *session.Session, p *entity.Player, record *database.CharacterRecord) {
	gw := h.gameWorld
	snap, ok := gw.PlayerSnapshot(p.ServerID)
	if !ok {
		return
	}
	at := *record
	at.X, at.Y, at.Z, at.Facing, at.World = snap.X, snap.Y, snap.Z, snap.Facing, int(snap.World)
	why, resume := resumable(&at, sess.HoldsServerWorld)
	if resume {
		return
	}
	h.loginPlace(sess, &at)
	if at.X == snap.X && at.Y == snap.Y && at.Z == snap.Z && at.World == int(snap.World) {
		return
	}
	log.Printf("placeTakenOver: '%s' cannot stay at (%.1f, %.1f, %.1f) world=%d (%s): moved to (%.1f, %.1f, %.1f) world=%d",
		snap.Name, snap.X, snap.Y, snap.Z, snap.World, why, at.X, at.Y, at.Z, at.World)
	gw.UpdatePosition(p.ServerID, at.X, at.Y, at.Z, at.Facing)
	gw.BeginWarp(p.ServerID, byte(at.World))
}

// mainland puts a character on its race's spot on the disc's worlds, as a new
// one stood before the homelands (database.MainlandPlace); false with no store
// or no spot.
func (h *CharacterHandler) mainland(c *database.CharacterRecord) bool {
	if h.store == nil {
		return false
	}
	return h.store.MainlandPlace(c)
}

// discWorlds is how many worlds CLIENT's gWorldInfo names on the Frontiers
// disc (TUNARIA, RATHE, ODUS, LAVASTM, PLANESKY, SECRETS): the worlds every
// client has, a retail PS2 and a page reading the player's own disc alike.
const discWorlds = entity.DiscWorlds

// resumable reports whether a login may start at the record's saved
// position, and if not, why. A world past the disc's resumes when it is a
// server's own the session's client holds (held; nil: none).
func resumable(record *database.CharacterRecord, held func(world uint8) bool) (string, bool) {
	if record.X == 0 && record.Y == 0 && record.Z == 0 {
		return "never saved", false
	}
	if record.World < 0 || record.World >= WorldCount {
		return fmt.Sprintf("world %d is not on every disc", record.World), false
	}
	if recordWorldLocked(record) { // contentlock.go
		return fmt.Sprintf("world %d is locked", record.World), false
	}
	if record.World >= discWorlds {
		if _, server := ServerWorld(uint8(record.World)); !server || held == nil || !held(uint8(record.World)) {
			return fmt.Sprintf("world %d is not on every disc", record.World), false
		}
	}
	if _, err := ValidateTeleport(record.X, record.Y, record.Z, byte(record.World)); err != nil {
		return err.Error(), false
	}
	return "", true
}

// HandleServerSelection handles server selection (opcode 0x2D).
func (h *CharacterHandler) HandleServerSelection(sess *session.Session, msg *protocol.Message) error {
	data := msg.Data()
	log.Printf("ServerSelection: received %d bytes from %s", len(data), sess.RemoteAddr())
	if len(data) > 0 {
		log.Printf("ServerSelection: data hex: %x", data)
	}

	// Set ack flags
	sess.Queue().SetBodyFlags(protocol.BodyFlagGuaranteedAck)

	// Only send character list if we haven't already
	if sess.State() >= session.StateCharacterSelect {
		log.Printf("ServerSelection: already in StateCharacterSelect or later, skipping character list resend")
		return nil
	}

	// Update session state
	sess.SetState(session.StateCharacterSelect)

	// Send character list
	h.SendCharacterSelectEQOA(sess)

	return nil
}

// applyEquipmentFromDB loads the character's equipped items and sets visual
// equipment bytes on the Player struct so the state channel reflects them.
func (h *CharacterHandler) applyEquipmentFromDB(player *entity.Player, serverID uint32, fill bool) {
	// the heirlooms' figures are the character's level's (heirloom.go)
	h.heirlooms.Note(serverID, int(player.Class), int(player.Race), player.Level)
	if h.gameWorld != nil {
		h.gameWorld.FlushWear(player.ServerID) // its items' wear not yet written, before the rows (entity/durability.go)
	}
	items, err := h.inventoryStore.GetPackItems(serverID) // nothing in a bank is worn
	if err != nil {
		log.Printf("applyEquipment: failed to load items for serverID=%d: %v", serverID, err)
		return
	}

	// What the worn items add to the stats (entity/gear.go), the primary
	// weapon's (or the two-hander's) damage with it; fill at a login.
	if h.gameWorld != nil {
		h.gameWorld.SetGear(player.ServerID, wornGear(items), fill)
	}

	// the looks it hides (hidelook.go), read before the look is made
	player.HiddenLocs = h.hiddenLooks(serverID)
	wornLook(player, items)

	robe := -1
	if player.RobeWorn {
		robe = int(player.Robe)
	}
	log.Printf("applyEquipment: serverID=%d chest=%d bracer=%d gloves=%d legs=%d boots=%d helm=%d robe=%d primary=0x%08X (type %d) secondary=0x%08X (type %d) shield=0x%08X",
		serverID, player.Chest, player.Bracer, player.Gloves, player.Legs, player.Boots, player.Helm,
		robe, player.Primary, player.PrimaryType, player.Secondary, player.SecondaryType, player.Shield)
}

// wornLook sets the player's look on the state channel from the items worn.
// It starts from nothing, so an item taken off leaves the character: these
// fields are set nowhere else, and an unequipped weapon or armour piece kept
// showing in every client until the next login.
//
// The hands go by the equip slot an item is worn in, as the reference server's channel
// and character list carry them (every player in the PS2 captures): item 0
// is the main hand, a weapon (14), a two-hander (16) or an item held in it
// (19); item 1 the off hand, a second weapon (15) or an item held in it
// (20), else the ranged weapon (18), since CLIENT's ApplyItems gives item 1
// alone a projectile (an arrow for type 7, a bolt for 9, the weapon itself
// for 10) and VISpellEventDriver shoots item 1's; item 2 the shield (17).
// Each hand's attack type goes with it, which the PS2 attaches the item
// with and picks the swing by (a two-hander's 2, 4 or 6 off item 0). Until
// 2026-10-22 only wear slots 14 and 13 were read, so a two-hander, a
// primary-only weapon, a held item and a bow never showed, and every type
// was 0, which has no attack animation.
func wornLook(player *entity.Player, items []database.CharInventoryEntry) {
	player.Helm, player.Chest, player.Bracer, player.Legs, player.Boots, player.Gloves = 0, 0, 0, 0, 0, 0
	player.Robe, player.RobeWorn, player.Primary, player.Secondary, player.Shield = 0, false, 0, 0, 0
	player.RobeTint, player.RobeColor = 0, 0
	player.ArmorColors = [len(player.ArmorColors)]uint32{}
	player.HeldColors = [len(player.HeldColors)]uint32{}
	player.WornPieces, player.WornMask = [entity.AuraSlots]int{}, 0
	player.WornItems = [entity.AuraSlots]int{}
	player.PrimaryType, player.SecondaryType = 0, 0
	player.CapeStyle, player.CapeColor = 0, 0
	// the worn looks the character hides (entity/hidelook.go): a part is
	// hidden when the item that shows it is worn in a hidden slot
	player.HiddenParts = 0
	hide := func(part uint16, item *database.CharInventoryEntry) {
		if item.EquipLoc >= 0 && item.EquipLoc < 32 && player.HiddenLocs&(1<<uint(item.EquipLoc)) != 0 {
			player.HiddenParts |= part
		} else {
			player.HiddenParts &^= part
		}
	}
	worn := map[int]*database.CharInventoryEntry{}
	for i := range items {
		item := &items[i]
		if item.EquipLoc < 0 {
			continue // not equipped
		}
		if _, ok := worn[item.EquipLoc]; !ok {
			worn[item.EquipLoc] = item
		}
		model := item.Pattern.Model
		color := entity.ArmorColor(item.Pattern.Color)
		switch item.Pattern.EquipSlot {
		case 1: // Head
			player.Helm, player.ArmorColors[database.DyeHelm] = byte(model), color
			hide(entity.HideHelm, item)
			player.SetWornPiece(entity.AuraHelm, item.Pattern.PatternID) // its aura's (entity/pieceaura.go)
		case 5: // Chest
			player.Chest, player.ArmorColors[database.DyeChest] = byte(model), color
			hide(entity.HideChest, item)
			player.SetWornPiece(entity.AuraChest, item.Pattern.PatternID) // its aura's (entity/pieceaura.go)
		case 7: // Bracers
			player.Bracer, player.ArmorColors[database.DyeBracer] = byte(model), color
			hide(entity.HideBracer, item)
			player.SetWornPiece(entity.AuraBracer, item.Pattern.PatternID) // its aura's (entity/pieceaura.go)
		case 10: // Legs
			player.Legs, player.ArmorColors[database.DyeLegs] = byte(model), color
			hide(entity.HideLegs, item)
			player.SetWornPiece(entity.AuraLegs, item.Pattern.PatternID) // its aura's (entity/pieceaura.go)
		case 11: // Feet
			player.Boots, player.ArmorColors[database.DyeBoots] = byte(model), color
			hide(entity.HideBoots, item)
			player.SetWornPiece(entity.AuraBoots, item.Pattern.PatternID) // its aura's (entity/pieceaura.go)
		case 19: // Hands/Gloves
			player.Gloves, player.ArmorColors[database.DyeGloves] = byte(model), color
			hide(entity.HideGloves, item)
			player.SetWornPiece(entity.AuraGloves, item.Pattern.PatternID) // its aura's (entity/pieceaura.go)
		case 2: // Robe: style 0 is a robe too; its tint and colour its record's
			player.Robe, player.RobeWorn = uint32(model), true
			player.RobeTint, player.RobeColor = entity.RobeLook(item.Pattern.Color)
			hide(entity.HideRobe, item)
			player.SetWornPiece(entity.AuraRobe, item.Pattern.PatternID) // its aura's (entity/pieceaura.go)
		case wearCape: // the cape slot (capes.go): drawn only by a client that draws capes
			if item.EquipLoc == equipCape {
				player.CapeStyle, player.CapeColor = capeLook(&item.Pattern)
				// a hidden cape is told to no client: it is only a look
				hide(entity.HideCape, item)
				if player.HiddenParts&entity.HideCape != 0 {
					player.CapeStyle, player.CapeColor = 0, 0
				}
				player.SetWornPiece(entity.AuraCape, item.Pattern.PatternID) // its aura's (entity/pieceaura.go)
			}
		}
	}
	first := func(slots ...int) *database.CharInventoryEntry {
		for _, e := range slots {
			if item := worn[e]; item != nil {
				return item
			}
		}
		return nil
	}
	if item := first(16, 14, 19); item != nil {
		player.SetWornPiece(entity.AuraMainHand, item.Pattern.PatternID) // its own aura's (entity/pieceaura.go)
		player.WornItems[entity.AuraMainHand] = item.ItemID              // and the copy's (instanceaura)
		player.Primary, player.PrimaryType = uint32(item.Pattern.Model), byte(item.Pattern.AttackType)
		player.HeldColors[0] = entity.ArmorColor(item.Pattern.Color)
		hide(entity.HidePrimary, item)
	}
	if item := first(15, 20, 18); item != nil {
		player.SetWornPiece(entity.AuraOffHand, item.Pattern.PatternID)
		player.WornItems[entity.AuraOffHand] = item.ItemID
		player.Secondary, player.SecondaryType = uint32(item.Pattern.Model), byte(item.Pattern.AttackType)
		player.HeldColors[1] = entity.ArmorColor(item.Pattern.Color)
		hide(entity.HideSecondary, item)
	}
	if item := first(17); item != nil {
		if player.WornMask&(1<<entity.AuraOffHand) == 0 {
			player.SetWornPiece(entity.AuraOffHand, item.Pattern.PatternID) // the off hand's: a shield there
			player.WornItems[entity.AuraOffHand] = item.ItemID
		}
		player.Shield = uint32(item.Pattern.Model)
		player.HeldColors[2] = entity.ArmorColor(item.Pattern.Color)
		hide(entity.HideShield, item)
	}
}

// characterGear is a character list entry's 32 bytes of gear (CLIENT's
// func_00BD2E80 reads them, and character select dresses its figure with
// them): the robe, its tint, the three items and their attack types, the six
// armour sets and their tints, from the same worn items as the channel's
// look. Nothing worn is a robe of -1 and armour 0xFF, as the reference server's lists
// have it; the robe's tint is its record's (entity.RobeLook), an armour
// slot's the tint nearest the worn piece's own colour, else 0 (entity.ArmorTint).
// Until 2026-10-22 every entry was blank, so character select showed every
// character bare and empty-handed.
func characterGear(items []database.CharInventoryEntry) []byte {
	return characterGearHiding(items, 0)
}

// characterGearHiding is characterGear of a character that hides the looks of
// the equip slots hidden (entity/hidelook.go): those parts bare.
func characterGearHiding(items []database.CharInventoryEntry, hidden uint32) []byte {
	p := entity.Player{HiddenLocs: hidden}
	wornLook(&p, items)
	g := make([]byte, 32)
	robe := uint32(0xFFFFFFFF)
	if p.RobeWorn {
		robe = p.Robe
	}
	binary.LittleEndian.PutUint32(g[0:4], robe)
	g[4] = p.RobeTint
	binary.LittleEndian.PutUint32(g[5:9], p.Primary)
	binary.LittleEndian.PutUint32(g[9:13], p.Secondary)
	binary.LittleEndian.PutUint32(g[13:17], p.Shield)
	g[17], g[18] = p.PrimaryType, p.SecondaryType
	for i, set := range []byte{p.Chest, p.Bracer, p.Gloves, p.Legs, p.Boots, p.Helm} {
		g[20+i] = 0xFF
		if set != 0 {
			g[20+i] = set
		}
		g[26+i] = entity.ArmorTint(p.ArmorColors[i])
	}
	entity.HideCharacterParts(g, p.HiddenParts)
	return g
}

// characterGearOn is characterGearHiding of a character shown in body model:
// a body with a helm of its own (the fire giant reaver's) shows no worn helm
// (entity/ownhelm.go).
func characterGearOn(model uint32, items []database.CharInventoryEntry, hidden uint32) []byte {
	g := characterGearHiding(items, hidden)
	if entity.BodyWearsHelm(model) {
		entity.HideCharacterParts(g, entity.HideHelm)
	}
	return g
}

// wornGear sums the stats of the items worn (an equip slot, not the bank),
// by the stat ids the dump gives them (itemPatternStats), and takes the
// swinging weapon's damage, its condition (hit points over their most; an
// item that holds none, as the default inventory's, whole) and whether it
// takes both hands (wear slot 15): the primary weapon's or the two-hander's,
// else the ranged weapon's (equip slot 18), which CLIENT's GetSwing swings
// only with no weapon in hand (until 2026-11-01 slot 18 was never read, and a
// bow's or a thrown weapon's every swing rolled DMG 0; a potion worn as the
// thrown weapon has DMG 0 and is thrown, not rolled: entity/potion.go). The
// hands are bare with no weapon in 14, 15 or 16 (a shield, an item held,
// bait and a fishing pole are none) and nothing in 18, where a monk's melee
// rolls on its hand to hand (entity/offence.go).
// The equip slots of a robe and of a chest piece (itempattern.equipslot), for the armour on the
// chest (wornGear).
const (
	wearRobe  = 2
	wearChest = 5
)

func wornGear(items []database.CharInventoryEntry) entity.Gear {
	g := entity.Gear{WeaponCond: 1}
	var main, off, ranged *database.CharInventoryEntry
	armed, robe := false, false
	for i := range items {
		it := &items[i]
		if it.EquipLoc < 0 || it.Location != 0 {
			continue
		}
		// what it lists, summed below at its condition's worth (entity/durability.go)
		g.Pieces = append(g.Pieces, entity.NewWornPiece(it.ItemID, it.EquipLoc, it.RemainHP, it.Pattern.MaxHP,
			it.Pattern.Duration, itemPatternStats(&it.Pattern)))
		g.SpeedPct += entity.ItemSpeedPct(it.Pattern.PatternID) // its own run speed (entity/itemspeed.go)
		// what it does when its wearer is hit (entity/wornshield.go)
		if s, ok := entity.WornShieldOf(it.Pattern.PatternID, it.Pattern.ItemName); ok {
			g.Shields = append(g.Shields, s)
		}
		// the armour on the chest, for a race shown in another body by it (entity/armorbody.go):
		// the chest piece's material, a robe over it cloth
		switch it.Pattern.EquipSlot {
		case wearRobe:
			robe = true
		case wearChest:
			g.Armor = entity.ArmorKindOf(it.Pattern.Model)
		}
		switch it.EquipLoc {
		case 14, 16:
			main = it
			armed = armed || handWeapon(&it.Pattern)
		case 15:
			armed = armed || handWeapon(&it.Pattern)
			if handWeapon(&it.Pattern) {
				off = it
			}
		case equipRanged:
			ranged = it
			armed = true
		}
	}
	w := main
	if w == nil || !handWeapon(&w.Pattern) && ranged != nil {
		w = ranged
	}
	if w != nil {
		g.WeaponDamage, g.WeaponSlot, g.WeaponType = w.Pattern.WeaponDamage, w.EquipLoc, w.Pattern.AttackType
		g.WeaponItem = w.ItemID // its condition is its piece's (SumPieces)
		g.WeaponTwoHanded = w.EquipLoc == 16 || w.Pattern.EquipSlot == wearTwoHand
		// its proc, and the off hand's (entity/weaponproc.go)
		procName, procDesc := w.Pattern.ProcSource() // an heirloom's is its epic's from that level
		if wp, ok := entity.WeaponProcOf(w.Pattern.PatternID, procName, procDesc); ok {
			g.MainProc = &wp
		}
	}
	if ranged != nil {
		g.RangedDamage, g.RangedType = ranged.Pattern.WeaponDamage, ranged.Pattern.AttackType
	}
	if off != nil {
		g.OffArmed, g.OffType, g.OffItem = true, off.Pattern.AttackType, off.ItemID
		g.OffDamage = off.Pattern.WeaponDamage
		procName, procDesc := off.Pattern.ProcSource()
		if wp, ok := entity.WeaponProcOf(off.Pattern.PatternID, procName, procDesc); ok {
			g.OffProc = &wp
		}
	}
	g.BareHands = !armed
	if robe {
		g.Armor = entity.ArmorCloth
	}
	g.SumPieces()
	return g
}

// handWeapon is whether an item worn in a weapon's hand (equip slots 14, 15
// and 16) is a weapon: anything there but a fishing pole or bait.
func handWeapon(p *database.ItemPatternRecord) bool {
	return p.EquipSlot != wearFishingPole && p.EquipSlot != wearBait
}

// generateRandomName generates a random character name.
func (h *CharacterHandler) generateRandomName() string {
	prefix := namePrefixes[rand.Intn(len(namePrefixes))]
	suffix := nameSuffixes[rand.Intn(len(nameSuffixes))]
	return prefix + suffix
}

// CharNameMin and CharNameMax are a character's name's length, in letters:
// 15 at most (the owner, 2026-11-25; 12 before, CLIENT's own name box). Every
// name buffer CLIENT has holds 23 (the channel's name at 116 is 24 bytes with
// its NUL), so a PS2 shows 15; it only types 12 (VIWndCharCreateName::Activate,
// SetMaxLength(13) counting the NUL) and 4 at least (its Validate).
const (
	CharNameMin = 3
	CharNameMax = 15
)

// isValidName checks if a name is valid.
func (h *CharacterHandler) isValidName(name string) bool {
	// Check length
	if len(name) < CharNameMin || len(name) > CharNameMax {
		return false
	}

	// Check for valid characters (letters only)
	for _, c := range name {
		if !((c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z')) {
			return false
		}
	}

	// A name carrying a word of the High profanity filter or worse
	// (profanity_names.go)
	if refusedName(name) {
		return false
	}

	// Check for reserved names
	reserved := []string{"admin", "gm", "moderator", "server", "system"}
	nameLower := strings.ToLower(name)
	for _, r := range reserved {
		if nameLower == r {
			return false
		}
	}

	return true
}

// HandleDelCharacter handles character deletion requests (opcode 0x2D).
// The client sends the character's ServerID as a zigzag varint.
// On success we send back a fresh 0x2C character list (same as the reference server).
func (h *CharacterHandler) HandleDelCharacter(sess *session.Session, msg *protocol.Message) error {
	if sess.AccountID() == 0 {
		SendDisconnect(sess, protocol.OpcodeBadLoginPassword)
		return nil
	}
	reader := buffer.NewReader(msg.Data())
	serverIDRaw, err := reader.Read7BitEncodedInt64()
	if err != nil {
		log.Printf("DelCharacter: failed to read serverID from %s: %v", sess.RemoteAddr(), err)
		return nil
	}
	serverID := uint32(serverIDRaw)

	log.Printf("DelCharacter: request to delete serverID=%d from %s", serverID, sess.RemoteAddr())

	// Only allow deleting characters belonging to this account.
	record, err := h.store.GetByServerID(serverID)
	if err != nil || record == nil {
		log.Printf("DelCharacter: serverID=%d not found", serverID)
		h.SendCharacterSelectEQOA(sess)
		return nil
	}
	if record.AccountID != int(sess.AccountID()) {
		log.Printf("DelCharacter: serverID=%d belongs to account %d, not %d — rejected",
			serverID, record.AccountID, sess.AccountID())
		h.SendCharacterSelectEQOA(sess)
		return nil
	}
	// Never one still in the world (CharacterInWorld): told as select tells a
	// character in use elsewhere (word 676), the list sent again with it in.
	if CharacterInWorld(h.gameWorld, h.sessionManager, serverID, sess) {
		log.Printf("DelCharacter: REFUSED '%s' (serverID=%d) from %s: still in the world; told so (0x%04X)",
			record.CharName, serverID, sess.RemoteAddr(), uint16(protocol.OpcodeCharSelectAreaUnavailable))
		SendCharSelectNotice(sess, protocol.OpcodeCharSelectAreaUnavailable)
		h.SendCharacterSelectEQOA(sess)
		return nil
	}

	looked := h.store.DB() != nil && h.store.DB().HasCharLook(serverID)
	if err := h.store.Delete(serverID); err != nil {
		log.Printf("DelCharacter: failed to delete serverID=%d: %v", serverID, err)
	} else {
		log.Printf("DelCharacter: deleted serverID=%d ('%s')", serverID, record.CharName)
		if h.gameWorld != nil {
			h.gameWorld.ForgetGuildMember(serverID)
		}
	}

	h.SendCharacterSelectEQOA(sess)
	if looked { // its look leaves the clients' lists (raceoptions.go)
		h.gameWorld.RefreshRaceLooks(h.store.DB())
	}
	return nil
}

// CharacterInWorld reports whether a character (its serverid) is still in the
// game: a live session other than except plays it (another window), or its
// Player is still in the world (a client that dropped, a Quit in a fight:
// entity/linkdead.go). Such a character is never deleted (the user,
// 2026-11-08: "add the delete guard for characters in another window"):
// Nuclear (399) was deleted that morning from a second window while the
// first played it, its saves then wrote rows for a character that was gone,
// and a keep restart could not put its session back.
func CharacterInWorld(gw *entity.World, sm *session.Manager, serverID uint32, except *session.Session) bool {
	if sm != nil && sm.LiveHolder(serverID, except) != nil {
		return true
	}
	return gw != nil && gw.HasCharacter(serverID)
}

// SendNameTaken sends a name taken response (opcode 0x2F).
func (h *CharacterHandler) SendNameTaken(sess *session.Session) {
	h.sendCreateRefusal(sess, protocol.OpcodeNameTaken)
}

// sendCreateRefusal answers a 0x002B the client must drop: the select page
// shows a word for each (decomp viclient.cpp) -- 0x002F 829 "Failed: name
// already taken", 0x0065 828 "Failed: invalid name", 0x002E 269 "Character
// create failed" -- and removes the entry CreateCharacter added, its select
// screen up and answering (ShowText). No list follows: CharacterList resets
// creation's form (VIWndCharCreateBlank::Reset), and with one a taken name cost
// the race, class, stats and look already chosen. Without one the pages are as
// they were left when the player opens them again, as CLIENT means them to be.
func (h *CharacterHandler) sendCreateRefusal(sess *session.Session, op protocol.GameOpcode) {
	msg := protocol.NewMessage(protocol.MessageTypeReliable, op)
	writer := buffer.NewWriter(msg.Span())
	writer.WriteUint16(uint16(op)) // Opcode in data
	msg.SetSize(writer.Position())
	sess.Queue().AddWithSequence(msg)
	log.Printf("Sent %s to %s", op, sess.RemoteAddr())
}

// lookInRange is what the client's pages can make of a look (decomp
// viwndcharcreatemisc.cpp, viwndcharcustfrontiers.cpp): face, hair style and
// length 0-3, hair colour 0-7.
func lookInRange(face, hairStyle, hairLength, hairColor int64) bool {
	in := func(v, hi int64) bool { return v >= 0 && v <= hi }
	return in(face, 3) && in(hairStyle, 3) && in(hairLength, 3) && in(hairColor, 7)
}

// checkNewChar bounds a creation form to what the client's pages can produce
// (decomp viwndcharcreate*.cpp): race 0-9 and the froglok's 10, class 0-14,
// sex 0-1, face, hair style and length 0-3, hair colour 0-7, city 0-2, and
// the stats as points spent over the race's and class's bonuses, none below
// zero and 20 in all; a race of racedefs only where creation takes it
// (entity.CheckCreation: world.open_races, its classes unless world.all_classes).
// "" means acceptable.
func checkNewChar(race, class, sex, hairColor, hairLength, hairStyle, face, city int64, stats []int32) string {
	in := func(v, lo, hi int64) bool { return v >= lo && v <= hi }
	switch {
	case !in(race, 0, entity.LastCustomRace):
		return fmt.Sprintf("race %d", race)
	case !in(class, 0, entity.LastCustomClass): // past 14 only a class of classdefs (CheckCreation)
		return fmt.Sprintf("class %d", class)
	case !in(sex, 0, 1):
		return fmt.Sprintf("sex %d", sex)
	case !lookInRange(face, hairStyle, hairLength, hairColor):
		return fmt.Sprintf("look face %d hair %d/%d/%d", face, hairStyle, hairLength, hairColor)
	case !in(city, 0, 2):
		return fmt.Sprintf("city %d", city)
	}
	if why := entity.CheckCreation(int(race), int(class), int(city)); why != "" {
		return why
	}
	total := int32(0)
	for _, v := range stats {
		if v < 0 || v > 20 {
			return fmt.Sprintf("stat points %v", stats)
		}
		total += v
	}
	if total > 20 {
		return fmt.Sprintf("stat points %v sum to %d", stats, total)
	}
	return ""
}

// listRecordMost is the most bytes a 0x002C record takes: a name's u32 and 24
// bytes at most, nine zigzags of at most 10 bytes, the live look's 71 bytes of
// gear (entity.LiveGearSize), with room to spare.
const listRecordMost = 256

// SendCharacterSelectEQOA sends the character list (opcode 0x2C).
func (h *CharacterHandler) SendCharacterSelectEQOA(sess *session.Session) {
	msg := protocol.NewMessage(protocol.MessageTypeReliable, protocol.OpcodeCharacterSelect)
	// a buffer of its own: a message's (protocol.DefaultMessageSize, 1,300
	// bytes) holds 13 of the live look's records, and a list of more
	// (world.max_characters, charslots.go) was cut there; the queue splits
	// a longer message into segments (session/queue.go)
	listBuf := make([]byte, 256+entity.MaxCharSlots*listRecordMost)
	writer := buffer.NewWriter(listBuf)

	// Write opcode in data (C# reference format: writer.Write(message.Opcode);)
	writer.WriteUint16(uint16(protocol.OpcodeCharacterSelect))

	// Get characters for this account from database
	var records []*database.CharacterRecord
	var err error
	accountID := sess.AccountID()

	log.Printf("SendCharacterSelectEQOA: session accountID=%d from %s", accountID, sess.RemoteAddr())

	if accountID > 0 {
		records, err = h.store.GetByAccountID(accountID)
		if err != nil {
			log.Printf("SendCharacterSelectEQOA: failed to get characters for account %d: %v", accountID, err)
			records = []*database.CharacterRecord{}
		}
		log.Printf("SendCharacterSelectEQOA: found %d characters for account %d", len(records), accountID)
		// a client whose page holds fewer (a PS2's 8): the most recently
		// played (charslots.go)
		records = h.sessionChars(sess, records)
		for i, r := range records {
			log.Printf("SendCharacterSelectEQOA:   [%d] ServerID=%d Name='%s' Race=%d Class=%d ModelID=0x%X", i, r.ServerID, r.CharName, r.Race, r.TClass, r.ModelID)
		}
	} else {
		// No account: no list. This sent every character on the server (a
		// legacy of the days before accounts) to a session the server had
		// dropped and the client's next packet made anew (F3
		// 20261026-103415). The client goes back to its login.
		log.Printf("SendCharacterSelectEQOA: REFUSED: no account on the session from %s; told to log in again (0x%04X)", sess.RemoteAddr(), uint16(protocol.OpcodeBadLoginPassword))
		SendDisconnect(sess, protocol.OpcodeBadLoginPassword)
		return
	}

	// Character count is ZIGZAG, like every field below it. Verified against a
	// real capture of the reference server (pcaps/ps2_sandstorm.pcap): 7 characters are sent
	// with a count byte of 0x0E = zigzag(7). NOTE: CLAUDE.md and MEMORY.md both
	// claim this field is UNSIGNED — that is wrong, and "fixing" it to unsigned
	// makes the PS2 see half the characters.
	writer.Write7BitEncodedInt64(int64(len(records)))

	// the characters' Hardcore states (hardcore.go): a PS2's list carries them
	// in the name, vanilla is sent them after it
	// (read whether or not world.hardcore is on: a fallen character stays
	// fallen, and marked, on a shard that turns it off)
	hcStates := h.hardcoreStates(accountID)

	var capes []listCape // the characters' capes, for a client that draws them (capes.go)
	wantCapes := readsCapes(sess)
	for _, c := range records {
		// Name (int32 length prefix + UTF-8 string)
		listName := listNameFor(sess, c, hcStates)
		writer.WriteInt32(int32(len(listName)))
		writer.WriteStringUTF8Raw(listName)

		// Use zigzag encoding for character fields (matches C# Write7BitEncodedInt64)
		// ModelID is int64 from C# bigint column, cast to int32 for zigzag encoding
		writer.Write7BitEncodedInt64(int64(c.ServerID))
		writer.Write7BitEncodedInt64(int64(int32(c.ModelID)))
		writer.Write7BitEncodedInt64(int64(entity.WireClass(c.TClass)))
		writer.Write7BitEncodedInt64(int64(entity.WireRace(c.Race)))
		writer.Write7BitEncodedInt64(int64(c.Level))

		// Appearance fields - zigzag
		writer.Write7BitEncodedInt64(int64(c.HairColor))
		writer.Write7BitEncodedInt64(int64(c.HairLength))
		writer.Write7BitEncodedInt64(int64(c.HairStyle))
		writer.Write7BitEncodedInt64(int64(c.FaceOption))

		// Equipment block — 32 bytes exactly.
		// PS2 func_00BD2E80 reads:
		//   raw(4,1)  robeModel         [0:4]   uint32, 0xFFFFFFFF = none
		//   raw(1,1)  robeTint          [4]     uint8
		//   raw(4,3)  weapons           [5:17]  3× uint32 (main hand, off hand, shield)
		//   raw(1,3)  attack types      [17:20] the three items' (m_p50)
		//   raw(1,6)  armorSlots        [20:26] chest,bracer,gloves,legs,boots,helm (0xFF=none)
		//   raw(1,6)  tints             [26:32] per-slot tint index
		var items []database.CharInventoryEntry
		if h.inventoryStore != nil {
			if items, err = h.inventoryStore.GetCharacterItems(uint32(c.ServerID)); err != nil {
				log.Printf("SendCharacterSelectEQOA: %s's items: %v", c.CharName, err)
				items = nil
			}
		}
		// the live game's record to a client of its look, with the dyes
		// (livelook.go); the disc's 32 bytes to every other
		hidden := h.hiddenLooks(uint32(c.ServerID))
		gear := characterGearOn(uint32(c.ModelID), items, hidden)
		if entity.IsWispRace(int(c.Race)) {
			// a Wisp at select is in its own form: nothing worn shows but its
			// cape (entity/wispform.go)
			entity.HideCharacterGear(gear)
		}
		worn := entity.Player{HiddenLocs: hidden}
		wornLook(&worn, items)
		writer.WriteBytes(h.listGear(sess, uint32(c.ServerID), gear, &worn))
		// its cape, for a client that draws capes (capes.go), in its dye if it
		// has one
		if lc, ok := characterCape(uint32(c.ServerID), items, h.hiddenLooks(uint32(c.ServerID))); ok && wantCapes {
			lc.color = h.capeDye(lc.serverID, lc.color)
			capes = append(capes, lc)
		}
	}

	msg.SetData(listBuf[:writer.Position()])
	sess.Queue().AddWithSequence(msg)

	log.Printf("Sent character list (%d chars, %d bytes%s) to %s",
		len(records), writer.Position(), map[bool]string{true: ", the live look"}[sess.LiveLook()], sess.RemoteAddr())
	log.Printf("CharacterList hex dump: %x", msg.Data())

	// The live look's offer, after the list, so a PS2's list keeps the
	// sequence number it always had (livelook.go); then creation's, where it
	// takes races or classes past the game's (creation.go)
	SendLiveLookOffer(sess)
	SendCreationOffer(sess)
	// and the server's own worlds' (serverworlds.go), before a character is
	// picked: a login into one goes by the client's answer; a client that
	// took the offer (at this session's first list) is told which of this
	// list's characters need them, so only their picks wait for its worlds
	SendServerWorldsOffer(sess)
	h.sendServerWorldsChars(sess, records)

	// then the capes': the offer once, and to a client that took it the
	// list's capes after every list (capes.go)
	SendCapesOffer(sess)
	sendCapesList(sess, capes)
	// and the larger pack and bank's, once, where this server holds more than
	// CLIENT's 40 (itemlists.go): answered before a character is chosen, so
	// the world's first dump is sent at the client's sizes
	SendItemListsOffer(sess)
	// and the race options', every session's once (raceoptions.go)
	SendRaceOptionsOffer(sess)
	// and more of each character for select (selectinfo.go): the offer once,
	// and to a client that took it the list's after every list
	SendSelectInfoOffer(sess)
	h.sendSelectInfo(sess, records)
	// and Hardcore's (hardcore.go): the offer once, the states after every list
	SendHardcoreOffer(sess)
	h.sendHardcoreChars(sess, records, hcStates)
	// and the class labels' (classlabels.go): the offer once, where classdefs
	// has a row; a client that took it is sent a new character's name at once
	SendClassLabelsOffer(sess)
	if sess.ClassLabels() && h.gameWorld != nil && h.store != nil {
		h.gameWorld.RefreshClassLabels(h.store.DB())
	}
}

// worldPaths maps a world index to the esfPath the client loads it from.
//
// Indices and the first eight paths match the client's own world table, which
// the reference server's S2 relocated and our SD rebuilds at WorldCount entries; keeping
// the two in step matters because a Teleport reaches a world through its table
// entry while a login reaches it through this string. "hdd:" is the prefix the
// SD's VIFile hooks claim, routing that entry to pfs0: on the PS2 hard disk;
// every other path falls through to retail's disc loader.
//
// READ OFF THE SD WE ACTUALLY SERVE, not from intent:
//
//	[0..7]   S2's, verbatim — the disc worlds, except 6 (unused) and
//	         7, which is a second copy of 5
//	[8..29]  ours, named by CONVENTION: slot N is "worldN" loading
//	         "hdd:worldN.ESF". init() in chat.go fills them, so this map and
//	         the SD's table cannot be edited apart.
//
// The convention is what makes a new world a file drop: put worldN.ESF in the
// server's worlds/ directory and slot N already points at it. The filename is
// the price — an ESF must be called worldN.ESF to be reachable at slot N.
//
// A SLOT IS NOT A WORLD. Every slot 8..29 names a file, and most of those files
// do not exist; entering one fails the client's open. worlds.Available reports
// which the server actually holds, and the startup log prints it.
//
// Guk was world 8 while worlds came off the MEMORY CARD ("mc:guk.esf", routed
// by re-tools/sd/guk_loader.S to VIMemCardReadFile). That route is retired —
// the SD we serve now hooks only "hdd:" — so an "mc:" path here would be handed
// to retail's disc loader, which cannot open it.
//
// A MISSING ENTRY IS NOT A HARMLESS GAP. worldPathFor falls back to Tunaria, so
// a world absent here silently logs a character back into world 0 at the
// coordinates they left the other world at — and where those coordinates are
// also legal in Tunaria (world 9 IS Tunaria zone 127, lifted), nothing
// downstream can tell. CoherentWorld cannot catch it either: the position is
// inside worldBounds[9], so the pair looks consistent. The observed symptom was
// Harbormaster Machado, a world 9 NPC, standing in world 0 — he passed the
// visibility filter because the SERVER still had the player in world 9 while
// the client had loaded tunaria.esf.
var worldPaths = map[uint8]string{
	0: "data\\tunaria.esf",
	1: "data2\\Rathe.esf",
	2: "data2\\Odus.esf",
	3: "data2\\Lavastm.esf",
	4: "data2\\Planesky.esf",
	5: "data3\\Secrets.esf",
	// 6 held "hdd:HDDSETUP.ESF", the setup SCREEN -- never a world, never
	// opened, a world change to it made the payload ExecPS2 EQSCENE.BIN. The
	// screen is gone, so the slot goes back to the convention every slot above
	// 7 already follows: an ordinary downloadable world. It is S2's dead
	// "Underfoot" entry underneath, which names an ESF that is on no disc, so
	// there was never anything to preserve here.
	6: "hdd:world6.ESF",
	7: "data3\\Secrets.esf",
	// 8..WorldCount-1 are added by init() in chat.go as hdd:worldN.ESF.
}

// worldPathFor returns the esfPath for a world index, falling back to Tunaria.
// The fallback is deliberate: an unknown index means a character row we cannot
// place, and dropping them in Tunaria is recoverable where sending a path the
// client cannot open is a dead session.
func worldPathFor(world uint8) string {
	if p, ok := worldPaths[world]; ok {
		return p
	}
	log.Printf("worldPathFor: unknown world %d, falling back to Tunaria", world)
	return worldPaths[0]
}

// SendMemoryDump sends the memory dump for entering the world (opcode 0x0D).
// Based on eqoa.live (Java) world entry sequence: Camera1(-1) → Ping+Time → MemoryDump.
// Reads all character data from the Player struct (single source of truth).
func (h *CharacterHandler) SendMemoryDump(sess *session.Session) {
	// Per C# reference: ObjectID = MySession.SessionID
	playerObjectID := sess.PlayerObjectID()
	if playerObjectID == 0 {
		playerObjectID = h.sessionManager.GeneratePlayerObjectID()
		sess.SetPlayerObjectID(playerObjectID)
		log.Printf("SendMemoryDump: WARNING - playerObjectID not set, generated %d", playerObjectID)
	}

	// Read all data from the Player struct
	gw := h.gameWorld
	if gw == nil {
		log.Printf("SendMemoryDump: ERROR - no game world")
		return
	}
	player := gw.SessionPlayer(sess)
	if player == nil {
		log.Printf("SendMemoryDump: ERROR - no player entity for session")
		return
	}

	log.Printf("SendMemoryDump: using playerObjectID=%d (0x%X) for '%s'", playerObjectID, playerObjectID, player.Name)

	// Send Camera1 (0x07D1) with value -1 (0xFFFFFFFF) before MemoryDump
	camMsg := protocol.NewMessage(protocol.MessageTypeReliable, protocol.OpcodeExpansionFlags)
	camWriter := buffer.NewWriter(camMsg.Span())
	camWriter.WriteUint16(uint16(protocol.OpcodeExpansionFlags))
	camWriter.WriteInt32(-1)
	camMsg.SetSize(camWriter.Position())
	sess.Queue().AddWithSequence(camMsg)
	log.Printf("SendMemoryDump: sent Camera1 with value -1 (world entry signal)")

	// Time only — no Ping. The reference server's first promoted packet is exactly
	// Camera1 at seq 1 and Time at seq 2; a Ping in between consumes a
	// sequence number and shifts the MemoryDump fragments by one.
	h.sendTimeOnly(sess)

	// the bank's tunar as kept now and what the auction house holds for it
	// filed (auction.go), so the dump carries both
	if h.auction != nil {
		h.auction.BeforeDump(sess, player)
	}

	// a new session: what the shops' windows offered in the last one is
	// forgotten (quests' AtWindow), which a respawn's dump does not do
	Quests().LoggedIn(player.CharServerID)

	// a login's: the rows kept for the character come back where its client
	// has room (itemlists.go)
	h.queueMemoryDumpAt(sess, player, true)

	// Send ignore list and buddy list after memory dump (matches eqoa.live)
	h.SendNoCollideList(sess)
	h.SendBuddyList(sess)

	// what the client asked for at character select, again on this connection
	// (raceoptions.go)
	h.resendPregameExtras(sess)

	// Initialize state channel 0 from Player struct
	h.initPlayerStateChannel(sess, player)

	// Initialize stat channel (0x42) from Player struct
	h.initPlayerStatChannel(sess, player)

	// Initialize buff channel (0x43) from Player struct
	h.initPlayerBuffChannel(sess, player)

	// IMPORTANT: Generate and queue state channel updates immediately
	// The tick routine won't run until CharacterInWorld is true, but the client
	// needs state channels BEFORE it will send CharacterInWorld
	h.flushStateChannels(sess)

	// a GM's client: the TEST menu (gmchannel.go)
	if h.gmChannel != nil {
		h.gmChannel(sess)
	}
}

// queueMemoryDump builds the MemoryDump (0x000D) out of the Player struct
// and the character's stored items and spells, and queues it. A login sends
// it after Camera1 and Time (SendMemoryDump); a respawn sends it alone
// (respawnPlayer), as the reference server does.
func (h *CharacterHandler) queueMemoryDump(sess *session.Session, player *entity.Player) {
	h.queueMemoryDumpAt(sess, player, false)
}

// queueMemoryDumpAt is queueMemoryDump; login (SendMemoryDump's) also brings
// back the rows kept for the character where its client has room
// (itemlists.go), which no other dump does.
func (h *CharacterHandler) queueMemoryDumpAt(sess *session.Session, player *entity.Player, login bool) {
	// The dump clears CLIENT's pet (m_petId, its name): told again after it
	// (entity/pet.go)
	if h.gameWorld != nil {
		defer h.gameWorld.PetDumped(sess)
	}
	// and CLIENT's prompt (Msg000D's SetMode(1) closes it unanswered): a rez's
	// offer still waiting is shown again after it (entity/resurrect.go's
	// RezOfferDumped; Live petition 5665, a rez in the 15 s before a respawn)
	if h.gameWorld != nil {
		defer h.gameWorld.RezOfferDumped(sess, time.Now())
	}
	// and a scene of its own: a client that draws capes is told its view's
	// capes again whatever it was told before (capes.go)
	if readsCapes(sess) {
		defer entity.GetOrCreateVisibility(sess).ResendCapes()
	}
	// and its pets' dyes (entity/petdyes.go)
	if sess.PetDyes() {
		defer entity.GetOrCreateVisibility(sess).ResendPetDyes()
	}
	// The bank as one piece (bank.go's bankMu): its tunar, its list and the
	// auction's lots and bids read and the dump queued with nothing of the
	// bank's moving between, so a payment or an item the auction house files
	// is either in this dump or after it (0x1253, 0x1251), never lost behind
	// it or in it twice. The bank's tunar is the live Player's: a respawn
	// hands a copy, taken before the lock.
	bankMu.Lock()
	defer bankMu.Unlock()
	bankTunar := player.BankTunar
	if h.gameWorld != nil {
		if live := h.gameWorld.SessionPlayer(sess); live != nil && live.CharServerID == player.CharServerID {
			bankTunar = live.BankTunar
		}
	}
	bankTunar = accountBankTunarNow(player.CharServerID, bankTunar) // the account's (accountbank.go)
	// The lists, as many records as the client holds (itemlists.go): a
	// character with more keeps the rest, and a login's brings kept ones back
	// where there is room. Read before the buffer is made, which their size
	// sets.
	packCap, bankCap := listCaps(sess)
	invItems, bankItems, keptPack, bankHidden, fitted := h.fitItemLists(player.CharServerID, packCap, bankCap, login, sessionOG(sess))
	// a grandfathered list (entity/itemslots.go) holds what the character
	// holds, past the limit: its own sizes
	packCap, bankCap = fitted.pack, fitted.bank

	msg := protocol.NewMessage(protocol.MessageTypeReliable, protocol.OpcodeMemoryDump)
	// MemoryDump can be 30KB+ with items/spells/hotkeys; write to a large
	// buffer then SetData (the Writer drops what does not fit, silently: the
	// auction's lists put up to ~5 KB more in it, and a record is at most
	// about 900 bytes: a 64-character name and a 256-character description in
	// UTF-16, its fields and stats)
	dumpBuf := make([]byte, 131072+1024*(len(invItems)+len(bankItems)))
	writer := buffer.NewWriter(dumpBuf)

	// Write opcode in data
	writer.WriteUint16(uint16(protocol.OpcodeMemoryDump))

	// === DumpCharacter section ===
	writer.WriteByte(0) // Unknown byte

	// The world file the client loads on entry.
	//
	// This is NOT decoration and it is NOT the world table: per
	// claude-notes/memcard-world-loading.md the load picks its path from one of
	// two sources, gated at client+0x662C — the login path sets the gate and
	// uses THIS string (copied to the override buffer at client+0xC1DC), while
	// a 0x00B2 Teleport leaves it clear and indexes the table instead. Both
	// converge on the same `jal ParseWorld` our SD hooks, so a "mc:" path here
	// loads off the memory card exactly as the teleport route does.
	//
	// Hardcoding tunaria was correct while world 0 was the only world; with a
	// player able to log out inside guk it would drop them at guk's
	// coordinates in Tunaria, i.e. under the map.
	worldPath := worldPathFor(player.World)
	writer.WriteInt32(int32(len(worldPath)))
	writer.WriteStringUTF8Raw(worldPath)
	if player.World != 0 {
		log.Printf("SendMemoryDump: world %d -> %q", player.World, worldPath)
	}

	// Character data (zigzag encoded) — all from Player struct
	writeDumpRecordBank(writer, player, bankTunar)

	// THE WORLD INDEX, and it must agree with the path string above.
	//
	// It was hardcoded 0 while world 0 was the only world, and stayed 0 after
	// the path string learned about the others — so a login into world 9 shipped
	// "hdd:world9.ESF" in one field and "I am in Tunaria" in the next. Measured
	// 2026-08-15: the client opened `data\tunaria.esf` and never touched the
	// HDD world at all (ST_INIT 0, ST_OPENS 0), which is the login-vs-teleport
	// asymmetry recorded in claude-notes/hdd-world-delivery.md — a teleport
	// carries the index and works, a login carried this zero.
	writer.Write7BitEncodedInt64(int64(player.World))

	// Position (floats) — from Player struct
	writer.WriteFloat32(player.X)
	writer.WriteFloat32(player.Y)
	writer.WriteFloat32(player.Z)
	writer.WriteFloat32(player.Facing)

	// Two unknown floats
	writer.WriteFloat32(0.0)
	writer.WriteFloat32(0.0)

	// === Hotkeys section (the character's own: hotkeys.go) ===
	writeHotkeys(writer, h.hotkeysOf(player.CharServerID))

	// Two int32s after hotkeys: VIClient m_p2BB60, then m_p2BB0C, the quest
	// journal's token, which 0x007C/0x007D set and the player's delete sends
	// back (quests.go)
	journalToken, journal := questJournal(sess, player)
	writer.WriteInt32(0)
	writer.WriteUint32(journalToken)

	// === Quests section === m_questCount (a raw u32, not zigzag), then each
	// line as ReadString(m_questTitle[q], 256): at most eight
	writer.WriteUint32(uint32(len(journal)))
	for _, line := range journal {
		writeWideString(writer, line, questLineBytes)
	}

	// === Inventory + Bank sections === (read above: fitItemLists)

	// The items prepared on the HUD's quick slots (gearsets.go)
	quick := map[int]int{}
	if h.inventoryStore != nil {
		if q, err := h.inventoryStore.QuickSlotsOf(player.CharServerID); err != nil {
			log.Printf("SendMemoryDump: quick slot query error: %v", err)
		} else {
			quick = q
		}
	}

	// Inventory (zigzag count + uint32 count + items)
	writer.Write7BitEncodedInt64(int64(len(invItems)))
	writer.WriteUint32(uint32(len(invItems)))
	for i := range invItems {
		q := int64(-1)
		if pos, ok := quick[invItems[i].ItemID]; ok {
			q = int64(pos)
		}
		writeItem(writer, &invItems[i], i, q, readsCapes(sess))
	}
	log.Printf("SendMemoryDump: wrote %d inventory items", len(invItems))
	// The client's inventory list as this dump leaves it (key = position,
	// counter = count): InteractItem's key resolves through it, and its reply
	// carries the position in THIS list.
	packList := newInvListCap(invItems, packCap)
	packList.kept = keptPack // a Lore item kept for it is one held (itemlist.go's loreRoom)
	grandfatherList(packList, false, fitted.keptPack, sessionOG(sess), sharedBank(player))
	sess.SetInventoryList(packList)
	// Dump the list the client will index into, so any disagreement about
	// order shows up here.
	for i := range invItems {
		log.Printf("INVLIST[%02d] key=%-4d equiploc=%-3d slot=%-3d model=%-4d %q",
			i, invItems[i].ItemID, invItems[i].EquipLoc,
			invItems[i].Pattern.EquipSlot, invItems[i].Pattern.Model,
			invItems[i].Pattern.ItemName)
	}

	// NOTE: the reference server format has NO weapon hotbar section between inventory
	// and bank. Bank immediately follows inventory.

	// Bank (zigzag count + uint32 count + items)
	writer.Write7BitEncodedInt64(int64(len(bankItems)))
	writer.WriteUint32(uint32(len(bankItems)))
	for i := range bankItems {
		writeSingleItem(writer, &bankItems[i], i, readsCapes(sess))
	}
	log.Printf("SendMemoryDump: wrote %d bank items", len(bankItems))
	// The bank list keeps keys of its own, numbered the same way.
	bankList := newInvListCap(bankItems, bankCap)
	bankList.kept = bankHidden // the account bank's rows not on its first page (accountbank.go)
	grandfatherList(bankList, true, fitted.keptBank, sessionOG(sess), sharedBank(player))
	packList.bank = bankList                 // a Lore item in the bank is one held (itemlist.go's loreRoom)
	packList.bankShared = sharedBank(player) // but not one in the account's (petition 2453)
	sess.SetBankList(bankList)
	// the account's other characters in the world see what this dump's reading
	// changed of their bank (kept rows back, the auction's deliveries: accountbank.go)
	syncAccountBankOf(player.CharServerID)

	var spells []database.CharSpellEntry
	if h.spellbookStore != nil {
		var err error
		spells, err = h.spellbookStore.GetCharacterSpells(player.CharServerID)
		if err != nil {
			log.Printf("SendMemoryDump: spellbook for %d: %v", player.CharServerID, err)
			spells = nil
		}
		spells = openBook(player.CharServerID, spells) // but a locked pack's were or vampire abilities
	}
	craft := craftSlotsDefault()
	if h.craftSlots != nil {
		craft = h.craftSlots(player.CharServerID)
	}
	writeMemoryDumpTailWith(writer, player, spells, craft, func(w *buffer.Writer) {
		h.auction.WriteDumpListsFor(w, sess, player.CharServerID)
	})
	log.Printf("SendMemoryDump: wrote %d abilities", len(spells))

	dumpData := dumpBuf[:writer.Position()]
	// Debug: EQOA_DUMP_MEMDUMP=<path> writes the payload (after the opcode) to
	// disc so it can be diffed against a captured retail dump.
	if path := os.Getenv("EQOA_DUMP_MEMDUMP"); path != "" {
		if err := os.WriteFile(path, dumpData[2:], 0o644); err != nil {
			log.Printf("SendMemoryDump: debug write %s: %v", path, err)
		} else {
			log.Printf("SendMemoryDump: debug wrote %d payload bytes to %s", len(dumpData)-2, path)
		}
	}
	if writer.Remaining() < 256 {
		log.Printf("SendMemoryDump: WARNING '%s''s dump filled its %d-byte buffer (%d left): it may be cut short", player.Name, writer.Length(), writer.Remaining())
	}
	// the sizes of its lists, first, to a client that holds more than CLIENT's
	// (itemlists.go)
	sendItemListsInForce(sess, packCap, bankCap)
	msg.SetData(dumpData)
	sess.Queue().AddWithSequence(msg)

	log.Printf("SendMemoryDump: sent %d bytes for '%s' to %s", writer.Position(), player.Name, sess.RemoteAddr())
	// Log first 80 bytes of MemoryDump payload (after opcode) for wire comparison
	logLen := len(dumpData) - 2 // skip opcode
	if logLen > 80 {
		logLen = 80
	}
	if logLen > 0 {
		log.Printf("SendMemoryDump: first %d payload bytes: %x", logLen, dumpData[2:2+logLen])
	}
}

// memoryDumpTrailerLen is the run of zero bytes every captured dump ends with,
// past the last field the client is known to read. Sending them costs nothing
// and covers any trailing read this format description does not yet model —
// a dump that ends one byte early is thrown away whole.
const memoryDumpTrailerLen = 39

// writeMemoryDumpTail writes everything the client reads after the bank/equipment
// container, in the order func_00BD0630 reads it; craft is the character's
// six tradeskill slots (craft.go: a character with no rows has the reference server's,
// {99, 1, 0, 98} four times and {99, 99, 99, 98} twice, which every capture
// carries and which were sent to everyone, misnamed a weapon hotbar, until
// 2026-10-29):
//
//	zigzag  bank listing rows     func_00BBCD10
//	zigzag  bank 32-byte rows     func_00BBD0A8
//	raw1    bank flag             (1 in every capture)
//	raw1    HaveCorpse            (set: the corpse's item list follows)
//	zigzag  ability count + rows  func_00BDCDC0 (VIAbility records)
//	raw4    run speed             (0x410D5555 = 8.833 in every capture)
//	raw4    the tradeskill token  (VIClientPart3834C +0x78C0; the reference server's 0)
//	6x4     raw4 tradeskill slots ReadSlots 0x00BFD178: {x00, level, rank, x0C}
//	raw4 + 4x zigzag + raw4       func_00BF71A0 CM header
//	29x zigzag, 7x zigzag         CM stat arrays
//
// This block used to be written as "float speed + 26x int32 + CM zigzags",
// which came out 8 bytes shorter than the client reads. The client's stream
// hit the end of the buffer part-way through the first CM array, failed the
// whole MemoryDump, and dropped the session back to server select — which is
// what "picking a character returns to server select" was.
//
// What CLIENT reads here, after the bank's items (func_00BB9C80, then
// Msg000D): the bank's listing rows (func_00BBCD10, a zigzag count), its
// 32-byte rows (func_00BBD0A8, a zigzag count), the bank's flag byte, the
// HaveCorpse byte (a set one is followed by the corpse's item list), and the
// ability list (ReadAbilities 0x00BDCDC0: a zigzag count of VIAbility
// records). The ability list is where retail carries every song and spell
// (the reference server's bard sends 42); the character's spellbook goes here, each row as
// writeAbilityRecord (ps2opcodes.go) writes it.
func writeMemoryDumpTail(w *buffer.Writer, player *entity.Player, spells []database.CharSpellEntry, craft [database.CraftSkills][4]uint32) {
	writeMemoryDumpTailWith(w, player, spells, craft, nil)
}

// writeMemoryDumpTailWith is writeMemoryDumpTail with the bank's two auction
// lists written by lists (AuctionHouse.WriteDumpLists: VIBankControl::Read's
// m_lots, the character's lots, and m_bids, its bids); nil writes both empty.
// The flag after them is VIBankControl's m_p78CC, which offers the auction's
// rows on the bank's menu and the start menu (VIWndBankMenu, OpenStartMenu).
func writeMemoryDumpTailWith(w *buffer.Writer, player *entity.Player, spells []database.CharSpellEntry, craft [database.CraftSkills][4]uint32, lists func(*buffer.Writer)) {
	if lists != nil {
		lists(w)
	} else {
		w.Write7BitEncodedInt64(0) // the bank's lots (m_lots)
		w.Write7BitEncodedInt64(0) // the bank's bids (m_bids)
	}
	w.WriteByte(0x01) // the bank's flag byte: the auction offered
	w.WriteByte(0x00) // HaveCorpse: no corpse list follows
	w.Write7BitEncodedInt64(int64(len(spells)))
	for i := range spells {
		writeAbilityRecord(w, &spells[i])
	}

	w.WriteFloat32(player.Speed)
	w.WriteUint32(craftToken)

	for _, slot := range craft {
		for _, v := range slot {
			w.WriteUint32(v)
		}
	}

	writeMasteryState(w, player)

	for i := 0; i < memoryDumpTrailerLen; i++ {
		w.WriteByte(0x00)
	}
}

// writeDumpRecord is the player's record in the MemoryDump, VINetCharacter's
// read (decomp vinetcharacter.cpp) up to the world index: the id, the name,
// class, race, level, the experience into it, m_p2C, the breath, the purse,
// the bank's tunar, the training points (m_p40) and m_p44, where the trainer
// stops a base: the highest stat cap (entity.Player.TrainerCap; CLIENT's
// GetP44Total).
func writeDumpRecord(writer *buffer.Writer, player *entity.Player) {
	writeDumpRecordBank(writer, player, player.BankTunar)
}

// writeDumpRecordBank is writeDumpRecord with the bank's tunar given.
func writeDumpRecordBank(writer *buffer.Writer, player *entity.Player, bankTunar int) {
	writer.Write7BitEncodedInt64(int64(player.CharServerID))
	writer.WriteInt32(int32(len(player.Name)))
	writer.WriteStringUTF8Raw(player.Name)
	writer.Write7BitEncodedInt64(int64(entity.WireClass(player.Class)))
	writer.Write7BitEncodedInt64(int64(entity.WireRace(player.Race)))
	writer.Write7BitEncodedInt64(int64(player.Level))
	writer.Write7BitEncodedInt64(int64(player.BarXP())) // the HUD bar's: the level's, or the next mastery point's
	writer.Write7BitEncodedInt64(int64(player.Debt))
	writer.WriteByte(byte(player.Breath)) // Breath (255 = full)
	writer.Write7BitEncodedInt64(int64(player.Tunar))
	writer.Write7BitEncodedInt64(int64(bankTunar))
	writer.Write7BitEncodedInt64(int64(player.UnusedTP))
	writer.Write7BitEncodedInt64(int64(player.TrainerCap()))
}

// writeMasteryState is the dump's class mastery block, CLIENT's
// VIClientPart4EC58::ReadState (decomp viclientpart4ec58.cpp): the server's
// token (raw), the unspent points (m_x0C, the mastery windows' "Available"),
// the spent ones (m_x10), m_x14 (no reader shows it), the share of
// experience going to masteries (m_x08, the mastery points window's 0-100),
// the run speed (raw; ReadState keeps it, only a buy's reply hands it to
// SetSpeed), the 29 stats the masteries it bought add (the trainer shows a
// stat as its base and training plus GetStat's) and the seven m_bonus,
// GetP44Total's addend to m_p44 for a stat's cap: each stat's cap less the
// highest (entity.Player.TrainerBonuses; entity/cmbuy.go, mastery.go).
func writeMasteryState(w *buffer.Writer, player *entity.Player) {
	m := player.Mastery
	st := entity.CMStateOfPlayer(player)
	w.WriteUint32(0)
	w.Write7BitEncodedInt64(int64(m.Points))
	w.Write7BitEncodedInt64(int64(m.Spent))
	w.Write7BitEncodedInt64(0)
	w.Write7BitEncodedInt64(int64(m.Percent))
	w.WriteUint32(math.Float32bits(st.Speed))
	for _, v := range st.Stats {
		w.Write7BitEncodedInt64(int64(v))
	}
	for _, v := range st.Bonuses {
		w.Write7BitEncodedInt64(int64(v))
	}
}

// dumpQuickSlot is a dumped item's fifth field, its QUICK SLOT (VINetItem
// +0x10), not where the database keeps it: the reference server's MemoryDump in
// ps2_sandstorm.pcap sends -1 for all 31 inventory items and 0 for all 39 bank
// items. Writing charinventory.location here put every inventory item on
// quick slot 0.
func dumpQuickSlot(e *database.CharInventoryEntry) int64 {
	if e.Location == 1 {
		return 0
	}
	return -1
}

// writeSingleItem serializes one DumpItem entry to the MemoryDump wire format.
// Wire format: 29 zigzag fields (with key as uint32) + name + desc + stat pairs.
// Mirrors the client's parseSingleItem() exactly.
// writeSingleItem writes one item row. `key` is the item's POSITION in its
// container (inventory or bank), 0-based — not a database id.
//
// This is the C# `Item.DumpItem(ref writer, int key)` called as
// `DumpItem(ref writer, item.ClientIndex)`, where ClientIndex is assigned
// `(byte)_itemContainer.Count` when the item is added. The client keeps it as
// the record's key and echoes it back in InteractItem (0x003E). A key equals a
// position only until a record leaves the list (the client packs the list and
// never renumbers), so requests resolve keys through the session's invList
// (itemlist.go), never by indexing. Sending charinventory.itemid here instead
// made clicking one row act on another.
//
// capes is whether the client draws capes (readsCapes): to one that does not, a
// cape goes out as a plain item, never worn (capes.go's wireWear, wireEquipLoc).
func writeSingleItem(w *buffer.Writer, e *database.CharInventoryEntry, key int, capes bool) {
	writeItem(w, e, key, dumpQuickSlot(e), capes)
}

// writeItem is writeSingleItem with the record's quick slot given: only the
// MemoryDump's inventory sends a prepared item's (gearsets.go); every other
// record arrives on none.
func writeItem(w *buffer.Writer, e *database.CharInventoryEntry, key int, quick int64, capes bool) {
	// Per-instance fields
	w.Write7BitEncodedInt64(int64(e.StackLeft))
	w.Write7BitEncodedInt64(int64(e.RemainHP))
	w.Write7BitEncodedInt64(int64(e.FrontCharges()))
	w.Write7BitEncodedInt64(int64(wireEquipLoc(e.EquipLoc, capes)))
	w.Write7BitEncodedInt64(quick)
	w.WriteUint32(uint32(key)) // key = container position (see doc comment)
	writeItemPattern(w, e, capes)
}

// writeItemPattern is the VIItem half of a record (0x00CBACE8): what an
// auction lot carries after its own fields. A cape's wear slot goes out as -1
// to a client that does not draw capes (capes, wireWear).
func writeItemPattern(w *buffer.Writer, e *database.CharInventoryEntry, capes bool) {
	p := &e.Pattern

	// Pattern fields
	w.Write7BitEncodedInt64(int64(p.PatternID)) // ItemID on wire
	w.Write7BitEncodedInt64(int64(p.ItemCost))
	w.Write7BitEncodedInt64(int64(p.Unk1))
	// the icon as a signed 32-bit DictID, as writeAbilityRecord writes a spell's:
	// CLIENT's ReadSigned gathers a zigzag into 32 bits, so an icon kept unsigned
	// (the panel stored a typed 0x... as is until 2026-11-09) lost its top bit
	w.Write7BitEncodedInt64(int64(int32(p.ItemIcon)))
	w.Write7BitEncodedInt64(int64(p.Unk2))
	w.Write7BitEncodedInt64(int64(wireWear(p.EquipSlot, capes)))
	w.Write7BitEncodedInt64(int64(p.Unk3))
	w.Write7BitEncodedInt64(int64(p.Trade))
	w.Write7BitEncodedInt64(int64(p.Rent))
	w.Write7BitEncodedInt64(int64(p.Unk4))
	w.Write7BitEncodedInt64(int64(p.AttackType))
	w.Write7BitEncodedInt64(int64(p.WeaponDamage))
	w.Write7BitEncodedInt64(int64(p.Unk5))
	w.Write7BitEncodedInt64(int64(p.LevelReq))
	w.Write7BitEncodedInt64(int64(p.MaxStack))
	w.Write7BitEncodedInt64(int64(p.MaxHP))
	w.Write7BitEncodedInt64(int64(p.Duration))
	w.Write7BitEncodedInt64(int64(p.ClassUse))
	w.Write7BitEncodedInt64(int64(raceUseForWire(p.RaceUse)))
	w.Write7BitEncodedInt64(int64(p.ProcAnim))
	w.Write7BitEncodedInt64(int64(p.Lore))
	w.Write7BitEncodedInt64(int64(p.Unk6))
	w.Write7BitEncodedInt64(int64(p.Craft))

	// Item name + description (WriteStringUnicode = int32 charCount + UTF-16LE)
	protocol.WriteWideString(w, itemNameShown(p))
	// a copy's own tag ("Aura: Virtuous", database/instanceaura.go) heads
	// its description, a line of its own: every client's item info shows it
	desc := entity.CraftedProcDescription(p.PatternID, p.ItemDesc)
	protocol.WriteWideString(w, database.InstanceTagged(desc, e.AuraTag, itemDescMax))

	// Stats: collect non-zero stats as index/value pairs
	// Index mapping: 0=str 1=sta 2=agi 3=dex 4=wis 5=int 6=cha
	//   8=HPMAX 10=POWMAX 12=HoT 13=PoT 14=AC
	//   22=PR 23=DR 24=FR 25=CR 26=LR 27=AR
	stats := itemPatternStats(p)
	w.Write7BitEncodedInt64(int64(len(stats)))
	// Write in ascending index order (matches C# iteration)
	indices := make([]int, 0, len(stats))
	for idx := range stats {
		indices = append(indices, idx)
	}
	sort.Ints(indices)
	for _, idx := range indices {
		w.Write7BitEncodedInt64(int64(idx))
		w.Write7BitEncodedInt64(int64(stats[idx]))
	}
}

// itemPatternStats builds a stat index→value map from an ItemPatternRecord's nullable columns,
// by CLIENT's stat ids (FindStatWord's table, decomp vikeyflash.cpp: 12 is
// word 240 "HoT", 13 word 241 "PoT"). Until 2026-11-06 the HoT column went out
// as 13 and the PoT column as 12, so every item's tooltip showed one for the
// other (petition 1091: the Flawless Rejuvenative Belt's HoT 25 read
// "PoT 25"; claude-notes/fishing-server-20261028.md had seen the table).
func itemPatternStats(p *database.ItemPatternRecord) map[int]int {
	stats := make(map[int]int)
	addStat := func(idx int, v *int) {
		if v != nil && *v != 0 {
			stats[idx] = *v
		}
	}
	addStat(0, p.Str)
	addStat(1, p.Sta)
	addStat(2, p.Agi)
	addStat(3, p.Dex)
	addStat(4, p.Wis)
	addStat(5, p.Intelligence)
	addStat(6, p.Cha)
	addStat(8, p.HPMAX)
	addStat(10, p.POWMAX)
	addStat(12, p.HoT)
	addStat(13, p.PoT)
	addStat(14, p.AC)
	addStat(22, p.PR)
	addStat(23, p.DR)
	addStat(24, p.FR)
	addStat(25, p.CR)
	addStat(26, p.LR)
	addStat(27, p.AR)
	addStat(28, p.Fish) // CLIENT's stat words name 28 "Fish" (VIKeyFlash's table): fishing.go adds it to the skill
	return stats
}

// flushStateChannels immediately generates and queues state channel messages.
// This is needed because the tick routine only runs for CharacterInWorld sessions,
// but the client needs state channels before it sends CharacterInWorld.
func (h *CharacterHandler) flushStateChannels(sess *session.Session) {
	conn := sess.Connection()
	if conn == nil {
		return
	}

	// Generate object updates for dirty channels, every entity slot in use
	for i, state := range conn.GetServerObjects() {
		if data, seq, xorByte := state.GenerateXORDelta(); data != nil {
			msg := protocol.NewMessage(protocol.MessageType(session.EntityChannel(i)), 0)
			msg.Sequence = seq
			msg.XORByte = xorByte
			msg.SetData(data)
			sess.Queue().Add(msg)
			log.Printf("flushStateChannels: channel %d, seq=%d, xorByte=%d, dataLen=%d",
				session.EntityChannel(i), seq, xorByte, len(data))
			if i == 0 && len(data) > 184 {
				log.Printf("flushStateChannels ch0: buf[140]=%d buf[183]=%d buf[184]=%d",
					data[140], data[183], data[184])
			}
		}
	}

	// Generate stat update (channel 0x42)
	statUpdate := conn.GetClientStatUpdate()
	if data, seq, xorByte := statUpdate.GenerateXORDelta(); data != nil {
		msg := protocol.NewMessage(protocol.MessageTypeStatUpdate, 0)
		msg.Sequence = seq
		msg.XORByte = xorByte
		msg.SetData(data)
		sess.Queue().Add(msg)
		log.Printf("flushStateChannels: stat update, seq=%d, xorByte=%d, dataLen=%d",
			seq, xorByte, len(data))
	}

	// Generate buff update (channel 0x43)
	buffUpdate := conn.GetClientBuffUpdate()
	if data, seq, xorByte := buffUpdate.GenerateXORDelta(); data != nil {
		msg := protocol.NewMessage(protocol.MessageTypeBuffUpdate, 0)
		msg.Sequence = seq
		msg.XORByte = xorByte
		msg.SetData(data)
		sess.Queue().Add(msg)
		log.Printf("flushStateChannels: buff update, seq=%d, xorByte=%d, dataLen=%d",
			seq, xorByte, len(data))
	}
}

// initPlayerStateChannel builds state channel 0 from the Player struct.
func (h *CharacterHandler) initPlayerStateChannel(sess *session.Session, player *entity.Player) {
	conn := sess.Connection()
	if conn == nil {
		log.Printf("initPlayerStateChannel: no connection for session")
		return
	}

	channel0 := conn.GetServerObject(0)
	if channel0 == nil {
		log.Printf("initPlayerStateChannel: channel 0 is nil")
		return
	}

	objectID := sess.PlayerObjectID()
	// in the client's look: the disc's, or the live game's (livelook.go)
	stateData := entity.ForViewerAuras(sess, entity.SerializePlayerUpdate(objectID, player), player.LookDyes(), h.gameWorld.PieceAurasOf(player))

	channel0.SetActive(true)
	entity.SetEntityState(channel0, stateData)

	log.Printf("initPlayerStateChannel: set channel 0 (%d bytes) for '%s' objectID=%d",
		len(stateData), player.Name, objectID)
}

// initPlayerStatChannel builds the stat channel (0x42) from the Player struct.
func (h *CharacterHandler) initPlayerStatChannel(sess *session.Session, player *entity.Player) {
	conn := sess.Connection()
	if conn == nil {
		log.Printf("initPlayerStatChannel: no connection for session")
		return
	}

	statChannel := conn.GetClientStatUpdate()
	if statChannel == nil {
		log.Printf("initPlayerStatChannel: stat channel is nil")
		return
	}

	statData := entity.SerializeStatUpdate(player)
	statChannel.SetActive(true)
	statChannel.SetData(statData)

	log.Printf("initPlayerStatChannel: set stat channel (236 bytes) HP=%d/%d Power=%d/%d",
		player.HP, player.MaxHP, player.Power, player.MaxPower)
}

// initPlayerBuffChannel builds the effects channel (0x43) from the Player
// struct, at its own length (4 bytes with none, which sends nothing until an
// effect starts, as the reference server's first 0x43 is the first effect).
func (h *CharacterHandler) initPlayerBuffChannel(sess *session.Session, player *entity.Player) {
	conn := sess.Connection()
	if conn == nil {
		return
	}

	buffChannel := conn.GetClientBuffUpdate()
	if buffChannel == nil {
		return
	}

	buffData := entity.SerializeBuffUpdate(player)
	buffChannel.SetActive(true)
	buffChannel.SetSizedData(buffData)

	log.Printf("initPlayerBuffChannel: set effects channel (%d bytes, %d effects)", len(buffData), len(player.Buffs))
}

// SendDelCharacter confirms character deletion.
func (h *CharacterHandler) SendDelCharacter(sess *session.Session, charID int) {
	msg := protocol.NewMessage(protocol.MessageTypeReliable, protocol.OpcodeDelCharacter)
	writer := buffer.NewWriter(msg.Span())
	writer.WriteUint16(uint16(protocol.OpcodeDelCharacter)) // Opcode in data
	writer.WriteUint32(uint32(charID))
	msg.SetSize(writer.Position())
	sess.Queue().AddWithSequence(msg)
}

// SendExpansionFlags sends opcode 0x07D1 (once called Camera1): a u32 into
// VIClient+0x50304, which CLIENT ANDs with the disc's own expansion flags for
// the race camera and the frame rate. Retail sends -1, every bit, on every
// session, and the reference server sends it first on a freshly promoted session, before
// Time and the MemoryDump fragments; see the note in AuthHandler where the
// same message is built. 0x07F5 (once Camera2) has no case in CLIENT.
func (h *CharacterHandler) SendExpansionFlags(sess *session.Session) {
	msg := protocol.NewMessage(protocol.MessageTypeReliable, protocol.OpcodeExpansionFlags)
	writer := buffer.NewWriter(msg.Span())
	writer.WriteUint16(uint16(protocol.OpcodeExpansionFlags))
	writer.WriteInt32(-1)
	msg.SetSize(writer.Position())
	sess.Queue().AddWithSequence(msg)
}

// SendTime sends the current game time (opcode 0x13).
func (h *CharacterHandler) SendTime(sess *session.Session) {
	// First send a ping message with version (0xF9 type)
	// Note: Ping messages don't have opcode in data - they're a special type
	pingMsg := protocol.NewMessage(protocol.MessageTypePing, 0)
	pingWriter := buffer.NewWriter(pingMsg.Span())
	pingWriter.WriteByte(protocol.GameVersionEQOAVanilla) // 0x12
	pingMsg.SetSize(pingWriter.Position())
	sess.Queue().AddWithSequence(pingMsg)

	h.sendTimeOnly(sess)
}

// SendNoCollideList sends opcode 0x1005: VIClientPart38300::Recv
// (0x00BFA850) appends a zigzag count of {ReadString(name, 32), u32 id}
// entries. It is the ignore list VIWndIgnoreList shows (612, "Ignore List"),
// and the same names RefreshCollision treats as non-collideable (0x1003 adds
// one, 0x1004 removes one by id). The entries are the World's
// (entity/social.go); none is a zigzag 0, which appends nothing.
func (h *CharacterHandler) SendNoCollideList(sess *session.Session) {
	msg := protocol.NewMessage(protocol.MessageTypeReliable, protocol.OpcodeNoCollideList)
	writer := buffer.NewWriter(msg.Span())

	writer.WriteUint16(uint16(protocol.OpcodeNoCollideList))
	var names []string
	var ids []uint32
	if h.gameWorld != nil {
		names, ids = h.gameWorld.IgnoreList(sess)
	}
	writer.Write7BitEncodedInt64(int64(len(names)))
	for i, n := range names {
		writer.WriteStringUTF8(n)
		writer.WriteUint32(ids[i])
	}

	msg.SetSize(writer.Position())
	sess.Queue().AddWithSequence(msg)
	log.Printf("Sent NoCollideList (%d) to %s", len(names), sess.RemoteAddr())
}

// SendBuddyList sends the buddy list (opcode 0x03D5).
// eqoa.live sends one message per buddy. Empty = no messages sent.
func (h *CharacterHandler) SendBuddyList(sess *session.Session) {
	n := 0
	if h.gameWorld != nil {
		n = h.gameWorld.SendBuddyList(sess)
	}
	log.Printf("BuddyList: %d buddies sent to %s", n, sess.RemoteAddr())
}

// sendTimeOnly sends just the Time message (opcode 0x13) without Ping.
// Used in MemoryDump sequence where C# only sends Time, not Ping.
func (h *CharacterHandler) sendTimeOnly(sess *session.Session) {
	// two u64 LE epoch-millisecond readings; the client's time of day is the
	// second's, and the session keeps the clock the client sets by it
	// (session/gameclock.go: a vampire's daylight, the resync)
	now := sess.QueueGameTime(time.Now())
	log.Printf("sendTimeOnly: sent Time message to %s (epoch=%d)", sess.RemoteAddr(), now)
}

// SendPlayerSpeed sends the player speed message (opcode 0xF8).
// This is needed for the character to be able to move.
func (h *CharacterHandler) SendPlayerSpeed(sess *session.Session, speed float32) {
	msg := protocol.NewMessage(protocol.MessageTypeReliable, protocol.OpcodePlayerSpeed)
	writer := buffer.NewWriter(msg.Span())

	// Write opcode in data
	writer.WriteUint16(uint16(protocol.OpcodePlayerSpeed))
	// Write speed as float32
	writer.WriteFloat32(speed)

	msg.SetSize(writer.Position())
	sess.Queue().AddWithSequence(msg)
	log.Printf("Sent PlayerSpeed (%.1f) to %s", speed, sess.RemoteAddr())
}

// hotkey represents a single quick-chat set with 4 slots (N/W/E/S), each its
// text (what it sends) and its title (what its button shows).
type hotkey struct {
	dirCode       int64
	nText, nTitle string
	wText, wTitle string
	eText, eTitle string
	sText, sTitle string
}

// defaultHotkeys are the 25 default hotkey entries from the eqoa.live reference server.
// A text starting with "|" followed by a number is a client command code.
// A text of " " (single space) marks a submenu navigation node.
// %4 = target name, %2 = class name, %3 = level.
var defaultHotkeys = []hotkey{
	{0, " ", "Responses", " ", "Options", " ", "Group", " ", "Communicate"},                                                                                                                                                // Main Menu
	{1, "Yes", "Yes", "No", "No", "I don't know", "I don't know", "", "More Responses"},                                                                                                                                    // N
	{5, " ", "Chat Mode", " ", "Pet Command", " ", "Grouping", " ", "Chat Filter"},                                                                                                                                         // W
	{6, "|14", "Normal Say", "|17", "Guild Speak", "|15", "Group Speak", "|16", "Shout"},                                                                                                                                   // WN
	{9, " ", "Attacking", " ", "Creation", " ", "Readiness", " ", "Important!"},                                                                                                                                            // E
	{10, "I am attacking %4", "Pulling", "|22", "Assist Target", "|21", "Assist Leader", "I am attacking %4, please assist me!", "Assist Me"},                                                                              // EN
	{13, " ", "Player", "", "Navigation", " ", "Ask Help", " ", "Action"},                                                                                                                                                  // S
	{14, "Hail %4", "Hail", "|19", "Tell", "|18", "Reply", "Goodbye %4", "Goodbye"},                                                                                                                                        // SN
	{22, "|24", "Passive", " ", "More Pet Commands", "|25", "Defensive", "|26", "Aggressive"},                                                                                                                              // WW
	{26, "|4", "Invite", " ", "Organization", "%2 %3 seeking xp  group!", "Need Group", " ", "Hunting"},                                                                                                                    // EW
	{38, "|4", "Invite", "|5", "Boot Member", "|15", "Group Speak", "|6", "Leave Group"},                                                                                                                                   // WE
	{42, "Ready?", "Ready?", "Low on health / power.", "Health/Power", "I am good to go!", "Good to Go!", "I need a short break, be right back in a minute!", "Break 1min"},                                                // EE
	{46, "Do you have spare time to answer a question?", "Request", "Where can I find ...", "Where to find?", "I am lost, where am I?", "Where am I?", "Where can I find the nearest town with merchants?", "Where Town?"}, // SE
	{50, "Thanks", "Thanks", "Nevermind", "Nevermind", "", "Greetings", "", "Notifications"},                                                                                                                               // NS
	{51, "%4 is training people!!!!!", "training people", "Looking for a healer lvs 1-2 PST", "looking 4", "|7", "ignore", "Watch out for trainers!!!!!!", "trainers"},                                                     // NSN
	{54, "|7", "Ignore Target", "|12", "Ignore Guild", "|10", "Ignore Shouts", " ", "Restore Commands"},                                                                                                                    // WS
	{58, "RUN! This is a battle we cannot win!", "Retreat!", "Someone just went Link Dead!", "Link Dead!", "HELP! I'm being attacked, peel it off of me!", "Peel!", "MEDIC! I need healing badly!", "Medic!"},              // ES
	{62, "|0", "Wave", "|2", "Point", "|3", "Cheer", "|1", "Bow"},                                                                                                                                                          // SS
	{87, "|27", "Neutral", "|30", "Pet Attack", "|29", "Pet Backoff", "|28", "Dismiss Pet"},                                                                                                                                // WWW
	{91, "Roll for loot please!", "Request Roll", "Loot up if you want this.", "Loot up!", "Would you like to group?", "Want Group?", "|23", "Roll 0-100"},                                                                 // EWW
	{219, "Follow me.", "Follow me", "Let's find another place to hunt.", "New Hunt", "Who wants to handle pulling?", "Puller?", "Where shall we hunt?", "Where hunt?"},                                                    // EWS
	{247, "|9", "Privacy List", "|13", "Restore guild", "|11", "Restore shout", "|8", "Stop Ignoring"},                                                                                                                     // WSS
	{30, "North", "North", "West", "West", "East", "East", "South", "South"},                                                                                                                                               // SW
	{179, "Good", "Good", "Bad", "Bad", "How's it?", "How's it?", "Okay", "Okay"},                                                                                                                                          // NSE
	{243, "Sorry, busy", "Sorry, busy", "Quit", "Quit", "Long break", "Long break", "Keyboard", "Keyboard"},                                                                                                                // NSS
}

// dumpHere sends sess's player a MemoryDump where it stands (a Relive's start and end: relive.go),
// its channels and lockouts told again as a respawn's are.
func (h *CharacterHandler) dumpHere(sess *session.Session) {
	gw := h.gameWorld
	if gw == nil {
		return
	}
	p := gw.SessionPlayer(sess)
	if p == nil {
		return
	}
	world, x, y, z, _, ok := gw.PlayerSpot(p)
	if !ok {
		return
	}
	placed, _, ok := gw.PlaceFacing(p.ServerID, x, y, z, world, p.Facing)
	if !ok {
		return
	}
	gw.SyncSelfChannels(sess)
	h.queueMemoryDump(sess, &placed)
	gw.SendLockouts(sess, time.Now())
}
