package handlers

import (
	"fmt"
	"log"
	"sync"
	"sync/atomic"
	"time"

	"github.com/eqoa/pkg/pkg/buffer"
	"github.com/eqoa/server/internal/database"
	"github.com/eqoa/server/internal/economy"
	"github.com/eqoa/server/internal/entity"
	"github.com/eqoa/server/internal/protocol"
	"github.com/eqoa/server/internal/session"
)

// InteractHandler handles NPC interaction (dialogue).
type InteractHandler struct {
	sessionManager *session.Manager
	gameWorld      *entity.World
	recentDuels    func() ([][2]string, error)
	icetombChest   func(*session.Session, *entity.Player, *entity.NPC) bool

	// corpse opens a dead NPC's loot (NPCWindowHandler.OpenCorpse); it
	// reports whether the NPC was a corpse.
	corpse func(*session.Session, *entity.NPC) bool

	// binds keeps the bind points spiritmasters give (spiritmaster.go).
	binds bindStore

	// ledger keeps the stables' ledgers the coachmen sign (coachledger.go);
	// isGM is whether a session's account is a GM's (ChatHandler.isGM), who
	// is offered every coach town. Nil: the coach menus as before. every is
	// each character's open offer to sign every ledger at once.
	ledger coachLedger
	isGM   func(*session.Session) bool
	every  everyLedgerAsks

	// spend takes a waysender's fee from the player, kept and shown
	// (NPCWindowHandler.spendTunar); false when it cannot pay. Nil: free.
	spend func(*session.Session, *entity.Player, int) bool

	// dyer answers the Armor Dyers (dyer.go); nil: no dyer
	dyer *Dyer
	// enchanter answers the Weapon Enchanters (enchanter.go); nil: none
	enchanter *Enchanter
	// gemSetter is Hogarth's gem setting (gemsetter.go); nil: none
	gemSetter *GemSetter
	// tokenShop answers the shops paid in an item, the Toy Shoppe's (tokenshop.go); nil: none
	tokenShop *TokenShop
	// groomer answers the Pet Groomers (petgroomer.go); nil: no groomer
	groomer *Groomer
	// genie is the lamps' genies (genie.go)
	genie *Genie
	// portal is the Summoning Portals' talk (summonportal.go)
	portal *Portal
	// heroCalls asks Call of the Hero's far members (callhero.go)
	heroCalls *HeroCalls
	// buffer is Buffer's talk (buffer.go); nil: an NPC named Buffer has nothing to say
	buffer *Buffer
	// mercs is the Mercenary Liaisons' (merc.go)
	mercs *Mercs
	// portals is the GMs' portals (gmportal.go); nil: none
	portals *GMPortals

	// overseers is npcoverseer (database.NPCOverseers): who says which bosses
	// are up (overseer.go). Nil: no one does.
	overseers func() (map[string][]database.NPCOverseerRow, error)

	// dialogLines is npcdialog (database.NPCDialog): what a town's people and
	// the guards say (entity/dialog.go). Nil: they say nothing.
	dialogLines func() ([]database.NPCDialogLine, error)

	// the boards' offer of Superior Invisibility (boardinvis.go)
	boardMu    sync.Mutex
	boardSeq   uint32
	boardAsked map[uint32]boardBox // the question last put, by the character's serverid
	boonAsked  map[uint32]boonAsk  // the boon's box last asked (boardboon.go), by the character's serverid
	boardSpell func() (entity.CastSpell, bool)
	// Mr. Moogie's boxes (moogie.go), under boardMu, and his favor's turn-in (metalmoogie.go; nil:
	// none offered)
	moogie moogieAsks
	// the talk trees' boxes (npctalk.go), under boardMu, and npctalk's reader (database.NPCTalk)
	talks     talkAsks
	talkTrees func() (map[string]map[int]database.TalkNode, error)
	favor     *MoogieFavor
	// Dabrish's boxes (dabrish.go), under boardMu, and his work: a level set
	// as #setlevel sets it (ChatHandler.applyLevel) and mastery points given
	// as #grantcm gives them (ChatHandler.giveMastery). Nil: his ledger is
	// closed.
	dabrish        dabrishAsks
	dabrishLevel   func(*session.Session, *entity.Player, int) (int, error)
	dabrishMastery func(*session.Session, int) (int, entity.Mastery, bool, error)
	// dabrishEpic is his epic exchange (dabrishepic.go); nil: not offered
	dabrishEpic         *dabrishEpics
	heroicMarkInventory *database.InventoryStore
	// recharge is Master Lizzlen's (lizzlen.go); nil: not offered
	recharge rechargeStore

	// signTexts is signtext (database.SignTexts): what the signs and boards
	// say (signs.go). Nil: a sign says world.npc_text's words for its name.
	signTexts func() (map[int]database.SignText, error)

	// lastLine is the npcdialog line each speaker said to each listener last
	// (by lineKey), so a second talk hears another.
	lastMu   sync.Mutex
	lastLine map[uint64]int

	// rehab is the rehabilitators (rehab.go): their menu, and its answers.
	// Nil: a rehabilitator is any other NPC.
	rehab *Rehab
	// marks are the Heirloom Marks: the Keeper, the Hot Zone Herald, Relive (marks.go); nil none
	marks *HeirloomMarks
	// welcome answers the welcome guide's box (welcome.go); nil: none is asked
	welcome *WelcomeGuide
	polls   *accountPolls
	// spheres is lightspheres' rows (lightsphere.go): teleporting spheres known by their place
	spheres lightSpheres
	// intro answers a new character's welcome and merchant question (cityintro.go); nil: none is asked
	intro *CityIntro

	// archivist answers the Spell Archivists' boxes (archivist.go), which a
	// request for one's shop asks (merchant.go); nil: none is asked
	archivist *Archivist
	// cm answers a run of mastery ranks' box (cmrun.go), which /mastery asks;
	// nil: none is asked
	cm *ClassMasteryHandler

	// tele is the Teleporter's boxes and what it offers (teleporter.go)
	tele Teleporter
	// ctf is the PvP Events herald's boxes (ctf.go)
	ctf CTFHerald
	// heroes is the Testing Heroes Vendor's talk (heroes.go); nil: an NPC of his
	// name has nothing to say
	heroes *Heroes
	// bugBoard is the Bug Finder Leaderboard's talk (bugboard.go); nil: the board says it cannot be read
	bugBoard *BugBoard
	// ideaBoard is the Idea Contributors board's talk (ideaboard.go); nil: the board says it cannot be read
	ideaBoard *IdeaBoard
	// memories is the Board of Memories (memoryboard.go); nil: the board says it cannot be read
	memories *MemoryBoard
	// library is the librarians' lore books (librarian.go); nil: no NPC lends a book
	library *Librarian
}

// SetDialogLines gives the handler npcdialog's reader (database.NPCDialog).
func (h *InteractHandler) SetDialogLines(f func() ([]database.NPCDialogLine, error)) {
	h.dialogLines = f
}

func lineKey(p *entity.Player, npc *entity.NPC) uint64 {
	return uint64(p.ServerID)<<32 | uint64(uint32(npc.ServerID))
}

// townSay is a town's person's or a guard's line to the player, if it says
// one (entity.World.TownLine): its name and words in a box of their own, as
// a quest NPC's are (QuestEngine.tellLocked).
func (h *InteractHandler) townSay(sess *session.Session, player *entity.Player, npc *entity.NPC) bool {
	if h.dialogLines == nil {
		return false
	}
	lines, err := h.dialogLines()
	if err != nil {
		log.Printf("Interact: npcdialog: %v", err)
		return false
	}
	key := lineKey(player, npc)
	h.lastMu.Lock()
	last := h.lastLine[key]
	h.lastMu.Unlock()
	speaker, line, id, ok := h.gameWorld.TownLine(player, npc, lines, last)
	if !ok {
		return false
	}
	h.sayLine(sess, player, key, speaker, line, id)
	return true
}

