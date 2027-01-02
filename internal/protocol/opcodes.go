package protocol

// GameOpcode represents a game protocol opcode.
type GameOpcode uint16

// PacketHeader special values.
const (
	PacketHeaderServerTransfer PacketHeader = 0xFFFF
	PacketHeaderNewConnection  PacketHeader = 0xFFFE
)

// PacketHeader represents special packet header values.
type PacketHeader uint16

// UnreliableTypes constants.
const (
	UnreliableTypeClientActorUpdate byte = 0x40
)

// =============================================================================
// 0x00XX - Core Game Opcodes
// =============================================================================

const (
	// 0x000X - Basic operations
	OpcodeDiscVersion    GameOpcode = 0x0000 // Game Version check
	OpcodeAuthenticate2  GameOpcode = 0x0001 // Username/Auth (game server connection)
	OpcodeInteract       GameOpcode = 0x0004 // NPC/Object interaction
	OpcodeSendReport     GameOpcode = 0x0009 // Send Report (client)
	OpcodePrepareItem    GameOpcode = 0x000A // an item onto a HUD quick slot: client u32 key + u8 slot, server u8 list index + u8 slot (Msg000A)
	OpcodeClientSayChat  GameOpcode = 0x000B // Chat Input from Client
	OpcodeMemoryDump     GameOpcode = 0x000D // Memory Dump - entity data on world enter
	OpcodeChangeChatMode GameOpcode = 0x000E // Change chat mode
	OpcodeAttack         GameOpcode = 0x000F // Auto Attack

	// The emotes, client -> server, bare (CLIENT's PlayEmote, 0x00BCFC38): the
	// client plays the action on itself; the server shows it to the others.
	OpcodeEmoteWave  GameOpcode = 0x001E // action 56
	OpcodeEmoteBow   GameOpcode = 0x0042 // action 57
	OpcodeEmotePoint GameOpcode = 0x0043 // action 60
	OpcodeEmoteCheer GameOpcode = 0x0044 // action 61

	// 0x001X - Targeting, Time, Loot, NPC Interaction
	OpcodeClassicTargetInfo    GameOpcode = 0x0010 // Classic Player Target Info
	OpcodeRandomName           GameOpcode = 0x0012 // Random name generation
	OpcodeTime                 GameOpcode = 0x0013 // Epoch Time stamps
	OpcodeCharacterInWorld     GameOpcode = 0x0014 // Character entered world
	OpcodeLootCorpse           GameOpcode = 0x0015 // Looting Corpse request
	OpcodeClientCloseLoot      GameOpcode = 0x0016 // Close loot window
	OpcodeLoot                 GameOpcode = 0x0018 // Loot Window (server)
	OpcodeClientLoot           GameOpcode = 0x0019 // Client loot item
	OpcodeLootTakeAll          GameOpcode = 0x001A // Msg001A 0x00BD98B0: no payload; every corpse item moves to the inventory
	OpcodePlayerP44            GameOpcode = 0x001C // one raw u32 into VIPlayer+0x44 (the stat-training window reads it with the CM count)
	OpcodeUpdateTrainingPoints GameOpcode = 0x001D // Spend and Remove Training Points

	// 0x002X - Character/Toon Opcodes
	OpcodeGrantXP          GameOpcode = 0x0020 // Receive XP
	OpcodePrepareWeapon    GameOpcode = 0x0021 // a weapon set (SOE's live client, not the disc): client u8 set + name, server u8 set + name + u32 main + u32 off (gearsets.go)
	OpcodeUseWeaponSet     GameOpcode = 0x0022 // the client takes up weapon set u8 (0-3, 4 bare hands; SOE's live client), then vanilla's u8 swap-back bits (handlers/gearswap.go)
	OpcodeSelectedChar     GameOpcode = 0x002A // Character Select (client selects char)
	OpcodeCreateCharacter  GameOpcode = 0x002B // Character Create (client creates char)
	OpcodeCharacterSelect  GameOpcode = 0x002C // Character View (server sends char list)
	OpcodeDelCharacter     GameOpcode = 0x002D // Character Delete
	OpcodeCreateCharFailed GameOpcode = 0x002E // no payload: the login window shows word 269 "Character create failed"
	OpcodeNameTaken        GameOpcode = 0x002F // Name already taken response

	// 0x003X - Skills, Quests, Inventory
	OpcodeUseSkill          GameOpcode = 0x0032 // Use Skill Request (client): u32 stamp, u8 bar slot, u32 target, then vanilla's u8 Auto Weapon Swap bits (handlers/gearauto.go)
	OpcodeAddSkillToBar     GameOpcode = 0x0033 // Add Skill to Bar Request (client)
	OpcodeArrangeAbility    GameOpcode = 0x003A // Send003A: stamp, u8 from display index, u8 to (client; answered by 0x00B6)
	OpcodeQuestPopupMulti   GameOpcode = 0x0034 // Quest Popup with multiple sections (server)
	OpcodeDialogueBoxOption GameOpcode = 0x0035 // Client Popup selection
	OpcodeTrainingPoints    GameOpcode = 0x0036 // u8 sound flag + zigzag TOTAL training points (VIPlayer+0x40); a change shows word 625
	OpcodeAddInvItem        GameOpcode = 0x003B // Add Inventory Item (server)
	OpcodeRemoveInvItem     GameOpcode = 0x003C // Delete Inventory Item Request (client)
	OpcodeArrangeItem       GameOpcode = 0x003D // Move Inventory Item Request (client)
	OpcodeInteractItem      GameOpcode = 0x003E // Unequip/Equip/Use Item Request (client)
	OpcodeEquipItem         GameOpcode = 0x003F // Server confirmation to equip

	// 0x004X - Pets, Quests, Merchants
	OpcodeUnequipItem     GameOpcode = 0x0040 // Unequip item
	OpcodePetCommands     GameOpcode = 0x0041 // Pet Commands
	OpcodeProfanityFilter GameOpcode = 0x0045 // Msg0045: zigzag on/off, shown as "Profanity Filter: On/Off" (550-552)
	OpcodeDialogueBox     GameOpcode = 0x0046 // Quest Popup (server)
	OpcodeEnableChannel   GameOpcode = 0x0049 // Enable channel
	OpcodeMerchantBuy     GameOpcode = 0x004A // Buying item from Merchant
	OpcodeMerchantSell    GameOpcode = 0x004B // Selling item to Merchant
	OpcodeMerchantDiag    GameOpcode = 0x004C // Merchant Interaction

	// 0x005X - Trade, Tunar
	OpcodePlayerTunar  GameOpcode = 0x0052 // Update Tunar on toon (server)
	OpcodeTradeUI      GameOpcode = 0x0056 // Trade UI
	OpcodeTradeRequest GameOpcode = 0x0057 // Trade Request (client)

	// 0x006X - Items, Quests
	OpcodeCreateCharBadName GameOpcode = 0x0065 // no payload: word 828 "Failed: invalid name"

	// 0x005X-006X - Items, Durability, Blacksmith
	OpcodeCharacterDied       GameOpcode = 0x005E // Character died
	OpcodeAdjustItemHP        GameOpcode = 0x0060 // Item HP (Durability)
	OpcodeBlackSmithMenu      GameOpcode = 0x0061 // Interact with Blacksmith / Open Repair Window
	OpcodeRequestRepair       GameOpcode = 0x0062 // Repair Item
	OpcodeCloseBlacksmithMenu GameOpcode = 0x0063 // "You are too far from the blacksmith"
	OpcodeHotkeySet           GameOpcode = 0x006A // a quick-chat set made (client: Send006A)
	OpcodeHotkeyDrop          GameOpcode = 0x006B // a quick-chat set taken away (client: Send006B)
	OpcodeHotkeyChoice        GameOpcode = 0x006C // a quick-chat set's choice changed (client: Send006C)

	// 0x007X - Quests, Pets, Groups
	OpcodeAssistTarget GameOpcode = 0x007B // out, Msg007B: u32 entity id to target (and ask 0x0010 about); -1 shows word 838. In: Assist Leader (DoAction 0x0B090000), a u32, the sender's target
	OpcodeAddQuestLog  GameOpcode = 0x007C // Add Quest to Log (server)
	OpcodeDeleteQuest  GameOpcode = 0x007D // Remove Quest from Log (client/server)
	OpcodeSetPet       GameOpcode = 0x007E // one raw u32 into m_petId
	OpcodeClearPet     GameOpcode = 0x007F // no payload: m_petId = -1, the pet name cleared

	// 0x008X - LFG Options
	OpcodeLootOptions GameOpcode = 0x0085 // Loot options

	// 0x00BX - Combat, Skills, Merchants, Entities
	OpcodeCastingCombat      GameOpcode = 0x00B1 // Casting Combat
	OpcodeAbilityAdd         GameOpcode = 0x00B3 // Msg00B3: u32 stamp, u32 announce flag (word 721), one VIAbility record
	OpcodeAbilityMemorize    GameOpcode = 0x00B4 // Msg00B4: the echo of 0x0033 -- stamp, u8 display index, u8 slot; toggles memorized
	OpcodeAbilitySlotMove    GameOpcode = 0x00B5 // Msg00B5: stamp, u8 from slot, u8 to slot
	OpcodeAbilityDisplayMove GameOpcode = 0x00B6 // Msg00B6: stamp, u8 from, u8 to -- the same move on the display index
	OpcodeMerchantBox        GameOpcode = 0x00B7 // Buy Sell Window for Merchant
	OpcodeAbilityRemove      GameOpcode = 0x00B8 // Msg00B8: stamp, zigzag display index -- erases that ability

	// 0x00CX - Weather, Cooldowns, Errors
	OpcodeWeatherControl  GameOpcode = 0x00C5 // Weather Control
	OpcodeSkyboxWeather   GameOpcode = 0x00C7 // Skybox Weather Control
	OpcodeRollRequest     GameOpcode = 0x00C8 // Roll Request
	OpcodeFactionMessages GameOpcode = 0x00C9 // Faction messages
	OpcodeLootMessages    GameOpcode = 0x00CA // Loot messages
	OpcodeAssist          GameOpcode = 0x00CB // in: Assist Target (DoAction 0x0B0E0006), a u32, the sender's target; answered by 0x007B
	OpcodeCooldownTimer   GameOpcode = 0x00CD // Cooldown Timer
	OpcodeErrorMessage    GameOpcode = 0x00CE // Chat Text Error

	// 0x00DX - Damage, NPC Messages, Misc
	OpcodeSummonPrompt     GameOpcode = 0x00D3 // Msg00D3: ReadString(name, 64) + u8 (0 summon, word 610; else resurrect, 611)
	OpcodeSummonAnswer     GameOpcode = 0x00D4 // the prompt's answer (SendD4On / SendD4Off): u8 1 Yes, 0 No
	OpcodeCancelPending    GameOpcode = 0x00D7 // Msg00D7: clears the merchant/loot request flags and closes the bank; shows nothing
	OpcodeSwingOutOfReach  GameOpcode = 0x00D8 // client -> server, bare: AutoAttackTick swung at a target out of reach (retries in 2 s)
	OpcodeExpDebt          GameOpcode = 0x00D9 // one raw u32 into the player record +0x2C (FrontiersForge: exp debt, unconfirmed)
	OpcodeDamageIndication GameOpcode = 0x00DB // Damage/Healing Indication
	OpcodeForceDisconnect  GameOpcode = 0x00EC // Disconnect(8): word 619 "You have logged in from another location."

	// 0x00FX - Entity State, Speed
	OpcodeMoveLock        GameOpcode = 0x00FC // u8 into VIClient+0x6DC8; while non-zero the walker zeroes forward speed
	OpcodeAbilitySetP14   GameOpcode = 0x00FD // Msg00FD: stamp, u32 ability id, u32 value for VIAbility+0x14 (0 = off the bar)
	OpcodePlayerSpeed     GameOpcode = 0x00F8 // Player speed
	OpcodeUnmemorizeAll   GameOpcode = 0x00FE // Send00FE: stamp (client; answered by 0x00FF)
	OpcodeAbilityClearBar GameOpcode = 0x00FF // Msg00FF: stamp; every ability (display < 0xFC) off the bar -- the answer to 0x00FE
)

// =============================================================================
// 0x03XX - Buddy List
// =============================================================================

const (
	OpcodeBuddyAdd       GameOpcode = 0x0366 // VIClient::AddBuddy: string name; the server asks that player (0x076F)
	OpcodeBuddyAccept    GameOpcode = 0x0367 // AnswerBuddyRequest: u32 request id (0x076F's)
	OpcodeBuddyRefuse    GameOpcode = 0x0368 // RejectBuddyRequest / Msg076F: u32 request id, u8 reason (1 busy, 2 refused, 8 list full)
	OpcodeBuddyRemove    GameOpcode = 0x0369 // Buddy list remove Request (client)
	OpcodeBuddyListEntry GameOpcode = 0x03D5 // Buddy list entry (server sends per buddy)
	OpcodeBuddyRemoved   GameOpcode = 0x03D6 // zigzag buddy id: erased from the buddy list
	OpcodeBuddyListFull  GameOpcode = 0x03D7 // Buddy list full
	OpcodeAddBuddyFailed GameOpcode = 0x03D8 // Add buddy failed
)

// =============================================================================
// 0x05XX - Guilds
// =============================================================================

const (
	OpcodeGuildInfo          GameOpcode = 0x0468 // Guild info (server→client, main guild data)
	OpcodeGuildCreate        GameOpcode = 0x0469 // Create guild (client→server)
	OpcodeGuildInvite        GameOpcode = 0x046A // Invite player (client→server)
	OpcodeGuildLeave         GameOpcode = 0x046B // Leave guild (client→server)
	OpcodeGuildKick          GameOpcode = 0x046C // Kick member (client→server)
	OpcodeGuildPromote       GameOpcode = 0x046D // Promote member (client→server)
	OpcodeGuildDemote        GameOpcode = 0x046E // Demote member (client→server)
	OpcodeGuildSetMOTD       GameOpcode = 0x046F // Set MOTD (client→server)
	OpcodeGuildCommandFailed GameOpcode = 0x0579 // a failed guild command (words 566-568), not a world entry
	OpcodeGuildInviteStuff   GameOpcode = 0x057A // Guild invite stuff
)

// =============================================================================
// 0x06XX - Groups
// =============================================================================

const (
	OpcodeAcceptGroupInvite  GameOpcode = 0x0622 // Accept Group Invite
	OpcodeLeaveGroup         GameOpcode = 0x0623 // Leave Group
	OpcodeDeclineGroupInvite GameOpcode = 0x0624 // Decline Group Invite
	OpcodeGroupInvite        GameOpcode = 0x0625 // Group Invite Request (client)
	OpcodeBootGroupMember    GameOpcode = 0x0626 // Boot Group Member
	OpcodeDisbandGroup       GameOpcode = 0x0627 // Disband Group
	OpcodeServerDisbandGroup GameOpcode = 0x062F // Server Disband Group
	OpcodeRemoveGroupMember  GameOpcode = 0x069A // Remove Group Member
	OpcodeGroupStuff         GameOpcode = 0x069C // Group Stuff
	OpcodeGroupChat          GameOpcode = 0x069E // Group Chat
)

// =============================================================================
// 0x07XX - Server Messages, Camera, Errors
// =============================================================================

