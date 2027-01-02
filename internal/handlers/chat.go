package handlers

import (
	"fmt"
	"log"
	"math"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/eqoa/pkg/pkg/buffer"
	"github.com/eqoa/server/internal/database"
	"github.com/eqoa/server/internal/entity"
	"github.com/eqoa/server/internal/protocol"
	"github.com/eqoa/server/internal/session"
	"github.com/eqoa/server/internal/shardchat"
	"github.com/eqoa/server/internal/skyisles"
)

// Chat, as a PS2 sends it and expects it back.
//
// The client keeps a chat MODE, VIClient+0x382E4: GroupChanged (0x00BD9B48 [V])
// stores it, sends it as 0x000E and prints "Chat Mode: <mode>." (words
// 595-599). Plain typed text goes out in that mode: 0x000B in say, whisper and
// group, 0x0C01 sub 2 in shout, 0x0578 sub 12 in guild. A /command sets the
// mode for one line and restores it (/g: 0x000E{2}, 0x000B, 0x000E{kept}).
// A tell has no mode: /t and /tell send the WHOLE typed line as 0x000B, and /r
// sends "/t <the 0x07A3 name> <text>" the same way (the chat-line parser
// func_00BCFE78 [A]; claude-notes/go-client-egress-pass-20261016/senders.md
// section 3). So the server routes 0x000B by the line first, then by the mode
// the sender's last 0x000E named.
const (
	ChatModeSay     byte = 0
	ChatModeWhisper byte = 1
	ChatModeGroup   byte = 2
	ChatModeShout   byte = 3
	ChatModeGuild   byte = 4
	// ChatModeLFG is no mode of the PS2's: the Rust client's, whose plain text
	// (0x000B) goes to the LFG channel while it is set (lfgchannel.go)
	ChatModeLFG byte = 5
	// ChatModeZone is the Rust client's too: the Zone channel (zonechat.go)
	ChatModeZone byte = 6
)

// sayRadius is how far a say carries (the C# reference's SayChat.Radius).
const sayRadius = 200.0

// Tell colour, 0x0A7B: no capture holds a tell, so it is a choice [P].
const tellR, tellG, tellB = 0xFF, 0x7F, 0xFF

// ChatHandler handles chat-related messages.
type ChatHandler struct {
	sessionManager *session.Manager
	gameWorld      *entity.World
	shards         *shardchat.Chat
	tellMu         sync.Mutex // queue a received tell alongside its reply name

	// diceAt is when each character last rolled the Rolling Dice (roll.go)
	diceMu sync.Mutex
	diceAt map[uint32]time.Time

	// pizzaSeen is each character's last /pizza: when, and which fact (pizza.go)
	pizzaMu   sync.Mutex
	pizzaSeen map[uint32]pizzaShown

	mu    sync.Mutex
	modes map[entity.EntityID]byte // each player's last 0x000E

	access accessLevels // the accounts' acctlevel: who is a GM (devcmds.go)

	// where a GM's level and purse are kept, and #template (devcmds.go)
	progress progressStore
	purse    purseStore
	template func(sess *session.Session, own bool) ([]string, error)
	mastery  masteryStore         // #grantcm's (mastery.go)
	cm       *ClassMasteryHandler // #cm's and #cmreset's (classmastery.go)
	resets   resetStore           // #rst_mastr's, #rst_both's, #banktunar's rows (gmresets.go)

	visuals spellVisualStore // #fx's and #spellfx's spells (spellfx.go)

	fishing *FishingHandler // /fish (fishing.go)
	craft   *CraftHandler   // #craftskill's and #craftlearn's (craft.go)

	gm gmChannel // the GM's TEST menu (gmchannel.go)

	dyes     dyeStore     // #dye's (dye.go)
	vampires vampireStore // #vampire's (vampirecmd.go)

	// #reward's record and its audit log (reward.go)
	rewards     rewardStore
	rewardAudit rewardAuditor
	// #makeguild's guilds and audit log (guildgm.go)
	guildGM    *GuildHandler
	guildAudit rewardAuditor

	// announces is the GMs' announcement at login, #announce's (loginannounce.go)
	announces *LoginAnnounces
	// contentDB is where #content's packs are; contentAsks what it asked each
	// account to confirm (contentcommand.go; under mu)
	contentDB   *database.SQLiteDB
	contentAsks map[int]contentAsking

	// safe is where /testinvis keeps a player's safe mode (safemode.go)
	safe safeModeStore
	// quickChat is where /quickchat reset deletes a character's sets (quickchat.go)
	quickChat quickChatStore
	// hideMercs is where /hide mercs is kept (hidemercs.go)
	hideMercs mercsHiddenStore
	// hideGMTag is where /hide gmtag is kept (hidegmtag.go)
	hideGMTag gmTagHiddenStore
	// prefarm is where /prefarm is kept (prefarm.go)
	prefarm prefarmStore
	// noAggro is where a GM's Safe Mode / #aggro off is kept (gmnoaggro.go)
	noAggro gmNoAggroStore
	// welcome is /tutorial's box (welcome.go); nil: no guide
	welcome *WelcomeGuide

	support *SupportHandler // /bug's (bugreport.go)
	portals *GMPortals      // /markportal's (gmportal.go)

	camps campTools // /mark's, /camp's and /path's (gmcamps.go)

	mutes    chatMutes    // #mute's, #hardmute's, #muteall's and #unmute's (chatmute.go)
	suspends suspendStore // #suspend's (suspend.go)
	shouts   shoutLimits  // Slagbreath's shout limit (shoutlimit.go)
	lfg      lfgChannel   // /l's channel, LFG (lfgchannel.go)
	zone     lfgChannel   // the same of /zone's channel, Zone (zonechat.go)

	campfix campfixReports // the players' camp reports, /campfix's (campfix.go)
	reviews testerReviews  // the open reviews of the testers' suggestions (testerreview.go)
	// mercs and familiars are /merc's and /familiar's (merc.go, familiar.go)
	mercs     *Mercs
	memories  *MemoryBoard // the line the Board of Memories waits for (memoryboard.go)
	familiars *Familiars

	// raid is the raid's handler: its loot's rolls and master looter (raidcmds.go)
	raid *RaidHandler
	// raidBossList is where #raidboss reads its bosses (raidbosscmd.go); nil:
	// it lists by the raid loot's rule
	raidBossList raidBossListStore

	portal *Portal // the name typed for a Summoning Portal (summonportal.go)

	// links are the item links made in chat lines, linkRows where a linked
	// record is read, and guildChat the guild handler's chat, where a line
	// with links said to the guild goes (itemlinks.go)
	links     *ItemLinks
	linkRows  itemLinkRows
	guildChat func(sess *session.Session, p *entity.Player, line chatText)
	// marks are the Heirloom Marks: /marks, /relive, #hotzone (marks.go); nil none
	marks *HeirloomMarks
}

// NewChatHandler creates a new chat handler.
func NewChatHandler(sessionMgr *session.Manager) *ChatHandler {
	return &ChatHandler{sessionManager: sessionMgr, modes: make(map[entity.EntityID]byte), links: NewItemLinks()}
}

// SetGameWorld sets the game world reference (called after world init).
func (h *ChatHandler) SetGameWorld(gw *entity.World) {
	h.gameWorld = gw
}

// RegisterHandlers registers chat handlers with the registry.
func (h *ChatHandler) RegisterHandlers(r *Registry) {
	r.Register(protocol.OpcodeClientSayChat, h.HandleSayChat)
	r.Register(protocol.OpcodeClientShout, h.HandleShoutChat)
	r.Register(protocol.OpcodeChangeChatMode, h.HandleChangeChatMode)
	r.Register(protocol.OpcodeProfanityFilter, h.HandleProfanityFilter)
	r.Register(protocol.OpcodeProfanityChoice, h.HandleProfanityChoice)
	r.Register(protocol.OpcodeRollRequest, h.HandleRollRequest) // roll.go: the L2 menu's roll
	// item links (itemlinks.go): the offer's answer, a line with links, a click
	r.Register(protocol.OpcodeItemLinksOffer, h.HandleItemLinksAnswer)
	r.Register(protocol.OpcodeItemLinkSay, h.HandleItemLinkSay)
	r.Register(protocol.OpcodeItemLinkAsk, h.HandleItemLinkAsk)
	r.Register(protocol.OpcodeInspectAsk, h.HandleInspectAsk)
}

// chatMode is the mode p's last 0x000E named, say before any.
func (h *ChatHandler) chatMode(p *entity.Player) byte {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.modes[p.ServerID]
}

// HandleChangeChatMode is 0x000E: GroupChanged's SendOpcodeByte(14, mode).
// Every world entry sends the kept mode again, so it is kept per character.
func (h *ChatHandler) HandleChangeChatMode(sess *session.Session, msg *protocol.Message) error {
	data := msg.Data()
	if len(data) < 1 || h.gameWorld == nil {
		return nil
	}
	mode := data[0]
	player := h.gameWorld.SessionPlayer(sess)
	if player == nil {
		return nil
	}
	h.mu.Lock()
	h.modes[player.ServerID] = mode
	h.mu.Unlock()
	h.portal.ModeChanged(player)   // a line right after it is a /command's (summonportal.go)
	h.mercs.ModeChanged(player)    // and no team's name (mercteam.go)
	h.memories.ModeChanged(player) // nor the Board of Memories' (memoryboard.go)
	log.Printf("ChangeChatMode: %s mode=%d", player.Name, mode)
	return nil
}

// readChatLine reads 0x000B: func_00BE6188(11, text, m_target) [A], a wide
// string (u32 count of UTF-16 units, then the units) and the sender's target,
// a raw u32 (0xFFFFFFFF for none; absent from an old client). CLIENT sends no
// line of 128 units or more; anything past 1023 is refused here.
func readChatLine(data []byte) (text string, target uint32, ok bool) {
	reader := buffer.NewReader(data)
	n, err := reader.ReadInt32()
	if err != nil || n <= 0 || n > 1023 {
		return "", 0, false
	}
	text, err = reader.ReadStringUnicode(int(n))
	if err != nil {
		return "", 0, false
	}
	target = 0xFFFFFFFF
	if t, err := reader.ReadUint32(); err == nil {
		target = t
	}
	return text, target, true
}

// HandleSayChat is 0x000B: a typed line (typedLine).
func (h *ChatHandler) HandleSayChat(sess *session.Session, msg *protocol.Message) error {
	message, target, ok := readChatLine(msg.Data())
	if !ok || h.gameWorld == nil {
		return nil
	}

	player := h.gameWorld.SessionPlayer(sess)
	if player == nil {
		log.Printf("SayChat: sender has no player entity, playerObjectID=%d", sess.PlayerObjectID())
		return nil
	}
	h.typedLine(sess, player, plainText(message), target)
	return nil
}