// sayLine says an npcdialog line in a box of its own and keeps its id as the
// last said to the player by that NPC (lineKey).
func (h *InteractHandler) sayLine(sess *session.Session, player *entity.Player, key uint64, speaker, line string, id int) {
	h.lastMu.Lock()
	if h.lastLine == nil || len(h.lastLine) > 20000 {
		h.lastLine = make(map[uint64]int)
	}
	h.lastLine[key] = id
	h.lastMu.Unlock()
	forgetDialogs(player)
	for _, part := range splitSay(speaker+": "+line, questBoxChars) {
		SendDialogueBox(sess, 0, part)
	}
}

// npcText is what an NPC says when talked to, by name (config
// world.npc_text), in place of the debug box. The GM panel replaces it while
// the server runs, so it is swapped whole, never written in place.
var npcText atomic.Pointer[map[string]string]

// SetNPCText sets what NPCs say when talked to, by name. It keeps a copy.
func SetNPCText(m map[string]string) {
	c := make(map[string]string, len(m))
	for k, v := range m {
		c[k] = v
	}
	npcText.Store(&c)
}

// NPCText is a copy of what NPCs say when talked to, by name.
func NPCText() map[string]string {
	c := map[string]string{}
	if m := npcText.Load(); m != nil {
		for k, v := range *m {
			c[k] = v
		}
	}
	return c
}

// npcTextFor is what the NPC of that name says, if anything.
func npcTextFor(name string) (string, bool) {
	m := npcText.Load()
	if m == nil {
		return "", false
	}
	text, ok := (*m)[name]
	return text, ok
}

// NewInteractHandler creates a new interact handler.
func NewInteractHandler(sessionMgr *session.Manager) *InteractHandler {
	return &InteractHandler{sessionManager: sessionMgr}
}

// SetGameWorld sets the game world reference.
func (h *InteractHandler) SetGameWorld(gw *entity.World) {
	h.gameWorld = gw
}

// RegisterHandlers registers interact handlers with the registry.
func (h *InteractHandler) RegisterHandlers(r *Registry) {
	r.Register(protocol.OpcodeInteract, h.HandleInteract)
	r.Register(protocol.OpcodeDialogueBoxOption, h.HandleDialogueOption)
	if h.gameWorld != nil {
		h.gameWorld.OnPlayerEntered(h.noticeBoon) // boon.go
	}
}

// talkOutOfReachLine is the live game's answer to a talk from out of reach.
const talkOutOfReachLine = "You can't chat with your target from there."