const (
	OpcodeAdminCode                     GameOpcode = 0x0700 // Admin Code: the GM's channel (handlers/gmchannel.go)
	OpcodeGMCommand                     GameOpcode = 0x0701 // a GM's TEST menu command (client)
	OpcodeGMTrigger                     GameOpcode = 0x0702 // the TEST menu's TRIGGER (client)
	OpcodeServerNotReadyDC              GameOpcode = 0x0728 // Disconnect(6): word 620 "Server not ready, please try again later. (nodbs)"
	OpcodeServerNotReadyLoginDC         GameOpcode = 0x072A // Disconnect(7): word 621 "Server not ready, please try again later. (loginto)"
	OpcodeBadLoginPassword              GameOpcode = 0x0729 // Disconnect(3): word 270 "Bad Login/Password"
	OpcodeNotSubscribed                 GameOpcode = 0x072B // Disconnect(4): word 593 "Not Subscribed."
	OpcodeTarget                        GameOpcode = 0x0760 // Target
	OpcodeTargetInformation             GameOpcode = 0x0761 // Target Player Info
	OpcodeBuddyInvite                   GameOpcode = 0x076F // Buddy Invite
	OpcodeGroupInviteAcceptedMessage    GameOpcode = 0x0770 // Group Invite Accepted Message
	OpcodeBuddyListStuff                GameOpcode = 0x0771 // Buddy List Stuff
	OpcodeCreateGroup                   GameOpcode = 0x0772 // Display Group Info
	OpcodeGroupInviteReceived           GameOpcode = 0x0773 // Msg0773: u32 invite id, u32, ReadString(name, 24); grouped = auto-decline
	OpcodeGroupInviteCancelled          GameOpcode = 0x0774 // Msg0774: the invitation was withdrawn
	OpcodeEntityAction                  GameOpcode = 0x0775 // u32 entity id + u8 VICSprite action; for the player only 34 plays
	OpcodeDisconnectNoError             GameOpcode = 0x0777 // Disconnect No Error
	OpcodeOutMatched                    GameOpcode = 0x077A // Outmatched warning
	OpcodeOutMatchedAck                 GameOpcode = 0x077B // CLIENT's answer to 0x077A (SendOpcode(1915)), no payload
	OpcodeFactionPage                   GameOpcode = 0x07E2 // Server Faction Page Response
	OpcodeZoneUnavailableDC             GameOpcode = 0x07A1 // Msg07A1: 8 bytes, then Disconnect(13): word 677 (the area is temporarily unavailable)
	OpcodeAdminEjectDC                  GameOpcode = 0x07A2 // Disconnect(14): word 716 "You have been ejected by a server administrator."
	OpcodeReplyName                     GameOpcode = 0x07A3 // ReadString(name, 24): the name /r replies to
	OpcodeLoggedInFromAnotherLocationDC GameOpcode = 0x07A4 // Disconnect(8): word 619, as 0x00EC
	OpcodeZoneTransferInit              GameOpcode = 0x07B0 // Recv07B0 0x00BE71B0: a sub-type byte, six sub-handlers (not decompiled)
	OpcodeZoneTransferConfirm           GameOpcode = 0x07B2 // one raw u32 into +0x7578 (the constructor sets 100); meaning unknown
	OpcodeGameServers                   GameOpcode = 0x07B3 // Server Listing
	OpcodeServerUpdatingDC              GameOpcode = 0x07C0 // Disconnect(17): word 1024 "The server has been shutdown by a server administrator."
	OpcodeAdministratorShutdown         GameOpcode = 0x07C1 // Disconnect(18): word 1024 "The server has been shutdown by a server administrator."
	OpcodeBestEffortPing                GameOpcode = 0x07D0 // Best Effort Ping
	OpcodeExpansionFlags                GameOpcode = 0x07D1 // u32 into +0x50304, ANDed with the disc's expansion flags (race camera, frame rate)
	OpcodeCharacterModifiedDisconnect   GameOpcode = 0x07D2 // Disconnect(19): word 1420 (modified by a customer service representative)
	OpcodeServerReady                   GameOpcode = 0x07E0 // Server ready/keepalive (no payload)
	// OpcodeConnStats is CLIENT->SERVER: the client's own DRDP counters as a
	// UTF-16 report (int32 charCount + UTF-16LE). Diagnostic only, no reply.
	OpcodeConnStats                 GameOpcode = 0x07E1 // Client connection statistics report
	OpcodeCharSelectNeedsFrontiers  GameOpcode = 0x07F4 // char select: word 1662 (that character needs the Frontiers disc); 0x07F2 too
	OpcodeCharSelectAreaUnavailable GameOpcode = 0x07F0 // char select: word 676 (the character's area is unavailable); 0x07F1/0x07F3 too
	OpcodeWorldUnavailable          GameOpcode = 0x07F3 // char select: word 676, as 0x07F0
	// OpcodeLiveFeatures (once "Camera2", the C# reference's 0x1B) is SOE's live
	// client's server feature word: a u32 into VIClient+0x813C (live
	// 0x012C9548, read by GetFeatures 0x012C79E0), 0x1B in both retail save
	// states: 0x01 the auction's menu entries, 0x02 Ogre and Alchemist in the
	// pickers, 0x08 the auction's stacks, 0x10 the duel part's challenge and
	// surrender. The disc has no case. Sent once, by handlers/livefeatures.go.
	OpcodeLiveFeatures GameOpcode = 0x07F5
	OpcodeTeleport     GameOpcode = 0x00B2 // Msg00B2: u8 world, pos, HPR, u32 token -- Respawn, answered by 0x0049 = zigzag(token)
)

// =============================================================================
// 0x08XX - LFG System
// =============================================================================

// SOE's live client's group search (VIWndGroupSearch; handlers/lfg.go): its
// part at VIClient+0x308F8 is the disc's VIClientPart2EFC8 grown, and sends
// 0x0801 {u8 sub, ...} where the disc sends 0x0B01 {u8 1, u8 show}: sub 1 the
// Group menu's Show/Hide Chat, 2 register, 3 unregister, 4 a search. Its
// answer is 0x0840 {u8 0x40, zz count, the rows}. A PS2 never sends 0x0801
// and has no case for 0x0840.
const (
	OpcodeLFG        GameOpcode = 0x0801 // live: sub 1 show/hide group chat, 2 register, 3 unregister, 4 search
	OpcodeLFGResults GameOpcode = 0x0840 // live: sub 0x40, a search's players
	OpcodeGroupShow  GameOpcode = 0x0B01 // disc: {u8 1, u8 show}, the Group menu's Show Chat (1) / Hide Chat (0)
)

// =============================================================================
// 0x09XX - Authentication
// =============================================================================

const (
	OpcodeAuthenticate     GameOpcode = 0x0904 // Username/Auth (login server connection)
	OpcodeDisconnectClient GameOpcode = 0x09B0 // Disconnect Client
)

// =============================================================================
// 0x0AXX - Chat Messages
// =============================================================================

const (
	OpcodeClientMessage GameOpcode = 0x0A7A // Client Message
	OpcodeColoredChat   GameOpcode = 0x0A7B // Message (Colored Text)
	OpcodeClientFaction GameOpcode = 0x0AC4 // View Faction Request (client)
)

// =============================================================================
// 0x0CXX - Shout
// =============================================================================

const (
	OpcodeClientShout GameOpcode = 0x0C01 // Client Shout
)

// =============================================================================
// 0x0EXX - Who List
// =============================================================================

const (
	OpcodeWhoList         GameOpcode = 0x0E01 // Who List Request (client)
	OpcodeWhoListResponse GameOpcode = 0x0E02 // Who List Generate (Server)
)

// =============================================================================
// 0x10XX - Ignore List
// =============================================================================

const (
	OpcodeIgnoreAdd       GameOpcode = 0x1000 // VIClientPart38300::Add: string name (VIWndIgnoreList's Add Target)
	OpcodeIgnoreRemove    GameOpcode = 0x1002 // VIClientPart38300::RemoveAt: u32 id, raw
	OpcodeNoCollideList   GameOpcode = 0x1005 // VIClientPart38300: a counted list of non-collideable names, appended
	OpcodeNoCollideAdd    GameOpcode = 0x1003 // one {name(32), id} added to the non-collideable list
	OpcodeNoCollideRemove GameOpcode = 0x1004 // one entry removed by id
)

// =============================================================================
// 0x12XX - Banking, Auctions
// =============================================================================

const (
	OpcodeAuctionRequest   GameOpcode = 0x1205 // VIBankControl's auction requests: a sub-op byte (5 sell .. 9)
	OpcodeAuctionStuff     GameOpcode = 0x1206 // the auction's replies: sub-ops 128..137 (Recv1206)
	OpcodeBankUI           GameOpcode = 0x124D // Bank UI
	OpcodeRemoveBankItem   GameOpcode = 0x1250 // Response to withdraw Item from bank (server)
	OpcodeAddBankItem      GameOpcode = 0x1251 // Auction Item Win / Add bank item
	OpcodeConfirmBankTunar GameOpcode = 0x1253 // Tunar in Bank Update (server)
	OpcodeBankItem         GameOpcode = 0x1254 // Withdraw Item from bank Request (client)
	OpcodeDepositBankTunar GameOpcode = 0x1255 // Withdraw Tunar from bank Request (client)
)

// =============================================================================
// 0x14XX - Class Mastery
// =============================================================================

const (
	OpcodeClassMastery       GameOpcode = 0x1401 // Class Mastery Request (client)
	OpcodeClassMasteryServer GameOpcode = 0x1402 // Class Mastery Response (server)
)

// =============================================================================
// 0x15XX - Dueling
// =============================================================================

// SOE's live client's duel (eqoa-live-1500, entity/duelwire.go): 0x1501 up,
// 0x1502 down, each {u8 sub, u32 duel id, ...}. The Frontiers disc has
// neither. The reference server's S2 player search runs the other way (0x1502 up,
// 0x1500/0x1501 down), so neither direction clashes.
const (
	OpcodeDuelRequest GameOpcode = 0x1501 // client: challenge, decline, accept, surrender, the wager's
	OpcodeDuel        GameOpcode = 0x1502 // server: the invitation, its answers, the duel's state
)

// =============================================================================
// Not retail: this server's and its clients' own
// =============================================================================