// typedLine is a typed line, 0x000B's or OpcodeItemLinkSay's route 0 with its
// links (itemlinks.go). Server commands first (/hddsetup and the GM's #), then
// a tell, then any other /command, then the sender's mode. Every command takes
// the line's text alone; what is said (a tell's body, the mode's line) carries
// its links.
func (h *ChatHandler) typedLine(sess *session.Session, player *entity.Player, line chatText, target uint32) {
	message := line.text

	// /afk (or #afk, a PS2's "/t afk"): the away tag; any other line from an
	// away player ends it, and goes on (afk.go)
	if h.afkTyped(sess, message) {
		return
	}

	// /hddsetup, for players who reach for the slash. The PS2 client eats most
	// /-commands locally, so this only ever fires when it forwards one as plain
	// chat — which costs nothing to support and saves explaining why the
	// spelling everyone tries is the one that does not work.
	if strings.HasPrefix(strings.ToLower(message), "/hddsetup") {
		hddSetupCommand(sess, player, strings.TrimSpace(message[len("/hddsetup"):]),
			func(t string) { h.gmReply(sess, t) }, hddChatConfirmHint)
		return
	}

	// /filter (or /profanity): the profanity filter turned over, everyone's
	// (profanity.go). The game's own toggle, action 0x0B052000, is in no
	// menu of the retail client, so a player had no way to it.
	if word, _, _ := strings.Cut(strings.ToLower(message), " "); word == "/filter" || word == "/profanity" {
		h.HandleProfanityFilter(sess, nil)
		return
	}

	// /fish (or #fish): a fishing session with the pole in the hand, everyone's
	// (fishing.go). A PS2 keeps an unknown /command to itself, so this comes
	// only from a client that forwards it; a PS2 uses the pole from a quick
	// slot instead.
	if word, _, _ := strings.Cut(strings.ToLower(message), " "); (word == "/fish" || word == "#fish") && h.fishing != nil {
		h.fishing.StartFishing(sess)
		return
	}

	// "/tan ?" (or "#tan ?"): the commands that begin with it (cmdsearch.go)
	if h.commandSearch(sess, message) {
		return
	}

	// /duel (duel.go): everyone's, from a client that forwards it (a PS2
	// keeps an unknown /command to itself and challenges by "/tell <name>
	// duel" instead, below)
	if word, rest, _ := strings.Cut(message, " "); strings.EqualFold(word, "/duel") {
		duelCommand(h.gameWorld, sess, rest, target)
		return
	}

	// the guild list and applications, /guilds, /apply ... (guildfinder.go), everyone's;
	// a PS2 keeps an unknown /command to itself, so its player types "#guilds", which
	// goes out as chat, or "/t guilds" (below)
	if word, rest, _ := strings.Cut(message, " "); h.guildGM != nil && len(word) > 1 && (word[0] == '/' || word[0] == '#') && guildCommandWords[strings.ToLower(word[1:])] {
		h.guildGM.FinderCommand(sess, player, strings.ToLower(word[1:]), rest)
		return
	}

	// the raid's commands, /raid and /raidaoe (a group's raid flag, entity/raidflag.go)
	// among them, and /help, /invite, /target and /tar, everyone's (raidcmds.go; a PS2's
	// "/t <word>" spellings are below)
	if h.raidLine(sess, player, message, target) {
		return
	}

	// /pvp (or #pvp; a PS2's is "/t pvp", below): the PvP flag, everyone's, where
	// world.pvp allows it (pvp.go)
	if word, rest, _ := strings.Cut(message, " "); strings.EqualFold(word, "/pvp") || strings.EqualFold(word, "#pvp") {
		pvpCommand(h.gameWorld, sess, rest, time.Now())
		return
	}

	// /ctf (or #ctf; a PS2's is "/t ctf", below): capture the flag's arena, its sign-up and
	// its leave, everyone's (ctf.go)
	if word, rest, _ := strings.Cut(message, " "); strings.EqualFold(word, "/ctf") || strings.EqualFold(word, "#ctf") {
		if h.isGM(sess) && arenaGMCommand(h.gameWorld, entity.GameCTF, "#ctf", sess, rest) {
			return // a GM's start, stop, time or teams (siege.go)
		}
		ctfCommand(h.gameWorld, sess, rest)
		return
	}

	// /dungeon (or #dungeon; a PS2's is "/t dungeon", below): the instanced dungeons, everyone's (dungeons.go)
	if word, rest, _ := strings.Cut(message, " "); strings.EqualFold(word, "/dungeon") || strings.EqualFold(word, "#dungeon") {
		dungeonCommand(h.gameWorld, sess, rest)
		return
	}
	// /addinstance and /removeinstance [name] [dungeon] (petition 1879; a PS2's "/t addinstance Bob", below)
	if word, rest, _ := strings.Cut(message, " "); dungeonMemberWord(word) != "" {
		dungeonCommand(h.gameWorld, sess, dungeonMemberWord(word)+" "+rest)
		return
	}

	// /siege (or #siege; a PS2's is "/t siege", below): the siege of Zentar's Keep, its sign-up
	// and its leave, everyone's; a GM's start, stop, time and teams (siege.go)
	if word, rest, _ := strings.Cut(message, " "); strings.EqualFold(word, "/siege") || strings.EqualFold(word, "#siege") {
		if h.isGM(sess) && arenaGMCommand(h.gameWorld, entity.GameSiege, "#siege", sess, rest) {
			return
		}
		siegeCommand(h.gameWorld, sess, rest)
		return
	}

	// /home (or #home; a PS2's is "/t home", below): the players' homes, everyone's (homes.go)
	if word, rest, _ := strings.Cut(message, " "); strings.EqualFold(word, "/home") || strings.EqualFold(word, "#home") {
		homeCommand(h.gameWorld, sess, rest)
		return
	}

	// /lfg (or #lfg) on|off: the live group search's registration (lfg.go),
	// everyone's. The live client sends 0x0801 for its own /lfg; vanilla
	// forwards the line; a PS2 keeps an unknown /command to itself, so its
	// player types "#lfg on", which goes out as chat
	if word, rest, _ := strings.Cut(message, " "); strings.EqualFold(word, "/lfg") || strings.EqualFold(word, "#lfg") {
		lfgCommand(h.gameWorld, sess, strings.ToLower(word), rest)
		return
	}

	// /l (or #l; a PS2's is "/t l", below): the LFG channel, everyone's (lfgchannel.go)
	if word, rest, _ := strings.Cut(message, " "); strings.EqualFold(word, "/l") || strings.EqualFold(word, "#l") {
		h.lfgLine(sess, player, line.tail(strings.TrimLeft(rest, " ")))
		return
	}

	// /zone (or #zone; a PS2's is "/t zone", below): the Zone channel, everyone's (zonechat.go)
	if word, rest, _ := strings.Cut(message, " "); strings.EqualFold(word, "/zone") || strings.EqualFold(word, "#zone") {
		h.zoneLine(sess, player, line.tail(strings.TrimLeft(rest, " ")))
		return
	}

	// /roll (or /random; #roll, #random from a PS2, which keeps an unknown
	// /command to itself): a random number for everyone in say range,
	// everyone's (roll.go)
	if word, rest, _ := strings.Cut(message, " "); isRollWord(word) {
		h.roll(sess, player, strings.Fields(rest))
		return
	}

	// /bug (or #bug from a PS2, which keeps an unknown /command to itself):
	// a bug report on the spot, everyone's (bugreport.go)
	if word, rest, _ := strings.Cut(message, " "); strings.EqualFold(word, "/bug") || strings.EqualFold(word, "#bug") {
		if h.support != nil {
			h.support.ChatReport(sess, player, rest)
		} else {
			SendErrorMessage(sess, "This server keeps no reports.")
		}
		return
	}
	// /petition (or #petition): a player reported or a GM asked for help, everyone's,
	// the muted too (petitioncmd.go)
	if word, rest, _ := strings.Cut(message, " "); strings.EqualFold(word, "/petition") || strings.EqualFold(word, "#petition") {
		h.petitionCommand(sess, player, rest)
		return
	}
	// /feature (or #feature): a feature request on the spot, apart from the
	// bugs (petition 1841; bugreport.go)
	if word, rest, _ := strings.Cut(message, " "); strings.EqualFold(word, "/feature") || strings.EqualFold(word, "#feature") {
		if h.support != nil {
			h.support.ChatFeature(sess, player, rest)
		} else {
			SendErrorMessage(sess, "This server keeps no reports.")
		}
		return
	}

	// /who (or #who; a PS2's is "/t who", below): who is in the world, everyone's (the user,
	// 2026-11-07: "lets allow anyone to use /who"). A GM's #who still says where each stands
	if word, _, _ := strings.Cut(message, " "); (strings.EqualFold(word, "/who") || strings.EqualFold(word, "#who")) && !h.isGM(sess) {
		h.whoList(sess)
		return
	}

	// /stuck (or #stuck; a PS2's is "/t stuck", below): home, as a gate sends its caster,
	// everyone's (entity/stuck.go)
	if word, _, _ := strings.Cut(message, " "); strings.EqualFold(word, "/stuck") || strings.EqualFold(word, "#stuck") {
		stuckCommand(h.gameWorld, sess)
		return
	}

	// /campfix (or #campfix; a PS2's "/t campfix"): a camp report, everyone's, and
	// /mark, /markadd and /markremove (# and /t too) while its sender has one open
	// (campfix.go), ahead of the GM's # commands and the tells. With none open a GM's
	// /mark and #mark are its own (gmcamps.go, below), "/t mark bob" is a tell, and
	// any other mark is told to open a report first.
	if cmd, rest, tell, ok := campfixLine(message); ok && h.campfixRoute(sess, player, cmd, rest, tell) {
		return
	}

	// /testinvis (or #testinvis; a PS2's is "/t testinvis", below): safe mode, no
	// creature attacks on sight, everyone's (safemode.go)
	if word, rest, _ := strings.Cut(message, " "); (strings.EqualFold(word, "/"+testInvisWord) || strings.EqualFold(word, "#"+testInvisWord)) && strings.TrimSpace(rest) == "" {
		h.testInvisCommand(sess, player)
		return
	}
	// /quickchat [reset] (or #quickchat; a PS2's is "/t quickchat reset", below):
	// a player's own quick chat back to the defaults (quickchat.go)
	if word, rest, _ := strings.Cut(message, " "); strings.EqualFold(word, "/"+quickChatWord) || strings.EqualFold(word, "#"+quickChatWord) {
		h.quickChatCommand(sess, player, rest)
		return
	}

	// /played (or #played; a PS2's is "/t played", below): the character's whole
	// time in the world, everyone's (playtime.go)
	if word, rest, _ := strings.Cut(message, " "); (strings.EqualFold(word, "/"+playedWord) || strings.EqualFold(word, "#"+playedWord)) && strings.TrimSpace(rest) == "" {
		h.playedCommand(sess, player)
		return
	}

	// /con (or #con; a PS2's is "/t con", below): the target's level, everyone's,
	// where world.con_level is on (conlevel.go)
	if word, rest, _ := strings.Cut(message, " "); ConLevelOnFor(sess) && conLine(word, rest) {
		conCommand(h.gameWorld, sess, player)
		return
	}

	// /hide mercs and /show mercs (or #hide mercs, #show mercs; a PS2's is "/t hide
	// mercs", below): other players' mercenaries out of the player's own view or
	// back, everyone's (hidemercs.go)
	if word, rest, _ := strings.Cut(message, " "); word != "" {
		if hide, ok := hideMercsLine(word, rest); ok {
			h.hideMercsCommand(sess, player, hide)
			return
		}
		if hide, ok := hideGMTagLine(word, rest); ok { // a GM's [GM] tag (hidegmtag.go)
			h.hideGMTagCommand(sess, player, hide)
			return
		}
	}

	// /prefarm [on|off] (or #prefarm; a PS2's is "/t prefarm ...", below): quest items
	// dropped ahead on the player's kills, or not, everyone's (prefarm.go)
	if word, rest, _ := strings.Cut(message, " "); word != "" {
		if arg, ok := prefarmLine(word, rest); ok {
			h.prefarmCommand(sess, player, arg)
			return
		}
	}

	// /anon [on|off] (or #anon; a PS2's is "/t anon", below): no inspect of the player,
	// and no place on buddy lists, everyone's (anon.go)
	if word, rest, _ := strings.Cut(message, " "); word != "" {
		if arg, ok := anonLine(word, rest); ok {
			h.anonCommand(sess, player, arg)
			return
		}
	}

	// /merc (or #merc; a PS2's is "/t merc ...", below): its mercenary, everyone's
	// (merc.go); /familiar (or #familiar, "/t familiar ...") its familiar (familiar.go)
	if word, rest, _ := strings.Cut(message, " "); strings.EqualFold(word, "/merc") || strings.EqualFold(word, "#merc") {
		h.mercs.Command(sess, player, rest)
		return
	}
	if word, rest, _ := strings.Cut(message, " "); strings.EqualFold(word, "/familiar") || strings.EqualFold(word, "#familiar") {
		h.familiars.Command(sess, player, rest)
		return
	}
	// /pet rename <name> (or #pet; a PS2's "/t pet rename <name>"): its summoned
	// pet's name, everyone's (petrename.go)
	if rest, ok := petRenameLine(message); ok {
		h.mercs.PetCommand(sess, player, rest)
		return
	}
	// /surname [name|clear] (or #surname; a PS2's "/t surname ..."): its surname,
	// everyone's from level 20, a GM's #surname clear <character> (surname.go)
	if rest, ok := surnameLine(message); ok {
		surnamesH.Load().Command(sess, player, rest, h.isGM(sess))
		return
	}

	// /marks (or #marks; a PS2's "/t marks", below): the character's Heirloom Marks, and
	// /relive [end] (#relive, "/t relive end"): a Relive's state or its end, everyone's (marks.go)
	// (a GM's /marks is its camp marks' list, gmcamps.go: a GM earns none)
	if word, _, _ := strings.Cut(message, " "); (strings.EqualFold(word, "/marks") || strings.EqualFold(word, "#marks")) &&
		HeirloomMarksOn() && !h.isGM(sess) {
		h.marks.marksCommand(sess, player)
		return
	}
	if word, rest, _ := strings.Cut(message, " "); (strings.EqualFold(word, "/relive") || strings.EqualFold(word, "#relive")) && HeirloomMarksOn() {
		h.marks.reliveCommand(sess, player, rest)
		return
	}

	// /record [name] (or #record; a PS2's is "/t record [name]", below): a combat
	// record, its own or any character's, everyone's (combatrecord.go)
	if word, rest, _ := strings.Cut(message, " "); strings.EqualFold(word, "/record") || strings.EqualFold(word, "#record") {
		recordCommand(h.gameWorld, sess, player, rest)
		return
	}

	// /mastery <name or id> [rank] (or #mastery; a PS2's "/t mastery ...", below): a
	// mastery's ranks bought at once after one Yes, everyone's (cmrun.go)
	if word, rest, _ := strings.Cut(message, " "); masteryRunLine(word) && h.cm != nil {
		h.cm.RunCommand(sess, player, rest)
		return
	}

	// /bank [page | next | prev] (or #bank; a PS2's "/t bank ...", below): the page
	// of the account's bank shown, with world.account_bank (accountbank.go)
	if word, rest, _ := strings.Cut(message, " "); bankPageWord(word) && database.AccountBankOn() {
		acctBankWindows.Load().bankPageCommand(sess, rest)
		return
	}

	// /tutorial (or #tutorial, and a PS2's "/t tutorial"): the welcome guide's box
	// again, everyone's (welcome.go)
	if tutorialLine(message) {
		h.welcome.Show(sess, player)
		return
	}
	// /pizza (or #pizza, a PS2's "/t pizza"): a Chicago pizza fact in a box,
	// everyone's (pizza.go)
	if pizzaLine(message) {
		h.pizzaFact(sess, player, time.Now())
		return
	}
	// /wiki (or #wiki, a PS2's "/t wiki"): a sign-in code for the player wiki,
	// with world.wiki_codes (wikicode.go)
	if c := wikiIssuer.Load(); c != nil && WikiCodesOn() && wikiLine(message) {
		c.command(sess, player)
		return
	}
	// /hcchat and /hc (#hc from a PS2, or "/t hc ..."): the Hardcore channel (hcchat.go)
	if text, ok := hcChatText(message); ok {
		h.hcChat(sess, player, text)
		return
	}
	// /hardcore (or #hardcore, a PS2's "/t hardcore"): the Hardcore choice's box
	// while a character is new, else what it is (hardcoreask.go)
	if hardcoreLine(message) {
		hardcoreCommand(sess, player)
		return
	}
	// /og (or #og, a PS2's "/t og"): the [OG] choice's box while a character
	// is new, else what it is (hardcoreask.go)
	if ogLine(message) {
		ogCommand(sess, player)
		return
	}

	// /boon (or #boon, a PS2's "/t boon"): the towns' boon on the player, and
	// "/boon off" to end it (boardboon.go)
	if off, ok := boonLine(message); ok {
		h.boonCommand(sess, off)
		return
	}

	// /grpsummon (#grpsummon, a PS2's "/t grpsummon"): the caller's group or raid
	// brought to it, a GM's or a listed account's (grpsummon.go); anyone else's
	// goes on as any other line, an unknown command or a tell
	if grpSummonLine(message) {
		if may, gm := h.mayGrpSummon(sess); may {
			h.grpSummonCommand(sess, player, gm, time.Now())
			return
		}
	}

	// GM commands start with #
	if strings.HasPrefix(message, "#") {
		h.handleGMCommand(sess, player, message)
		return
	}

	if name, body, isTell := parseTell(message); isTell {
		// A qualified address always names a character. The PS2's command
		// aliases below (including a tell whose body is "duel") are local.
		if realm, character := shardchat.Address(name); realm != "" {
			if h.gmChatGate(sess, player, "tell "+name, body) {
				h.addressedTell(sess, player, realm, character, line.tail(body))
			}
			return
		}
		// a PS2's /who: it keeps an unknown /command to itself and cannot type a #
		if body == "" && strings.EqualFold(name, "who") {
			h.whoList(sess)
			return
		}
		// a PS2's /l, the LFG channel (lfgchannel.go): no character's name is one letter
		if strings.EqualFold(name, "l") {
			h.lfgLine(sess, player, line.tail(body))
			return
		}
		// and /zone (zonechat.go), unless someone here has the name
		if strings.EqualFold(name, "zone") && findPlayerByName(h.gameWorld, name) == nil {
			h.zoneLine(sess, player, line.tail(body))
			return
		}
		// a GM's "/t delete", "/t delete undo", "/t clone", "/t place <name>"
		// and "/t move" (with their options, gmnpcrow.go), and a tester's of
		// its own (testersuggest.go); anyone else's is a tell
		if w, b, ok := npcRowTell(name, body); ok && h.isGM(sess) {
			h.handleGMCommand(sess, player, strings.TrimSpace("#"+w+" "+b))
			return
		}
		if w, b, ok := testerRowTell(name, body); ok && !h.isGM(sess) && h.granted(sess, "#"+w) {
			h.handleGMCommand(sess, player, strings.TrimSpace("#"+w+" "+b))
			return
		}
		// a GM's "/t review ..." and "/t reviewport", and a tester's "/t
		// review" (testerreview.go)
		if w := strings.ToLower(name); (w == "review" || w == "reviewport") && (h.isGM(sess) || h.granted(sess, "#"+w)) {
			h.handleGMCommand(sess, player, strings.TrimSpace("#"+w+" "+body))
			return
		}
		// and their "/t ph ..." and "/t placeholder ..." (placeholder.go)
		if w := strings.ToLower(name); (w == "ph" || w == "placeholder") && (h.isGM(sess) || h.granted(sess, "#ph")) {
			h.handleGMCommand(sess, player, strings.TrimSpace("#ph "+body))
			return
		}
		// and "/t phcheck [name]" (phcheck.go)
		if strings.EqualFold(name, "phcheck") && (h.isGM(sess) || h.granted(sess, "#phcheck")) {
			h.handleGMCommand(sess, player, strings.TrimSpace("#phcheck "+body))
			return
		}
		// a PS2's raid flag and the raid's other commands: it sends /t on as typed and
		// neither keeps /raid nor can type a # (entity/raidflag.go), and a tell with no
		// text is no tell; /t invite, /t target, /t need ... when they are commands
		// (raidcmds.go)
		if h.raidTell(sess, player, name, body) {
			return
		}
		// and the guild list: "/t guilds", "/t apply <guild>" ... (guildfinder.go)
		if w := strings.ToLower(strings.TrimSpace(name)); guildCommandWords[w] && h.guildGM != nil && findPlayerByName(h.gameWorld, w) == nil {
			h.guildGM.FinderCommand(sess, player, w, body)
			return
		}
		// the PvP flag the same way (pvp.go), and "/t pvp off" or "/t pvp on" for one way
		// alone (2026-11-08: a relog took his flag down and the "/pvp" he typed to
		// take it off put it back up)
		if b := strings.ToLower(strings.TrimSpace(body)); strings.EqualFold(name, "pvp") && (b == "" || b == "off" || b == "on") {
			pvpCommand(h.gameWorld, sess, b, time.Now())
			return
		}
		// and /ctf (ctf.go): "/t ctf", "/t ctf join", "/t ctf leave", "/t ctf rules"
		if b := strings.ToLower(strings.TrimSpace(body)); strings.EqualFold(name, "ctf") && (b == "" || b == "join" || b == "leave" || b == "rules") {
			ctfCommand(h.gameWorld, sess, b)
			return
		}
		// and /dungeon (dungeons.go): "/t dungeon", "/t dungeon enter Guk", ...
		if strings.EqualFold(name, "dungeon") {
			dungeonCommand(h.gameWorld, sess, body)
			return
		}
		if w := dungeonMemberWord("/" + name); w != "" && findPlayerByName(h.gameWorld, name) == nil {
			dungeonCommand(h.gameWorld, sess, w+" "+body)
			return
		}
		// and /siege (siege.go): "/t siege", "/t siege join", "/t siege leave", "/t siege rules"
		if b := strings.ToLower(strings.TrimSpace(body)); strings.EqualFold(name, "siege") && (b == "" || b == "join" || b == "leave" || b == "rules") {
			siegeCommand(h.gameWorld, sess, b)
			return
		}
		// and /home (homes.go): "/t home", "/t home invite Name", ...
		if strings.EqualFold(name, "home") {
			homeCommand(h.gameWorld, sess, body)
			return
		}
		// and /bank's pages (accountbank.go): "/t bank", "/t bank next", "/t bank 3"
		if strings.EqualFold(name, "bank") && bankPageArg(body) && database.AccountBankOn() {
			acctBankWindows.Load().bankPageCommand(sess, body)
			return
		}
		// and /stuck (entity/stuck.go)
		if body == "" && strings.EqualFold(name, "stuck") {
			stuckCommand(h.gameWorld, sess)
			return
		}
		// and /con, the target's level (conlevel.go): "/t con" alone, where
		// world.con_level is on; "/t con hello" is a tell
		if ConLevelOnFor(sess) && strings.TrimSpace(body) == "" && strings.EqualFold(name, "con") {
			conCommand(h.gameWorld, sess, player)
			return
		}
		// and /testinvis, safe mode (safemode.go)
		if strings.TrimSpace(body) == "" && strings.EqualFold(name, testInvisWord) {
			h.testInvisCommand(sess, player)
			return
		}
		// and /played, the time played (playtime.go): "/t played" alone
		if strings.TrimSpace(body) == "" && strings.EqualFold(name, playedWord) {
			h.playedCommand(sess, player)
			return
		}
		// and /quickchat reset (quickchat.go): "/t quickchat" alone or with "reset";
		// any other body to "quickchat" is a tell
		if b := strings.TrimSpace(body); strings.EqualFold(name, quickChatWord) && (b == "" || strings.EqualFold(b, "reset")) {
			h.quickChatCommand(sess, player, b)
			return
		}
		// and /hide mercs, /show mercs (hidemercs.go): "/t hide mercs", "/t show
		// mercs"; anything else to a "hide" or a "show" is a tell
		if hide, ok := hideMercsLine("/"+name, body); ok {
			h.hideMercsCommand(sess, player, hide)
			return
		}
		if hide, ok := hideGMTagLine("/"+name, body); ok { // "/t hide gmtag" (hidegmtag.go)
			h.hideGMTagCommand(sess, player, hide)
			return
		}
		// and /prefarm (prefarm.go): "/t prefarm" alone, "on" or "off"; anything else
		// to a "prefarm" is a tell
		if strings.EqualFold(name, prefarmWord) && prefarmTellWords(body) {
			h.prefarmCommand(sess, player, strings.ToLower(strings.TrimSpace(body)))
			return
		}
		// and /anon (anon.go), the same way
		if strings.EqualFold(name, anonWord) && anonTellWords(body) {
			h.anonCommand(sess, player, strings.ToLower(strings.TrimSpace(body)))
			return
		}
		// and the mercenary's and the familiar's words (merc.go, familiar.go): "/t
		// merc" alone or with one of them; anything else to a "merc" is a tell
		// and /surname (surname.go): "/t surname <name>", "/t surname clear",
		// "/t surname" alone; a surname is one word, so a longer body is a tell
		if b := strings.TrimSpace(body); strings.EqualFold(name, "surname") && !strings.Contains(b, " ") && surnamesH.Load() != nil {
			surnamesH.Load().Command(sess, player, b, h.isGM(sess))
			return
		}
		if strings.EqualFold(name, "merc") && mercWords(body) {
			h.mercs.Command(sess, player, body)
			return
		}
		if strings.EqualFold(name, "familiar") && familiarWords(body) {
			h.familiars.Command(sess, player, body)
			return
		}
		// and the Heirloom Marks (marks.go): "/t marks", "/t relive", "/t relive end"
		if b := strings.ToLower(strings.TrimSpace(body)); strings.EqualFold(name, "marks") && b == "" && HeirloomMarksOn() {
			h.marks.marksCommand(sess, player)
			return
		}
		if b := strings.ToLower(strings.TrimSpace(body)); strings.EqualFold(name, "relive") && (b == "" || b == "end") && HeirloomMarksOn() {
			h.marks.reliveCommand(sess, player, b)
			return
		}
		// and the combat record: "/t record" its own, "/t record <name>" a
		// character's (combatrecord.go); more than a name is a tell
		if strings.EqualFold(name, "record") && !strings.ContainsAny(strings.TrimSpace(body), " \t") {
			recordCommand(h.gameWorld, sess, player, body)
			return
		}
		// and /mastery (cmrun.go): "/t mastery <name or id> [rank]", alone its usage
		if strings.EqualFold(name, masteryRunWord) && h.cm != nil {
			h.cm.RunCommand(sess, player, body)
			return
		}
		if wager, ok := duelTell(body); ok {
			// the reference server's challenge, "whisper "duel" to another player"
			// (duel.go): the challenge, not a tell
			h.gameWorld.DuelChallenge(sess, 0, name, wager, time.Now())
			return
		}
		if h.gmChatGate(sess, player, "tell "+name, body) {
			h.tell(sess, player, name, line.tail(body))
		}
		return
	}

	// A GM's /command spelling of a # command (devcmds.go), from a client
	// that forwards the /commands it does not know; and a sub GM's of its own
	// (devcmds.go's granted: /fly).
	if gm := slashGM(message); gm != "" && (h.isGM(sess) || h.granted(sess, strings.ToLower(strings.Fields(gm)[0]))) {
		h.handleGMCommand(sess, player, gm)
		return
	}

	// Any other /command reaches the server only from a client that forwards
	// what it does not know (the reference server's S2 does): answer the sender alone,
	// with retail's word 826, instead of saying it to the room.
	if strings.HasPrefix(message, "/") {
		word := message
		if i := strings.IndexByte(word, ' '); i >= 0 {
			word = word[:i]
		}
		SendErrorMessage(sess, fmt.Sprintf("Unrecognized command %q.", word))
		return
	}

	// the name a Summoning Portal is waiting for (summonportal.go): every
	// command above has had its turn, and no one hears it
	if h.portal.TakeName(sess, player, message) {
		return
	}
	// and the name a saved team of mercenaries is waiting for (mercteam.go)
	if h.mercs.TakeTeamName(sess, player, message) {
		return
	}
	// and what the Board of Memories is waiting for (memoryboard.go)
	if h.memories.TakeLine(sess, player, message) {
		return
	}

	if !h.gmChatGate(sess, player, chatModeName(h.chatMode(player)), message) {
		return // a GM's Silence (gmchannel.go)
	}
	switch h.chatMode(player) {
	case ChatModeGroup:
		h.groupChat(sess, player, line)
	case ChatModeGuild:
		routeGuildChat(h.gameWorld, sess, player, line)
	case ChatModeShout:
		h.shout(sess, player, line)
	case ChatModeLFG:
		h.lfgSay(sess, player, line)
	case ChatModeZone:
		h.zoneSay(sess, player, line)
	case ChatModeWhisper:
		h.whisper(sess, player, target, line)
	default:
		h.say(sess, player, line)
	}
}