// HandleInteract handles NPC interaction requests (opcode 0x0004).
// Client sends: uint32 targetObjectID
// A corpse opens its loot, a sign or a board its words (and nothing else),
// the hard-disk technician his menu, a travel NPC its routes, a greeter its
// words, a quest giver the player is too low for its city's "not yet" and a
// town's person or a guard a line of npcdialog; where world.mob_info is on a
// monster its name and level, in reach or not (mobinfo.go); anything else
// answers nothing.
func (h *InteractHandler) HandleInteract(sess *session.Session, msg *protocol.Message) error {
	data := msg.Data()
	if len(data) < 4 {
		return nil
	}

	reader := buffer.NewReader(data)
	targetObjectID, _ := reader.ReadUint32()

	log.Printf("Interact from %s: targetObjectID=%d", sess.RemoteAddr(), targetObjectID)

	if h.gameWorld == nil {
		return nil
	}

	// Look up the target entity
	targetEntity, found := h.gameWorld.FindEntityByObjectID(sess, targetObjectID)
	if !found {
		log.Printf("Interact: target objectID %d not found", targetObjectID)
		return nil
	}

	// Distance check
	player := h.gameWorld.SessionPlayer(sess)
	if player == nil {
		return nil
	}
	// A corpse is reached as the attack button reaches it (loot.go's HandleLootCorpse): a
	// large creature's allowance beyond; one out of that reach is said to be (Live
	// petition 5348: "it should say something like 'This is too far away'. Right now it
	// says nothing").
	if npc, ok := targetEntity.(*entity.NPC); ok && npc.Dead && h.corpse != nil {
		if reach := entity.InteractRange + npc.ReachExtra(); !entity.InRange(player, npc, reach) {
			log.Printf("Interact: %s too far from %q's corpse (%.1f > %.1f)", player.Name, npc.Name,
				entity.DistanceBetween(player, npc), reach)
			SendColoredChat(sess, corpseTooFar, 255, 63, 63)
			return nil
		}
		if h.corpse(sess, npc) {
			return nil
		}
	}
	// An NPC may have a nearer reach of its own (entity/talkreach.go).
	if !h.gameWorld.InTalkReach(player, targetEntity) {
		// A monster out of reach is looked at, not talked to: its name and
		// level, where world.mob_info is on (mobinfo.go).
		if npc, ok := targetEntity.(*entity.NPC); ok && showMobInfo(sess, player, npc, targetObjectID) {
			return nil
		}
		// Name the target and print both positions. "too far (dist=21.3)" alone
		// cannot distinguish the two failures that look identical from the
		// client: a genuinely distant NPC, versus the server resolving the
		// WRONG entity for the objectID the player clicked (object IDs are
		// recycled per session, so a stale one still resolves — to someone
		// else). With the name in the log, one line tells them apart.
		tx, ty, tz := targetEntity.GetPosition()
		log.Printf("Interact: %s too far from %s (dist=%.1f, reach %.1f or its npctalkreach) player=(%.1f, %.1f, %.1f) target=(%.1f, %.1f, %.1f) objID=%d",
			player.Name, entity.EntityName(targetEntity),
			entity.DistanceBetween(player, targetEntity), entity.InteractRange,
			player.X, player.Y, player.Z, tx, ty, tz, targetObjectID)
		// The live game answered a talk from out of reach in red (2012
		// footage, Neriak's guards and a theologist, ten times over).
		SendColoredChat(sess, talkOutOfReachLine, 255, 63, 63)
		return nil
	}

	// A pet or a mercenary: its own answer and no other's, whatever it is
	// named (petrename.go).
	if npc, ok := targetEntity.(*entity.NPC); ok && npc.IsCompanion() {
		h.companionTalk(sess, player, npc, targetObjectID)
		return nil
	}

	if npc, ok := targetEntity.(*entity.NPC); ok && h.icetombChest != nil && h.icetombChest(sess, player, npc) {
		return nil
	}
	if npc, ok := targetEntity.(*entity.NPC); ok && npc.Name == "Shutaki" && h.gameWorld.TalkShutaki(player, npc.ServerID) {
		return nil
	}

	if npc, ok := targetEntity.(*entity.NPC); ok && (npc.Name == entity.GukBloodSeal || npc.Name == entity.GukSteelSeal) && h.gameWorld.TalkGukSeal(player, npc.ServerID) {
		return nil
	}

	// Buggup challenges every faction when spoken to in Heroic Guk.
	if npc, ok := targetEntity.(*entity.NPC); ok && npc.Name == "Summoner Buggup" && h.gameWorld.TalkBuggup(player, npc.ServerID) {
		return nil
	}

	// One of a people who will not speak to the player's red standing
	// (talkrefusal.go, factionrefusetalk: Graumord's citizens, petition
	// 3111): its refusal, and none of its business, quests included.
	if npc, ok := targetEntity.(*entity.NPC); ok && h.talkRefuses(sess, player, npc) {
		return nil
	}

	// One with lines for mortals (mortalsnub.go: the vampires' trainers) says
	// one to a player who is no vampire, and none of its business.
	if npc, ok := targetEntity.(*entity.NPC); ok && h.snubsMortal(sess, player, npc) {
		return nil
	}

	// A tour's stand-in says where its host is while he is out (npctour.go):
	// the Holiday Elf's "Santa's out on his sleigh", before its own talk.
	if npc, ok := targetEntity.(*entity.NPC); ok {
		h.tourStandLine(sess, npc)
	}

	// A tour's host (npctour.go): Santa Claus's sleigh ride over Freeport;
	// a quest step or hand-in the player can do with him now comes first
	// (petition 2368: he only ever offered the ride, never took the Grinch's Face).
	if npc, ok := targetEntity.(*entity.NPC); ok && h.gameWorld.IsTourHost(npc) && Quests().ReadyTalk(sess, player, npc) {
		return nil
	}
	if npc, ok := targetEntity.(*entity.NPC); ok && h.tourTalk(sess, player, npc) {
		return nil
	}

	// A corpse: its loot (loot.go).
	if npc, ok := targetEntity.(*entity.NPC); ok && npc.Dead && h.corpse != nil && h.corpse(sess, npc) {
		return nil
	}

	// A lamp's genie (genie.go): its master's wishes, no one else's.
	if npc, ok := targetEntity.(*entity.NPC); ok && h.genie.Talk(sess, player, npc) {
		return nil
	}

	// A Summoning Portal (summonportal.go): anyone may call through it.
	if npc, ok := targetEntity.(*entity.NPC); ok && h.portal.Talk(sess, player, npc) {
		return nil
	}

	// A raid's portal the last one through closes (raidportal.go), before its
	// quest's step, which the portal does.
	if npc, ok := targetEntity.(*entity.NPC); ok && h.raidPortalTalk(sess, player, npc) {
		return nil
	}

	// Mr. Moogie (moogie.go): buffs cleared or a full heal, out of PvP and duels; his metal twin's
	// duel and his favor (metalmoogie.go).
	if npc, ok := targetEntity.(*entity.NPC); ok && h.moogieTalk(sess, player, npc) {
		return nil
	}

	// A Metal Moogie (metalmoogie.go): another's duel, said in a line.
	if npc, ok := targetEntity.(*entity.NPC); ok && h.metalTalk(sess, npc) {
		return nil
	}

	// Master Lizzlen (lizzlen.go): the charges of the player's clicky items restored.
	if npc, ok := targetEntity.(*entity.NPC); ok && h.lizzlenTalk(sess, player, npc) {
		return nil
	}

	// Dabrish (dabrish.go): a level of the player's choosing, or mastery points.
	if npc, ok := targetEntity.(*entity.NPC); ok && h.dabrishTalk(sess, player, npc) {
		return nil
	}

	// The Heirloom Keeper (keeper.go) and the Hot Zone Herald (hotzones.go): Heirloom Marks.
	if npc, ok := targetEntity.(*entity.NPC); ok && (h.marks.keeperTalk(sess, player, npc) || h.marks.heraldTalk(sess, player, npc)) {
		return nil
	}

	// The New Year's timekeeper (newyear.go): how long until the next drop.
	if npc, ok := targetEntity.(*entity.NPC); ok && h.newYearTalk(sess, player, npc) {
		return nil
	}

	// The PvP Events herald (ctf.go): capture the flag's sign-up; and a talk to a banner or a power-up
	// of the arena's match is a touch.
	if npc, ok := targetEntity.(*entity.NPC); ok && h.ctfTalk(sess, player, npc) {
		return nil
	}

	// The Heroic Raids board (heroicraids.go): the hidden raids it alone sends parties into; and a scripted
	// fight's valves (entity/mythicnagafen.go).
	if npc, ok := targetEntity.(*entity.NPC); ok && (h.blueQueenTalk(sess, player, npc) || h.heroicRaidsTalk(sess, player, npc) || h.mythicValveTalk(sess, player, npc)) {
		return nil
	}

	// The Dungeon Warden (dungeons.go): the instanced raid dungeons.
	if npc, ok := targetEntity.(*entity.NPC); ok && h.dungeonsTalk(sess, player, npc) {
		return nil
	}

	// The Real Estate Listings (homes.go): the players' homes.
	if npc, ok := targetEntity.(*entity.NPC); ok && h.homesTalk(sess, player, npc) {
		return nil
	}

	// The Teleporter (teleporter.go): every raid and every camp.
	if npc, ok := targetEntity.(*entity.NPC); ok && h.teleporterTalk(sess, player, npc) {
		return nil
	}

	// A Mercenary Liaison (merc.go): a mercenary for nothing.
	if npc, ok := targetEntity.(*entity.NPC); ok && h.mercs.Talk(sess, player, npc) {
		return nil
	}

	// Buffer (buffer.go): his five buffs, five hours each, a second after the talk.
	if npc, ok := targetEntity.(*entity.NPC); ok && h.buffer.Talk(sess, player, npc) {
		return nil
	}

	// The Testing Heroes Vendor (heroes.go): his stock, for the faction's standing.
	if npc, ok := targetEntity.(*entity.NPC); ok && h.heroes.Talk(sess, player, npc) {
		return nil
	}

	// The Bug Finder Leaderboard (bugboard.go): the players who reported the most bugs.
	if npc, ok := targetEntity.(*entity.NPC); ok && (memorialTalk(sess, player, npc) || leaderboardTalk(sess, player, npc)) { // the Memorial of the Fallen, the Hardcore Leaderboard (memorial.go)
		return nil
	}
	if npc, ok := targetEntity.(*entity.NPC); ok && h.bugBoard.Talk(sess, player, npc) {
		return nil
	}
	// The Idea Contributors board (ideaboard.go): the players whose feature requests were adopted.
	if npc, ok := targetEntity.(*entity.NPC); ok && h.ideaBoard.Talk(sess, player, npc) {
		return nil
	}

	// The Board of Memories (memoryboard.go): who the players were on other servers.
	if npc, ok := targetEntity.(*entity.NPC); ok && h.memories.Talk(sess, player, npc) {
		return nil
	}

	// A sign post or an announcement board (signs.go): its words (a sign of
	// kind quest: a quest at it first), and never the town dialog, a shop or
	// a route.
	if npc, ok := targetEntity.(*entity.NPC); ok && h.signSay(sess, player, npc) {
		return nil
	}

	// Travel NPCs. Two kinds, and the difference is the world:
	//
	//   Coachman/Coachwoman — overland travel WITHIN the current world.
	//   Gatekeeper/Harbormaster — CROSS-world travel. These are the only
	//     routes that set CoachDest.World, and the only way to reach another
	//     world short of a GM #goto.
	//
	// Both reuse the same pending-destination list and option-box paging, so a
	// warp NPC needs no new dialogue plumbing.
	// The hard-disk technician. Checked before the travel NPCs because a name
	// belongs to exactly one of them, and because his menu is not a list of
	// destinations — a numbered pick here means something else entirely.
	if npc, ok := targetEntity.(*entity.NPC); ok && npc.Name == HDDSetupNPC {
		player.PendingCoachDests = nil // this box is not a travel box
		// Say so BEFORE opening the menu, rather than letting the player pick a
		// line and be turned down. A menu whose every option is refused is worse
		// than no menu, and the player has something to do about this one.
		if hddConsoleUpdating(sess) {
			player.PendingHDDMenu = HDDMenuNone
			h.npcSay(sess, HDDUpdatingReply)
			log.Printf("HDD: %s opened %s while mid-SD-refresh; told to update again",
				player.Name, HDDSetupNPC)
			return nil
		}
		player.PendingYesNo = false
		player.PendingBind = entity.Bind{}
		player.PendingSpar = entity.SparPick{}
		player.PendingHDDMenu = HDDMenuMain
		h.sendOptionBox(sess, HDDGreeting, HDDMenuFor(HDDMenuMain))
		log.Printf("HDD: %s opened %s", player.Name, HDDSetupNPC)
		return nil
	}

	// A sphere of light known by its place (lightsphere.go): its line and "Touch the light."
	if npc, ok := targetEntity.(*entity.NPC); ok && h.lightSphereTalk(sess, player, npc) {
		return nil
	}

	// A spiritmaster not yet bound to offers its bind first (the reference server's Zole,
	// recorded by questrec16); Yes does its quest's step too (answerBind).
	if npc, ok := targetEntity.(*entity.NPC); ok && IsSpiritmaster(npc.Name) {
		if b, bound := h.gameWorld.BindOf(player.ServerID); !bound || b.By != npc.Name {
			forgetDialogs(player)
			h.askBind(sess, player, npc)
			return nil
		}
	}

	// A coachman signs his ledger for whoever talks to him (coachledger.go),
	// before his quest's step, which is that signing.
	signedNow := false // this talk signed the coachman's ledger
	if npc, ok := targetEntity.(*entity.NPC); ok && entity.IsCoachman(npc.Name) {
		signedNow = h.signLedger(sess, player, npc)
	}

	// A season's gift of the day from its NPC (seasonrewards.go); the talk goes on
	if npc, ok := targetEntity.(*entity.NPC); ok {
		Rewards().Talk(sess, player, npc)
	}

	// A trigger's run waiting for someone to talk to this NPC (gmtriggers.go).
	if npc, ok := targetEntity.(*entity.NPC); ok && Triggers().Talk(sess, player, npc) {
		return nil
	}

	// A Plane of Sky essence's passage, with its isle's key (skypass.go), before
	// its quest steps, which only the passage does.
	if npc, ok := targetEntity.(*entity.NPC); ok && h.skyPassTalk(sess, player, npc) {
		return nil
	}

	// A trader's menu (npctalk.go, questtrade.go; work board 747): its talk
	// tree, whose answers hand in its quests, in place of their offers.
	if npc, ok := targetEntity.(*entity.NPC); ok && h.tradeMenu(sess, player, npc) {
		return nil
	}

	// A quest's step at this NPC, or a quest it offers (quests.go), before
	// the NPC's own business.
	if npc, ok := targetEntity.(*entity.NPC); ok && Quests().Talk(sess, player, npc) {
		return nil
	}

	// An overseer (overseer.go, table npcoverseer): which of his bosses are up.
	if npc, ok := targetEntity.(*entity.NPC); ok && h.overseerTalk(sess, player, npc) {
		return nil
	}

	// A rehabilitator's menu (rehab.go): resets and paths, free.
	if npc, ok := targetEntity.(*entity.NPC); ok && h.rehab.Talk(sess, player, npc) {
		return nil
	}

	// An advisor of the Oasis campfire: what the character carries, a
	// fever's cure (wereinfect.go).
	if npc, ok := targetEntity.(*entity.NPC); ok && Quests().AdvisorTalk(sess, player, npc) {
		return nil
	}
	// an Armor Dyer (dyer.go)
	if npc, ok := targetEntity.(*entity.NPC); ok && h.dyer.Talk(sess, player, npc) {
		return nil
	}
	// a Weapon Enchanter (enchanter.go)
	if npc, ok := targetEntity.(*entity.NPC); ok && h.enchanter.Talk(sess, player, npc) {
		return nil
	}
	// Gardabrish: more pack and bank slots (slotupgrade.go)
	if npc, ok := targetEntity.(*entity.NPC); ok && slotShop().Talk(sess, player, npc) {
		return nil
	}
	// Hogarth Bartholomew's gem setting, once "Gnadriin" is done (gemsetter.go)
	if npc, ok := targetEntity.(*entity.NPC); ok && h.gemSetter.Talk(sess, player, npc) {
		return nil
	}
	// a shop paid in an item, the Toy Shoppe (tokenshop.go)
	if npc, ok := targetEntity.(*entity.NPC); ok && h.tokenShop.Talk(sess, player, npc) {
		return nil
	}
	// a Pet Groomer (petgroomer.go)
	if npc, ok := targetEntity.(*entity.NPC); ok && h.groomer.Talk(sess, player, npc) {
		return nil
	}
	// a poker table (poker.go)
	if npc, ok := targetEntity.(*entity.NPC); ok && PokerTables().Talk(sess, player, npc) {
		return nil
	}
	// a chess table (chess.go)
	if npc, ok := targetEntity.(*entity.NPC); ok && ChessTables().Talk(sess, player, npc) {
		return nil
	}
	// a game of dice (dice.go)
	if npc, ok := targetEntity.(*entity.NPC); ok && DiceGames().Talk(sess, player, npc) {
		return nil
	}
	// a craps table (craps.go)
	if npc, ok := targetEntity.(*entity.NPC); ok && CrapsGames().Talk(sess, player, npc) {
		return nil
	}

	// A GM's portal switched on at this NPC (gmportal.go, /markportal): Yes
	// or No to its place (a waysender's own trips listed with it).
	if npc, ok := targetEntity.(*entity.NPC); ok && h.portalTalk(sess, player, npc) {
		return nil
	}

	// A spiritmaster binds (spiritmaster.go), a waysender sends the player to
	// another town (waysender.go).
	if npc, ok := targetEntity.(*entity.NPC); ok && IsSpiritmaster(npc.Name) {
		forgetDialogs(player)
		h.askBind(sess, player, npc)
		return nil
	}
	if npc, ok := targetEntity.(*entity.NPC); ok && IsWaysender(npc.Name) && h.offerWay(sess, player, npc) {
		return nil
	}
	// a sparring dummy asks its level and element (sparring.go)
	if npc, ok := targetEntity.(*entity.NPC); ok && npc.Dummy == entity.SparringDummy {
		h.askSparLevel(sess, player, npc)
		return nil
	}

	if npc, ok := targetEntity.(*entity.NPC); ok {
		var routes []entity.CoachDest
		switch {
		case entity.IsWarpNPC(npc.Name):
			// only the worlds this client's table has (LoadableWorlds), and
			// no homeland's (warpRoutes)
			routes = warpRoutes(h.gameWorld, npc, LoadableWorlds(sess))
			if len(routes) == 0 {
				all := warpRoutes(h.gameWorld, npc, func(uint8) bool { return true })
				if line := waysLocked(sess, all); line != "" { // contentlock.go
					h.sendDialogueBox(sess, line)
					return nil
				}
			}
		case entity.IsCoachman(npc.Name):
			// the towns his coach runs to whose ledgers the player signed,
			// else why not, and his offer to sign every ledger at once
			// (coachledger.go)
			if h.coachMenu(sess, player, npc, signedNow) {
				return nil
			}
		}
		if len(routes) > 0 {
			forgetDialogs(player)
			player.PendingCoachDests = routes
			player.CoachPage = 0
			player.CoachFrom = npc.ServerID
			h.sendCoachPage(sess, player)
			return nil
		}
	}

	// A greeter: its words (world.npc_text) instead of the debug box (a sign
	// with no row of signtext says them above).
	if npc, ok := targetEntity.(*entity.NPC); ok {
		if text, ok := npcTextFor(npc.Name); ok {
			forgetDialogs(player)
			// a box at most CLIENT shows, as a quest NPC's words (tellLocked)
			for _, part := range splitSay(text, questBoxChars) {
				h.sendDialogueBox(sess, part)
			}
			return nil
		}
	}

	// The giver of a quest the player finished, with nothing more for it,
	// sends it on to the next quest's giver (questpointers.go, SendOn).
	if npc, ok := targetEntity.(*entity.NPC); ok && Quests().SendOn(sess, player, npc) {
		forgetDialogs(player)
		return nil
	}

	// A quest giver whose next quest for the player waits on its level alone
	// (quests_notyet.go): its city's "come back when you are stronger", in
	// place of a town's words.
	if npc, ok := targetEntity.(*entity.NPC); ok && Quests().NotYet(sess, player, npc) {
		forgetDialogs(player)
		return nil
	}

	// A librarian (librarian.go, petition 3831): its shelf of lore books, after
	// its quests and before a talk tree or a town's line.
	if npc, ok := targetEntity.(*entity.NPC); ok && h.library.Talk(sess, player, npc, targetObjectID) {
		return nil
	}

	// An NPC's talk tree (npctalk.go, work board 883): its conversation, in
	// place of a town's line.
	if npc, ok := targetEntity.(*entity.NPC); ok && h.talkTree(sess, player, npc) {
		return nil
	}

	// Someone a quest leads to, met before whoever sends the player there
	// (questseefirst.go): whom to see first.
	if npc, ok := targetEntity.(*entity.NPC); ok && Quests().SeeFirst(sess, player, npc) {
		forgetDialogs(player)
		return nil
	}

	// A town's people and the guards of Norrath (entity/dialog.go): a line of
	// npcdialog, when one fits.
	if npc, ok := targetEntity.(*entity.NPC); ok && h.townSay(sess, player, npc) {
		return nil
	}

	// A monster with nothing to say: its name and level, and nothing else,
	// where world.mob_info is on (mobinfo.go; petition 1459).
	if npc, ok := targetEntity.(*entity.NPC); ok && showMobInfo(sess, player, npc, targetObjectID) {
		return nil
	}

	// Anything else has nothing to say: the interact button does nothing, as
	// on a PS2 an NPC with no words, no shop and no route answers nothing
	// (F3 20261025-171528). CLIENT waits on no answer to 0x0004
	// (VIClient::InteractWithTarget). What the box said is a GM's #npcinfo.
	log.Printf("Interact: %s has nothing to say to %s", entity.EntityName(targetEntity), player.Name)
	return nil
}