const (
	// OpcodeEntityView is what a client keeps in view (session/entityslots.go):
	// how many entity slots and how far, two u32s after the opcode, both ways.
	// The server offers the most it will fill and the farthest it will look
	// once the player is in the world, and a client that keeps more than
	// CLIENT's answers with its own two (any time after, again whenever they
	// change). No retail message has it: CLIENT's dispatcher handles nothing
	// above 0x1402 and has no default case, and S2's own are 0x1500-0x1507, so
	// a PS2 ignores the offer and never asks.
	OpcodeEntityView GameOpcode = 0x7E00

	// OpcodePowerBars is others' power for the bars a client draws under
	// their health (entity/powerbars.go): a u32 after the opcode, both ways.
	// The server offers it (1) once the player is in the world; a client
	// that draws the bars answers 1 to have them and 0 to stop, at any time
	// after. A PS2 ignores the offer as it ignores OpcodeEntityView's.
	OpcodePowerBars GameOpcode = 0x7E01

	// OpcodePowerBarsData is the power, server to a client that asked: a
	// u8 count, then for each a u32 id (as that client knows the entity)
	// and a u8 power of 255. Each one is the whole set: an id it leaves out
	// has no bar. The ids: the group window's other members, players and
	// mercs (since 2026-11-12), the player's own pet (the id 0x007E gave it),
	// the target and the target's target; sent only on a change, every 5
	// ticks at most.
	OpcodePowerBarsData GameOpcode = 0x7E02

	// OpcodeQuestMarkers is the quest marks a client draws on its map
	// (handlers/questmarks.go): a u32 after the opcode, both ways, as
	// OpcodePowerBars: the server offers it (1, and 2 for the map's quest
	// filters taken) once the player is in the world; a client that draws
	// them answers 1 to have them and 0 to stop, the answer's second byte
	// a filter's bits for a server that takes them (handlers/
	// questmarksfilter.go: spells 1, armour 2, new places 4, epic and path 8,
	// hunt and gather 16, weres and vampires 32; 0 every quest). A PS2
	// ignores the offer.
	OpcodeQuestMarkers GameOpcode = 0x7E03

	// OpcodeQuestMarkersData is the marks, server to a client that asked: a
	// u8 count, then for each a u8 kind (1 a quest the player may take from
	// that NPC, 2 a step of the player's to do at it, 3 a kill or loot step's
	// creatures), a u8 world, f32 x and z (the NPC's spawn), the NPC's name
	// and a u8 count of quests, each its name, u8 lowest and highest levels,
	// its line (the offer's start, the step's journal line) and its detail
	// (the rewards, what the step needs); a text is a u8 byte count and
	// UTF-8; after the set, each of its marks' quests' u8 flags in order
	// (bit 0: an ability quest for the player's class, petition 2285; bit 1:
	// a filter's quest for later, the player's level all it lacks). Each one
	// is the whole set (handlers/questmarks.go).
	OpcodeQuestMarkersData GameOpcode = 0x7E04

	// OpcodeQuestProgress is not retail either: the quest tracker for a
	// client's HUD (handlers/questprogress.go), offered and answered as
	// OpcodeQuestMarkers is (a u32: the server's offer 1, the client's answer
	// 1 to have it, 0 to stop).
	OpcodeQuestProgress GameOpcode = 0x7E05

	// OpcodeQuestProgressData is the tracker, server to a client that asked:
	// a u8 count of quests (the journal's, in its order), each its name and a
	// u8 count of objectives, each its text, u16 had and u16 needed (needed
	// 0: nothing to count); a text is a u8 byte count and UTF-8; after them,
	// each quest's u8 flags (bit 0: an ability quest). Each one is the whole
	// tracker.
	OpcodeQuestProgressData GameOpcode = 0x7E06

	// OpcodeGMTriggers is not retail either: the names of a GM's triggers for
	// its TEST menu (handlers/gmtriggers.go), a u32 after the opcode, both
	// ways. The server offers it (1) to a GM's client right after the GM
	// channel's 0x0700 {35, n}; a client that shows the names answers 1 to
	// have the menu's eight lines' (OpcodeGMTriggersData), 2 to have every
	// trigger in their place (OpcodeGMTriggerList, the menu a line a trigger),
	// and 0 to stop; another value is taken as 1, as a server from before the
	// list took any but 0. A PS2 ignores the offer.
	OpcodeGMTriggers GameOpcode = 0x7E07

	// OpcodeGMTriggersData is the names, server to a client that asked: a u8
	// count, then each trigger of the menu's eight lines: a u8 index (0-7,
	// the line top to bottom, the number 0x0702 sends back), u8 flags (bit 0
	// on, bit 1 running now) and its name (a u8 byte count and UTF-8, at most
	// 32 bytes). Each one is the whole set: a line it leaves out shows the
	// client's own word, TRIGGER. Sent after the client's 1 and whenever a
	// trigger is saved, deleted, starts or ends.
	OpcodeGMTriggersData GameOpcode = 0x7E08

	// OpcodeDuelWindow is not retail: whether a client has SOE's live duel
	// window (VIWndDuel, entity/duel.go), a u32 after the opcode, both ways.
	// The server offers it (1) once the player is in the world; a client
	// that shows the live window answers 1 to be sent the live game's duel
	// messages (OpcodeDuel) in place of boxes, and to see its opponent as a
	// player (its own TargetInRange asks its duel part), 0 to go back. A PS2
	// ignores the offer and duels by boxes.
	OpcodeDuelWindow GameOpcode = 0x7E09

	// OpcodeMailForm is not retail: whether a client sends SOE's live mail
	// forms (several recipients, the To line read back; handlers/mail.go), a
	// u32 after the opcode, both ways. The server offers it (1) once the
	// player is in the world; a client that sends the live forms answers 1
	// and from then sends them (0 goes back to the disc's). Each request is
	// answered by its own form whatever the answer. A PS2 ignores the offer;
	// the server never offers 0. Its bit 2, either way, is for a name with a
	// server's mark ("v.Bob", handlers/mailshard.go): the server reads one
	// and mails it there (3 offered), the client keeps the dot that SOE's
	// live client drops (3 answered).
	OpcodeMailForm GameOpcode = 0x7E0A
	// OpcodeAuctionForm is not retail: whether a client has SOE's live
	// auction forms (the stack UI of feature bit 0x08, handlers/auction.go),
	// a u32 after the opcode, both ways. The server offers it (bit 1; bit 2
	// says its search has the CRAFTING equip type) once the
	// player is in the world; a client whose sell form names a quantity
	// answers 1, and from then on its Sell's count is how many items go up
	// (one of a stack is one item, not the whole record) and it is shown a
	// lot a disc client put up whole in its own terms (per item, bid for
	// whole); 0 goes back. Without it a Sell of count 1 puts up the whole
	// bank record, as the disc's form (whose count is the constant 1) means
	// it; a count over 1 is a quantity from any client. A PS2 ignores it.
	OpcodeAuctionForm GameOpcode = 0x7E0B
	// OpcodeLiveLook is not retail: whether a client reads SOE's live game's
	// look (entity/livelook.go): the 201-byte entity state channel and the
	// 0x002C record of eqoa-live-1500's CLIENT, which carry a colour (RGBA)
	// for each armour slot, held item and the robe where the disc's carry a
	// tint index. A u32 after the opcode, both ways: the server offers it (1)
	// after a session's first character list; a client that reads the live
	// look answers 1 to have it and 0 to go back. A PS2 ignores the offer and
	// is sent the disc's look, as is every client of a server that never
	// offers it (the reference server). Bit 1 of the answer: its select page lists every
	// character (handlers/charslots.go); bit 2: it draws this server's armour,
	// set 9 (the ornate plate) and the trim colours (entity/livelook.go
	// ArmorChannel): its channels are then 225 bytes and its records' gear 95,
	// six trim colours after the live game's; every client without it is
	// sent set 9 as set 4.
	OpcodeLiveLook GameOpcode = 0x7E0C

	// OpcodeLiveLookInForce is the server's answer to OpcodeLiveLook, a u32:
	// the look every character list from here on is in (1 the live game's,
	// 0 the disc's), so a client never reads a list in the wrong one (lists
	// are reliable, and come after it). A client still choosing a character
	// is then sent its list again in that look. The entity channels say
	// theirs by their length (162 the disc's, 201 the live game's, 225 with
	// this server's armour). Then a u32, the characters listed, and a u32,
	// bit 2 set when this server's armour (set 9 and the trims) is in force.
	OpcodeLiveLookInForce GameOpcode = 0x7E0D

	// OpcodeBugReportOffer is not retail: whether a client opens Support's
	// request form on Bug Report from a key of its own (vanilla's F3) and
	// sends a note of its own side (OpcodeBugReportNote) with each petition
	// it files, a u32 after the opcode, both ways. The server offers it (1)
	// once the player is in the world (handlers/bugreport.go), followed by a
	// second u32: the most characters a request's or reply's text may have
	// (handlers.CSTextMost, 2047; since 2026-11-08, when the server began to
	// put a long message's pieces back together, session/fragments.go). A
	// client that does answers 1 (a u32 alone), and the server's line on how
	// to report a bug names its key. A PS2 ignores the offer, and a client of a
	// server that never offers it shows no such key.
	OpcodeBugReportOffer GameOpcode = 0x7E0E
	// OpcodeBugReportNote is not retail: a client's note of its own side
	// (its build, platform and graphics, frame rate, what it shows of itself
	// and its target) for the petition it files next, by Support's form or
	// by /bug, from a client that answered OpcodeBugReportOffer 1: a u32
	// version (1), then a u32 byte count and that many bytes of UTF-8 text,
	// "key: value" lines, at most BugNoteMax bytes. The server keeps it on the
	// session for the next petition filed within a minute and puts it in that
	// petition's server view, for the GMs alone.
	OpcodeBugReportNote GameOpcode = 0x7E0F
	// OpcodeMemberInvites is not retail: any member of a group may invite
	// into it (the user, 2026-11-06), where CLIENT lets only the leader
	// (InviteEntity, InviteToGroup: word 640). A u32 after the opcode, 1, from
	// the server once the player is in the world (handlers/group.go); a
	// client that has it invites as any member, and sends no answer. A PS2
	// ignores it and keeps the leader's rule, and a client of a server that
	// never offers it does too.
	OpcodeMemberInvites GameOpcode = 0x7E17
	// OpcodeRaidRosterOffer is not retail: the whole of a raid group for a client
	// that can show it, where CLIENT holds four (entity/raid.go). A u32 after the
	// opcode, from the server once the player is in the world (handlers/group.go): 3
	// since 2026-11-12, the records may carry the raid's groups and each one's kind
	// (2 the groups alone, earlier that day; 1 before). A PS2 ignores it and keeps its
	// window of four.
	OpcodeRaidRosterOffer GameOpcode = 0x7E18
	// OpcodeRaidRosterAnswer is a client's answer to the offer: a u32, 1 to be sent
	// the roster, 2 to be sent it with each record's group (an offer of 2 or more), 3
	// with its group and its kind (an offer of 3), 0 to stop.
	OpcodeRaidRosterAnswer GameOpcode = 0x7E19
	// OpcodeRaidRoster is the roster, to a client that asked, on a change and at most
	// once a second: u16 members in all, u16 this message's first, u8 how many it
	// holds, then each: u32 the id the client knows it by, u8 and the bytes of its
	// name, u8 class, u8 level, u8 HP of 255, u8 power of 255, and to a client that
	// answered 2 or 3 a u8 its group in the raid, from 1 (entity/raidsubgroups.go; a
	// merc's is its owner's), and to one that answered 3 a u8 its kind (bit 0: a
	// mercenary). In the order they joined, the leader first, the client's own
	// character among them, the raid's living mercs too (each after its owner, as they
	// join a group; since 2026-11-12, so a client can target them). 0 members:
	// its group is no raid group (now). entity/raidroster.go.
	OpcodeRaidRoster GameOpcode = 0x7E1A

	// OpcodeRaceLabels is a race of racedefs' own words for a client that shows
	// them (entity/racelabels.go, handlers/racelabels.go): a u32 after the
	// opcode, both ways, as OpcodePowerBars: the server offers it (1) once the
	// player is in the world; a client that can answers 1 to have them and 0 to
	// stop. A PS2 ignores the offer and keeps the wire race's word.
	OpcodeRaceLabels GameOpcode = 0x7E1C

	// OpcodeRaceLabelsData is the list, server to a client that asked: a u8 count
	// of races, then each race's name and short name, a u16 count of its
	// characters and each one's name (a string is a u8 byte count and UTF-8).
	// Each one is the whole list: a name it leaves out reads as its wire race.
	OpcodeRaceLabelsData GameOpcode = 0x7E1D

	// OpcodeClassLabels is a class of classdefs' own words for a client that
	// shows them (entity/classlabels.go, handlers/classlabels.go; the Totemcaller,
	// claude-notes/totemcaller-class-plan-20261128.md): a u32 after the opcode,
	// both ways. The server offers it (1) after a session's first character
	// list, and only while classdefs has a row; a client that can answers 1 to
	// have them and 0 to stop. A PS2 ignores the offer and keeps the wire
	// class's word. Not retail; 0x7E98-0x7E99 are this lane's.
	OpcodeClassLabels GameOpcode = 0x7E98

	// OpcodeClassLabelsData is the list, server to a client that asked: a u8
	// count of classes, then each class's u8 id, u8 wire class, name and short
	// name, a u16 count of its characters and each one's name (a string is a
	// u8 byte count and UTF-8). Each one is the whole list: a name it leaves out
	// reads as its wire class. It goes at the answer, after a GM's edit, at a
	// login of such a character, at a keep restart's resume and at every world
	// entry (the pregame's went on the lobby's connection).
	OpcodeClassLabelsData GameOpcode = 0x7E99

	// OpcodeCreationOffer is not retail: what character creation takes past
	// the game's own races and classes (entity/creation.go, handlers/creation.go,
	// world.open_races and world.all_classes), a u32 after the opcode, both ways,
	// as OpcodeLiveLook: the server offers it (1) after a session's first
	// character list, only while it takes something past the game's; a client
	// whose create pages can show it answers 1 and is sent OpcodeCreationRaces
	// at once (0 asks nothing). A PS2 ignores the offer and creates from the
	// disc's pages; a client that never answers is never sent the races.
	OpcodeCreationOffer GameOpcode = 0x7E1E

	// OpcodeCreationRaces is the races creation takes past the game's own, to a
	// client that answered OpcodeCreationOffer: u8 version (1), u8 flags (bit 0
	// every class for every race), u8 races, then each: u8 id (characters.race),
	// u8 like (the game's race whose stage place, cameras, music and starting
	// city its create pages take), u8 city (a human's when like is 0: 1 east, 2
	// west; else 0), 7 s8 bonuses (STR STA AGI DEX WIS INT CHA), u16 its classes
	// (bit N class N), u32 male and u32 female body (CHAR.ESF DictIDs), then its
	// name and short name (each a u8 byte count and UTF-8) and its description
	// (a u16 byte count and UTF-8).
	OpcodeCreationRaces GameOpcode = 0x7E1F

	// OpcodeFly is not retail: a GM's flight (#fly, handlers/fly.go), a u32
	// after the opcode, both ways, and never to a client that has not said it
	// flies. From a client: 1, it flies (vanilla says so with its answer to the
	// GM channel's OpcodeGMTriggers offer, so a session of a PS2's, which has no
	// such answer, never has this opcode sent to it, not even as an offer). From
	// the server: 1 flight is on, 0 it is off. A client's own word sets nothing
	// but what the server may send it: only #fly turns flight on.
	OpcodeFly GameOpcode = 0x7E1B

	// The Pet Groomer's dyes on pets (entity/petdyes.go, handlers/petgroomer.go,
	// tables petdyes and petdyeareas; the owner, 2026-11-16: the drachnid pet
	// should "have 2 different color areas that can be changed like armor dye
	// (will be a template for pet color dye)"). 0x7E90-0x7E92, past the
	// decorations' 0x7E80-0x7E82, are this lane's.

	// OpcodePetDyesOffer is not retail: the server's offer of its pets' dyes,
	// server to client once the player is in the world: a u8, the newest layout
	// it sends (2 since 2026-11-16, a rule byte per pet; 1 before).
	// A PS2 ignores it (CLIENT's dispatcher has no case above 0x1402 and no
	// default) and never answers, so it draws every pet in its body's own
	// colours.
	OpcodePetDyesOffer GameOpcode = 0x7E90

	// OpcodePetDyesAnswer is a client's answer to OpcodePetDyesOffer, client to
	// server: a u8, the layout it reads (1, or 2 with the rule byte; one past
	// the offer's is the offer's), 0 to stop (a wider answer is read by its
	// first byte). From a 1 on it is sent OpcodePetDyes.
	OpcodePetDyesAnswer GameOpcode = 0x7E91

	// OpcodePetDyes is the dyed pets in a client's view, server to a client
	// that answered 1, in the world, when the set changes and again at each
	// MemoryDump and world change: a u8 count, then for each pet a u32 id (as
	// that client knows the entity: the visibility channel's object id), a
	// u32 body (the model DictID the dyes are for: the client draws them only
	// on that body), a u32 colour of area 1 and a u32 of area 2 (0xRRGGBBAA,
	// red first; 0 that area's own colours), and a u64 mask of area 2's
	// materials (bit n the body's palette material n; 0: area 1 is the whole
	// body and area 2 nothing), little-endian. A colour multiplies the
	// area's layer colours' red, green and blue as an NPC's body tint does
	// (OpcodeNPCTints), as much of it as its alpha says. Each one is the
	// whole set: an id it leaves out is drawn in its own colours. Layout 2
	// (the owner, 2026-11-16: "the pets need their clothes as one dye and the
	// rest another like we two tone equipment") puts a u8 after each mask: 0
	// (entity.PetDyesByRule) the client tells the areas apart, area 1 the
	// body's clothing and area 2 the rest of it, the mask unused (a body with
	// no petdyeareas row); 1 (PetDyesByMask) the mask as layout 1 has it.
	OpcodePetDyes GameOpcode = 0x7E92

	// OpcodeNoclip is not retail: a GM's /noclip (handlers/noclip.go,
	// entity/noclip.go; a GM's petition 1904), server to a client that
	// flies (OpcodeFly's): a u32, 1 on and 0 off. On, the client's walk passes
	// through every wall, floor and ceiling while it flies (it is sent with
	// OpcodeFly 1, and its end with OpcodeFly 0). A client that does not know it
	// flies as #fly does, its walls still its own; a PS2 is never sent it.
	// 0x7E7A, not the next free, is this lane's (a sibling lane may take
	// 0x7E6F onwards).
	OpcodeNoclip GameOpcode = 0x7E7A

	// OpcodeCombatRecord is not retail: a character's combat record, its PvP and its
	// duels (entity/combatrecord.go, handlers/combatrecord.go), for a client with a
	// window of it: a u32 after the opcode, both ways, as OpcodeRaceLabels. The server
	// offers it (1) once the player is in the world; a client that shows it answers 1
	// (0 to stop) and from then is sent its record (OpcodeCombatRecordData) whenever a
	// count changes it. A PS2 ignores the offer, and a client of a server that never
	// makes it shows nothing of it.
	OpcodeCombatRecord GameOpcode = 0x7E20

	// OpcodeCombatRecordData is the record. From a client that answered
	// OpcodeCombatRecord, a u32 (1): send it now (its window opening). From the
	// server, in answer and on a change: a u8 version (1), the character's name, a u8
	// count of rows, then each row: a u8 style (0 a heading, 1 a label and its value),
	// its label and its value, every string a u8 byte count and UTF-8. The rows are
	// the server's words and figures as they stand when sent ("2 hours ago"), drawn
	// as they come.
	OpcodeCombatRecordData GameOpcode = 0x7E21

	// OpcodeServerWorlds is not retail: the worlds this server has past the
	// disc's, each made of the disc's own zones where they stand on the disc
	// (internal/worlds, cmd/worldbuild, handlers/serverworlds.go), a u32 after
	// the opcode, both ways, as OpcodeCreationOffer: the server offers them (1)
	// after a session's first character list, while it has any; a client that
	// can build them off its own disc (eqoa-rust-client-vanilla) answers 1 and
	// is sent OpcodeServerWorldsData. A PS2 ignores the offer and is never sent
	// into them. 0x7E22-0x7E26 were taken by other lanes the same day: these
	// stand clear of them.
	OpcodeServerWorlds GameOpcode = 0x7E30

	// OpcodeServerWorldsData is the worlds, to a client that answered
	// OpcodeServerWorlds: u8 version (1), u8 worlds, then each: u8 its slot, its
	// name, u32 the built file's size and u32 its CRC-32, u8 zones, then each:
	// the disc's world file it is on, u16 its index there, u32 its record's size
	// and u32 its CRC-32 (header and body, as on the disc), u8 its cell's column
	// and u8 row, its name, and u8 the race whose home it is (racedefs' id, 0
	// none: a client names it the race's starting place); every string a u8
	// byte count and UTF-8. From
	// the client: the worlds it holds now, built and checked (u8 count, then each
	// slot); the server sends it into those alone (LoadableWorlds).
	OpcodeServerWorldsData GameOpcode = 0x7E31

	// OpcodeServerWorldsChars is which of a session's characters a login needs
	// the server's own worlds for, server to a client that answered
	// OpcodeServerWorlds 1 (petition 1468, 2026-11-10: every pick in a page
	// waited for the worlds to be built, a wait almost no character needs):
	// u8 version (1), u8 count, then each character's ServerID (u32,
	// little-endian, as 0x002C carries it) whose login starts in one of the
	// server's worlds for a client that holds it and on its race's mainland
	// spot for one that does not (handlers.loginServerWorld: saved there, and
	// a place a login resumes; one standing there in the world, left behind
	// by a dropped client, too). Each one is the whole set: a character it
	// leaves out is placed the same whatever the client holds, and its pick
	// need wait for nothing. Sent at once after the client's 1, BEFORE
	// OpcodeServerWorldsData (a list of 70 KB is seconds on the way, and a
	// pick made meanwhile goes by this), and again after every later
	// character list of the session. A client that reads it holds a pick only
	// for a character it names, natively as in a page; one that does not (an
	// older vanilla: its dispatcher passes an unknown opcode on and nothing
	// takes it) holds as it did. Never sent to a session that did not take
	// the offer, so never to a PS2. (0x7E55 is left unused, this lane's.)
	OpcodeServerWorldsChars GameOpcode = 0x7E54

	// OpcodeRaceOptions is not retail: a custom race's own character options
	// (entity/raceoptions.go, handlers/raceoptions.go): a u32 after the opcode,
	// both ways, as OpcodeRaceLabels. The server offers it (1) after a session's
	// first character list; a client that can answers 1 (0 to stop) and is sent
	// the options each race has (OpcodeRaceOptionsData, once a session) and the
	// looks the characters chose (OpcodeRaceLooks, then whenever they change). A
	// client that answers 2 (vanilla since 2026-11-11) shows a game race's rows
	// under the four as well (the skin shades, entity/skinshades.go), so it alone
	// is sent the game races' (one that answered 1 showed a race's rows instead of
	// the four), and its 0x002A may carry a re-chosen row after its five ints, in
	// the 0x002B choices' form ('R', version, count, key and step each). A
	// client that answers 3 (vanilla since 2026-11-12) draws a tattoo (a colour
	// of mode 4, entity/tattoos.go) as well, so it alone is sent the
	// barbarians' tattoo row. A PS2 ignores the offer: a body chosen is the character's model on every
	// client, and nothing else of a look reaches one.
	OpcodeRaceOptions GameOpcode = 0x7E22

	// OpcodeRaceOptionsData is each race's options, to a client that answered
	// OpcodeRaceOptions: u8 version (1), u8 races, then each: u8 race (as
	// characters.race holds it), u8 rows, then each row: its key and label, u8
	// kind (1 a body, 2 a colour, 3 a texture), u8 parts, then each part: u32 the
	// body it is of, u8 entries and each palette entry (u8), u8 rects and each
	// rect's four u8 (u0, v0, u1, v1 in 255ths of the texture); then u8 steps for
	// a male and each step: its name, u32 value (a body's or a texture's DictID,
	// or a colour), u16 size (a body's scale against its race's own, 1000ths; 0
	// for a colour or a texture); then u8 steps for a female (0: the male's) and
	// each as the male's. Every string is a u8 byte count and UTF-8.
	OpcodeRaceOptionsData GameOpcode = 0x7E23

	// OpcodeRaceLooks is the looks the characters chose, to a client that
	// answered OpcodeRaceOptions: u8 version (1), u16 characters, then each: its
	// name (a u8 byte count and UTF-8; a GM's both with and without the tag its
	// channel name carries), u32 the body the look is of (its own model: a look
	// is drawn only on it, never under an illusion or another body), u8 parts,
	// then each part: u8 kind (2 a colour, 3 a texture), u32 value, u8 entries and
	// each palette entry, u8 rects and each rect's four u8. Each one is the whole
	// list: a name it leaves out is drawn in its body's own colours.
	OpcodeRaceLooks GameOpcode = 0x7E24

	// OpcodeJump is not retail: a player's jump (entity/jump.go,
	// handlers/jump.go; world.jump), a u32 after the opcode, both ways. CLIENT's
	// walk has no jump, so the server offers it (1) only to a client of its own:
	// one that answered the bug report offer (OpcodeBugReportOffer), which a PS2
	// never does, so a PS2 is never sent it. A client that jumps answers 1 (0: it
	// does not), and the movement check takes a jump's arc from that player
	// (movecheck.go). The server says 0 to a client it offered jumps to before a
	// restart into a server without them.
	OpcodeJump GameOpcode = 0x7E28

	// OpcodeItemLists is not retail: a pack and a bank that hold more than
	// CLIENT's 40 records each (world.pack_slots, world.bank_slots;
	// entity/itemslots.go, handlers/itemlists.go). The server offers them after
	// a session's first character list, once, only while it holds more: a u32
	// 1, then u32 the pack's records and u32 the bank's, little-endian. A
	// client that holds more answers 1 and the records it holds of each (u32,
	// u32), or 0 to stop; the server takes each between 40 and its own. A PS2
	// ignores the offer (CLIENT's dispatcher has no default case) and holds 40.
	OpcodeItemLists GameOpcode = 0x7E29
	// OpcodeItemListsInForce is the sizes in force, server to a client that
	// answered OpcodeItemLists: u32 the pack's records, u32 the bank's, sent
	// before every MemoryDump (a login, a respawn, a restart's), whose lists
	// hold that many at most and which every add after it fills to. A client
	// never told holds 40 of each. (0x7E2B is left unused, the item lists'.)
	OpcodeItemListsInForce GameOpcode = 0x7E2A

	// OpcodeMapTravel is not retail: a GM's travel to a spot of the map
	// (handlers/maptravel.go), offered at a GM's world entry with the GM's
	// channel (SendGMChannel): a u32 after the opcode, 1. A client that has a
	// map (vanilla) lets the GM ask for a spot of it then (OpcodeMapTravelTo); a
	// PS2 ignores the offer (CLIENT's dispatcher has no default case), and no
	// one else is offered it.
	OpcodeMapTravel GameOpcode = 0x7E34
	// OpcodeMapTravelTo is a GM's ask, client to server: u32 world (the
	// MemoryDump's world index), f32 x, f32 z, little-endian. The server moves
	// a GM's character there as #goto x y z does, on the ground's floor, and
	// refuses anyone else's (logged, nothing said, nothing moved).
	OpcodeMapTravelTo GameOpcode = 0x7E35

	// 0x7E10-0x7E16 were voice chat's (offer, config, roster, signal, room,
	// lobby, room state), removed with it on 2026-11-08: left unused, as a
	// client from before then may still send them

	// OpcodeCapes is not retail: a cape, an equip slot of this server's own
	// (world.capes; entity/capes.go, handlers/capes.go), for a client that
	// draws capes. A u32 after the opcode, both ways, as OpcodeLiveLook: the
	// server offers it (1) after a session's first character list, only while
	// world.capes is on; a client that draws capes answers 1 (0 to stop). From
	// its 1 on, the items it is sent keep a cape's wear slot (28) and a worn
	// cape's equip slot (22), it may put a cape on and take it off with the
	// game's own messages (0x003E, 0x003F, 0x0040), and it is sent
	// OpcodeCapesList with each character list and OpcodeCapesInView in the
	// world. A PS2 ignores the offer (CLIENT's dispatcher has no default case)
	// and is sent a cape as a plain item (wear -1), never worn. (0x7E22-0x7E24
	// are the race options'.)
	OpcodeCapes GameOpcode = 0x7E25

	// OpcodeCapesInView is the capes worn in a client's view, server to a
	// client that answered OpcodeCapes 1, in the world: a u8 count, then for
	// each a u32 id (as that client knows the entity: its own object id for
	// its own character, the visibility channel's for another), a u8 style
	// (the cape record's model, never 0) and a u32 colour (0xRRGGBBAA: the
	// cape's dye, an Armor Dyer's or #dye's, else its record's colour; 0 the
	// art's own), little-endian. Players only. Each one is the whole set: an
	// id it leaves out wears no cape. Sent when the set changes, and again at
	// each MemoryDump and world change.
	OpcodeCapesInView GameOpcode = 0x7E26

	// OpcodeCapesList is the capes the characters of a list wear, server to a
	// client that answered OpcodeCapes 1, after each character list (0x002C)
	// and when its answer comes while it is choosing: a u8 count, then for each
	// character that wears one a u32 its ServerID (as 0x002C carries it), a u8
	// style and a u32 colour, as OpcodeCapesInView. The whole list each time.
	OpcodeCapesList GameOpcode = 0x7E27

	// OpcodePetEffects is not retail: the effects on the player's pet, for a
	// client that draws them under its pet's bar (entity/peteffects.go,
	// handlers/peteffects.go; the user, 2026-11-09: "put the buff icons under
	// the pet name plate"). A u32 after the opcode, both ways, as
	// OpcodePowerBars: the server offers it (1) once the player is in the
	// world; a client that draws them answers 1 to have them and 0 to stop, at
	// once and whenever that changes. A PS2 ignores the offer (CLIENT's
	// dispatcher has no case above 0x1402 and no default) and never asks, so
	// it is sent none: the pet's effects are on no PS2's screen, its own
	// effects window (channel 0x43) the player's alone.
	OpcodePetEffects GameOpcode = 0x7E32

	// OpcodePetEffectsData is the pet's effects, server to a client that
	// asked, whenever they change (one goes on, runs out, is cast again, the
	// pet goes or another comes) and at once after the ask: a u8 count, then
	// for each, in the order they went on, a u32 icon (a DictID, as channel
	// 0x43's records carry it), a u32 its time left in milliseconds as the
	// message is made, and a u8 byte count and the name in UTF-8 (at most 31
	// characters, as channel 0x43's). Each one is the whole set; 0 effects:
	// none, or no pet. At most 16 (entity.PetEffectsMost).
	OpcodePetEffectsData GameOpcode = 0x7E33

	// OpcodeGMTriggerList is every GM trigger, server to a client that
	// answered OpcodeGMTriggers 2 (handlers/gmtriggers.go; the user, 2026-11-09:
	// "can we add the triggers to client menu also in gm menus"), in place of
	// OpcodeGMTriggersData: a u16 count, then each row of gmtriggers by slot: a
	// u32 slot, u8 flags (bit 0 on, bit 1 running now) and its name (a u8 byte
	// count and UTF-8, at most 32 bytes; 0 for a trigger with none), little-
	// endian. Each one is the whole table, off triggers too. Sent after the
	// client's 2 and whenever a trigger is saved, deleted, starts or ends. A
	// client fires a line by its slot with OpcodeGMTriggerFire.
	OpcodeGMTriggerList GameOpcode = 0x7E36

	// OpcodeGMTriggerFire is a GM's firing of a trigger by its slot, client to
	// server: a u32 slot, little-endian. The server fires it as 0x0702 and
	// #trigger <n> do, for a GM alone (anyone else's is logged and dropped),
	// and tells the GM what it did. A client sends it only for a line of
	// OpcodeGMTriggerList's; 0x0702's byte reaches slots 1 to 256 and no
	// further.
	OpcodeGMTriggerFire GameOpcode = 0x7E37

	// OpcodeNumberTagsOffer is not retail: what made each figure, for a client
	// that colours its numbers by it (entity/numbertags.go,
	// handlers/numbertags.go; the user, 2026-11-09, of a player's ask to "see/
	// change colors of damage/procs/healing for player/pets similar to the way
	// SS does": "we can add the number colors to extended menu"). Server to
	// client once the player is in the world: a u8, the newest tag layout it
	// tells (3), below.
	// A PS2 ignores it (CLIENT's dispatcher has no case above 0x1402 and no
	// default) and never answers.
	OpcodeNumberTagsOffer GameOpcode = 0x7E38

	// OpcodeNumberTagsAnswer is a client's answer to OpcodeNumberTagsOffer,
	// client to server, at once and whenever it changes: a u8, the layout it
	// reads (1 to 3) to have its figures tagged, 0 to stop. From then on, each 0x00DB the session is sent
	// of a figure its player or its player's pet made carries one byte after
	// the retail body (u32 attacker, zigzag amount, u32 defender): its low 6
	// bits what made it (1 melee, 2 a spell or an ability, 3 a damage over
	// time's tick, 4 a damage shield, 5 a proc, 6 a heal, 7 a heal over time's
	// tick), bit 7 set when the player's pet made it, bit 6 (from layout 2) when
	// its merc did, both (layout 3) on its merc's own pet's damage. Every other 0x00DB (a
	// figure on the player that another made, any to a session that never
	// answered or stopped) is the retail body alone.
	OpcodeNumberTagsAnswer GameOpcode = 0x7E39

	// The raid's windows (a GM's petitions 1448 and 1451: the leader's
	// mark, loot rules, need before greed's rolls, the master looter's list;
	// entity/raidrules.go, handlers/raidloot.go). Not retail: CLIENT's dispatcher
	// has no case above 0x1402 and no default, so a PS2 ignores every one and is
	// told the same in chat lines (and answers them by /t need, /t assign ...).
	// Every id in them is the one the RECEIVING client knows the player by (its
	// own, a visibility channel's, or groupFarID's stand-in, as 0x7E1A's); a name
	// is a u8 byte count and its bytes.
	//
	// OpcodeRaidOffer, server to client once the player is in the world: a u8, 1.
	OpcodeRaidOffer GameOpcode = 0x7E42
	// OpcodeRaidAnswer, client to server at once after the offer and on a change:
	// a u8, 1 to be sent the raid's state, its rolls as windows and the master
	// looter's list (0x7E44, 0x7E45, 0x7E47), 0 for the chat lines a PS2 gets.
	OpcodeRaidAnswer GameOpcode = 0x7E43
	// OpcodeRaidState, server to client to one that answered 1, on a change (looked
	// at once a second, on heroic raid entry/exit and after a raid command):
	// u32 leader (0: no raid group), u32 helper (0 none), u32
	// main assist (0 none), u8 loot rule (0 free for all, 1 need before greed, 2
	// master looter), u8 flags (bit 0 in combat: no rule change and no disband, bit
	// 1 the client's player leads, bit 2 it is the helper, bit 3 plain group
	// loot rule, bit 4 inside a heroic raid instance even without a group).
	OpcodeRaidState GameOpcode = 0x7E44
	// OpcodeRaidRoll, server to client, one roll for an answered client offered it:
	// u32 roll id (1-999, round), u16 seconds left; 0 seconds is the roll over for
	// that client (chosen, decided, the corpse gone) and nothing follows; else u8
	// flags (bit 0 it may Need, by the equip rules) and the item as an inventory
	// record (0x003B's body: writeSingleItem, its key the roll id).
	OpcodeRaidRoll GameOpcode = 0x7E45
	// OpcodeRaidRollChoice, client to server: u32 roll id, u8 choice (1 need, 2
	// greed, 3 pass); taken, it is answered with 0x7E45 of 0 seconds.
	OpcodeRaidRollChoice GameOpcode = 0x7E46
	// OpcodeRaidMasterLoot, server to client, after 0x0018 when a master looter opens
	// a corpse it holds, and u8 0 alone when that hold ends: u8 1, u16 seconds left
	// of the hold, u8 count, then each u32 id and its name (the raid's members and
	// those kicked from it in that fight).
	OpcodeRaidMasterLoot GameOpcode = 0x7E47
	// OpcodeRaidCommand, client to server: u8 op, then 1 loot rule (u8), 2 leave the
	// raid, 3 assign (u32 the open corpse's record key, u32 the player's id), 4
	// abandon the open corpse, 5 raid-invite (u32 target), 6 the raid flag, 7
	// assist the main assist, 8 leader (u32 target), 9 helper (u32 target, 0
	// none), 10 main assist (u32 target, 0 none), 11 kick (u32 target), 12 move a
	// member to a group of the raid (u32 target, u8 group from 1), 13 swap two
	// members' groups (u32 target, u32 target) (entity/raidsubgroups.go), 14 add a
	// player to the party's instance (u32 target), 15 take one out of it (u32
	// target) (entity/instancemembers.go; a group's as well as a raid's).
	OpcodeRaidCommand GameOpcode = 0x7E48
	// OpcodeDPSMeterOffer is not retail: a damage meter, who in the player's
	// group did how much damage in the fight and how fast (entity/dpsmeter.go,
	// handlers/dpsmeter.go; the owner, 2026-11-10: "lets add dps meters, will
	// work solo, group, raid"). Server to client once the player is in the
	// world: a u8, the newest OpcodeDPSMeterData layout it writes. A PS2 ignores it (CLIENT's
	// dispatcher has no case above 0x1402 and no default) and never answers.
	OpcodeDPSMeterOffer GameOpcode = 0x7E3A

	// OpcodeDPSMeterAnswer is a client's answer to OpcodeDPSMeterOffer, client
	// to server, at once and whenever it changes: a u8, the layout of
	// OpcodeDPSMeterData to be sent, capped at the newest, or 0 to stop.
	OpcodeDPSMeterAnswer GameOpcode = 0x7E3B

	// OpcodeDPSMeterData is the meter, server to a client that requested a layout: at
	// most once a second while a fight in its group is on and something in it
	// changed, and once more as the fight ends (a fight ends DPSMeterIdle after
	// the last damage anyone in the group did). Little-endian: a u8 layout (1),
	// u32 the fight's number (another number, another fight; numbers are the
	// server's, never 0), u8 1 when the fight is over (this is its last
	// message) else 0, u32 the fight's length in ms (from its first damage to
	// its latest), u32 the damage of all its lines (what each line's share is
	// of), u16 its lines in all, u16 the receiver's own line's place among them
	// (1 the most damage), u8 the lines here (at most entity.DPSMeterLinesMost,
	// the most damage first, the receiver's own always among them: in the last
	// place when its place is past them), then each line: u8 flags (1 the receiver's own; 2 no longer
	// in its group: one that did damage in this fight and left), u8 its class,
	// u32 its damage (its pet's included), u32 its pet's share of that, and its
	// name (a u8 byte count and UTF-8, at most 23 bytes). Every member of the
	// group in the world has a line, none of damage too.
	//
	// Layout 2 (Heirloom petition 3030: "DPS meter should have options to
	// include healing per second, and if possible power provided per second";
	// entity/dpsheal.go) is layout 1 with, after the u16 own place, u32 the
	// healing of all its lines, u32 their power given, u16 the receiver's own
	// place by healing and u16 by power (1 the most); and in each line, after its
	// pet's damage, u32 its healing (what its heals restored: no overhealing;
	// its pet's and merc's included), u32 its pet's and merc's share of that and
	// u32 the power it gave others. Its lines are those with the best place by
	// any of damage, healing and power (all of them when they fit), in the order
	// of damage. Healing and power count only in a fight under way, which only
	// damage starts and lengthens.
	//
	// Layout 3 (Heirloom petition 3134: "Mercenary DPS, HPS seem to fall under a
	// broad 'Pet' category on the DPS meter. Recommend splitting them into the
	// mercenary names"; entity/dpsmerc.go) is layout 2 with each merc's line
	// apart: its owner's line without the merc's damage, healing and power (nor
	// their pet's shares), and a line of the merc's own (its name and class)
	// flagged 4, and 8 too when it is the receiver's own merc (2 with its
	// owner's). Each line, after its name, has its owner's name (u8 byte count
	// and UTF-8: none for a player's line, and none for any line of a message
	// it would make too long). The wholes are layout 2's; the lines and places
	// count the mercs' lines as lines.
	//
	// Layout 4 sends one row per player. After the layout 2 header and before
	// the row count, it adds three u32 totals and three u16 ranks excluding
	// mercenaries (damage, healing, power). The row's base figures exclude
	// mercenaries. Flag 4 adds three u32 mercenary shares after the name,
	// in the same metric order. See entity/dpsmeter.go.
	//
	// Layout 5 (Heirloom petition 3136) is layout 4 then each merc's own line
	// after the rows (entity/dpsmeter.go's encodeDPSMeterLayout).
	//
	// Layout 6 (Heirloom petition 3397, entity/dpstaken.go) is layout 5 with
	// the damage taken: after layout 4's places and before the row count, u32
	// the damage all lines took and u16 the receiver's own place by its own
	// taken; each row, last, u32 the damage it took (its mercs' left out) and
	// u32 its mercs' share; each merc line, last, u32 the damage it took. And
	// every merc out of a member in the group has a merc line, of nothing too.
	// Taken counts only in a fight under way, as healing and power do.
	OpcodeDPSMeterData GameOpcode = 0x7E3C

	// OpcodeDPSMeterReset is a client's reset, client to server: a u8, 1. The
	// fight under way, if any, is the receiver's no more (nothing is sent of it
	// again); the next damage in its group starts another, under another
	// number.
	OpcodeDPSMeterReset GameOpcode = 0x7E3D
)