// HandleShoutChat is 0x0C01, VIClientPart2EFCC's message: sub 2 is a shout
// (func_00CBBE10 [A]: u8 2, a wide string); sub 1 is func_00CBBEE0's u8, the
// quick chat's Restore Shouts (1) and Ignore Shouts (0): entity/chathidden.go.
func (h *ChatHandler) HandleShoutChat(sess *session.Session, msg *protocol.Message) error {
	data := msg.Data()
	if len(data) < 1 || h.gameWorld == nil {
		return nil
	}
	if data[0] == 1 && len(data) > 1 {
		if h.gameWorld.SetShoutsHeard(sess, data[1] != 0) {
			log.Printf("Shout: %s hears shouts: %v", h.gameWorld.SessionPlayer(sess).Name, data[1] != 0)
		}
		return nil
	}
	if data[0] != 2 {
		log.Printf("Shout: sub %d from %s: % X", data[0], sess.RemoteAddr(), data)
		return nil
	}
	message, _, ok := readChatLine(data[1:])
	if !ok {
		return nil
	}
	player := h.gameWorld.SessionPlayer(sess)
	if player == nil {
		log.Printf("ShoutChat: sender has no player entity, playerObjectID=%d", sess.PlayerObjectID())
		return nil
	}
	h.shoutLine(sess, player, plainText(message))
	return nil
}