// warpRoutes is a gatekeeper's or harbormaster's trips (GetWarpDestinations):
// the others of the worlds loadable takes, but none standing in a server's own
// world, and none at all from one standing there. A homeland's gatekeeper
// (tools/worlds/homelands.json, serverworlds.go) flies its race to its city by
// its quest, one way (the owner, 2026-11-10: "the flight is one-way"); as a
// stop of the network every gatekeeper offered a vanilla player a trip back
// into every homeland, and a new player who talked to its own before the
// starter quests got the network's whole menu instead of its quest.
func warpRoutes(gw *entity.World, npc *entity.NPC, loadable func(world uint8) bool) []entity.CoachDest {
	if _, homeland := ServerWorld(npc.World); homeland {
		return nil
	}
	return gw.GetWarpDestinations(npc.Name, func(world uint8) bool {
		if _, homeland := ServerWorld(world); homeland {
			return false
		}
		return loadable == nil || loadable(world)
	})
}

// EntityInfo is what #npcinfo shows of an NPC or a player: its ids, look,
// level and place, and an NPC's spawn and gear. objectID is the id the
// asking session knows it by.
func EntityInfo(target entity.Entity, objectID uint32) string {
	var info string
	switch t := target.(type) {
	case *entity.NPC:
		info += fmt.Sprintf("[%s] ServerID=%d ObjID=%d\n", t.Name, t.ServerID, objectID)
		info += fmt.Sprintf("NPCID=%d Type=%d\n", t.NPCID, t.NPCType)
		info += fmt.Sprintf("HP=%d/%d\n", t.HP, t.MaxHP)
		info += fmt.Sprintf("Level=%d\n", t.Level)
		info += fmt.Sprintf("Speed=%.1f\n", t.Speed)
		info += fmt.Sprintf("Pos=(%.1f, %.1f, %.1f)\n", t.X, t.Y, t.Z)
		info += fmt.Sprintf("Facing=%.2f\n", t.Facing)
		info += fmt.Sprintf("Model=%d Size=%.2f\n", t.ModelID, t.Size)
		info += fmt.Sprintf("Spawn=(%.1f, %.1f, %.1f) F=%.2f\n", t.SpawnX, t.SpawnY, t.SpawnZ, t.SpawnFacing)
		info += fmt.Sprintf("Wpn=%d/%d Shld=%d\nTorso=%d Arm=%d Glv=%d\nLeg=%d Ft=%d Hd=%d\n",
			t.PrimaryWeapon, t.SecondaryWeapon, t.Shield,
			t.Torso, t.Forearm, t.NPCGloves,
			t.NPCLegs, t.Feet, t.Head)
		if w := t.DuelWord(); w != "" {
			info += w + "\n" // whose metal duel it is, his gearlings' too (entity/metalmoogie.go)
		}
	case *entity.Player:
		info += fmt.Sprintf("[%s] ServerID=%d ObjID=%d\n", t.Name, t.ServerID, objectID)
		info += fmt.Sprintf("HP=%d/%d Power=%d/%d\n", t.HP, t.MaxHP, t.Power, t.MaxPower)
		info += fmt.Sprintf("Level=%d\n", t.Level)
		info += fmt.Sprintf("STR=%d STA=%d AGI=%d DEX=%d\nWIS=%d INT=%d CHA=%d\n",
			t.Str, t.Sta, t.Agi, t.Dex, t.Wis, t.Int, t.Cha)
		info += fmt.Sprintf("AC=%d Poi=%d Dis=%d Fire=%d\nCold=%d Lit=%d Arc=%d\n",
			t.AC, t.PoisonR, t.DiseaseR, t.FireR, t.ColdR, t.LightningR, t.ArcaneR)
		info += fmt.Sprintf("Speed=%.1f\n", t.Speed)
		info += fmt.Sprintf("Pos=(%.1f, %.1f, %.1f)\n", t.X, t.Y, t.Z)
		info += fmt.Sprintf("Facing=%.2f\n", t.Facing)
		info += fmt.Sprintf("Model=%d Size=%.2f\n", t.ModelID, t.Size)
	default:
		info += fmt.Sprintf("[???] ObjID=%d\n", objectID)
	}
	return info
}