// A tint on the bodies of the NPCs of a name, for a client that draws one
// (entity/npctint.go, handlers/npctint.go, table npctint; the server owner,
// 2026-11-10: Yhafiran, "the black and green oriental dragon", wears the
// disc's only green oriental dragon, and "vanilla draws Yhafiran tinted toward
// black and green").
const (
	// OpcodeNPCTintsOffer is not retail: the server's offer of its NPCs'
	// body tints, server to client once the player is in the world: a u8, the
	// newest layout of OpcodeNPCTints below the server sends (2 since
	// 2026-11-13; 1 before). A PS2 ignores it (CLIENT's
	// dispatcher has no case above 0x1402 and no default) and never answers,
	// so it draws every NPC in its body's own colours.
	OpcodeNPCTintsOffer GameOpcode = 0x7E3E

	// OpcodeNPCTintsAnswer is a client's answer to OpcodeNPCTintsOffer, client
	// to server: a u8, the layout it reads (1, or 2 with the glows; one past
	// the offer's is the offer's), 0 to stop (a wider answer is read by its
	// first byte). A client answers at once: one that answers 1
	// drops what it held and is sent the tints there are (OpcodeNPCTints),
	// none when there are none.
	OpcodeNPCTintsAnswer GameOpcode = 0x7E3F

	// OpcodeNPCTints is the tints, server to a client that answered 1, at
	// once and whenever they change (a GM's edit of npctint): a u16 count,
	// then each tint: its NPC name (a u8 byte count and UTF-8, as
	// database.NPCClassKey keys it: lower case, trimmed, no trailing '$', cut
	// to the 24 bytes the entity channel carries a name in) and a u32 colour
	// 0xRRGGBBAA, little-endian. The client draws the body of every NPC whose
	// name keys the same (a player's never) with each of its colours' red,
	// green and blue times the tint's (255ths), as much of it as the alpha
	// says (0xFF the whole, 0 none). Each one is the whole set; 0 names: none.
	// At most entity.NPCTintsMost. Layout 2 (a GM's petition 1893:
	// Mr. Moogie's whole body in a soft red glow) follows each colour with a
	// u32 glow 0xRRGGBBAA (0 none): a light of the body's own, the held items'
	// glow (vanilla's aura.rs) on every layer of it, the colour at the alpha's
	// share; it lists the names of a glow alone too.
	OpcodeNPCTints GameOpcode = 0x7E40

	// OpcodeDecorLightsOffer is not retail: the server's offer of its
	// decoration lights (entity/decorlights.go; the owner, 2026-11-16: the
	// Christmas tree's lights "in different colors", a template "so we can put
	// christmas lights on fences buildings etc"), server to client once the
	// player is in the world: a u8, the newest layout it sends (1). A PS2
	// ignores it and draws none.
	OpcodeDecorLightsOffer GameOpcode = 0x7E80

	// OpcodeDecorLightsAnswer is a client's answer to OpcodeDecorLightsOffer:
	// a u8, the layout it reads (0: none, stop). From a nonzero answer on the
	// client drops what it held and is sent the lights (OpcodeDecorLights) at
	// once and whenever they change.
	OpcodeDecorLightsAnswer GameOpcode = 0x7E81

	// OpcodeDecorLights is every string of lights of a season that is on (and
	// every one of none), server to a client that answered, the whole set each
	// time, little-endian: a u16 count of strings, then each: u8 anchor (1 on
	// every NPC of a name, 0 in a world); for 1 its name (u8 byte count and
	// UTF-8, keyed as OpcodeNPCTints keys one), the bulbs in the NPC's own frame
	// at its size 1 (x right, y up, z ahead), for 0 a u8 world, the bulbs in
	// world coordinates; u8 effect (0 steady, 1 twinkle, 2 alternate, 3 chase),
	// f32 period (s), f32 size (a bulb's glow across), f32 brightness, the cord
	// (u32 0xRRGGBBFF, 0 none; f32 width; f32 sag, of a span), u8 colour
	// count and each u32 0xRRGGBBFF, u16 bulb count and each: f32 x, y, z, u8
	// colour index (bit 7: the string's top, a tree's star; bit 6: the cord
	// breaks before it), u8 phase (of 256 in its effect's cycle). Then the art the decorations' NPCs wear, sent to
	// this client in their bodies' place: a u16 count, each a u32 sprite
	// DictID, a u8 world, a u16 zone (its index in the world's file), the zone
	// that holds it, which the client reads to have the sprite, and an f32
	// sink: the art drawn that much lower, in its own units. Then the presents
	// (a u16 count of sets, each its anchor as a string's, a u16 count of
	// boxes, each f32 x, y, z, w, h, d, yaw, u32 colour, u32 ribbon (0 none),
	// u8 bow): a client before them stops reading at the art. Then the looks
	// (entity.EncodeDecorLights), then, for layout 2, the walk-ons (an NPC's
	// body walked onto or through: entity.AppendWalkOns, npctour.go).
	OpcodeDecorLights GameOpcode = 0x7E82

	// OpcodeRide is not retail: the server's word that the player rides an NPC's
	// vehicle (entity/npctour.go: Santa's sleigh tour of Freeport), sent only to a
	// client that answered OpcodeDecorLightsOffer with layout 2 or more (vanilla);
	// a PS2 is moved by teleports instead. Little-endian: a u8, 1 on, 0 off. On:
	// the vehicle NPC's name (u8 byte count and UTF-8, keyed as OpcodeNPCTints
	// keys one) and the rider's place on it, f32 x, y, z in its frame (x right, y
	// up, z ahead, as a light string's): the client keeps its walker there, the
	// vehicle as it draws it, every frame, with no fall and no walk of its own
	// (the server sends a run speed of 0 too), until off. Off: f32 x, y, z and
	// facing, where the client sets its walker down (the server has put the
	// player there).
	OpcodeRide GameOpcode = 0x7E83
)