// shoutLine is a shout, 0x0C01 sub 2's or OpcodeItemLinkSay's route 1 with its
// links (itemlinks.go). A typed line in shout mode comes here, a portal's name
// too (summonportal.go), which takes the text alone.
func (h *ChatHandler) shoutLine(sess *session.Session, player *entity.Player, line chatText) {
	h.gameWorld.AFKActive(sess, "a shout") // an away tag ends (afk.go)
	h.gameWorld.ChatAttends(sess, line.text, time.Now())
	if h.portal.TakeName(sess, player, line.text) || h.mercs.TakeTeamName(sess, player, line.text) ||
		h.memories.TakeLine(sess, player, line.text) {
		return
	}
	if !h.gmChatGate(sess, player, "shout", line.text) {
		return
	}
	h.shout(sess, player, line)
}

// playerSessions maps every in-world player to its session, in one pass:
// World.FindSessionByEntityID walks every session for every lookup, and
// calling it inside ForEachPlayer takes the world's read lock twice.
func playerSessions(gw *entity.World) map[entity.EntityID]*session.Session {
	out := make(map[entity.EntityID]*session.Session)
	if gw == nil || gw.SessionManager == nil {
		return out
	}
	gw.SessionManager.ForEach(func(s *session.Session) bool {
		if !s.CharacterInWorld() {
			return true
		}
		if p := gw.SessionPlayer(s); p != nil {
			out[p.ServerID] = s
		}
		return true
	})
	return out
}

// hearer is a player who hears a line, and its session.
type hearer struct {
	s *session.Session
	p *entity.Player
}

// inSayRange is who hears player's say: every other player within sayRadius
// in its world, then the speaker itself.
func (h *ChatHandler) inSayRange(sess *session.Session, player *entity.Player) []hearer {
	sessions := playerSessions(h.gameWorld)
	var hear []hearer
	h.gameWorld.ForEachPlayer(func(p *entity.Player) {
		if !entity.SamePlace(p, player) || p.ServerID == player.ServerID { // its world and instance (entity/homes.go)
			return
		}
		dx, dz := float64(p.X-player.X), float64(p.Z-player.Z)
		if math.Sqrt(dx*dx+dz*dz) <= sayRadius {
			if s := sessions[p.ServerID]; s != nil {
				hear = append(hear, hearer{s, p})
			}
		}
	})
	return append(hear, hearer{sess, player})
}

// say is mode 0: "Name: text", white (0x0A7A, as the reference server says NPC lines
// [C]), to every player within sayRadius in the sender's world; with its links
// to a client that takes them (relayTo).
func (h *ChatHandler) say(sess *session.Session, player *entity.Player, message chatText) {
	if message = message.clean(chatLineMost); message.text == "" {
		return
	}
	message = hateFiltered(sess, player, "say", message) // chatfilter.go
	line := message.wrap(player.Name+": ", "").made()
	deaf := h.gameWorld.Ignorers(player.Name) // who ignores the speaker hears nothing
	n := 0
	for _, l := range h.inSayRange(sess, player) {
		if deaf[l.p.CharServerID] {
			continue
		}
		shown := lineFor(l.p, line.forSession(l.s))
		relayTo(l.s, protocol.OpcodeClientMessage, clientMessagePayload(shown), line, shown, wideLineMost)
		n++
	}
	log.Printf("SayChat: %q to %d players", line.text, n)
}

// shout is mode 3: "Name shouts: text" in (63, 255, 63), 0x0A7B, as the reference server
// sends it [C], to every player in the world; with its links to a client that
// takes them (relayTo).
func (h *ChatHandler) shout(sess *session.Session, player *entity.Player, message chatText) {
	if message = message.clean(chatLineMost); strings.TrimSpace(message.text) == "" { // spaces alone are no line
		return
	}
	if !h.shoutAllowed(sess) { // Slagbreath's limit (shoutlimit.go)
		return
	}
	message = hateFiltered(sess, player, "shout", message) // chatfilter.go: the other shard is sent it starred
	h.broadcastShout(player.Name, message, sess, player)
	h.shards.Shout(shardMessage("shout", player.Name, "", message))
}

// broadcastShout is a shout to every player in the world here, this shard's or
// another's (shardchat.go), its slurs masked for all of them (shoutLineFor).
// It goes to none who chose Ignore Shouts but its speaker (entity/chathidden.go).
func (h *ChatHandler) broadcastShout(name string, message chatText, sess *session.Session, player *entity.Player) {
	skip := h.gameWorld.ShoutsHidden()
	if player != nil {
		delete(skip, player.CharServerID)
	}
	n := h.broadcast(name, message.wrap(name+" shouts: ", "").made(), shoutRGB, skip, sess, player)
	log.Printf("ShoutChat: %q to %d players", name+" shouts: "+message.text, n)
}

// shoutRGB is a shout's colour.
var shoutRGB = [3]byte{0x3F, 0xFF, 0x3F}

// broadcast sends name's line in the colour to every player in the world, but
// those who ignore the name and those skip names (by CharServerID; nil: none),
// and to the speaker (sess and player, nil another shard's) wherever it is;
// how many were sent it.
func (h *ChatHandler) broadcast(name string, line chatText, rgb [3]byte, skip map[uint32]bool, sess *session.Session, player *entity.Player) int {
	n := 0
	self := false
	sessions := playerSessions(h.gameWorld)
	deaf := h.gameWorld.Ignorers(name) // before ForEachPlayer: it takes the world's lock
	to := func(s *session.Session, p *entity.Player) {
		if p != nil && (deaf[p.CharServerID] || skip[p.CharServerID]) {
			return
		}
		shown := shoutLineFor(p, line.forSession(s))
		relayTo(s, protocol.OpcodeColoredChat, coloredChatPayload(shown, rgb[0], rgb[1], rgb[2]), line, shown, wideLineMost)
		n++
	}
	h.gameWorld.ForEachPlayer(func(p *entity.Player) {
		s := sessions[p.ServerID]
		if s == nil {
			return
		}
		to(s, p)
		if player != nil && p.ServerID == player.ServerID {
			self = true
		}
	})
	if !self && sess != nil {
		to(sess, player)
	}
	return n
}

// groupChat is mode 2: 0x069E (the dispatcher [A]: a u32 CLIENT does not use,
// a wide line in (.5, .5, 1)) with the C# reference's "Name tells the group:"
// to every member, the sender included, but a member who chose Hide Chat on
// the Group menu (lfg.go). Not in a group: word 629. A raid's group (entity's
// GroupIsRaid: a raid flag raised, or past four) hears "Name tells the raid:"
// in raidChatRGB instead, a line in its colour (the user, 2026-11-08: "make it
// say tells the raid instead of group and make text color orange").
// With its links to a client that takes them (relayTo).
func (h *ChatHandler) groupChat(sess *session.Session, player *entity.Player, message chatText) {
	if message = message.clean(chatLineMost); message.text == "" {
		return
	}
	members := h.gameWorld.GroupChatHearers(player)
	if len(members) == 0 {
		SendErrorMessage(sess, "You are not in a group.")
		return
	}
	raid := h.gameWorld.GroupIsRaid(player)
	channel := "group"
	if raid {
		channel = "raid"
	}
	message = hateFiltered(sess, player, channel, message) // chatfilter.go
	line := message.wrap(player.Name+" tells the group: ", "")
	rgb := raidChatRGB
	if raid {
		var mark string
		mark, rgb = raidChatMark(h.gameWorld.RaidRole(player))
		line = message.wrap(mark+player.Name+" tells the raid: ", "")
	}
	line = line.made()
	sessions := playerSessions(h.gameWorld)
	for _, m := range members {
		if s := sessions[m.ServerID]; s != nil {
			shown := lineFor(m, line.forSession(s))
			if raid {
				relayTo(s, protocol.OpcodeColoredChat, coloredChatPayload(shown, rgb[0], rgb[1], rgb[2]), line, shown, wideLineMost)
			} else {
				relayTo(s, protocol.OpcodeGroupChat, buildGroupChat(uint32(player.ServerID), shown), line, shown, wideLineMost)
			}
		}
	}
	log.Printf("GroupChat: %q to %d members", line.text, len(members))
}

// raidChatRGB is a raid's chat: orange.
var raidChatRGB = [3]byte{255, 140, 0}

// raidLeadRGB and raidHelperRGB are the raid's leader's and helper's lines: a shade off
// the raid's orange, the leader's toward gold, the helper's toward peach (petition 1816:
// "distinguish the leader ... and the co-leader with a slight colour change and short
// marking showing they are leader").
var (
	raidLeadRGB   = [3]byte{255, 200, 40}
	raidHelperRGB = [3]byte{255, 170, 110}
)

// raidChatMark is the mark before a raid line's speaker and the line's colour: "[L] "
// for the leader, "[H] " for the helper, none for the rest.
func raidChatMark(lead, helper bool) (string, [3]byte) {
	switch {
	case lead:
		return "[L] ", raidLeadRGB
	case helper:
		return "[H] ", raidHelperRGB
	}
	return "", raidChatRGB
}

// guildChatLinePayload is 0x0468 sub 5, Recv0468 (0x00BF0D38 [A]): a u32 the
// client does not use, then a wide line of at most 255 characters, drawn in
// (.25, 1, .8).
func guildChatLinePayload(senderID uint32, text string) []byte {
	return build(protocol.OpcodeGuildInfo, 2+1+4+4+510, func(w *buffer.Writer) {
		w.WriteByte(5)
		w.WriteUint32(senderID)
		writeWideString(w, text, 512)
	})
}

// guildSpeech is a guild chat line with its speaker in it, "Name tells the guild: text", as the
// original's servers wrote it (a raid filmed on them, on a PS2, YouTube UCb3uxNthFM of 2006-11-30: its
// chat box holds five such lines; Live petition 7750). CLIENT prints the line of 0x0468/5 as it is,
// so the words are the server's: "Name: text" until 2026-12-28, which was ours.
func guildSpeech(name string, line chatText) chatText {
	return line.wrap(name+" tells the guild: ", "").made()
}

// RouteGuildChat is guild chat from 0x000B in mode 4 (0x0578 sub 12 is the
// guild handler's): guildSpeech to every online member, the sender included,
// as the guild handler sends it.
// Not in a guild: an error to the sender alone.
func RouteGuildChat(gw *entity.World, sess *session.Session, player *entity.Player, message string) {
	routeGuildChat(gw, sess, player, plainText(message))
}

// routeGuildChat is RouteGuildChat of a line with its links, sent with them to
// a client that takes them (relayTo).
func routeGuildChat(gw *entity.World, sess *session.Session, player *entity.Player, message chatText) {
	if gw == nil || player == nil {
		return
	}
	if player.GuildID == 0 {
		SendErrorMessage(sess, "You are not in a guild.")
		return
	}
	if message = message.clean(chatLineMost); message.text == "" {
		return
	}
	message = hateFiltered(sess, player, "guild", message) // chatfilter.go
	// the guild handler's line (0x0578 sub 12): CLIENT prints it as it is
	line := guildSpeech(player.Name, message)
	sessions := playerSessions(gw)
	type member struct {
		s *session.Session
		p *entity.Player
	}
	var to []member
	gw.ForEachPlayer(func(p *entity.Player) {
		if p.GuildID == player.GuildID && p.HearsGuildChatOf(player) {
			if s := sessions[p.ServerID]; s != nil {
				to = append(to, member{s, p})
			}
		}
	})
	for _, m := range to {
		shown := lineFor(m.p, line.forSession(m.s))
		relayTo(m.s, protocol.OpcodeGuildInfo, entity.BuildGuildChat(0, shown), line, shown, guildLineMost)
	}
	log.Printf("GuildChat: %q to %d members", line.text, len(to))
}

// parseTell splits a /t or /tell line (the command word in any case, as the
// client's parser lower-cases it) into the name and the text.
func parseTell(line string) (name, text string, ok bool) {
	word, rest, _ := strings.Cut(line, " ")
	switch strings.ToLower(word) {
	case "/t", "/tell":
	default:
		return "", "", false
	}
	rest = strings.TrimLeft(rest, " ")
	name, text, _ = strings.Cut(rest, " ")
	// a GM's or an [OG] character's name as it is drawn ("/t [GM] [OG] Name ...";
	// entity/ogtag.go)
	for entity.IsNameTag(name) {
		name, text, _ = strings.Cut(strings.TrimLeft(text, " "), " ")
	}
	return name, strings.TrimLeft(text, " "), true
}