// sendCoachPage sends the current page of coaching destinations to the player:
// as many as its client's box holds beside "More..." and "Back" (navPage,
// dialogRoom: five a box, and four on a middle page, on a PS2).
func (h *InteractHandler) sendCoachPage(sess *session.Session, player *entity.Player) {
	dests := player.PendingCoachDests
	page := player.CoachPage
	total := len(dests)

	start, end, hasMore, hasBack := navPage(total, page, dialogRoom(sess))
	pageDests := dests[start:end]

	words, own := coachWordsByName[player.CoachBy] // a filmed coachman's (npcwords.go)
	options := make([]string, 0, len(pageDests)+2)
	for _, d := range pageDests {
		tag := ""
		if d.QuestStop {
			tag = questStopTag // a step of a quest under way there (questcoachway.go)
		}
		if d.SignLedger {
			label := signMyLedger
			if own && words.Sign != "" {
				label = words.Sign
			}
			options = append(options, label)
			continue
		}
		if own && !d.Ledgers && d.Submenu == nil {
			options = append(options, words.labelTagged(d, tag))
			continue
		}
		options = append(options, tagged(destLabel(d), tag)) // after the fee, at the end
	}
	if hasMore {
		options = append(options, "More...")
	}
	if hasBack {
		options = append(options, "Back")
	}

	greeting := "Greetings, traveler! Where would you like to go?"
	trips, every := false, false
	for _, d := range dests {
		every = every || d.Ledgers
		trips = trips || !d.Ledgers && !d.SignLedger
	}
	switch {
	case len(dests) > 0 && dests[0].Via != "":
		greeting = wayAskMany // a waysender's, as the reference server's dockmasters ask
	case !trips && every:
		greeting = everyLedgerAlone // a coachman's offer with no town (coachledger.go)
	case own && words.Greet != "":
		greeting = words.Greet
	case !trips && len(dests) > 0:
		greeting = ledgerOnlyAsk // the entry to sign his ledger alone (coachledger.go)
	}
	log.Printf("Coaching: page %d, showing %d dests (%d-%d of %d), options=%v", page, len(pageDests), start, end-1, total, options)
	h.sendOptionBox(sess, greeting, options)
}