// The real offence and defence figures for a client's own stat window (vanilla's
// Stat Window, statwnd.rs; petition 2925: "Would it be possible to also include
// OFF MODS, DEF MODS"; the owner, 2026-11-24: "Yes, real figures"): the ranges the
// server's rolls use, as #stats states them (entity/statfigures.go), which the
// stat channel (0x42) does not carry. Not retail.
const (
	// OpcodeStatFigures is a u8 both ways. Server to client once the player is
	// in the world, except where Character > Summary's stat caps are the game's
	// (handlers/vanillaui.go QoLStatCaps: world.vanilla_ui, an [OG]
	// character's QoLOGOff): 1, the layout of OpcodeStatFiguresData. Client to
	// server: 1 while its stat window is open (it is sent the figures at once
	// and whenever they change), 0 when it closes (nothing more). A PS2
	// ignores the offer and is sent nothing.
	OpcodeStatFigures GameOpcode = 0x7E84

	// OpcodeStatFiguresData is the figures, server to a client that answered
	// 1, the whole set each time, little-endian: a u8 count, then each a u8 id
	// and an i32 value. A client skips an id it does not know. The ids
	// (entity.StatFig*), each a hit's damage:
	//   1, 2: melee low and high: a hit of the player's main hand (a monk's
	//         bare hands) on a creature of its own level, its floor applied;
	//   3, 4: ranged low and high: one arrow of its ranged weapon on such a
	//         creature (sent instead of 1 and 2 while one is worn);
	//   5, 6: defence low and high: a creature of its own level's hit on it,
	//         after its AC and AGI.
	OpcodeStatFiguresData GameOpcode = 0x7E85
)

// One faction's standing on the HUD, for a client that tracks one outside the
// faction window (handlers/factiontrack.go, entity/factiontrack.go; Heirloom
// petition 3216, Cucumber: "track one chosen faction on screen"). The window's
// own pages (OpcodeClientFaction, OpcodeFactionPage) come only while it is
// open; this follows a kill's, a quest's or a GM's change as it happens.
const (
	// OpcodeFactionTrackOffer is the offer, server to client at every world
	// entry (none to an [OG] character or on world.vanilla_ui): a u8, 1, the
	// layout of OpcodeFactionTrackData. A PS2 ignores it.
	OpcodeFactionTrackOffer GameOpcode = 0x7E86

	// OpcodeFactionTrackAnswer is the faction to follow, client to server, at
	// once after the offer and whenever the player picks another: a wide string
	// (a u32 count of UTF-16 units, then the units), its name in any case, or a
	// part of one name; empty to follow none (nothing more is sent).
	OpcodeFactionTrackAnswer GameOpcode = 0x7E87

	// OpcodeFactionTrackData is the standing, server to a client that named a
	// faction: at once after the answer and whenever the standing the faction
	// window would show changes. A u8 layout (1), a u8 known (1 the name is a
	// faction's, 0 none or several: the standing is then 0), the wide name (the
	// faction's own, or the answer's as sent when unknown), and a zigzag
	// standing, -2000..2000.
	OpcodeFactionTrackData GameOpcode = 0x7E88
)

// The HUD's mail icon (handlers/mailstatus.go; the owner, 2026-12-25: "lets add
// a mail icon to hud bottom right if player has mail"). Not retail. 0x0D41's
// sub-op 5 says only that a gram came, nothing of reading, deleting or taking,
// and OpcodeMailForm and OpcodeMailAttach say what a client may send.
const (
	// OpcodeMailStatus is server to client only: a u8 version (1), a u16 count
	// of the unread grams in the player's box and a u16 count of those still
	// carrying something it can take, read or not (handlers/mailattach.go). A
	// client shows its icon while either is above 0. Sent at every world entry
	// and keep restart, and after a gram arrives, is opened, deleted or has
	// what it carries taken; both are 0 where the quality-of-life additions
	// are off for the session (an [OG] character, world.vanilla_ui). A PS2
	// ignores it (CLIENT has no case for 0x7Exx), as does a client without the
	// icon.
	OpcodeMailStatus GameOpcode = 0x7E89
)

// Characters' surnames on the name plates of a client that draws them
// (handlers/surname.go; Live petition 5648). A PS2 ignores the offer: its
// players see a surname in /who alone.
const (
	// OpcodeSurnameOffer both ways. Server to client once the player is in
	// the world: a u8, the layout of OpcodeSurnames (1). Client to server: a
	// u8, 1 to be sent the surnames, 0 to stop.
	OpcodeSurnameOffer GameOpcode = 0x7EF8
	// OpcodeSurnames server to client, to one that answered 1: a u8 layout
	// (1), a u16 count, and each: a character's name (its own, no tag), then
	// its surname ("" none: forget the one held), each a u8 byte count and its
	// UTF-8 bytes. Sent whole once after the answer (every character in the
	// world with one), then a character at a time: its login with one, a
	// surname taken, changed or cleared.
	OpcodeSurnames GameOpcode = 0x7EF9
)

// A monster's name and level when the player talks to it (□, Q on vanilla's
// keyboard) and it has nothing to say, for a client that shows them in the
// target's details box (handlers/mobinfo.go, world.mob_info; a GM's
// petition 1459, 2026-11-10: "press the mob information button on monster (Q
// by default on keyboard). This should ONLY show the monsters name and level,
// nothing else.").
const (
	// OpcodeMobInfoOffer is not retail: the server's offer, server to client
	// once the player is in the world, only where world.mob_info is on: a u8,
	// 1, the layout of OpcodeMobInfo, then a u8, the highest layout the server
	// sends (2; a client that reads only the first byte answers 1). A PS2 ignores it (CLIENT's dispatcher
	// has no case above 0x1402 and no default) and never answers: its talk to
	// such a monster is answered with a dialogue box (0x0046) of the same two
	// lines.
	OpcodeMobInfoOffer GameOpcode = 0x7E4C

	// OpcodeMobInfoAnswer is a client's answer to OpcodeMobInfoOffer, client to
	// server, at once: a u8, the layout of OpcodeMobInfo to be sent in place
	// of the dialogue box (1 or 2), 0 for the box (a wider answer is read by
	// its first byte).
	OpcodeMobInfoAnswer GameOpcode = 0x7E4D

	// OpcodeMobInfo is a monster's name and level, server to a client that
	// answered 1, in answer to its 0x0004 on a living NPC without the NPC bit
	// (what CLIENT lets a player attack) that has nothing to say or stands out
	// of the talk's reach. Little-endian: a u8 layout (1), the u32 id the
	// 0x0004 named (the monster as that client knows it), a u8 its level (the
	// NPC's Level: the con colour's, the entity channel's byte 140), and its
	// name (a u8 byte count and the bytes, at most 63, of what a PS2 can type:
	// handlers/consoletext.go). The client shows the two as CLIENT's
	// VIWndGame::DrawTargetInfo shows a pet's (the name, then word 503 "Level"
	// and the level), in the target's details box, while its □ is held.
	// Layout 2 (a client that answered 2) adds a u8 count of extra lines, each
	// a u8 length and ASCII bytes (at most 63), drawn under the level: the
	// commands of the player's own mercenary (handlers/mobinfo.go).
	OpcodeMobInfo GameOpcode = 0x7E4E
)

// A creature's details and loot chart (handlers/mobdetails.go, world.mob_details;
// Heirloom petition 3163: "view a mob's loot chart: right-click a mob to view its
// details like stats and loot table"). Not retail; 0x7EFA-0x7EFC, past the surname's
// 0x7EF8-0x7EF9.
const (
	// OpcodeMobDetailsOffer is the server's offer, server to client once the
	// player is in the world, only where world.mob_details is on and the
	// session has the quality-of-life additions (handlers.QoLOnFor: not on a
	// world.vanilla_ui shard, not an [OG] character's): a u8, the layout of
	// OpcodeMobDetails (1). A client that knows it (vanilla) asks with
	// OpcodeMobDetailsAsk; it answers nothing to the offer. A PS2 ignores it
	// (CLIENT's dispatcher has no case above 0x1402 and no default).
	OpcodeMobDetailsOffer GameOpcode = 0x7EFA

	// OpcodeMobDetailsAsk is a client's ask, client to server: a u8 layout (1)
	// and the u32 id the client knows a creature by. Asks are rate limited per
	// session (handlers/mobdetails.go: a few at once, then one every two
	// seconds); one past the limit is answered with status 2.
	OpcodeMobDetailsAsk GameOpcode = 0x7EFB

	// OpcodeMobDetails is the answer, server to client. Little-endian: a u8
	// layout (1), the u32 id asked about, a u8 status (0 shown; 1 no creature
	// the client knows by that id, or not a creature: a player, an NPC with
	// the NPC bit, a corpse, a pet; 2 asked too often, ask again in a moment;
	// 3 not on this server). Status 0 goes on: the name (a u8 byte count and
	// ASCII, at most 63), a u8 level, the class (u8-counted ASCII, "" for a
	// creature of none), a u8 consider colour as 0x0010's (0 red, 1 yellow, 2
	// white, 3 dark blue, 4 light blue, 5 green) for the asker, u32 hit
	// points now and u32 their most, then a u8 count of info lines (each
	// u8-counted ASCII: its kind of loot, its region's), then a u16 count of
	// loot rows and a u8 of flags (1: rows were left out past the most sent),
	// each row a u8 source (0 its own items, 1 what it holds, 2 a loot table,
	// 3 a category of its region's, a row a category, 4 a quest's item, 5 a
	// table every creature rolls), a u16 chance a kill in hundredths of a
	// percent (10000 every kill; at least 1 for any chance above none), a u32
	// item record id (0 for a category's row, which names its pool), and its
	// text (u8-counted ASCII: the item's name, or the category and how many
	// items its pool holds). Read off the loot model a corpse rolls with
	// (handlers/loot.go rollCorpse, loottables/npcloot, lootcategory, the
	// quests' loot steps): what can drop, never what will.
	OpcodeMobDetails GameOpcode = 0x7EFC
)

// A target's level beside its name (handlers/conlevel.go, world.con_level; Live
// petition 5130, the owner 2026-11-15: "yes lets allow").
const (
	// OpcodeConLevelOffer is not retail: the server's offer, server to client
	// once the player is in the world, only where world.con_level is on: a u8,
	// 1, its layout. A client that knows it (vanilla) shows its target's level
	// (the entity channel's byte 140, sent everywhere) in its target box; it
	// answers nothing. A PS2 ignores it (CLIENT's dispatcher has no case above
	// 0x1402 and no default); its players type /con ("/t con"). 0x7E70, not
	// the next free, is this lane's (sibling lanes hold 0x7E69-0x7E6F).
	OpcodeConLevelOffer GameOpcode = 0x7E70
)

// More answers in an NPC's box (handlers/dialogroom.go, session/dialogroom.go;
// the owner, 2026-11-15: "lets increase the dialog box for heroic dungeons,
// coachmen etc. to stack higher before pagination").
const (
	// OpcodeDialogRoom is not retail: how many answers a client shows in one
	// 0x0034, a u32 after the opcode, both ways. The server offers its most
	// (session.MaxDialogRoom) once the player is in the world; a client that
	// shows more than CLIENT's six answers with its own, and the session's
	// boxes hold the least of the two from then on. A PS2 ignores the offer
	// (CLIENT's dispatcher has no case above 0x1402 and no default) and never
	// answers, so its boxes keep six. 0x7E71 is this lane's.
	OpcodeDialogRoom GameOpcode = 0x7E71
)

// 0x7E78 was Cancel Cast's (2026-12-30, taken out again): leave it unused, as
// a client released with it may still send it.

// Mercenaries told apart and dismissed from the menu, and the group search's
// registration and its "Allow anyone in my group to invite" (a GM's
// petitions 1475, 1476 and 1488, 2026-11-11; handlers/mercui.go,
// handlers/groupreg.go). None is retail: a PS2 ignores every offer (CLIENT's
// dispatcher has no case above 0x1402 and no default) and never answers, so it
// is sent nothing else.
const (
	// OpcodeMercsOffer both ways: the server's offer once the player is in the
	// world, where world.mercs is on (a u8, the layout of OpcodeMercsData, 1),
	// and the client's answer (a u8, the layout of OpcodeMercsData it reads,
	// 1 to 3, 0 to stop).
	OpcodeMercsOffer GameOpcode = 0x7E5A
	// OpcodeMercsData is the mercenaries the player may see, to a client that
	// answered 1, at once and whenever it changes: a u8 layout (1), a u8 of
	// flags (bit 0: the player's own merc is out), a u16 count and each merc
	// in the player's world by its name (a u8 byte count and the bytes, as its
	// entity channel names it). Vanilla draws their names in the pet's colour
	// tinted red (petition 1488) and shows Group > Dismiss Mercenary while
	// bit 0 is set (petition 1475). Each is the whole set. To a client that
	// answered 2: layout 2, each merc's name followed by its hirer's (a u8
	// byte count and the bytes), which vanilla shows under the merc's name
	// plate as "<Hirer's Mercenary>" (the owner, 2026-11-11). To a client that
	// answered 3: layout 3, each merc's hirer's name followed by a u8 its class
	// (0-14) and a u8 its mode (0 none, 1 a defensive healer, 2 an offensive
	// one), which vanilla shows in its □ details box under its name (the
	// owner, 2026-11-12: "for mercs show class also in the square pop up").
	OpcodeMercsData GameOpcode = 0x7E5B
	// OpcodeMercDismiss is the client's Dismiss Mercenary: a u8, 1. The
	// player's merc goes as at /merc dismiss.
	OpcodeMercDismiss GameOpcode = 0x7E5C

	// OpcodeGroupRegOffer both ways: the server's offer once the player is in
	// the world (a u8, the layout of OpcodeGroupRegState, 1) and the client's
	// answer (a u8, 1 to be sent OpcodeGroupRegState, 0 to stop).
	OpcodeGroupRegOffer GameOpcode = 0x7E5D
	// OpcodeGroupRegState is the group search's standing, to a client that
	// answered 1, at once and whenever it changes: a u8 layout (1) and a u8 of
	// flags: bit 0 the character is registered (0x0801 sub 2, /lfg on), bit 1
	// its own "Allow anyone in my group to invite" is on, bit 2 its group's
	// members may invite now (no group, a raid group, or a regular group whose
	// leader has the setting on; else only its leader invites).
	OpcodeGroupRegState GameOpcode = 0x7E5E
	// OpcodeGroupInvitesSetting is the client's "Allow anyone in my group to
	// invite": a u8, 1 yes, 0 no. Kept for the character (table
	// chargroupinvites); in force for its group at once while it leads one.
	OpcodeGroupInvitesSetting GameOpcode = 0x7E5F
)