// findPlayerByName is the in-world player named name (case-insensitive).
func findPlayerByName(gw *entity.World, name string) *entity.Player {
	name = entity.PlainName(name) // a drawn name's tags (entity/ogtag.go)
	var found *entity.Player
	gw.ForEachPlayer(func(p *entity.Player) {
		if found == nil && strings.EqualFold(p.Name, name) {
			found = p
		}
	})
	return found
}

// tellTo and tellFrom are a tell's two lines as the original's servers wrote them: "You tell Name:
// text" to who tells it and "Name tells you: text" to who is told (raw footage of them on a PS2,
// YouTube PckWMDXSU6M at 2:25, both in its chat box; a player's picture of it, Live petition 7750).
// Until 2026-12-28 they were ours: "You told Name, 'text'" and "Name tells you, 'text'".
func tellTo(name string, text chatText) chatText   { return text.wrap("You tell "+name+": ", "") }
func tellFrom(name string, text chatText) chatText { return text.wrap(name+" tells you: ", "") }

// tell delivers a tell to the named player only (tellFrom), with 0x07A3
// naming the sender so the recipient's /r answers them
// (Msg07A3 [A]: ReadString(name, 24) into +0x4F0B8, the only writer of the
// reply name). The sender sees tellTo's line; CLIENT echoes
// nothing itself. An unknown or offline name is an error to the sender alone.
// Both lines carry the body's links to a client that takes them (relayTo).
func (h *ChatHandler) tell(sess *session.Session, from *entity.Player, name string, text chatText) {
	text = text.clean(chatLineMost)
	if name == "" || text.text == "" {
		SendErrorMessage(sess, "Tell Failed")
		return
	}
	to, toSess := h.tellTarget(name)
	if toSess == nil {
		SendErrorMessage(sess, fmt.Sprintf("%s is not connected.", name))
		return
	}
	text = hateFiltered(sess, from, "tell", text).made() // chatfilter.go
	// one who ignores the sender does not get it, and the sender is not told
	// (a GM's tell always arrives)
	if from.GM || !h.gameWorld.Ignores(to.CharServerID, from.Name) {
		h.receiveTell(toSess, to, from.Name, text)
	}
	h.tellLine(sess, from, tellTo(to.Name, text))
	h.afkAnswer(sess, from, to) // its away message, if it is away (afk.go)
	log.Printf("Tell: %s -> %s", from.Name, to.Name)
}

func (h *ChatHandler) tellTarget(name string) (*entity.Player, *session.Session) {
	to := h.gameWorld.PlayerByName(name)
	if to == nil || h.gameWorld.SessionManager == nil {
		return nil, nil
	}
	return to, h.gameWorld.FindSessionByEntityID(to.ServerID)
}

func (h *ChatHandler) receiveTell(sess *session.Session, to *entity.Player, sender string, text chatText) {
	h.tellMu.Lock()
	defer h.tellMu.Unlock()
	SendReplyName(sess, sender)
	h.tellLine(sess, to, tellFrom(sender, text))
}

// tellLine is one of a tell's or a whisper's lines to p, in the tells' colour.
func (h *ChatHandler) tellLine(s *session.Session, p *entity.Player, line chatText) {
	shown := lineFor(p, line.forSession(s))
	relayTo(s, protocol.OpcodeColoredChat, coloredChatPayload(shown, tellR, tellG, tellB), line, shown, wideLineMost)
}

// whisper is mode 1, which no window of the client offers (its four modes
// are say, shout, group and guild): a 0x000B in it goes to the sender's
// target alone, if that is a player, and never to the room [P].
func (h *ChatHandler) whisper(sess *session.Session, from *entity.Player, target uint32, text chatText) {
	if text = text.clean(chatLineMost); text.text == "" {
		return
	}
	var to *entity.Player
	if target != 0xFFFFFFFF {
		if e, ok := h.gameWorld.FindEntityByObjectID(sess, target); ok {
			to, _ = e.(*entity.Player)
		}
	}
	if to == nil {
		SendErrorMessage(sess, "You must target a player to whisper.")
		return
	}
	toSess := playerSessions(h.gameWorld)[to.ServerID]
	if toSess == nil {
		SendErrorMessage(sess, fmt.Sprintf("%s is not connected.", to.Name))
		return
	}
	text = hateFiltered(sess, from, "whisper", text).made()          // chatfilter.go
	if from.GM || !h.gameWorld.Ignores(to.CharServerID, from.Name) { // as a tell
		h.tellLine(toSess, to, text.wrap(from.Name+" whispers, '", "'"))
	}
	if toSess != sess {
		h.tellLine(sess, from, text.wrap("You whisper to "+to.Name+", '", "'"))
		h.afkAnswer(sess, from, to) // afk.go
	}
}

// buildClientMessage builds a 0x0A7A line (clientMessagePayload): white text,
// at most 1023 characters.
func buildClientMessage(message string) *protocol.Message {
	msg := protocol.NewMessage(protocol.MessageTypeReliable, protocol.OpcodeClientMessage)
	msg.SetData(clientMessagePayload(message))
	return msg
}

// buildColoredMessage builds a 0x0A7B line (coloredChatPayload) in green
// (0x3F, 0xFF, 0x3F). CLIENT reads three colour bytes; the C# reference's
// fourth was never read.
func buildColoredMessage(message string) *protocol.Message {
	msg := protocol.NewMessage(protocol.MessageTypeReliable, protocol.OpcodeColoredChat)
	msg.SetData(coloredChatPayload(message, 0x3F, 0xFF, 0x3F))
	return msg
}

// worldNames labels each world index for GM output. Index 9 is the one world
// that is not on the disc: it is streamed off the PS2 hard disk as
// pfs0:/T127.ESF, through the "hdd:" prefix our SD teaches VIFile::Open.
//
// INDEX 8 IS NO LONGER GUK. It was, while worlds came off the memory card; the
// SD we serve now hooks only "hdd:" and its entry 8 is a byte-identical clone
// of entry 2 (Odus), the placeholder that keeps an unclaimed index reading a
// real world. It is named for what it loads, because a label that says "Guk"
// while the client loads Odus is how the server and the client's table drift
// apart without anything failing — the same drift that put a world 9 NPC in
// world 0. Rename it the day something is put there.
//
// This list is also the RANGE CHECK for #goto and #tele, so a world
// the client's table can reach but this array cannot name is silently
// unreachable from the server side. It must stay the same length as
// handlers.worldPaths; TestEveryReachableWorldHasAPath pins that.
var worldNames = [WorldCount]string{
	"Tunaria", "Rathe", "Odus", "Lavastm", "Planesky",
	"Secrets", "world6", "Secrets2",
	// 8..29 are filled by init() with the SD's own naming convention.
}

// WorldCount is the length of the client's world table, which our SD builds and
// whose two `sltiu` bounds it raises to this number. Slots 0-7 come from
// the reference server's S2; 8 upward are ours, named worldN and loading hdd:worldN.ESF,
// so a new world is an ESF dropped into worlds/ rather than an SD rebuild.
//
// CHANGING THIS ALONE IS NOT ENOUGH — it must match
// `make_hdd_sd.py --world-count`. A server that names more worlds than the
// client's table holds sends players to an index the client indexes past the
// end of.
const WorldCount = 30

// WORLD 6 IS NOW THE HDD SETUP SCREEN, claimed 2026-08-11.
//
// It was dead and always had been: named "Underfoot", loading
// data3\Underfoot.esf, which is on no retail disc — an ISO 9660 walk finds
// TUNARIA, RATHE, ODUS, LAVASTM, PLANESKY and SECRETS, no UNDERFOOT — and in no
// patch set. The reference server's S2 ships the entry regardless. The note here used to
// say to claim it deliberately with `make_hdd_sd.py --world 6=` and rename it
// in the same change; this is that change.
//
// THE SCREEN IS GONE, AND SO IS THE SLOT'S SPECIAL MEANING. Its path was
// "hdd:HDDSETUP.ESF" and the SD payload's VIFile::Open hook watched for exactly
// that name: instead of opening anything it sceRead EQSCENE.BIN off the card and
// ExecPS2'd it. Everything that screen did to the disk was EQPREP's, and EQPREP
// is on the command channel -- check, create, format and repair, the last of
// which only the screen used to offer. So the hook, the token and the constant
// went together, and slot 6 is an ordinary unused world again.

func init() {
	for i := 8; i < WorldCount; i++ {
		worldNames[i] = fmt.Sprintf("world%d", i)
		worldPaths[uint8(i)] = fmt.Sprintf("hdd:world%d.ESF", i)
	}
}

// teleDest is one named shortcut for #tele.
//
// Each names the NPC that stands there wherever one does, and the NPC's row is
// then the single source of truth for where "there" is: `#tele freeport` and
// walking up to Coachman Ronks cannot disagree, and moving the NPC moves the
// shortcut with it. The literal coordinates are the fallback for when that NPC
// is not loaded — an unrecognised name in this table would otherwise silently
// become "teleport to the origin", which in world 9 is 12,000 units outside the
// only zone that has terrain.
//
// A camp's shortcut (campDests, camps.go) is one creature of many of its name:
// Near takes the NPC of that name in its world nearest the literal spawn
// (within campAnchorReach), so the camp's own creature, not a namesake across
// the world; Levels is the camp's creatures' levels, for the list.
type teleDest struct {
	NPC     string  // NPC whose spawn point defines this destination, if any
	X, Y, Z float32 // fallback, used only when that NPC is not loaded
	World   byte
	Label   string
	Near    bool   // the NPC of that name nearest X, Z in World (a camp's)
	Levels  string // a camp's creatures' levels here
}

// campAnchorReach is how far from its written spawn a camp's anchor may have
// moved and still be the camp's.
const campAnchorReach = 300

// findTeleDest is a #tele name's shortcut: a place's (teleDests), else a
// camp's by its name or an alias (campDests, campAliases), and the name it is
// listed by.
func findTeleDest(name string) (string, teleDest, bool) {
	key := strings.ToLower(strings.TrimSpace(name))
	if d, ok := teleDests[key]; ok {
		return key, d, true
	}
	if a, ok := campAliases[key]; ok {
		key = a
	}
	d, ok := campDests[key]
	return key, d, ok
}

// campNames lists the camps by their creatures' lowest level, then name.
func campNames() []string {
	names := make([]string, 0, len(campDests))
	for n := range campDests {
		names = append(names, n)
	}
	low := func(n string) int {
		v, _ := strconv.Atoi(strings.SplitN(campDests[n].Levels, "-", 2)[0])
		return v
	}
	sort.Slice(names, func(i, j int) bool {
		if a, b := low(names[i]), low(names[j]); a != b {
			return a < b
		}
		return names[i] < names[j]
	})
	return names
}

// campListLines is the camps as #tele lists them: "dfc 33-40" a camp, as
// many to a line as fit in width.
func campListLines(width int) []string {
	var lines []string
	line := ""
	for _, n := range campNames() {
		item := n + " " + campDests[n].Levels
		if line != "" && len(line)+2+len(item) > width {
			lines = append(lines, line)
			line = ""
		}
		if line != "" {
			line += ", "
		}
		line += item
	}
	if line != "" {
		lines = append(lines, line)
	}
	return lines
}

// teleDests are the named GM teleport shortcuts, keyed lower-case.
var teleDests = map[string]teleDest{
	"freeport": {
		NPC: "Coachman Ronks",
		X:   25273.7, Y: 54.1, Z: 15719.1, World: 0,
		Label: "Freeport (Coachman Ronks)",
	},
	// Where every login lands. See loginSpawn in character.go: a character's
	// saved position is overridden with this on world entry, so the anchor NPC
	// is the single thing that decides where players start.
	"vaal": {
		NPC: "Archivist Vaal",
		X:   25385.7, Y: 54.1, Z: 15741.5, World: 0,
		Label: "Freeport (Archivist Vaal)",
	},
	// World 9 is Tunaria zone 127 (Widows Peak) lifted by cmd/zonelift and
	// streamed off the PS2 hard disk. The fallback Y is 400 rather than the
	// ground's 66.5 on purpose: it is the height every verified arrival there
	// has used, and dropping the last few units is how it was checked. Machado
	// stands on the measured ground at the same X/Z, so resolving through him
	// simply lands you the same place without the fall.
	"world9": {
		NPC: "Harbormaster Machado",
		X:   13000, Y: 400, Z: 23000, World: 9,
		Label: "Widows Peak (world 9, HDD)",
	},
	// The Plane of Disease's arrival (the Secrets world, 5) and the Dead
	// Hills (NW) of the Rathe (world 1), where Necrologist Zizclank sends a
	// player there (waysender.go); the fallbacks are where tools/seed_pod.py
	// puts them.
	"pod": {
		NPC: "Portal to the Dead Hills",
		X:   5063, Y: -25.3, Z: 3881, World: 5,
		Label: "the Plane of Disease (Portal to the Dead Hills)",
	},
	"deadhills": {
		NPC: "Necrologist Zizclank",
		X:   4280, Y: 97.8, Z: 6412, World: 1,
		Label: "the Dead Hills (Necrologist Zizclank)",
	},
}

// teleNames lists the shortcut names in a stable order — map iteration is
// randomised, and a help list that reshuffles every call is a small cruelty.
func teleNames() []string {
	names := make([]string, 0, len(teleDests))
	for n := range teleDests {
		names = append(names, n)
	}
	sort.Strings(names)
	return names
}