// HandleDialogueOption handles the client's dialogue option selection (opcode 0x0035).
// Client sends: uint32 targetObjectID + byte selectedOption (255 = cancel).
func (h *InteractHandler) HandleDialogueOption(sess *session.Session, msg *protocol.Message) error {
	data := msg.Data()
	if len(data) < 5 {
		return nil
	}

	reader := buffer.NewReader(data)
	targetObjectID, _ := reader.ReadUint32()
	selectedOption, _ := reader.ReadByte()
	if targetObjectID&0xFF000000 != pollBoxMark {
		log.Printf("DialogueOption from %s: targetObjectID=%d option=%d", sess.RemoteAddr(), targetObjectID, selectedOption)
	}

	if h.gameWorld == nil {
		return nil
	}

	player := h.gameWorld.SessionPlayer(sess)
	if player == nil {
		return nil
	}

	if targetObjectID&0xFF000000 == pollBoxMark {
		if h.polls != nil {
			h.polls.answer(sess, player, targetObjectID, selectedOption)
		}
		return nil
	}
	// A quest's box (quests.go).
	if Quests().Answer(sess, player, targetObjectID, selectedOption) {
		return nil
	}
	// A GM trigger's popup (gmtriggers.go): its one answer changes nothing.
	if IsTriggerBox(targetObjectID) {
		return nil
	}
	// the welcome guide's (welcome.go); an old one does nothing
	if h.welcome.Answer(sess, player, targetObjectID, selectedOption) {
		return nil
	}
	// a place text's Done (entity/placetexts.go): nothing more
	if entity.IsPlaceTextBox(targetObjectID) {
		return nil
	}
	// a new character's welcome or merchant question (cityintro.go); an old one does nothing
	if h.intro.Answer(sess, player, targetObjectID, selectedOption) {
		return nil
	}
	// the Hardcore choice's (hardcoreask.go); an old one does nothing
	if hardcoreAnswer(sess, player, targetObjectID, selectedOption) {
		return nil
	}
	// A rehabilitator's question (rehab.go); an old one does nothing.
	if h.rehab.Answer(sess, player, targetObjectID, selectedOption) {
		return nil
	}
	// An advisor's cure (wereinfect.go); an old one does nothing.
	if Quests().AdvisorAnswer(sess, player, targetObjectID, selectedOption, h.spend) {
		return nil
	}
	// a dyer's question (dyer.go); an old one does nothing
	if h.dyer.Answer(sess, player, targetObjectID, selectedOption) {
		return nil
	}
	// a Weapon Enchanter's (enchanter.go)
	if h.enchanter.Answer(sess, player, targetObjectID, selectedOption) {
		return nil
	}
	// a poker table's (poker.go); an old one does nothing
	if PokerTables().Answer(sess, player, targetObjectID, selectedOption) {
		return nil
	}
	// a game of dice's (dice.go); an old one does nothing
	if DiceGames().Answer(sess, player, targetObjectID, selectedOption) {
		return nil
	}
	// a craps table's (craps.go); an old one does nothing
	if CrapsGames().Answer(sess, player, targetObjectID, selectedOption) {
		return nil
	}
	// Gardabrish's (slotupgrade.go); an old one does nothing
	if slotShop().Answer(sess, player, targetObjectID, selectedOption) {
		return nil
	}
	// the gem setter's (gemsetter.go); an old one does nothing
	if h.gemSetter.Answer(sess, player, targetObjectID, selectedOption) {
		return nil
	}
	// a token shop's (tokenshop.go); an old one does nothing
	if h.tokenShop.Answer(sess, player, targetObjectID, selectedOption) {
		return nil
	}
	// a groomer's (petgroomer.go); an old one does nothing
	if h.groomer.Answer(sess, player, targetObjectID, selectedOption) {
		return nil
	}
	// a genie's (genie.go); an old one does nothing
	if h.genie.Answer(sess, player, targetObjectID, selectedOption) {
		return nil
	}
	// a raid portal's (raidportal.go); an old one does nothing
	if h.answerRaidPortal(sess, player, targetObjectID, selectedOption) {
		return nil
	}
	// a Summoning Portal's (summonportal.go); an old one does nothing
	if h.portal.Answer(sess, player, targetObjectID, selectedOption) {
		return nil
	}
	// a Call of the Hero's (callhero.go); an old one does nothing
	if h.heroCalls.Answer(sess, player, targetObjectID, selectedOption) {
		return nil
	}
	// a board's boon (boardboon.go), before its other offer; an old one does nothing
	if h.answerBoardBoon(sess, player, targetObjectID, selectedOption) {
		return nil
	}
	// a board's offer (boardinvis.go); an old one does nothing
	if h.answerBoardInvis(sess, player, targetObjectID, selectedOption) {
		return nil
	}
	// the Board of Memories' (memoryboard.go); an old one does nothing
	if h.memories.Answer(sess, player, targetObjectID, selectedOption) {
		return nil
	}
	// a librarian's (librarian.go); an old one does nothing
	if h.library.Answer(sess, player, targetObjectID, selectedOption) {
		return nil
	}
	// a talk tree's (npctalk.go); an old one does nothing
	if h.answerTalk(sess, player, targetObjectID, selectedOption) {
		return nil
	}
	// Mr. Moogie's (moogie.go); an old one does nothing
	if h.answerMoogie(sess, player, targetObjectID, selectedOption) {
		return nil
	}
	// Dabrish's (dabrish.go); an old one does nothing
	if h.answerDabrish(sess, player, targetObjectID, selectedOption) {
		return nil
	}
	// the Heirloom Marks' (keeper.go, hotzones.go, relive.go); an old one does nothing
	if h.marks.answerKeeper(sess, player, targetObjectID, selectedOption) ||
		h.marks.answerHerald(sess, player, targetObjectID, selectedOption) ||
		h.marks.answerRelive(sess, player, targetObjectID, selectedOption) {
		return nil
	}
	// the Teleporter's (teleporter.go); an old one does nothing
	if h.answerTeleporter(sess, player, targetObjectID, selectedOption) {
		return nil
	}
	// a tour's host's (npctour.go); an old one does nothing
	if h.answerTour(sess, player, targetObjectID, selectedOption) {
		return nil
	}
	// a Mercenary Liaison's (merc.go); an old one does nothing
	if h.mercs.Answer(sess, player, targetObjectID, selectedOption) {
		return nil
	}
	// the PvP Events herald's (ctf.go); an old one does nothing
	if h.answerCTF(sess, player, targetObjectID, selectedOption) {
		return nil
	}
	// the Heroic Raids board's (heroicraids.go); an old one does nothing
	if h.answerHeroicRaids(sess, player, targetObjectID, selectedOption) {
		return nil
	}
	// the Dungeon Warden's (dungeons.go); an old one does nothing
	if h.answerDungeons(sess, player, targetObjectID, selectedOption) {
		return nil
	}
	// the Real Estate Listings' (homes.go); an old one does nothing
	if h.answerHomes(sess, player, targetObjectID, selectedOption) {
		return nil
	}
	// the Testing Heroes Vendor's (heroes.go); an old one does nothing
	if h.heroes.Answer(sess, player, targetObjectID, selectedOption) {
		return nil
	}
	// a Spell Archivist's (archivist.go); an old one does nothing
	if h.archivist.Answer(sess, player, targetObjectID, selectedOption) {
		return nil
	}
	// a run of mastery ranks' (cmrun.go); an old one does nothing
	if h.cm.AnswerRun(sess, player, targetObjectID, selectedOption) {
		return nil
	}
	// a mastery removal's second confirmation (classmastery.go); an old one
	// does nothing
	if h.cm.AnswerRemove(sess, player, targetObjectID, selectedOption) {
		return nil
	}
	// a coachman's offer to sign every ledger at once (coachledger.go); an
	// old one does nothing
	if h.answerEveryLedger(sess, player, targetObjectID, selectedOption) {
		return nil
	}
	// the auto-group queue's (autogroup.go)
	if answerAutoGroup(h.gameWorld, sess, targetObjectID, selectedOption) {
		return nil
	}
	// a self rez's question (entity/resurrect.go, respawn.go); an old one says so
	if entity.IsRezChoiceBox(targetObjectID) {
		h.answerRezChoice(sess, player, targetObjectID, selectedOption)
		return nil
	}
	// A duel's invitation or "Cancel duel?" (duel.go)
	if entity.IsDuelBox(targetObjectID) {
		h.gameWorld.DuelBoxAnswer(sess, targetObjectID, selectedOption, time.Now())
		return nil
	}

	// The technician's menu, before the travel list is consulted. A pick is
	// just a number; only the menu the player has open says what it means, and
	// reading a "format the disk" pick against a list of destinations is the
	// one mistake here that cannot be undone.
	if player.PendingHDDMenu != HDDMenuNone {
		menu := player.PendingHDDMenu
		if selectedOption == 255 {
			// Same rule as below: a close is not the player's last word, the
			// PS2 sends 255 before the real pick when two boxes are open. But
			// an ARMED format must not survive a closed box, so the arm goes
			// even though the menu stays.
			clearFormatArm(player.ServerID)
			return nil
		}
		player.PendingHDDMenu = HandleHDDMenuPick(sess, player, menu,
			int(selectedOption), func(t string) { h.npcSay(sess, t) })
		if next := HDDMenuFor(player.PendingHDDMenu); next != nil {
			h.sendOptionBox(sess, HDDGreeting, next)
		}
		return nil
	}

	// A spiritmaster's question (spiritmaster.go); a close (255) keeps it
	// open, as a travel list stays below.
	if player.PendingBind.Set {
		if selectedOption != 255 {
			h.answerBind(sess, player, selectedOption)
		}
		return nil
	}
	// A sparring dummy's level or element (sparring.go)
	if player.PendingSpar.Asked != 0 {
		if selectedOption != 255 {
			h.answerSpar(sess, player, selectedOption)
		}
		return nil
	}

	if len(player.PendingCoachDests) == 0 {
		return nil
	}

	// 255 is the client closing a dialogue box, and it is NOT reliably the
	// player's last word: the PS2 sends it immediately BEFORE the real
	// selection when more than one box is open (opening the dialogue twice is
	// easy, and the Interact rate limiter makes a double-click likely).
	// Observed 2026-08-06:
	//
	//   option=255   <- clears the list
	//   option=1     <- "Odus", dropped on the floor, no error anywhere
	//
	// Discarding the destinations here therefore ate a real pick and looked
	// exactly like the travel NPC ignoring the player. Only a selection or the
	// next Interact should replace the list; a close just closes the box.
	if selectedOption == 255 {
		return nil
	}

	// A pick is taken only by the NPC that offered the list: a closed box
	// leaves the list behind, and a player who walked off with it could
	// otherwise answer it from anywhere and travel from there.
	if !h.travelNPCNear(player) {
		log.Printf("DialogueOption: %s picked option %d away from npc %d's travel list; dropped",
			player.Name, selectedOption, player.CoachFrom)
		forgetDialogs(player)
		SendColoredChat(sess, talkOutOfReachLine, 255, 63, 63)
		return nil
	}

	// A waysender's box of its own words (npcwords.go)
	if player.WayStep != 0 {
		h.answerWay(sess, player, int(selectedOption))
		return nil
	}

	// A waysender's one trip, asked as Yes or No (waysender.go)
	if player.PendingYesNo {
		dest := player.PendingCoachDests[0]
		player.PendingCoachDests, player.PendingYesNo = nil, false
		if selectedOption == 0 {
			h.travel(sess, player, dest)
		}
		return nil
	}

	dests := player.PendingCoachDests
	page := player.CoachPage
	total := len(dests)

	start, end, hasMore, hasBack := navPage(total, page, dialogRoom(sess))
	destsOnPage := end - start

	idx := int(selectedOption)

	// Check for "More..." selection
	if hasMore && idx == destsOnPage {
		player.CoachPage++
		h.sendCoachPage(sess, player)
		return nil
	}

	// Check for "Back" selection
	moreOffset := 0
	if hasMore {
		moreOffset = 1
	}
	if hasBack && idx == destsOnPage+moreOffset {
		player.CoachPage--
		h.sendCoachPage(sess, player)
		return nil
	}

	// Destination selection
	destIdx := start + idx
	if idx >= destsOnPage || destIdx >= total { // an answer past the page's is none of its stops
		log.Printf("DialogueOption: invalid option %d (page %d, total %d)", selectedOption, page, total)
		player.PendingCoachDests = nil
		return nil
	}

	dest := dests[destIdx]
	player.PendingCoachDests = nil
	if dest.Submenu != nil {
		// no trip: a menu of its own (Freeport's Homelands, coachgroups.go)
		player.PendingCoachDests, player.CoachPage = dest.Submenu, 0
		h.sendCoachPage(sess, player)
		return nil
	}
	if dest.Ledgers {
		// no trip: a coachman's offer to sign every ledger (coachledger.go)
		h.askEveryLedger(sess, player)
		return nil
	}
	if dest.SignLedger {
		// no trip: the name in this coachman's ledger (coachledger.go)
		h.confirmLedger(sess, player)
		return nil
	}
	h.travel(sess, player, dest)
	return nil
}