// A merc's inventory and spell windows in vanilla, like the player's own
// (handlers/mercwin.go; the owner, 2026-11-15: "the merc inventory should pop
// up like player inventory menu also show the merc equipped gear. players can
// replace it and/or give them new equipment like a player", and "also merc
// spell menu should be like players also with spell book and 10 spells").
// None is retail: a PS2 ignores the offer (CLIENT's dispatcher has no case
// above 0x1402 and no default), never answers, and keeps the merc's boxes
// (0x0034) and /merc. The server stays the judge of every move (the player's
// gates, two-handers, a full merc or pack, NO TRADE and LORE, never an item
// lost: mercinv.go) and answers each ask with the merc's whole state. All
// little-endian; a string is a u8 byte count and its UTF-8 bytes.
const (
	// OpcodeMercWindowOffer both ways. Server to client once the player is in
	// the world, where world.mercs is on: a u8, 1, the layout of
	// OpcodeMercWindowState and OpcodeMercSpellsState. Client to server: a u8,
	// the layout it reads (1; 2 a client reading the state's kind 4), 0 to stop. A client that answered 1 has the
	// merc's menu's Items > Inventory and Spells, and /merc [name] inv, open
	// its windows in place of the boxes, and is sent the merc's state after
	// every change to what it holds or casts, by any road (the boxes, /merc,
	// the window).
	OpcodeMercWindowOffer GameOpcode = 0x7E72
	// OpcodeMercWindowAsk client to server: a u8 the merc's slot (1-3; 0 the
	// player's only one, as /merc without a name), a u8 the ask, then its
	// fields:
	//   1 open: none; answered by OpcodeMercWindowState with flag 1;
	//   2 give: a u32, the pack record's key (VINetItem's inv_index, as 0x003E
	//     names it): the whole record goes to the merc (/merc give's rules);
	//   3 equip: a u32 the merc's record id, then an i8 the equip slot (0-21;
	//     -1 the first its wear takes, as /merc equip): a filled slot is
	//     swapped, what it held (and what a two-hander takes off) carried;
	//   4 unequip: a u32 the merc's record id: worn to carried;
	//   5 take: a u32 the merc's record id: into the player's pack (0x003B),
	//     as much as fits, a LORE item only while the player holds none.
	//   6 stock: a u32 the item's id (a stock record's id), then a u32 how
	//     many (0, or none sent: a stack): from its owner's potion stock into
	//     the pack, at most a stack, as /merc stock takes it (NO TRADE and LORE
	//     as for one summoned);
	//   7 close: none; the window is down (no stock's change is sent it).
	//   8 use: a u32 the merc's record id: a carried meal or grocer's drink
	//     eaten or drunk now, its effect on the merc (/merc use; petition
	//     3285).
	// Each is answered by OpcodeMercWindowResult and, done, the state.
	OpcodeMercWindowAsk GameOpcode = 0x7E73
	// OpcodeMercWindowState server to client: a u8 layout (the client's answer:
	// 1, or 2, which adds the record kind 4 below); a u8 of flags
	// (bit 0 open the window, bit 1 the hire is gone: close it); a u8 the
	// merc's slot; its name; a u8 class, a u8 race, a u8 level; five u32s, its
	// hit points and most, power and most, and AC; seven u32s, STR STA AGI DEX WIS INT CHA (its figures now
	// while it is out, its buffs among them; else as its row makes it); a u8
	// the records it holds at most (40); a u8 the count, and each record: a
	// u32 its id (0 an heirloom, which is only shown), a u8 its kind (0
	// carried, 1 worn, 2 an heirloom worn where it wears nothing of its own,
	// 3 the owner's potion stock: an alchemist's window's, its id the item's
	// id, its stack the stock's count; 4, layout 2's, carried and a meal or a
	// grocer's drink its owner may Use: ask 8; kind 0 in layout 1), then the record as 0x003B carries it
	// (ReadNetItem: its equip slot the worn slot, -1 carried). While the
	// window is open (from its open to ask 7) a brew or a throw's change to
	// the stock sends it again, at most every 5 s.
	OpcodeMercWindowState GameOpcode = 0x7E74
	// OpcodeMercWindowResult server to client, after each OpcodeMercWindowAsk
	// and OpcodeMercSpellsAsk: a u8 the opcode's low byte (0x73 or 0x76), a u8
	// the ask, a u8 1 done or 0 refused. Why a refusal is, and what was done,
	// comes as the chat line every client gets.
	OpcodeMercWindowResult GameOpcode = 0x7E75
	// OpcodeMercSpellsAsk client to server: a u8 the merc's slot (as
	// OpcodeMercWindowAsk's), a u8 the ask, then its fields:
	//   1 open: none; answered by OpcodeMercSpellsState with flag 1;
	//   2 set: a u8 the slot (0-9), a u32 the spell id (0 empties the slot); a
	//     spell on another slot moves; the first change of a merc with none
	//     set starts from its default ten;
	//   3 clear: every slot emptied (it casts nothing it does not slot);
	//   4 default: none set again (its whole book, as before the window);
	//   5 save, 6 load, 7 delete: a string, the name of a saved spell set of
	//     the merc's class (handlers/mercspellsets.go; 1-24 printable
	//     characters, any case): save keeps its ten under the name (over one
	//     of the name; 10 sets a class at most), load puts the set's ten on
	//     its slots, each spell it can cast (the rest left empty, the player
	//     told how many);
	//   8 rename: two strings, the set's name and its new one.
	// The merc casts only what its ten hold once they are set
	// (entity/mercloadout.go); a spell turned on in a PS2's Spells box goes on
	// the first empty slot, one turned off comes off its slot.
	OpcodeMercSpellsAsk GameOpcode = 0x7E76
	// OpcodeMercSpellsState server to client: a u8 layout (1); a u8 of flags
	// (bit 0 open the window, bit 1 the merc is not out: close it, bit 2 its
	// ten were set by its hirer, else they are its default); a u8 the merc's
	// slot; its name; a u8 class, a u8 level; a u8 the count, and each spell
	// of its book: the ability record as VIAbility::Read reads it (the
	// MemoryDump's: its display index its place in this list, valid 1 and slot
	// its slot 0-9 while on one, else 0 and -1, +0x14 1), then its use (a
	// string: "hit", "heal", "buff", "pet", "potion"...) and a u8 1 when its
	// menu turned it off; then ten u32s, the slots' spell ids (0 empty); then
	// the character's saved spell sets of the merc's class: a u8 the most a
	// class keeps (10), a u8 the count, and each set's name (a string) and ten
	// u32 spell ids. A client before the sets stops reading at the ten.
	OpcodeMercSpellsState GameOpcode = 0x7E77
)

// The regional weather (#1549, entity/weather.go, internal/weather), not
// retail, away from 0x7E2C-0x7E2F and the 0x7E6F-0x7E7A frontier. A PS2 has
// its rain and snow from the retail 0x00C5/0x00C7 alone and ignores these.
const (
	// OpcodeWeather is the offer, both ways, as OpcodePowerBars: the server
	// offers it (a u32, 1) once the player is in the world; a client that
	// draws the weather itself (vanilla, #1550) answers a u32, 1 to be sent
	// OpcodeWeatherData, 0 to stop.
	OpcodeWeather GameOpcode = 0x7E93

	// OpcodeWeatherData is the weather's timelines round the player, server
	// to client, little-endian (weather.EncodeData): u8 zones (<= 4: the
	// player's, then any other within 100 units), each: u8 world, u16 col,
	// u16 row, u8 timelines (0-3), each: u16 squares (bit (sz%4)*4 + (sx%4);
	// 0xFFFF a GM's), u32 revision, u32 seed, f32 wind_x, f32 wind_z, u8 n
	// (2-12), n phases of {i32 at_ms relative to this message, u8 kind (0
	// clear 1 rain 2 snow 3 sand 4 whiteout), u8 strength (s*255)}. Sent on
	// entry, a change of zone and a change of revision.
	OpcodeWeatherData GameOpcode = 0x7E94
)

// The dyers' colour picker (handlers/dyepicker.go; the owner, 2026-11-17:
// "lets upgrade the dyer NPCs to show a RGB color picker, add to client if
// needed. then we have any rgb combo"). A client that has a picker window
// (vanilla) is offered "Pick any colour..." beside the palette at the Equipment
// Dyer's, the Pet Groomer's and the Weapon Enchanter's colour questions; a PS2
// and an older client are never offered it and keep the palette. All
// little-endian; each message's first byte is its kind.
const (
	// OpcodeDyePicker is not retail, server to client. Kind 0
	// (DyePickerOffer), once the player is in the world: a u8, the newest
	// version the server speaks (1). Kind 1 (DyePickerOpen), a picker opened
	// for the player's choice of "Pick any colour...": u32 token (the answer's),
	// u8 target (0 the character's dye slots, 1 its pet's areas, 2 a held
	// weapon's aura), u8 flags (bit 0: the alpha may be chosen; else it is
	// FF), u32 the colour now (0xRRGGBBAA, red first; 0 none), u8 title length
	// and its UTF-8 bytes, u8 n and n u8 slots (target 0: chardyes' slots,
	// database.DyeChest...; 1: the pet's areas, 0 and 1; 2: the aura's place
	// in the live channel's auras, 9 the main hand's ... 12 the off hand's
	// second), for target 1 the pet as OpcodePetDyes has it (u32 id as the
	// client knows it, 0 not in view; u32 body; u32 area 1's and u32 area 2's
	// colours; u64 mask; u8 rule), then u8 n and n u32 palette colours (the
	// dyer's own). The client previews the colour on what the slots are and
	// sends OpcodeDyePickerAnswer. Kind 2 (DyePickerClose): u32 token, the
	// picker of that token closed by the server (a new question asked).
	OpcodeDyePicker GameOpcode = 0x7E95

	// OpcodeDyePickerAnswer is not retail, client to server. Kind 0: u8, the
	// version the client speaks (1; 0 stop): its answer to the offer, from
	// which it is offered the picker. Kind 1: u32 token, u32 colour
	// (0xRRGGBBAA): the colour chosen, applied as a palette choice is (the
	// player still near whoever asked, the slots as asked, the price paid).
	// Kind 2: u32 token, the picker cancelled.
	OpcodeDyePickerAnswer GameOpcode = 0x7E96
)

// Item links in chat, EQ1's: a player puts a link to one of its own items in a
// line, and whoever clicks it sees the item as the linker held it then
// (handlers/itemlinks.go; a GM's petition 1463, 2026-11-10). A PS2,
// and any client that does not take links, sees the item's name in the line,
// plain, the retail message byte for byte. All little-endian.
const (
	// OpcodeItemLinksOffer is not retail, both ways. Server to client at every
	// world entry: a u8, 1, the layout of OpcodeItemLinkLine and
	// OpcodeItemLinkRecord, then a u8, 1, the journal's quests link too
	// (petition 8916; an older client reads the layout alone). A PS2 ignores it (CLIENT's dispatcher has no case
	// above 0x1402 and no default) and never answers. Client to server: a u8,
	// 1 this client takes links (it is sent OpcodeItemLinkLine and may send
	// OpcodeItemLinkSay), 0 it does not (plain lines from then on); then a u8,
	// 1 quest links too (none: an older client, sent their words plain). Kept
	// on the session, through a keep
	// restart; a session that never answers takes none.
	OpcodeItemLinksOffer GameOpcode = 0x7E4F

	// OpcodeItemLinkSay is a typed line with links, client to server, sent by
	// a client that answered 1 in place of the retail chat message when the
	// line holds a link: u8 route (0 as 0x000B, routed by the line and then by
	// the chat mode; 1 as 0x0C01 sub 2, a shout; 2 as 0x0578 sub 12, the
	// guild's; any other dropped), u32 target (0x000B's; route 0 only), the
	// text as 0x000B carries it (u32 count of UTF-16 units, 1..1023, then the
	// units: the line as typed, each link's item name in its place), u8 link
	// count, then each link: u16 start, u16 length (UTF-16 units into the
	// text, at least 1), u8 list (0 the pack, worn items among it; 1 the
	// bank; 2 the quest journal), u32 key (the record's key as the client
	// files it, VIItemList::GetSlotId, as 0x003E sends it; for list 2, the
	// CRC-32 (IEEE) of the journal line's UTF-16LE units as the server sent
	// them). A link that does not
	// resolve to a record the sender holds is its plain text; past four in a
	// line the rest are plain text too.
	OpcodeItemLinkSay GameOpcode = 0x7E50

	// OpcodeItemLinkLine is a chat line with its links, server to a client
	// that answered 1, in place of the retail message it would get: u8 link
	// count (1..4), each link u16 start, u16 length (UTF-16 units into the
	// text the inner message carries, as that client shows it: after the
	// speaker's words and that hearer's profanity mask), u32 link id; then the
	// inner message whole, its u16 opcode first, exactly as a client without
	// links is sent it: 0x0A7A (a say), 0x0A7B (a shout, a tell and its echo,
	// a whisper, a raid's line), 0x069E (the group's) or 0x0468 sub 5 (the
	// guild's). A line without links is never wrapped.
	OpcodeItemLinkLine GameOpcode = 0x7E51

	// OpcodeItemLinkAsk is a client's "show me this link", client to server: a
	// u32 link id. Answered with OpcodeItemLinkRecord, from a session in the
	// world, at most 30 in 10 s a session.
	OpcodeItemLinkAsk GameOpcode = 0x7E52

	// OpcodeItemLinkRecord is a link's item or quest, server to the asker: u32
	// link id, u8 status (1 the item follows; 2 a quest's: its name and its
	// text, each a u32 count of UTF-16 units and the units (at most 127 and
	// 511); 0 no such link: never made, or expired an
	// hour after it was last linked), then for 1 the item as 0x003B's body
	// (the record as every record outside the MemoryDump goes: worn slot -1,
	// quick slot -1), its key the link id, as the linker held it when it was
	// linked. Nothing after the record.
	OpcodeItemLinkRecord GameOpcode = 0x7E53

	// OpcodeInspectOffer is not retail: a look at another player's worn gear
	// (Heirloom petition 4854; handlers/inspect.go), server to a client that
	// takes item links, a u8 1 after OpcodeItemLinksOffer at every world entry.
	// A client that shows an Inspect asks with OpcodeInspectAsk; nothing
	// answers the offer. A PS2 ignores it.
	OpcodeInspectOffer GameOpcode = 0x7ECA

	// OpcodeInspectAsk is a client's "show me this player's gear", client to
	// server: a u32, the player's id as the client sees it (as an invite
	// names one). Answered with OpcodeInspectGear, from a session in the
	// world that takes links; counted with OpcodeItemLinkAsk's asks.
	OpcodeInspectAsk GameOpcode = 0x7ECB

	// OpcodeInspectGear is the answer, server to the asker: u32 the id asked,
	// u8 status (1 the gear follows; 0 no player of that id in sight: not a
	// player, another world, farther than inspectReach, a hidden GM), then for
	// 1: u8 length and the player's name (UTF-8), u8 count, and each worn item
	// in its slot's order: u8 worn slot (0x003B's equip slot), u32 link id (an
	// item link, asked for with OpcodeItemLinkAsk as one in chat is), u8 length
	// and its name as a link names it (UTF-8).
	OpcodeInspectGear GameOpcode = 0x7ECC
)