// placeName is worldName with, in the Plane of Sky, the isle at (x, y, z)
// (skyisles): "Plane of Sky (Night Chain 1)".
func placeName(w byte, x, y, z float32) string {
	return skyisles.Place(int(w), worldName(w), x, y, z)
}

// worldName labels a world index for GM output, tolerating an out-of-range one
// rather than panicking on a value that only a bug could produce.
func worldName(w byte) string {
	if int(w) < len(worldNames) {
		return worldNames[w]
	}
	return "?"
}

// handleGMCommand processes server-side GM commands (start with #): a GM's
// alone (devcmds.go: accountinfo.acctlevel 1 or more), but #hddsetup, which
// is everyone's, and a sub GM's (devcmds.go's subGMCommands: #fly, #speed,
// #goto, #gotoplayer, and its own suggestions, testersuggest.go), those alone for a sub GM.
func (h *ChatHandler) handleGMCommand(sess *session.Session, player *entity.Player, message string) {
	parts := strings.Fields(message)
	if len(parts) == 0 {
		return
	}
	cmd := gmAlias(strings.ToLower(parts[0])) // "#copy" is "#clone" (devcmds.go)
	if cmd != "#hddsetup" && !h.isGM(sess) {
		if !h.granted(sess, cmd) {
			SendErrorMessage(sess, fmt.Sprintf("Unrecognized command %q.", parts[0]))
			return
		}
		cmd = testerAlias(cmd) // a tester's "#place" is "#tplace" (testersuggest.go)
	}

	switch cmd {
	case "#goto", "#teleport":
		// #goto <x> <y> <z> [world] | <town or NPC name>. Keeping the
		// player's world in step with where it was sent matters: else
		// visibility keeps filtering against the old one and the destination
		// looks empty (teleportTo).
		h.gotoCommand(sess, player, cmd, parts[1:])

	case "#gotoplayer":
		h.gotoPlayerCommand(sess, player, parts[1:])

	case "#giveitem":
		h.giveItemCommand(sess, player, parts[1:])

	case "#summon":
		h.summonCommand(sess, player, parts[1:])

	case "#grpsummon":
		// #grpsummon: the GM's group or raid brought to it (grpsummon.go)
		h.grpSummonCommand(sess, player, true, time.Now())

	case "#despawn":
		h.despawnCommand(sess, player)

	case "#monstersearch":
		h.monsterSearchCommand(sess, parts[1:])

	case "#nearby":
		h.nearbyCommand(sess, player)

	case "#tele":
		// #tele <name> — teleport to a named place, so the coordinates of the
		// handful of destinations worth reaching repeatedly do not have to be
		// remembered or retyped. #goto is still the general form.
		if len(parts) < 2 {
			h.gmReply(sess, "Usage: #tele <name>")
			for _, n := range teleNames() {
				d := teleDests[n]
				h.gmReply(sess, fmt.Sprintf("  %s - %s", n, d.Label))
			}
			h.gmReply(sess, "XP camps (their creatures' levels here; #tele camps says where each is):")
			for _, l := range campListLines(70) {
				h.gmReply(sess, "  "+l)
			}
			return
		}
		if strings.EqualFold(parts[1], "camps") {
			h.gmReply(sess, "XP camps, from EQOA-Data's map (#tele <name>):")
			for _, n := range campNames() {
				d := campDests[n]
				h.gmReply(sess, fmt.Sprintf("  %s %s - %s (%s)", n, d.Levels, d.Label, worldName(d.World)))
			}
			return
		}
		name, _, ok := findTeleDest(parts[1])
		if !ok {
			h.gmReply(sess, fmt.Sprintf("Unknown place %q. Try: %s, or a camp (#tele lists them)",
				parts[1], strings.Join(teleNames(), ", ")))
			return
		}
		// Prefer the NPC's own spawn point; fall back to the literal only when
		// that NPC is not loaded, and SAY SO — a silent fallback is how a
		// destination goes on working after the thing that defines it is gone.
		//
		// Shared with the account pages' teleport, which performs the same act
		// from outside the game: two resolvers would drift, and the drift would
		// be found by a player standing in the wrong place.
		x, y, z, world, via, _ := ResolveTeleDest(h.gameWorld, name)
		if !CanLoadWorld(sess, world) {
			h.gmReply(sess, CannotLoad(player.Name, world))
			return
		}
		worldChanged := player.World != world
		player.World = world
		facing := player.Facing
		if _, d, _ := findTeleDest(name); d.Near && (d.X != x || d.Z != z) {
			// beside a camp: facing it (CLIENT's heading, VIVect3::HPR)
			facing = float32(math.Atan2(float64(d.X-x), float64(d.Z-z)))
		}
		h.gameWorld.UpdatePosition(player.ServerID, x, y, z, facing)
		sendTeleportGM(sess, x, y, z, facing, world)
		beginWorldLoad(sess, worldChanged)
		h.gmReply(sess, fmt.Sprintf("Teleported to %s - (%.0f, %.0f, %.0f) world=%s",
			via, x, y, z, placeName(world, x, y, z)))
		log.Printf("GM: %s teleported to %s (%.1f, %.1f, %.1f) world=%d",
			player.Name, name, x, y, z, world)

	case "#world":
		// #world [n] — report or set the world the SERVER thinks you are in,
		// without moving you. The recovery hatch for the failure this exists
		// because of: a cross-world teleport whose world fails to LOAD leaves
		// the server filtering visibility to a world the client never reached,
		// so no NPC appears — including the travel NPC you would need to get
		// back. Without this the only fix is editing the database.
		if len(parts) < 2 {
			h.gmReply(sess, fmt.Sprintf("World: %d (%s) at (%.0f, %.0f, %.0f)",
				player.World, placeName(player.World, player.X, player.Y, player.Z), player.X, player.Y, player.Z))
			h.gmReply(sess, "Usage: #world <n> - set without teleporting")
			return
		}
		w, err := strconv.Atoi(parts[1])
		if err != nil || w < 0 || w >= len(worldNames) {
			h.gmReply(sess, fmt.Sprintf("Bad world; expected 0..%d", len(worldNames)-1))
			return
		}
		if title, locked := WorldLocked(sess, byte(w)); locked && byte(w) != player.World {
			h.gmReply(sess, fmt.Sprintf("%s (world %d) is locked (%s; #content)", worldName(byte(w)), w, title))
			return
		}
		player.World = byte(w)
		h.gmReply(sess, fmt.Sprintf("World set to %d (%s). NPCs for that world "+
			"will populate on the next visibility tick.", w, worldName(byte(w))))
		log.Printf("GM: %s set world to %d", player.Name, w)

	case "#speed":
		// #speed <factor>: the GM's (or a sub GM's) run speed at factor of its
		// own, 1 to 10 (the owner, 2026-11-11: "/speed 2 (doubles speed) etc. to
		// 10, /speed 1 default"); 1 gives its own back
		base := player.GMSpeedBase()
		if len(parts) < 2 {
			h.gmReply(sess, fmt.Sprintf("Speed: %.1f (%gx of %.1f). Usage: #speed <1-10>, 1 your own", player.Speed, player.Speed/base, base))
			return
		}
		f, err := strconv.ParseFloat(parts[1], 32)
		if err != nil || f < 1 || f > 10 {
			h.gmReply(sess, "Usage: #speed <1-10> (or /speed): 2 is twice your own speed, 1 your own")
			return
		}
		speed := player.SetGMSpeed(float32(f))
		SendPlayerSpeed(sess, speed)
		h.gmReply(sess, fmt.Sprintf("Speed %gx: %.1f", f, speed))

	case "#testmode":
		// #testmode: a toggle: every hit taken and shown in full, never a death
		// (1 HP left), to measure a raid boss's damage with no healer
		// (entity/gmchannel.go; a GM's petition 1272)
		if on, ok := h.gameWorld.ToggleGMTestMode(player.ServerID); ok {
			if on {
				h.gmReply(sess, "Test mode on: you take every hit in full and cannot die (a killing hit leaves 1 HP). #testmode again to end it.")
			} else {
				h.gmReply(sess, "Test mode off: you can die again.")
			}
			log.Printf("GM: %s test mode %v", player.Name, on)
		}

	case "#tankprofile1", "#tankprofile2", "#tankprofile3", "#tankprofile4", "#tankprofile5":
		n := int(cmd[len(cmd)-1] - '0')
		if now, ok := h.gameWorld.SetTankProfile(player.ServerID, n); ok {
			if now == 0 {
				h.gmReply(sess, "Tank profile off. Your usual stats apply.")
			} else {
				agi, ac, resist := entity.TankProfileStats(now)
				stats := fmt.Sprintf("AGI %d and AC %d", agi, ac)
				if resist != 0 {
					stats += fmt.Sprintf(", all resists %d", resist)
				}
				h.gmReply(sess, fmt.Sprintf("Tank profile %d on: %s. %s again to end it.", now, stats, parts[0]))
			}
			log.Printf("GM: %s tank profile %d", player.Name, now)
		}

	case "#size":
		// #size <factor>: the GM's target (a player or an NPC), else the GM, at
		// factor of its own size; 1 gives it back (entity/gmscale.go)
		f, err := strconv.ParseFloat(strings.TrimSpace(strings.Join(parts[1:], "")), 32)
		if len(parts) < 2 || err != nil {
			h.gmReply(sess, "Usage: #size <factor> (or /size): your target, else you; 2.5 is two and a half times its own size, 1 its own")
			return
		}
		// a creature, a player or the GM itself
		line, ok := h.gameWorld.GMScale(player, float32(f))
		h.gmReply(sess, line)
		if ok {
			log.Printf("GM: %s size %g: %s", player.Name, f, line)
			h.keepNPCSize(sess, player) // a creature's kept (gmnpcrow.go)
		}

	case "#setlevel":
		// #setlevel [name] <level>: the named character's, else the GM's
		// target player's, else the GM's own (devcmds.go)
		h.setLevelCommand(sess, player, parts[1:])

	case "#hp":
		// #hp <current> [max]
		if len(parts) < 2 {
			h.gmReply(sess, fmt.Sprintf("HP: %d/%d. Usage: #hp <current> [max]", player.HP, player.MaxHP))
			return
		}
		hp, _ := strconv.Atoi(parts[1])
		player.HP = hp
		if len(parts) >= 3 {
			maxhp, _ := strconv.Atoi(parts[2])
			player.MaxHP = maxhp
		}
		// HP reaches the console on the stat channel (0x42, m_stat[7] and
		// [8]), which statChannelSyncSystem re-serializes from the Player.
		// 0x0020 is level and exp: sending HP there set the PS2's LEVEL.
		h.gmReply(sess, fmt.Sprintf("HP set to %d/%d", player.HP, player.MaxHP))

	case "#debt":
		// #debt [amount]: the GM's experience debt, or set it (0 clears;
		// entity/deathdebt.go)
		if len(parts) < 2 {
			debt, _ := h.gameWorld.DebtOf(player.ServerID)
			h.gmReply(sess, fmt.Sprintf("Experience debt: %d (a death at level %d adds %d). Usage: #debt <amount>, 0 clears",
				debt, player.Level, entity.DeathDebt(player.Level)))
			if rez, left, _ := h.gameWorld.RezOf(player.ServerID, time.Now()); rez > 0 { // entity/resurrect.go
				h.gmReply(sess, fmt.Sprintf("A rez may give back a share of the %d your last death added, for %v more", rez, left.Round(time.Second)))
			}
			return
		}
		amount, err := strconv.Atoi(parts[1])
		if err != nil || amount < 0 {
			h.gmReply(sess, "Usage: #debt <amount>, 0 clears")
			return
		}
		h.gameWorld.SetDebt(player.ServerID, amount)
		h.gmReply(sess, fmt.Sprintf("Experience debt set to %d", amount))

	case "#tunar":
		// #tunar <amount>
		if len(parts) < 2 {
			h.gmReply(sess, fmt.Sprintf("Tunar: %d. Usage: #tunar <amount>", player.Tunar))
			return
		}
		amount, _ := strconv.Atoi(parts[1])
		h.setTunar(sess, player, amount)

	case "#spawn":
		// #spawn <name>: a copy of that NPC beside you; alone, the NPCs near
		h.spawnCommand(sess, player, parts[1:])

	case "#kill":
		// #kill — kill targeted NPC
		if player.TargetObjectID == 0 || player.TargetObjectID == 0xFFFFFFFF {
			h.gmReply(sess, "No target selected")
			return
		}
		target, found := h.gameWorld.FindEntityByObjectID(sess, player.TargetObjectID)
		if !found {
			h.gmReply(sess, "Target not found")
			return
		}
		if _, ok := target.(*entity.NPC); ok {
			// ProcessAttack is one auto-attack swing now (attack.go), which
			// leaves most NPCs standing: kill outright.
			if name, ok := h.gameWorld.KillNPCByObjectID(sess, player.TargetObjectID); ok {
				h.gmReply(sess, fmt.Sprintf("Killed %s", name))
			} else {
				h.gmReply(sess, "Already dead")
			}
		} else {
			h.gmReply(sess, "Can only kill NPCs")
		}

	case "#npcinfo":
		// #npcinfo: the target's ids, look, level, place and spawn, in a box
		// (what talking to a silent NPC showed before F3 20261025-171528)
		h.npcInfoCommand(sess, player)

	case "#stats":
		// #stats: what the server works out and the game does not show (HoT,
		// PoT, the stats' parts and caps, the rolls), on the target or the GM
		// (entity/statsreport.go; F3 20261026-014422)
		for _, l := range h.gameWorld.StatsReport(sess, player.TargetObjectID, time.Now()) {
			h.gmReply(sess, l)
		}

	case "#pos":
		h.gmReply(sess, fmt.Sprintf("Position: (%.1f, %.1f, %.1f) facing=%.2f in %s",
			player.X, player.Y, player.Z, player.Facing, placeName(player.World, player.X, player.Y, player.Z)))

	case "#who":
		count := 0
		h.gameWorld.ForEachPlayer(func(p *entity.Player) {
			count++
			h.gmReply(sess, fmt.Sprintf("  %s Lv%d in %s at (%.0f, %.0f, %.0f)",
				p.Name, p.Level, placeName(p.World, p.X, p.Y, p.Z), p.X, p.Y, p.Z))
		})
		h.gmReply(sess, fmt.Sprintf("%d players online", count))

	case "#hddsetup":
		// Also reachable as the Freeport setup NPC; both go through
		// hddSetupCommand so the format guard cannot exist in one and not the
		// other. `parts[1:]` rejoined, so "format confirm" arrives as one arg.
		hddSetupCommand(sess, player, strings.Join(parts[1:], " "),
			func(t string) { h.gmReply(sess, t) }, hddChatConfirmHint)

	case "#guildhall":
		// Teleport to guild hall (ARENA.ESF zone)
		// ARENA.ESF center: (0, 0, 0), bbox (-19,-4,-32) to (19,6,19)
		// Spawn in main hall area
		sendTeleportGM(sess, 12.0, 0.5, 14.0, 0, 0)
		h.gameWorld.UpdatePosition(player.ServerID, 12.0, 0.5, 14.0, player.Facing)
		beginWorldLoad(sess, player.World != 0)
		player.World = 0
		h.gmReply(sess, "Teleported to Guild Hall (ARENA.ESF)")
		log.Printf("GM: %s entered guild hall", player.Name)

	case "#effect":
		// #effect [<icon> [name] | clear]
		h.effectCommand(sess, parts[1:])

	case "#reward":
		// #reward [player]: on a server with world.gm_reward_xp (the Live
		// shard), 10% more experience for 30 minutes (rewardxp.go; petition
		// 5033); else GM's Reward on the GM's target, a player, for an hour
		// (reward.go; petition 1501)
		if RewardXPOn() {
			h.rewardXPCommand(sess, player, parts[1:])
		} else {
			h.rewardCommand(sess, player, parts[1:])
		}

	case "#content":
		h.contentCommand(sess, parts[1:])

	case "#contentlock":
		h.contentLockCommand(sess, player, parts[1:])

	case "#announce":
		// #announce [<text> | off | clear | none]: the line every player
		// entering the world is sent last (loginannounce.go; petition 2120)
		h.announceCommand(sess, player, message)

	case "#clearbuffs", "#nukebuffs":
		// #clearbuffs: every effect on the GM ended now, as its time running
		// out ends it (clearbuffscmd.go; F3 20261029-011146)
		h.clearBuffsCommand(sess)

	case "#faction":
		// #faction <faction> [standing]: your standing, or set it
		h.factionCommand(sess, parts[1:])
	case "#template":
		// level 60, every class spell, 1,000,000 tunar, the best gear worn
		// (template.go); #template <player>: theirs, with its normal class
		// abilities alone and no mastery points
		h.templateCommand(sess, parts[1:])
	case "#grantcm":
		// #grantcm <amount> [name]: mastery points to the named player, the target or the GM, never past entity.MasteryCap in all
		// (mastery.go)
		h.grantMasteryCommand(sess, parts[1:])
	case "#cm":
		// #cm: the masteries the target (a player) or the GM bought
		// (classmastery.go)
		if h.cm == nil {
			h.gmReply(sess, "#cm: masteries are not served here")
			break
		}
		for _, l := range h.cm.GMLines(sess, player.TargetObjectID) {
			h.gmReply(sess, l)
		}
	case "#cmreset":
		// #cmreset: every mastery of the target (a player) or the GM taken
		// away, what they cost given back
		if h.cm == nil {
			h.gmReply(sess, "#cmreset: masteries are not served here")
			break
		}
		h.gmReply(sess, h.cm.GMReset(sess, player.TargetObjectID))
	case "#aggro":
		// #aggro [on|off]: whether creatures attack you on sight (aggrocmd.go)
		h.aggroCommand(sess, parts[1:])
	case "#safemode":
		// #safemode [on|off]: the TEST menu's Safe Mode, a toggle alone
		// (aggrocmd.go): #aggro off's flag
		h.safeModeCommand(sess, parts[1:])
	case "#tour":
		// #tour [name]: a tour started as its host's talk starts it, the GM
		// aboard (npctour.go); out or resting, how long
		name := strings.Join(parts[1:], " ")
		if name == "" {
			name = h.gameWorld.FirstTour()
		}
		if host := h.gameWorld.TourHost(name); host == "" {
			h.gmReply(sess, "#tour: no tour "+strconv.Quote(name)+" (npctours of a season that is on)")
		} else if line := h.gameWorld.AnswerTour(sess, player, name, true, time.Now()); line != "" {
			h.gmReply(sess, host+": "+line)
		}
	case "#fly":
		// #fly [on|off]: a GM's flight, alone it turns over (fly.go)
		h.flyCommand(sess, parts[1:])
	case "#raidboss":
		// #raidboss [all]: the raid bosses alive in the world now, where, and
		// their hit points (a GM's petition 1947): the GMs' list's, or every
		// creature the raid loot takes for one (raidbosscmd.go)
		h.raidBossCommand(sess, parts[1:])
	case "#formula":
		// #formula [jibs|default|shadow <shard>]: each shard's damage formula
		// mode, and an admin's switch of one (formulacmd.go)
		h.formulaCommand(sess, parts[1:])
	case "#tauntadd":
		// #tauntadd [0|100-300]: this server's taunt rule, and an admin's
		// change of it (tauntaddcmd.go)
		h.tauntAddCommand(sess, parts[1:])
	case "#gminvis":
		// #gminvis: the GM out of every other client's view, or back (gminvis.go)
		h.gmInvisCommand(sess, player)

	case "#noclip":
		// #noclip [on|off]: the server's own GMs' flight through walls, alone it
		// turns over (noclip.go, petition 1904)
		h.noclipCommand(sess, parts[1:])
	case "#movecheck":
		// #movecheck [off|log|speed|enforce]: the server's view of players' own
		// moves (movecheckcmd.go, entity/movecheck.go)
		h.moveCheckCommand(sess, player.Name, parts[1:])
	case "#ticks":
		// #ticks: how long the world's ticks took over the last minute
		// (tickscmd.go, entity/ticktime.go)
		h.ticksCommand(sess)
	case "#net":
		// #net [name]: the reliable stream to the players' clients: what
		// waits for an acknowledgement, resends, round trips (netcmd.go)
		h.netCommand(sess, parts[1:])
	case "#packetlog":
		// #packetlog [on|off]: every packet's own lines in the log
		// (packetlogcmd.go, internal/debuglog)
		h.packetLogCommand(sess, player.Name, parts[1:])
	case "#fx":
		// #fx <visual> [seconds] | <spell>: a spell visual played on the
		// target now, nothing saved (spellfx.go)
		h.fxCommand(sess, parts[1:])
	case "#hotzone":
		// #hotzone [...]: the Hot zones, listed or changed, each change audited (hotzones.go)
		_, rest, _ := strings.Cut(strings.TrimSpace(message), " ")
		h.marks.hotZoneCommand(sess, player, rest)
	case "#spellfx":
		// #spellfx <spell> [<visual> | 0]: a spell's visual, said or set
		// (spellfx.go)
		h.spellFXCommand(sess, parts[1:])
	case "#trigger":
		// #trigger [n | name | stop [n]]: the GMs' scripted events
		// (gmtriggers.go)
		h.triggerCommand(sess, parts[1:])
	case "#craftskill":
		// #craftskill [<skill 0-5> <level 1-10> [rank 0-9]]: the GM's own
		// tradeskill, said or set (craft.go)
		h.craftSkillCommand(sess, parts[1:])
	case "#craftlearn":
		// #craftlearn <recipe id | all [skill]>: recipes in the GM's own
		// book (craft.go)
		h.craftLearnCommand(sess, parts[1:])
	case "#rst_mastr", "#rst_both":
		// #rst_mastr / #rst_both [name]: the live client's resets, masteries
		// (and training points) given back (gmresets.go)
		h.resetCommand(sess, player, strings.Join(parts[1:], " "), cmd == "#rst_both")
	case "#rem_abil":
		// #rem_abil <name> <ability>: an ability out of a book (gmresets.go)
		h.removeAbilityCommand(sess, player, strings.Join(parts[1:], " "))
	case "#banktunar":
		// #banktunar [name] <n>: n added to a bank (gmresets.go)
		h.bankTunarCommand(sess, player, parts[1:])
	case "#servdown":
		// #servdown: the server restarted, an admin's, asked twice (gmresets.go)
		h.servDownCommand(sess, player)
	case "#makeguild":
		// #makeguild <guild name> <character>: the character the guild's master (guildgm.go)
		h.makeGuildCommand(sess, player, strings.TrimSpace(message[len(parts[0]):]))
	case "#mute", "#hardmute", "#muteall", "#unmute":
		// an account's timed chat mutes, a top rank GM's (chatmute.go)
		h.muteCommand(sess, player, cmd, parts[1:])
	case "#suspend", "#unsuspend":
		// an account's timed suspension, a top rank GM's (suspend.go)
		h.suspendCommand(sess, player, cmd, parts[1:])
	case "#dye":
		// #dye [<slot|armor|all> <colour|none>]: the target's (a player) or
		// the GM's dyes, drawn by clients of the live game's look (dye.go)
		h.dyeCommand(sess, parts[1:])
	case "#batcamp":
		// #batcamp [start|end|carrier <n>]: the vampires' bat camps (batcarrier.go)
		h.batCampCommand(sess, parts[1:])
	case "#newyear":
		// #newyear [on|off|test [seconds]|stop]: the New Year's event, turned or rehearsed
		// (newyear.go)
		h.newYearCommand(sess, parts[1:])
	case "#weather":
		// #weather [status|list|auto|end <id>|reload|<kind> ...]: the regional
		// weather where the GM stands, and a GM's (weather.go)
		h.weatherCommand(sess, player, parts[1:])
	case "#vampire":
		// #vampire [on|off]: whether the target (a player) or the GM is a
		// vampire, whom the sun burns by day, and what the sun does to it
		// now (vampirecmd.go)
		h.vampireCommand(sess, parts[1:])
	case "#mark":
		// #mark [note]: where the GM stands kept as its next mark (gmcamps.go)
		h.markCommand(sess, player, strings.Join(parts[1:], " "))
	case "#marks":
		// #marks [undo|clear]: the GM's marks (gmcamps.go)
		h.marksCommand(sess, parts[1:])
	case "#review":
		// #review: the ghost switch; a GM's #review
		// [<number>|here|approve|deny|list|close]: what the testers suggest
		// (testerreview.go)
		h.reviewCommand(sess, player, parts[1:])
	case "#reviewport":
		// #reviewport: to the next camp of the testers' suggestions (testerreview.go)
		h.reviewPortCommand(sess, player)

	case "#tplace", "#tclone", "#tmove", "#tdelete", "#troamer":
		h.testerCommand(sess, player, cmd, parts[1:]) // testersuggest.go

	case "#delete":
		h.deleteCommand(sess, player, parts[1:]) // gmnpcrow.go

	case "#clone":
		h.cloneCommand(sess, player, parts[1:]) // gmnpcrow.go

	case "#place":
		h.placeCommand(sess, player, parts[1:]) // gmnpcrow.go

	case "#move":
		h.moveCommand(sess, player, parts[1:]) // gmnpcrow.go

	case "#roamer":
		h.roamerCommand(sess, player, parts[1:]) // gmnpcrow.go

	case "#aura":
		h.auraCommand(sess, player, parts[1:]) // gmaura.go

	case "#camp":
		// #camp <creature>[, <creature>...] | undo: a static spawn at each
		// mark, popping one of the names each time (gmcamps.go)
		h.campCommand(sess, player, parts[1:])
	case "#path":
		// #path [loop|pingpong|once] [walk|run] | clear: the target walks
		// the marks (gmcamps.go)
		h.pathCommand(sess, player, parts[1:])
	case "#ph":
		// #ph <name>[odds], ... | clear: the target's spawn point pops one of
		// 1-5 kinds at their odds (placeholder.go); #placeholder is the same
		h.phCommand(sess, player, parts[1:])
	case "#phcheck":
		// #phcheck [name]: a named's placeholders, a placeholder's named, or
		// those near the GM; read only (phcheck.go)
		h.phCheckCommand(sess, player, parts[1:])
	case "#markportal":
		// #markportal [exit [place] | on [id] | off [id] | list | cancel]: a
		// portal's entry (the target) and landing, filed as a ticket and
		// kept off until switched on (gmportal.go)
		h.markPortalCommand(sess, player, parts[1:])

	case "#hazard":
		// #hazard add <damage> <every s> [radius] [still] [name] | list | remove [id]: a place that
		// hurts a player in it (gmhazard.go, petition 1960)
		h.hazardCommand(sess, player, parts[1:])

	case "#help":
		for _, l := range gmHelpLines {
			h.gmReply(sess, l)
		}
		if h.mayGMInvis(sess) {
			h.gmReply(sess, gmInvisHelp)
		}

	default:
		h.gmReply(sess, fmt.Sprintf("Unknown GM command: %s (try #help)", cmd))
	}
}