// coachPickReach is how far from the NPC that offered a travel list a pick
// is still taken: three times the reach to talk (a dyer's colour pick's),
// room for a step back or a large coachman's bulk, never across a town.
const coachPickReach = entity.InteractRange * 3

// travelNPCNear is whether the NPC whose travel list the player has open
// (CoachFrom) is still in the world, in the player's world and within
// coachPickReach of the player across the ground.
func (h *InteractHandler) travelNPCNear(player *entity.Player) bool {
	if player.CoachFrom == 0 {
		return false
	}
	w, x, _, z, ok := h.gameWorld.NPCSpot(player.CoachFrom)
	if !ok || w != player.World {
		return false
	}
	dx, dz := x-player.X, z-player.Z
	return dx*dx+dz*dz <= coachPickReach*coachPickReach
}

// travel sends the player on a picked trip: a waysender's level and fee
// first (its words: the reference server's "Very well."), then the teleport.
func (h *InteractHandler) travel(sess *session.Session, player *entity.Player, dest entity.CoachDest) {
	if _, locked := WorldLocked(sess, dest.World); locked { // locked since the list was sent: before the fee
		h.sendDialogueBox(sess, TeleportClosed(dest.World))
		return
	}
	if dest.MinLevel > 0 && player.Level < dest.MinLevel {
		h.sendDialogueBox(sess, tooWeak(dest.Name))
		return
	}
	if dest.Fee > 0 && h.spend != nil && !h.spend(sess, player, dest.Fee) {
		h.sendDialogueBox(sess, fmt.Sprintf("The trip to %s costs %d tunar.", dest.Name, dest.Fee))
		log.Printf("Waysender: %s cannot pay %d for %s", player.Name, dest.Fee, dest.Name)
		return
	}
	if dest.Fee > 0 && h.spend != nil {
		economy.Spent(economy.Travel, player.CharServerID, player.Name, dest.Fee)
	}
	if dest.Via != "" {
		gone := wayGo
		if w, ok := wayScripts[dest.Via]; ok && w.Gone != "" {
			gone = w.Gone // its own (npcwords.go)
		}
		sess.Queue().AddWithSequence(buildClientMessage(dest.Via + ": " + gone))
	}
	h.warp(sess, player, dest)
}