// The profanity filter as a client's own setting (a GM's petition
// 1490, 2026-11-11: "Under options then interface add an option to turn the
// profanity filter on or off"). The filter itself is retail's 0x0045 and the
// server's (handlers/profanity.go): on at every login, masking what that one
// player hears. A client with the setting is told it may say so at world
// entry and answers with it; a PS2 ignores the offer, keeps the filter on and
// may still turn it over with 0x0045 (or /filter).
const (
	// OpcodeProfanityChoice is not retail, both ways. Server to client at
	// every world entry: a u8, 1, the layout. Client to server, at once and
	// whenever its setting changes: a u8, 0 off (lines as said, but a shout's
	// slurs: shoutLineFor), 2 Medium
	// (only racial slurs masked: petition 1625), any other (1, which an older
	// client sends for its On) High (every profane word masked); a wider
	// answer is read by its first byte. Nothing
	// is answered. The choice is the player's own (lineFor) and is kept
	// through a keep restart (entity.KeptPlayer). Only the profanity mask
	// turns: what a PS2 cannot be sent (consoletext.go) stays filtered for
	// every client.
	OpcodeProfanityChoice GameOpcode = 0x7E60

	// OpcodeCrashReportOffer is not retail: the server takes a client's crash
	// reports (handlers/crashreport.go), sent once the player is in the
	// world: a u32 version (1), then a u32, the most bytes of a report's text
	// it takes. A client that kept a report of a crash of its own (vanilla:
	// a panic's message and backtrace, its build and platform) sends each with
	// OpcodeCrashReport and lets it go at the server's OpcodeCrashReportFiled.
	// CLIENT has no such case, so a PS2 ignores the offer and sends nothing.
	OpcodeCrashReportOffer GameOpcode = 0x7E64
	// OpcodeCrashReport is a crash report, from a client the server offered
	// them (OpcodeCrashReportOffer): a u32 version (1), a u32 number of the
	// client's own for the report (the answer names it), a u32 byte count and
	// that many bytes of UTF-8 text, at most the offer's most. A report longer
	// than a DRDP piece (1,300 bytes) comes in pieces, put back together
	// (session/fragments.go). Each is filed as a petition, Bug Report / Crash.
	OpcodeCrashReport GameOpcode = 0x7E65
	// OpcodeCrashReportFiled is the server's answer to OpcodeCrashReport: the
	// u32 number the client gave it, then a u32, the petition it was filed as
	// (0: not kept, and not to be sent again). The client lets the report go
	// at any answer.
	OpcodeCrashReportFiled GameOpcode = 0x7E66
	// OpcodeDevice is not retail: which device a client is on, to tell a house's
	// players from one player's windows (handlers/boxdevices.go). The server
	// asks once the player is in the world, a u32 version (1) and a fixed 8-byte
	// tag; the client
	// answers a u32 version (1), 16 random bytes it made once and keeps with
	// its settings, nothing of the machine's own, and the tag. CLIENT has no such case, so a
	// PS2 ignores it.
	OpcodeDevice GameOpcode = 0x7E6A
	// OpcodeSelectInfo is not retail: a client that shows more of each character
	// at select (vanilla: its level, its mastery points, its race by name, its
	// class; and appearance options) is offered it after a session's first
	// character list. The offer is u32 1, and the reply is the supported version. A PS2
	// ignores the offer and is never sent OpcodeSelectInfoData.
	OpcodeSelectInfo GameOpcode = 0x7E67
	// OpcodeSelectInfoData is each character of the list a client that took
	// OpcodeSelectInfo was last sent, after every list and at its answer: a u8
	// version (1 or 2), a u16 count, then each character's u32 ServerID, u8 race (its
	// own, racedefs' id where the list sends its wire race), u8-counted race name
	// (racedefs' name; empty for a game race, which the client names itself),
	// u16 mastery points (spent and unspent), and a u8 count of the race option
	// rows Customize can re-choose, each row's u8-counted key. Version 2 appends
	// each character's u8 sex, u8 value count, and u8-counted keys with u32 values.
	OpcodeSelectInfoData GameOpcode = 0x7E68
)

// The game's own UI on a shard (world.vanilla_ui, handlers/vanillaui.go; the
// owner 2026-11-18: "in vanilla test shard lets disable all quality of life
// settings"). Not retail, away from every lane's range (0x7E97-0x7E9F left to
// the weather's and the dyes' neighbours).
const (
	// OpcodeVanillaUI is server to client only, and only to a client that
	// answered OpcodeBugReportOffer 1 (vanilla; a PS2 never does, so it is
	// never sent one): a u8 version (1), then a u32 of the client's own
	// additions this server turns off for the session (handlers.QoL* bits:
	// the map and minimap, the quest helper, a target's level, the DPS
	// meter, the number colours, the stat caps, others' power bars, the buff
	// window, the pet's effects, auto-cast and auto target). Sent at every
	// world entry where world.vanilla_ui is set; a server without it never
	// sends one, and the client keeps everything. An [OG] account's session
	// (world.og_accounts, handlers/ogaccount.go) is sent QoLOGOff: bits 12
	// to 14 too (the map and links locked, no mouse, no touch). Bit 15
	// (QoLFollowGroupOnly) goes to every vanilla session where
	// world.follow_any_player is false: follow takes group members only.
	OpcodeVanillaUI GameOpcode = 0x7EA0

	// OpcodeMailAttach is not retail: what a tell-gram carries, tunar and an
	// item (handlers/mailattach.go; the owner, 2026-11-19: "the mail system
	// should let players mail each other armor, tunar, etc."). Both ways, a
	// sub-op byte first. Server to client: 0 the offer (u8 version 1, u8 the
	// items a gram may carry, u32 the postage), sent with the mail forms'
	// offer when this server keeps grams; 2 what a gram carries (u32 its id,
	// u32 tunar, a zigzag count of records, each as 0x003B writes one, its
	// key its index, then u8 1 when it came back to its sender), after the
	// gram's 0x0D41 sub-op 3; 3 the inbox's marks (a zigzag count, each u32
	// a gram's id, u32 its tunar, u8 its records), after its sub-op 2; 4 a
	// take's answer (u32 the gram, u8 1 taken, 0 refused); 5 why a send was
	// refused (a wide line), before its 0x0D41 sub-op 1 (status 12). Client
	// to server: 0 the answer (u8 1: it shows and takes them); 1 a live send
	// with attachments (the live 0x0D01 sub-op 1's fields, then u32 tunar, a
	// zigzag count, each u32 a pack record's key and a zigzag count of it);
	// 4 take (u32 the gram). A client that never answered (a PS2) is told in
	// the gram's text that something is attached.
	OpcodeMailAttach GameOpcode = 0x7EA1
)

// The librarians' lore books (handlers/librarian.go, Heirloom petition 3831). Not
// retail, 0x7EA8-0x7EA9 (past the mail's 0x7EA1). A PS2 and a vanilla without the
// window ignore the offer and never answer: they read a book in the librarian's
// dialogue boxes, a page at a time.
const (
	// OpcodeLoreBooks is the window's offer, a u32 1, sent at the world entry
	// where the quality-of-life additions are on for the session (QoLOnFor). A
	// client that shows the window answers a u32, 1 to be sent it (0 not).
	OpcodeLoreBooks GameOpcode = 0x7EA8
	// OpcodeLoreBookData, server to client: a u8 version (1), then a u8 kind.
	// Kind 1, the shelf (a talk to a librarian opens it): u32 the librarian's
	// entity id as the client knows it, its name, a u16 count, then each book a
	// u32 id, its title, its author ("" none) and a u16 count of its pages.
	// Kind 2, a page (asked for): u32 the book's id, u16 the page (0-based),
	// u16 the book's count of pages and the page's text. Every text is a u16
	// byte count and UTF-8 (a page at most 1,100 bytes: one fragment).
	// Client to server: a u8 1, a u32 book id and a u16 page, a book off the
	// shelf last sent, answered while that librarian is in reach (else a line
	// in red).
	OpcodeLoreBookData GameOpcode = 0x7EA9
)

// [HC] Hardcore characters (world.hardcore, handlers/hardcore.go; the owner
// 2026-11-18: "lets add [HC] tag for characters. Hardcore mode chars stay dead
// and cannot respawn"). Not retail.
const (
	// OpcodeHardcore is offered once a session after its first character list
	// on a shard with world.hardcore: a u32, 1, both ways. A client that answers
	// 1 (vanilla) offers the choice on its create page, writes it after
	// 0x002B's fields (before the race options' block: 'H', a u8 version 1, a
	// u8 choice, 1 Hardcore), and is sent OpcodeHardcoreChars. A PS2 ignores
	// the offer; its characters are asked in the game (a question box).
	OpcodeHardcore GameOpcode = 0x7EB0
	// OpcodeHardcoreChars is each listed character's Hardcore state, after
	// every list and at the answer, to a client that took OpcodeHardcore: a u8
	// version (1), a u16 count, then each character's u32 ServerID, its plain
	// name (u8-counted UTF-8; the list's may carry a PS2's marks), a u8 of flags
	// (1 Hardcore, 2 fallen, 4 its choice is still to be asked in the game) and,
	// fallen, a u32 Unix time of the fall, a u8 level and a u16 of Combat
	// Mastery points then, and u8-counted killer and place.
	OpcodeHardcoreChars GameOpcode = 0x7EB1
	// OpcodeHardcoreFall is a client's own Hardcore character fallen, to a
	// client that took OpcodeHardcore: a u32 Unix time, u8-counted killer and
	// place, and a u16 of seconds until the server sends it to its login
	// (0x0777).
	OpcodeHardcoreFall GameOpcode = 0x7EB2
	// OpcodeNpcRoles is what the server knows of its NPCs that a client cannot
	// read off their names and flags, for vanilla's minimap colours (Heirloom
	// petition 3092; handlers/npcroles.go): server to client only, to a client
	// that answered OpcodeBugReportOffer (a PS2 never is), at that answer. A u8
	// version (1), a u8 of flags (1 the first part: forget what the last said;
	// 2 the last part), a u16 count, then each NPC: a u8 role (1 a spell
	// merchant), a u8 class (0-14 the class whose scrolls it sells most, 255
	// none), and its name (u8-counted UTF-8). A long list comes in parts.
	OpcodeNpcRoles GameOpcode = 0x7EE0
	// 0x7EE1 and 0x7EE2 are the group finder's (opcodes_party.go), 0x7EE4 and 0x7EE5 the
	// chess tables' (opcodes_chess.go)
)

// The spell visuals a client plays at once (handlers/extrafx.go,
// entity/extrafx.go; the user, 2026-12-06: "design fights with more particle
// effects ... where ps2 doesn't load it, and its not a lag fest", "default PC
// is 64 but they can turn it down to 24 and maybe increase it to 96").
// CLIENT's VISpellEffectSystem plays 24 at once from one pool of 2,000
// particles; a 25th is refused. Not retail, past the NPC roles' 0x7EE0.
const (
	// OpcodeSpellFXOffer is the server's offer, server to client once the
	// player is in the world, to a session the quality-of-life additions are
	// on for: a u8, the layout (1). A PS2 ignores it (CLIENT's dispatcher has
	// no case above 0x1402 and no default) and never answers.
	OpcodeSpellFXOffer GameOpcode = 0x7EE8
	// OpcodeSpellFXAnswer is a client's answer, client to server, at the offer
	// and whenever its Spell Effects setting changes: a u8, the visuals it
	// plays at once (24, the game's, to 96). A session that answered more than
	// 24 is sent the extra visuals a GM marked for such a client (a trigger's
	// PC-only visual step), at most as many a second as it has room for past
	// the game's 24; every other session (a PS2, an older build, a client at
	// 24) is sent none of them, its 0x00B1s as before.
	OpcodeSpellFXAnswer GameOpcode = 0x7EE9
)

// OpcodeCinderPool is the ground boundary of a Heroic Nagafen pool, sent reliably to its
// instance. The body is world (u8), instance and remaining milliseconds (u32 each).
// When time remains, four f32s follow: world x, y, z and the horizontal damage radius.
// Zero milliseconds clears the boundary for that instance. All numbers are little endian.
const OpcodeCinderPool GameOpcode = 0x7EC4

// OpcodeCutscene is a negotiated dungeon camera. Offer/answer: [0,version=1].
// All other messages start with kind, little-endian u32 instance and u32 ticket.
// S→C arm (1) adds the world byte. C→S ready (2) asks to start once loaded.
// S→C play (3) carries cutscene.Scene.Append. C→S finished/skip (4), S→C cancel (5).
// S→C arena music (6): the ids, then u8 world, u8 length and a track name (length 0: stop;
// entity/arenamusic.go). A client from before it drops the kind.
// S→C arena music preload (9): same body with the intro's ticket, sent before arm so the
// client can prepare the track during loading.
const OpcodeCutscene GameOpcode = 0x7EC5

// Optional dungeon HUD text over the camera channel. A client advertises
// version 1 with [DungeonAnnounceCap, 1] after the camera offer. A line is
// [DungeonAnnounceLine, world u8, instance u32, duration-ms u16, UTF-8 text].
const (
	DungeonAnnounceCap  byte = 7
	DungeonAnnounceLine byte = 8
	// After the camera offer, [10, 1] opts into the Named King's target buff.
	// Snapshot [11, instance u32, viewer's object id u32, world u8, stacks u8].
	// A count of zero clears the buff. No personal debuffs are needed.
	DungeonSacrificeCap byte = 10
	DungeonSacrifice    byte = 11
	IcetombFinaleCap    byte = 12
	IcetombFinale       byte = 13
)

// The bestiary (handlers/bestiary.go). Not retail, away from the other lanes' ranges
// (0x7EC0-0x7EC3 the group effects' and the creatures' debuffs, 0x7ED0-0x7ED2 another
// lane's, 0x7EF0 a test's unknown opcode).
const (
	// OpcodeBestiary is the bestiary's offer (Heirloom petition 3192: "some
	// type of bestiary that shows mobs you encounter and the zones they are
	// from"; handlers/bestiary.go): a u32 1, both ways, sent at the world entry
	// by a server that keeps one (a database) to a session the quality-of-life
	// additions are on for (not world.vanilla_ui, not an [OG] character). A
	// client that shows one (vanilla's Character > Bestiary) answers 1; a PS2
	// ignores it.
	OpcodeBestiary GameOpcode = 0x7EF4
	// OpcodeBestiaryData is a page of the bestiary. Client to server: a u16
	// page (0 the first), asked as the window opens and at each turn. Server
	// to client: a u8 version (1), a u16 page, a u16 count of pages, a u16 of
	// the kinds met, then a u8 count of rows, each a u8 style (0 a zone's
	// heading, 1 a kind) and two strings (u8 byte count, UTF-8): a heading's
	// zone and "", or a kind and what is known of it ("12 killed, first Nov
	// 3"). The kinds go by zone, then by name; a page holds bestiaryPageLines
	// rows, its zone's heading again at its top.
	OpcodeBestiaryData GameOpcode = 0x7EF5
	// Mercenary menu, offered only where world.mercs is on. Offer: u8 1,
	// answered with u8 1. Ask: u8 slot (1..3), u8 operation (0 read, 1 set).
	// Set adds two u32 halves of the hire timestamp, name8 expected name,
	// u8 field id and name8 value. State: u8 version, slot, hired count,
	// present flag, then (if present) two u32 hire halves, u32 entity id,
	// name8 name/class/race/status, u8 level, u8 field count. Each field:
	// u8 id/page/kind (page 0 overview, 1 build; kind 0 choice, 1 text),
	// name8 label/value, u8 option count and name8 options. No options on a
	// choice means read-only. All strings are u8 length-prefixed UTF-8.
	OpcodeMercMenuOffer GameOpcode = 0x7EFD
	OpcodeMercMenuAsk   GameOpcode = 0x7EFE
	OpcodeMercMenuState GameOpcode = 0x7EFF
)

// OpcodeRepairAll is an empty server offer at world entry. A client can answer
// with a single u8 1 to accept silent wear updates. A quote request also implies
// support. Client: u32 smith id to quote, plus u64 quoted cost to repair. Server
// answer: u32 smith id, u32 repairable count (max u32 if unavailable), u64 total
// cost. Silent 0x0060 updates end with a u8 1, as do all but the first in a repair.
const OpcodeRepairAll GameOpcode = 0x7ED3

// The guild list's window (handlers/guildfinder.go). Not retail. A PS2 and an
// older vanilla ignore the offer and never answer it: /guilds lists in chat.
const (
	// OpcodeGuildFinder is the window's offer, a u32 1, sent at the world entry.
	// A client that has the window answers with a u32, nonzero.
	OpcodeGuildFinder GameOpcode = 0x7E7C
	// OpcodeGuildFinderData, server to client, is a part of the list: a u8 version
	// (1), a u8 of flags (1 its first part, which empties the one kept; 2 its last;
	// 4 the window is to open), with the first a u8 of the player's standing (1 in
	// a guild, 2 an officer of it), its guild's name and message and a u8 (1 it
	// takes no applications), then a zigzag count and the rows, each a u8 of its
	// kind: 0 a guild (a u32 id, name, zigzag members and online, the master's
	// name, the message, a u8, 1 the player has applied) or 1, to an officer, an
	// applicant (a u32 character, name, zigzag level, the class's and the race's
	// names, a u8 (1 on), when it applied). Strings are a u32 count and the
	// bytes.
	//
	// Client to server: a u8, 1 the list, 2 apply and 3 take back (a u32 guild),
	// 4 accept and 5 decline (a u32 character), 6 the guild's message (a wide
	// string, "" clears it), 7 take applications (a u8, 1 yes). Each but 1 is
	// answered in chat and with the list again.
	OpcodeGuildFinderData GameOpcode = 0x7E7D
)

// The Board of Memories' window (handlers/memoryboard.go). Not retail. A PS2 and an
// older vanilla ignore the offer and never answer it: the board lists in its boxes.
const (
	// OpcodeMemoryBoard is the window's offer, a u32 1, sent at the world entry.
	// A client that shows it answers with a u32, nonzero to be shown it: 1 the
	// window alone, 3 its form to register in too (the bit 2).
	OpcodeMemoryBoard GameOpcode = 0x7ED8
	// OpcodeMemoryBoardData, server to client, is a part of the board's list: a u8
	// version (1), a u8 of flags (1 the list's first part, which empties the one
	// kept; 2 its last; 4 the window is to open, with the first alone), a zigzag
	// count, then for each row a zigzag id, the zigzag id of the row it is an alt of
	// (0 none), a u8 (1 the player's own), a u8 of how many accounts claim that
	// character on that server (255 at most), and four strings (as a who list's
	// name: a u32 count and the bytes): the name, the guild ("" none), the server
	// and the character here its player shows beside it ("" hidden). To a client
	// that shows the form, two more, their strings as the list's: a u8 2 opens it
	// (a zigzag id of the row an alt is for, 0 a main; that row's name, server and
	// guild, "" for a main; a zigzag count and the servers to choose from), and a
	// u8 3 answers it (why it was not taken, "" it was).
	//
	// Client to server: a u8, 1 the list asked for again (answered whole when the
	// board is in reach, else with an empty first and last part), 2 a letter (a
	// zigzag id of the row it is for, the wide subject and the wide text), or 3 the
	// form (the zigzag id it was opened with, then the name, the server and the
	// guild, "" none, as the list's strings). A letter is answered as the mail
	// answers a send (0x0D41 sub 1: 1 sent, 12 not), a refusal said in red before
	// it.
	OpcodeMemoryBoardData GameOpcode = 0x7ED9
)