// effectCommand is #effect: with nothing after it, the player's active
// effects; `clear` takes them all off; `<icon> [name]` puts one on, the icon
// a DictID in hex as VIWndInfluence blits it. They reach the client on state
// channel 0x43 within buffChannelSyncSystem's two seconds.
func (h *ChatHandler) effectCommand(sess *session.Session, args []string) {
	const usage = "Usage: #effect <icon hex> [name] | #effect clear"
	switch {
	case len(args) == 0:
		fx := h.gameWorld.PlayerEffects(sess)
		if len(fx) == 0 {
			h.gmReply(sess, "No effects. "+usage)
		}
		for i, e := range fx {
			h.gmReply(sess, fmt.Sprintf("  %d: %08X %s", i+1, e.Icon, e.Name))
		}
	case strings.EqualFold(args[0], "clear"):
		h.gameWorld.ClearEffects(sess)
		h.gmReply(sess, "Effects cleared")
	default:
		e, err := parseEffect(args)
		if err != nil {
			h.gmReply(sess, usage)
			return
		}
		if !h.gameWorld.AddEffect(sess, e) {
			h.gmReply(sess, fmt.Sprintf("There are %d effects already (the client keeps no more)", entity.MaxEffects))
			return
		}
		h.gmReply(sess, fmt.Sprintf("Effect %08X %q on", e.Icon, e.Name))
	}
}