// warp is travel's teleport alone: the player sent to the trip's landing, no
// level, fee or words (a Plane of Sky passage's key is its fare: skypass.go).
func (h *InteractHandler) warp(sess *session.Session, player *entity.Player, dest entity.CoachDest) {
	if _, locked := WorldLocked(sess, dest.World); locked { // contentlock.go
		h.sendDialogueBox(sess, TeleportClosed(dest.World))
		return
	}
	if h.gameWorld != nil {
		// over the floor there, never a hair under it (petition 4631: entity/triplanding.go)
		dest.Y = h.gameWorld.TripLandingY(dest.World, dest.X, dest.Y, dest.Z)
		// beside whoever stands there, never on their head (entity/openspot.go)
		dest.X, dest.Y, dest.Z = h.gameWorld.OpenLanding(player.ServerID, dest.World, dest.X, dest.Y, dest.Z)
	}
	log.Printf("Coaching: teleporting %s to %s (%.1f, %.1f, %.1f) world=%d",
		player.Name, dest.Name, dest.X, dest.Y, dest.Z, dest.World)

	// a trip (a coach, a harbor's boat, a waysender) neither breaks nor
	// carries a charm: petSystem's distance check (entity/charm.go's
	// charmRunRange) decides, a charmed pet within it running after its master

	// Increment teleport counter
	player.TeleportCounter++

	// Remember the world BEFORE the teleport so it survives a relog. This used
	// to be hardcoded to 0 in the send below, which was correct while every
	// route was intra-Tunaria and silently wrong the moment one was not.
	worldChanged := player.World != dest.World
	player.World = dest.World

	// Send teleport packet
	h.sendTeleport(sess, dest.World, dest.X, dest.Y, dest.Z, dest.Facing, player.TeleportCounter)

	// Hold the state channels until the client has loaded, and drop the
	// entities it can currently see. The client re-arms everything by sending
	// 0x0049 when it is done — see worldload.go.
	beginWorldLoad(sess, worldChanged)

	// Update player position in the world
	h.gameWorld.UpdatePosition(player.ServerID, dest.X, dest.Y, dest.Z, dest.Facing)
	h.gameWorld.ArmDungeonIntro(sess)
}

// sendDialogueBox sends a simple dialogue box (no options) to the client.
// C# reference: Entity.Interaction.SendDialogue with dialogueType = DialogueBox (0x0046)
// Wire format: uint16 opcode + uint32 counter(0) + int32 charCount + UTF-16LE string
func (h *InteractHandler) sendDialogueBox(sess *session.Session, text string) {
	msg := protocol.NewMessage(protocol.MessageTypeReliable, protocol.OpcodeDialogueBox)
	writer := buffer.NewWriter(msg.Span())

	writer.WriteUint16(uint16(protocol.OpcodeDialogueBox))
	writer.WriteUint32(0) // counter = 0 for simple dialogue
	protocol.WriteWideString(writer, dialogueText(text)) // '%' doubled, as SendDialogueBox

	msg.SetSize(writer.Position())
	sess.Queue().AddWithSequence(msg)
}

// sendOptionBox sends a dialogue with selectable options to the client.
// Wire format (from eqoa.live pcap): uint16 opcode + uint32 dialogueCounter + UTF-16LE text + byte optionCount + [UTF-16LE options...]
// The uint32 is a dialogue counter/ID (pcap shows values like 4), NOT the option count.
func (h *InteractHandler) sendOptionBox(sess *session.Session, text string, options []string) {
	msg := protocol.NewMessage(protocol.MessageTypeReliable, protocol.OpcodeQuestPopupMulti)
	writer := buffer.NewWriter(msg.Span())

	writer.WriteUint16(uint16(protocol.OpcodeQuestPopupMulti))
	writer.WriteUint32(0) // dialogue counter (not option count)
	protocol.WriteWideString(writer, text)
	if room := dialogRoom(sess); len(options) > room {
		options = options[:room] // CLIENT's box holds six (maxDialogOptions)
	}
	writer.WriteByte(byte(len(options))) // text options count
	for _, opt := range options {
		protocol.WriteWideString(writer, opt)
	}

	msg.SetSize(writer.Position())
	sess.Queue().AddWithSequence(msg)
}

// sendTeleport sends a teleport packet to the client.
// C# reference: ServerTeleportPlayer.cs (opcode 0x07F6)
// Wire format: uint16 opcode + int32 world + float32 x,y,z,facing + 8 bytes padding + uint32 counter
func (h *InteractHandler) sendTeleport(sess *session.Session, world byte, x, y, z, facing float32, counter uint32) {
	sendTeleportWarp(sess, world, x, y, z, facing, counter)
}

// sendTeleportWarp is the travel NPCs' teleport, as a plain function so the
// account pages can perform the same warp.
//
// THE COUNTER IS THE DIFFERENCE between this and sendTeleportGM, which is
// otherwise byte-for-byte identical and always writes 0. The travel NPCs
// increment a per-player counter for each warp; that is the path proven to work
// live, so anything that wants a warp to behave like a Harbormaster's has to
// send it the same way rather than approximately.
func sendTeleportWarp(sess *session.Session, world byte, x, y, z, facing float32, counter uint32) {
	msg := protocol.NewMessage(protocol.MessageTypeReliable, protocol.OpcodeTeleport)
	writer := buffer.NewWriter(msg.Span())

	writer.WriteUint16(uint16(protocol.OpcodeTeleport))
	writer.WriteByte(world) // world is enum World : byte in C#
	writer.WriteFloat32(x)
	writer.WriteFloat32(y)
	writer.WriteFloat32(z)
	writer.WriteFloat32(facing)
	// 8 bytes padding
	writer.WriteUint32(0)
	writer.WriteUint32(0)
	// Teleport counter
	writer.WriteUint32(counter)

	msg.SetSize(writer.Position())
	sess.Queue().AddWithSequence(msg)
}

// npcSay puts one line in the player's chat window, attributed to the
// technician. It is the same ClientMessage the chat command replies with, so
// the NPC and #hddsetup produce identical text for identical outcomes — the
// point of routing both through hddSetupCommand in the first place.
func (h *InteractHandler) npcSay(sess *session.Session, text string) {
	sess.Queue().AddWithSequence(buildClientMessage(HDDSetupNPC + ": " + text))
}