// =============================================================================
// Game Version Constants
// =============================================================================

const (
	GameVersionEQOAFrontiers = 0x25
	GameVersionEQOAVanilla   = 0x12
	// GameVersionSandstormS2 is what a client running the reference server's S2 patch
	// reports on its SECOND session — the world-transfer / session-handoff one
	// that follows character select. S2 rewrites `li $v0, 18` to `li $v0, 19` at
	// CLIENT 0x00BC1EC8, in the outgoing write at 0x00BC1DCC, so the handshake
	// self-identifies as patched (S2 also appends two u32 fields there, which
	// the DiscVersion handler ignores — it reads only the leading byte).
	//
	// The first session still reports 0x12, so an unpatched and a patched client
	// are indistinguishable until after character select. Rejecting 0x13 answers
	// GameVersionUnknown and the client shows string 719, "We are updating the
	// game, please try again later." — which reads like a patch-server problem
	// and is not one.
	GameVersionSandstormS2 = 0x13
	// GameVersionSandstormS2Live is what the reference server's live S2 (October 2026)
	// sends instead: a u32 21, then its own identity fields
	// (claude-notes/sandstorm-s2-live-20261015.md); its world table is S2's
	// eight, with no hard-disk loader after it.
	GameVersionSandstormS2Live = 0x15
	GameVersionUnknown         = 0x00
)

// =============================================================================
// Session Opcodes
// =============================================================================

const (
	SessionOpcodeNewSession      int8 = 0x21
	SessionOpcodeCloseSession    int8 = 0x14
	SessionOpcodeContinueSession int8 = 0x01
)

// =============================================================================
// Bundle Opcodes
// =============================================================================

const (
	BundleOpcodeProcessAll              byte = 99
	BundleOpcodeProcessReport           byte = 35
	BundleOpcodeProcessMessages         byte = 32
	BundleOpcodeProcessMessageAndReport byte = 19
	BundleOpcodeNewProcessReport        byte = 3
	BundleOpcodeNewProcessMessages      byte = 0
)

// String returns the string representation of an opcode.
func (op GameOpcode) String() string {
	switch op {
	case OpcodeDiscVersion:
		return "DiscVersion"
	case OpcodeAuthenticate:
		return "Authenticate"
	case OpcodeAuthenticate2:
		return "Authenticate2"
	case OpcodeRandomName:
		return "RandomName"
	case OpcodeCharacterSelect:
		return "CharacterSelect"
	case OpcodeSelectedChar:
		return "SelectedChar"
	case OpcodeCreateCharacter:
		return "CreateCharacter"
	case OpcodeDelCharacter:
		return "DelCharacter"
	case OpcodeNameTaken:
		return "NameTaken"
	case OpcodeCharacterInWorld:
		return "CharacterInWorld"
	case OpcodeMemoryDump:
		return "MemoryDump"
	case OpcodeCreateCharFailed:
		return "CreateCharFailed"
	case OpcodeAbilityAdd:
		return "AbilityAdd"
	case OpcodeAbilitySlotMove:
		return "AbilitySlotMove"
	case OpcodeAbilityRemove:
		return "AbilityRemove"
	case OpcodeMoveLock:
		return "MoveLock"
	case OpcodeAbilitySetP14:
		return "AbilitySetP14"
	case OpcodeAbilityClearBar:
		return "AbilityClearBar"
	case OpcodeCharSelectNeedsFrontiers:
		return "CharSelectNeedsFrontiers"
	case OpcodeCharSelectAreaUnavailable:
		return "CharSelectAreaUnavailable"
	case OpcodeZoneUnavailableDC:
		return "ZoneUnavailableDC"
	case OpcodeAdminEjectDC:
		return "AdminEjectDC"
	case OpcodeServerUpdatingDC:
		return "ServerUpdatingDC"
	case OpcodeServerNotReadyDC:
		return "ServerNotReadyDC"
	case OpcodeGuildCommandFailed:
		return "GuildCommandFailed"
	case OpcodeZoneTransferInit:
		return "ZoneTransferInit"
	case OpcodeZoneTransferConfirm:
		return "ZoneTransferConfirm"
	case OpcodePlayerP44:
		return "PlayerP44"
	case OpcodeSummonPrompt:
		return "SummonPrompt"
	case OpcodeSwingOutOfReach:
		return "SwingOutOfReach"
	case OpcodeExpDebt:
		return "ExpDebt"
	case OpcodeLootTakeAll:
		return "LootTakeAll"
	case OpcodeCreateCharBadName:
		return "CreateCharBadName"
	case OpcodeForceDisconnect:
		return "ForceDisconnect"
	case OpcodeReplyName:
		return "ReplyName"
	case OpcodeTime:
		return "Time"
	case OpcodeGameServers:
		return "GameServers"
	case OpcodeBestEffortPing:
		return "BestEffortPing"
	case OpcodeExpansionFlags:
		return "ExpansionFlags"
	case OpcodeLiveFeatures:
		return "LiveFeatures"
	case OpcodeTeleport:
		return "Teleport"
	case OpcodeClientSayChat:
		return "ClientSayChat"
	case OpcodeClientShout:
		return "ClientShout"
	case OpcodeColoredChat:
		return "ColoredChat"
	case OpcodeClientMessage:
		return "ClientMessage"
	case OpcodeHotkeyChoice:
		return "HotkeyChoice"
	case OpcodeHotkeySet:
		return "HotkeySet"
	case OpcodeHotkeyDrop:
		return "HotkeyDrop"
	case OpcodeTarget:
		return "Target"
	case OpcodeTargetInformation:
		return "TargetInformation"
	case OpcodeAttack:
		return "Attack"
	case OpcodeEmoteWave:
		return "EmoteWave"
	case OpcodeEmoteBow:
		return "EmoteBow"
	case OpcodeEmotePoint:
		return "EmotePoint"
	case OpcodeEmoteCheer:
		return "EmoteCheer"
	case OpcodeInteract:
		return "Interact"
	case OpcodeDisconnectClient:
		return "DisconnectClient"
	case OpcodeGroupInvite:
		return "GroupInvite"
	case OpcodeCreateGroup:
		return "CreateGroup"
	case OpcodeGroupInviteReceived:
		return "GroupInviteReceived"
	case OpcodeWhoList:
		return "WhoList"
	case OpcodeWhoListResponse:
		return "WhoListResponse"
	case OpcodeLoot:
		return "Loot"
	case OpcodeGrantXP:
		return "GrantXP"
	case OpcodePlayerTunar:
		return "PlayerTunar"
	case OpcodeEquipItem:
		return "EquipItem"
	case OpcodeUnequipItem:
		return "UnequipItem"
	case OpcodeAddInvItem:
		return "AddInvItem"
	case OpcodeRemoveInvItem:
		return "RemoveInvItem"
	case OpcodeMerchantBuy:
		return "MerchantBuy"
	case OpcodeMerchantSell:
		return "MerchantSell"
	case OpcodeMerchantBox:
		return "MerchantBox"
	case OpcodeDialogueBox:
		return "DialogueBox"
	case OpcodeAddQuestLog:
		return "AddQuestLog"
	case OpcodeDeleteQuest:
		return "DeleteQuest"
	case OpcodeBankUI:
		return "BankUI"
	case OpcodeWeatherControl:
		return "WeatherControl"
	case OpcodeSkyboxWeather:
		return "SkyboxWeather"
	case OpcodeDuelRequest:
		return "DuelRequest"
	case OpcodeDuel:
		return "Duel"
	case OpcodeDuelWindow:
		return "DuelWindow"
	case OpcodeMailForm:
		return "MailForm"
	case OpcodeMailAttach:
		return "MailAttach"
	case OpcodeLoreBooks:
		return "LoreBooks"
	case OpcodeLoreBookData:
		return "LoreBookData"
	case OpcodeAuctionForm:
		return "AuctionForm"
	case OpcodeLFG:
		return "LFG"
	case OpcodeLFGResults:
		return "LFGResults"
	case OpcodeGroupShow:
		return "GroupShow"
	case OpcodeLiveLook:
		return "LiveLook"
	case OpcodeLiveLookInForce:
		return "LiveLookInForce"
	case OpcodeBugReportOffer:
		return "BugReportOffer"
	case OpcodeBugReportNote:
		return "BugReportNote"
	case OpcodeCrashReportOffer:
		return "CrashReportOffer"
	case OpcodeCrashReport:
		return "CrashReport"
	case OpcodeCrashReportFiled:
		return "CrashReportFiled"
	case OpcodeDevice:
		return "Device"
	case OpcodeSelectInfo:
		return "SelectInfo"
	case OpcodeSelectInfoData:
		return "SelectInfoData"
	case OpcodeMemberInvites:
		return "MemberInvites"
	case OpcodeRaidRosterOffer:
		return "RaidRosterOffer"
	case OpcodeRaidRosterAnswer:
		return "RaidRosterAnswer"
	case OpcodeRaidRoster:
		return "RaidRoster"
	case OpcodeCombatRecord:
		return "CombatRecord"
	case OpcodeCombatRecordData:
		return "CombatRecordData"
	case OpcodeFly:
		return "Fly"
	case OpcodeNoclip:
		return "Noclip"
	case OpcodeJump:
		return "Jump"
	case OpcodeCreationOffer:
		return "CreationOffer"
	case OpcodeCreationRaces:
		return "CreationRaces"
	case OpcodeServerWorlds:
		return "ServerWorlds"
	case OpcodeServerWorldsData:
		return "ServerWorldsData"
	case OpcodeServerWorldsChars:
		return "ServerWorldsChars"
	case OpcodeMercsOffer:
		return "MercsOffer"
	case OpcodeMercsData:
		return "MercsData"
	case OpcodeMercDismiss:
		return "MercDismiss"
	case OpcodeMercWindowOffer:
		return "MercWindowOffer"
	case OpcodeMercWindowAsk:
		return "MercWindowAsk"
	case OpcodeMercWindowState:
		return "MercWindowState"
	case OpcodeMercWindowResult:
		return "MercWindowResult"
	case OpcodeMercSpellsAsk:
		return "MercSpellsAsk"
	case OpcodeMercSpellsState:
		return "MercSpellsState"
	case OpcodeWeather:
		return "Weather"
	case OpcodeWeatherData:
		return "WeatherData"
	case OpcodeGroupRegOffer:
		return "GroupRegOffer"
	case OpcodeGroupRegState:
		return "GroupRegState"
	case OpcodeGroupInvitesSetting:
		return "GroupInvitesSetting"

	case OpcodeCapes:
		return "Capes"
	case OpcodeCapesInView:
		return "CapesInView"
	case OpcodeCapesList:
		return "CapesList"
	case OpcodePetEffects:
		return "PetEffects"
	case OpcodePetEffectsData:
		return "PetEffectsData"
	case OpcodeRaceOptions:
		return "RaceOptions"
	case OpcodeRaceOptionsData:
		return "RaceOptionsData"
	case OpcodeRaceLooks:
		return "RaceLooks"
	case OpcodeNoCollideList:
		return "NoCollideList"
	case OpcodeFactionPage:
		return "FactionPage"
	case OpcodeClientFaction:
		return "ClientFaction"
	case OpcodeFactionMessages:
		return "FactionMessages"
	case OpcodeEntityView:
		return "EntityView"
	case OpcodePowerBars:
		return "PowerBars"
	case OpcodePowerBarsData:
		return "PowerBarsData"
	case OpcodeQuestMarkers:
		return "QuestMarkers"
	case OpcodeQuestProgress:
		return "QuestProgress"
	case OpcodeQuestProgressData:
		return "QuestProgressData"
	case OpcodeQuestMarkersData:
		return "QuestMarkersData"
	case OpcodeGMTriggers:
		return "GMTriggers"
	case OpcodeGMTriggersData:
		return "GMTriggersData"
	case OpcodeGMTriggerList:
		return "GMTriggerList"
	case OpcodeGMTriggerFire:
		return "GMTriggerFire"
	case OpcodeNumberTagsOffer:
		return "NumberTagsOffer"
	case OpcodeNumberTagsAnswer:
		return "NumberTagsAnswer"
	case OpcodeRaidOffer:
		return "RaidOffer"
	case OpcodeRaidAnswer:
		return "RaidAnswer"
	case OpcodeRaidState:
		return "RaidState"
	case OpcodeRaidRoll:
		return "RaidRoll"
	case OpcodeRaidRollChoice:
		return "RaidRollChoice"
	case OpcodeRaidMasterLoot:
		return "RaidMasterLoot"
	case OpcodeRaidCommand:
		return "RaidCommand"
	case OpcodeBuffWindow:
		return "BuffWindow"
	case OpcodeBuffWindowData:
		return "BuffWindowData"
	case OpcodeBuffRemove:
		return "BuffRemove"
	case OpcodeGroupEffects:
		return "GroupEffects"
	case OpcodeGroupEffectsData:
		return "GroupEffectsData"
	case OpcodeNPCDebuffs:
		return "NPCDebuffs"
	case OpcodeNPCDebuffsData:
		return "NPCDebuffsData"
	case OpcodeReadyCheckOffer:
		return "ReadyCheckOffer"
	case OpcodeReadyCheckAnswer:
		return "ReadyCheckAnswer"
	case OpcodeReadyCheck:
		return "ReadyCheck"
	case OpcodeReadyCheckReply:
		return "ReadyCheckReply"
	case OpcodeDPSMeterOffer:
		return "DPSMeterOffer"
	case OpcodeHardcore:
		return "Hardcore"
	case OpcodeHardcoreChars:
		return "HardcoreChars"
	case OpcodeHardcoreFall:
		return "HardcoreFall"
	case OpcodeAccountSettings:
		return "AccountSettings"
	case OpcodeNpcRoles:
		return "NpcRoles"
	case OpcodeVanillaUI:
		return "VanillaUI"
	case OpcodeConLevelOffer:
		return "ConLevelOffer"
	case OpcodeDialogRoom:
		return "DialogRoom"
	case OpcodeDPSMeterAnswer:
		return "DPSMeterAnswer"
	case OpcodeDPSMeterData:
		return "DPSMeterData"
	case OpcodeDPSMeterReset:
		return "DPSMeterReset"
	case OpcodeMapTravel:
		return "MapTravel"
	case OpcodeMapTravelTo:
		return "MapTravelTo"
	case OpcodeNPCTintsOffer:
		return "NPCTintsOffer"
	case OpcodeNPCTintsAnswer:
		return "NPCTintsAnswer"
	case OpcodeNPCTints:
		return "NPCTints"
	case OpcodeCraps:
		return "Craps"
	case OpcodeCrapsData:
		return "CrapsData"
	case OpcodeParty:
		return "Party"
	case OpcodePartyData:
		return "PartyData"
	case OpcodeDecorLightsOffer:
		return "DecorLightsOffer"
	case OpcodeDecorLightsAnswer:
		return "DecorLightsAnswer"
	case OpcodeDecorLights:
		return "DecorLights"
	case OpcodeRide:
		return "Ride"
	case OpcodeStatFigures:
		return "StatFigures"
	case OpcodeFactionTrackOffer:
		return "FactionTrackOffer"
	case OpcodeFactionTrackAnswer:
		return "FactionTrackAnswer"
	case OpcodeFactionTrackData:
		return "FactionTrackData"
	case OpcodeMailStatus:
		return "MailStatus"
	case OpcodeGuildFinder:
		return "GuildFinder"
	case OpcodeGuildFinderData:
		return "GuildFinderData"
	case OpcodeTutorial:
		return "Tutorial"
	case OpcodeGroupFinder:
		return "GroupFinder"
	case OpcodeGroupFinderData:
		return "GroupFinderData"
	case OpcodeMemoryBoard:
		return "MemoryBoard"
	case OpcodeMemoryBoardData:
		return "MemoryBoardData"
	case OpcodeSurnameOffer:
		return "SurnameOffer"
	case OpcodeSurnames:
		return "Surnames"
	case OpcodeStatFiguresData:
		return "StatFiguresData"
	case OpcodePetDyesOffer:
		return "PetDyesOffer"
	case OpcodePetDyesAnswer:
		return "PetDyesAnswer"
	case OpcodePetDyes:
		return "PetDyes"
	case OpcodeItemLinksOffer:
		return "ItemLinksOffer"
	case OpcodeItemLinkSay:
		return "ItemLinkSay"
	case OpcodeItemLinkLine:
		return "ItemLinkLine"
	case OpcodeItemLinkAsk:
		return "ItemLinkAsk"
	case OpcodeItemLinkRecord:
		return "ItemLinkRecord"
	case OpcodeInspectOffer:
		return "InspectOffer"
	case OpcodeInspectAsk:
		return "InspectAsk"
	case OpcodeInspectGear:
		return "InspectGear"
	default:
		return "Unknown"
	}
}