// parseEffect reads #effect's `<icon> [name]`: the icon a DictID in hex (0x
// optional), the rest of the words the name.
func parseEffect(args []string) (entity.BuffSlot, error) {
	if len(args) == 0 {
		return entity.BuffSlot{}, fmt.Errorf("no icon")
	}
	icon, err := strconv.ParseUint(strings.TrimPrefix(strings.ToLower(args[0]), "0x"), 16, 32)
	if err != nil {
		return entity.BuffSlot{}, err
	}
	return entity.BuffSlot{Icon: uint32(icon), Name: strings.Join(args[1:], " ")}, nil
}

// gmReply sends a system message back to the GM.
func (h *ChatHandler) gmReply(sess *session.Session, text string) {
	msg := buildClientMessage("[GM] " + text)
	sess.Queue().AddWithSequence(msg)
}

// sendTeleportGM sends a teleport packet for GM #goto.
// PS2 opcode 0x07F6: world(1) + x,y,z,facing(4×float32) + padding(8) + counter(4)
func sendTeleportGM(sess *session.Session, x, y, z, facing float32, world byte) {
	msg := protocol.NewMessage(protocol.MessageTypeReliable, protocol.OpcodeTeleport)
	writer := buffer.NewWriter(msg.Span())
	writer.WriteUint16(uint16(protocol.OpcodeTeleport))
	writer.WriteByte(world)
	writer.WriteFloat32(x)
	writer.WriteFloat32(y)
	writer.WriteFloat32(z)
	writer.WriteFloat32(facing)
	writer.WriteUint32(0) // padding
	writer.WriteUint32(0) // padding
	writer.WriteUint32(0) // counter
	msg.SetSize(writer.Position())
	sess.Queue().AddWithSequence(msg)
}

// whoList tells sess who is in this server's world, by name, level and class, in name order,
// and how many: anyone's /who. Where each stands is a GM's #who alone. A hidden GM is left
// out for anyone but a GM, as in the who window (whoShows).
func (h *ChatHandler) whoList(sess *session.Session) {
	type shown struct {
		name         string
		id           uint32
		level, class int
	}
	var who []shown
	viewer := h.gameWorld.SessionPlayer(sess)
	h.gameWorld.ForEachPlayer(func(p *entity.Player) {
		if whoShows(viewer, p) {
			who = append(who, shown{p.ShownName(), p.CharServerID, p.Level, p.Class})
		}
	})
	// each one's surname after its name (surname.go), read outside the World's lock
	var lines []string
	for _, w := range who {
		lines = append(lines, fmt.Sprintf("%s: level %d %s", surnameAfter(w.name, w.id), w.level, entity.ClassName(w.class)))
	}
	sort.Slice(lines, func(i, j int) bool { return strings.ToLower(lines[i]) < strings.ToLower(lines[j]) })
	for _, l := range lines {
		sess.Queue().AddWithSequence(buildClientMessage(l))
	}
	n := "players are"
	if len(lines) == 1 {
		n = "player is"
	}
	sess.Queue().AddWithSequence(buildClientMessage(fmt.Sprintf("%d %s in the world.", len(lines), n)))
}

// stuckCommand is /stuck: its player home, or the line saying why not (entity/stuck.go).
func stuckCommand(w *entity.World, sess *session.Session) {
	if w == nil {
		return
	}
	// a player of the arena's match goes back to its camp (entity/ctf.go)
	if line, arena := w.CTFStuck(sess, time.Now()); arena {
		ctfTell(sess, line)
		return
	}
	if why := w.Stuck(sess, time.Now()); why != "" {
		SendErrorMessage(sess, why)
	}
}

// gmHelpLines is #help's list, a line a command (cmdsearch.go reads it too).
var gmHelpLines = []string{
	"GM Commands (each also as /name):",
	"  #goto <x> <y> <z> [world] | <town or NPC> - teleport (#teleport too)",
	"  #gotoplayer <name> - go to an online player (a GM may visit a full or locked heroic raid)",
	"  #giveitem <item id> <player> [count] - give an online player an item",
	"  #summon <name> - bring an online player to you",
	"  #grpsummon - bring every other member of your group or raid to you",
	"  #spawn <name> - a copy of that NPC beside you; #despawn takes the target away",
	"  #hide gmtag, #show gmtag - your [GM] tag off your name, or back (kept)",
	"  " + surnameGMUsage,
	"  #monstersearch <start of a name> - up to ten NPC names",
	"  " + batCampUsage + " - the vampires' bat camps: which are up, or one brought up now, ended, or given its carrier",
	"  " + newYearUsage + " - the New Year's event: when the next drop is, the whole of it on or off (an admin's), or a rehearsal now",
	"  " + weatherUsage + " - the regional weather: status, a GM's weather (heavy, 10 min, here unless given), end it",
	"  #nearby - NPCs within 200",
	"  #tele <name> - teleport to a named place (no name lists them)",
	"  #world [n] - show/set world without teleporting",
	"  #guildhall - enter guild hall",
	"  #hddsetup [check|create|format] - hard disk setup",
	"  #speed <1-10> - your run speed at that many times your own; 1 gives it back",
	"  #setlevel [name] <lvl> - set a level, nothing else (no name: your target player, else you)",
	"  #size <factor> - your target (player or NPC), else you, at factor of its own size; 1 gives it back; a creature keeps it in its row",
	"  #roamer [radius] - the target creature roams (300, or radius) from its spawn; #roamer off (stop, none, no, stay): it stands on its spawn whatever its name's rule",
	"  #aura <kind> <RRGGBBAA> [source] [nodes] | off - an aura on every NPC of your target's name (kind default/none/shell/particles/both); #aura item <id> ... the item's worn piece",
	"  #delete [undo] - your target creature's row deleted for good (/t delete on a PS2); undo puts your last back",
	"  #clone - a copy of your target creature's row where you stand, facing as you face (/t clone on a PS2); #copy is the same",
	"  #place <name> - a new creature of that name where you stand, facing as you face (/t place <name> on a PS2)",
	"  #review - the testers' suggestions' ghosts on or off; #reviewport - to the next camp of them, oldest first, again for the one after",
	"  #review list - the camps waiting; #review <number> goes to one, #review here the one around you",
	"  #review approve | deny [n ...] - make them real, or drop them (all, or those of the list's numbers); #review close",
	"  #testmode - toggle: you take every hit in full and cannot die (1 HP left)",
	"  #tankprofile1 / 2 / 3 - toggle: AGI 400 and AC 1000 / 2000 / 3000",
	"  #tankprofile4 - toggle AGI 400 and AC 4000",
	"  #tankprofile5 - toggle AGI 600, AC 7000 and all resists 315",
	"  #hp <cur> [max] - set HP",
	"  #tunar <amt> - set gold",
	"  #template [player] - level 60, every spell of your class, 1,000,000 tunar, the best gear you may wear (another's: normal class abilities, no mastery points)",
	"  #effect [<icon hex> [name] | clear] - list, add or clear the effects channel's slots (the spells behind them go on)",
	"  #clearbuffs - every buff on you ended now, as its time running out ends it (#nukebuffs too)",
	"  #reward [player] - GM's Reward on your target (a player) for an hour: DS 25, heal 25 when hit, +100 AC, +50 stats",
	"  #content - the content packs, what is locked; #content unlock|lock <pack>, then #content confirm",
	"  " + contentLockUse,
	"  #announce [<text> | off] - the login announcement: every player entering the world is sent it last; alone, says it",
	"  #faction <faction> [standing] - your standing with a faction, or set it",
	"  #grantcm <amount> [name] - mastery points to the named player, your target or you, never past the cap spent and unspent",
	"  #debt [amount] - your experience debt, or set it (0 clears)",
	"  #cm - the masteries your target (a player) or you bought; #cmreset takes them all back, points returned",
	"  #rst_mastr [name] - a character's masteries all taken back, points returned (no name: your target, else you)",
	"  #rst_both [name] - that and every training point given back",
	"  #rem_abil <name> <ability> - an ability (its name or spell id) out of a character's book",
	"  #banktunar [name] <amount> - added to a bank (negative takes away; no name: your target, else you)",
	"  #servdown - restart the server, everyone saved (an admin's; say it twice)",
	"  #makeguild <guild name> <character> - the character (online or not) made the guild's master, the guild made if there is none (its masters set to Elder; out of another guild first); quote a name of several words (#makeguild \"Bad Boys\" Bob) or the last word is the character",
	"  #mute <name> <time> - a top rank GM's: that character's account cannot shout or talk in LFG or Zone for so long, every character of it (10m, 5h, 2d; a bare number is hours; 0 lifts; no time: its mutes; past 7 days an owner's)",
	"  #hardmute <name> <time> - that account has guild and group chat alone, and no mail, for so long (0 lifts)",
	"  #muteall <name> <time> - that account cannot say, shout, tell, group, guild, LFG, Zone or mail for so long (0 lifts)",
	"  #unmute <name> - every mute of that character's account lifted",
	"  #suspend <name> <time> - a top rank GM's: that character's account put out of this server for so long (times as #mute's; 0 or #unsuspend <name> lifts; no time: what holds)",
	"  #aggro [on|off] - whether creatures attack you on sight (off until #aggro on)",
	"  #safemode [on|off] - the TEST menu's Safe Mode: creatures leave you alone (a toggle alone)",
	"  #fly [on|off] - fly where you look at your run speed, no gravity (alone: on, or off again; until you log out)",
	"  #movecheck [off|log|speed|enforce] - the check of players' own moves, and who it moved back",
	"  #ticks - how long the server's ticks took over the last minute, system by system",
	"  #net [name] - what each client has not acknowledged and how long, resends and round trips (a name: that one's, and its client's own counters)",
	"  #packetlog [on|off] - every packet's own lines in the server's log (off by default)",
	"  #fx <visual> [seconds] | <spell> - play a spell visual (0x1DAEB5B6) on your target, nothing saved",
	"  #spellfx <spell> [<visual> | 0] - a spell's visual, or give it one (0: its stand-in)",
	"  #trigger [n | name | stop [n]] - the triggers (the GM panel's), fire one, or stop their runs",
	"  #craftskill [<skill 0-5> <level 1-10> [rank 0-9]] - your tradeskills, or set one",
	"  #craftlearn <recipe id | all [skill 0-5]> - recipes into your Recipe Book",
	"  #dye [<slot|armor|all> <RRGGBB|tN|name|none>] - your target's (a player) or your dyes, seen by clients of the live game's look",
	"  #vampire [on|off] - whether your target (a player) or you is a vampire, burned by day; what the sun does to it now",
	"  #kill - kill target",
	"  #npcinfo - the target's ids, model, size, level, spawn and gear",
	"  #stats - HoT, PoT, stats and caps, the melee rolls, hate: the target's or your own",
	"  #pos - show position",
	"  #mark [note] - keep where you stand as your next mark (#marks lists them; #marks undo, #marks clear)",
	"  #camp <creature>[, <creature>...] - a static spawn at each mark, popping one of them at random each time; #camp undo",
	"  #path [loop|pingpong|once] [walk|run] - your target walks your marks; #path clear takes its path away",
	"  #ph <name>[odds], ... - your target's spawn point pops 1-5 kinds, odds adding to 100 (#ph deathfist reaver90, deathfist prophet10); #ph alone shows them, #ph clear; #placeholder, /t ph on a PS2",
	"  #phcheck [name] - read only: a named's PH spawns (where, up/dead, respawn, odds), a PH's named; target or name one, alone those near; /t phcheck",
	"  #markportal - your target (an NPC) is a portal's entry; #markportal exit [place] - its landing: your target, else where you stand; filed as a ticket, off until #markportal on [id] (off, list, cancel)",
	"  #hazard add <damage> <every seconds> [radius] [still] [name] - a place that hurts a player in it, where you stand (again only once moved; still: standing still too); #hazard list, #hazard remove [id]",
	"  #who - list players",
}
