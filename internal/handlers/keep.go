package handlers

// keep.go — the handlers' part of a session carried through a restart of the
// server process (claude-notes/session-keep-restart-20261106.md;
// session/keep.go, entity/keep.go and network/udp/keep.go have the rest).
//
// A character comes back as a login builds it (enterFromRecord), from the row
// the shutdown's save wrote; what the handlers keep of a session beside it is
// carried here: the server's copies of the client's item lists (which record
// each key the client sends names, until the dump below sends them anew), the
// auction's live forms and the quest marks and tracker the client asked for.
// Then, once the client has reported where it stands, it is sent a
// MemoryDump there, as a respawn sends one (CLIENT's Msg000D brings the
// client's copy of the character in line with this process's: its lists, its
// journal, its abilities; it keeps its scene and its world), with the run
// speed its effects give, its lockouts and, for a GM, its channel. A character
// that was dead respawns, as it would have.

import (
	"errors"
	"fmt"
	"log"
	"sort"
	"sync/atomic"
	"time"

	"github.com/eqoa/server/internal/database"
	"github.com/eqoa/server/internal/entity"
	"github.com/eqoa/server/internal/protocol"
	"github.com/eqoa/server/internal/session"
)

// keepChars is the character handler RegisterDefaultHandlers made, which a
// resume builds characters and sends dumps through; keepWindows its NPC window
// handler, which holds what the corpses hold.
var (
	keepChars   atomic.Pointer[CharacterHandler]
	keepWindows atomic.Pointer[NPCWindowHandler]
	keepTrades  atomic.Pointer[TradeHandler]
)

// KeptExtras is what a restart carries of the handlers' own state for a
// session.
type KeptExtras struct {
	Inventory     *KeptList `json:"inventory,omitempty"`
	Bank          *KeptList `json:"bank,omitempty"`
	AuctionForm   bool      `json:"auction_form,omitempty"`
	QuestMarks    bool      `json:"quest_marks,omitempty"`
	QuestProgress bool      `json:"quest_progress,omitempty"`
	// QuestMarkFilter is the map's quest filter the client asked for with
	// the marks (questmarksfilter.go; 0 every quest)
	QuestMarkFilter uint8 `json:"quest_mark_filter,omitempty"`
	// QuestHeadMarks is whether the client asked for the marks over the
	// NPCs' heads (questheadmarks.go)
	QuestHeadMarks bool `json:"quest_head_marks,omitempty"`
	// QuestHeadRepeats is whether it tells a repeatable quest's apart.
	QuestHeadRepeats bool `json:"quest_head_repeats,omitempty"`
	// QuestSpawns: each [quest, step] whose spawns stood for the character at the
	// freeze (alive or a corpse lying). A keep restart carries no quest spawn, so
	// at the resume those steps are owed theirs again, at their fixed location
	// or before the player (questevents.go's respawnLost).
	QuestSpawns       [][2]int              `json:"quest_spawns,omitempty"`
	QuestSpawnRetries []KeptQuestSpawnRetry `json:"quest_spawn_retries,omitempty"`
	// QuestPorts: of those, the ports (entity/port.go) a fresh spawn would not
	// have: on its port's place, bound by a rune (questrune.go). Put back on
	// the spawns made again
	QuestPorts []KeptQuestPort `json:"quest_ports,omitempty"`
	// QuestHeld: the steps whose spawns wait for it back at their fight
	// (questheld.go)
	QuestHeld []KeptQuestHeld `json:"quest_held,omitempty"`
	// LootOpen: its client has a corpse's window open (ResumeCharacter closes it)
	LootOpen bool `json:"loot_open,omitempty"`
	// Trading: it was in a trade, asked or open. A trade does not come
	// through (its offers are the old process's), and its client's window
	// would stand open on nothing: ResumeCharacter calls it off as the other
	// side's cancel does (0x0056 1, which CLIENT takes whatever its id), and
	// says why.
	Trading bool `json:"trading,omitempty"`
	// Silenced: a GM silenced its character (Silence; keepgm.go)
	Silenced bool `json:"silenced,omitempty"`
}

// ResumeTradeLine is what a player whose trade the restart ended is told.
const ResumeTradeLine = "Your trade was called off by the server update. Nothing changed hands."

// KeptList is an item list's copy (itemlist.go's invList); Cap the records
// the client's list holds (0, or a file from before it: CLIENT's 40).
type KeptList struct {
	Recs []KeptListRec `json:"recs"`
	Next uint32        `json:"next"`
	Cap  int           `json:"cap,omitempty"`
	// Kept: the items of the rows kept beside the list (invList.kept)
	Kept []int `json:"kept,omitempty"`
	// Page: a bank list's page of the account bank (invList.page, accountbank.go)
	Page int `json:"page,omitempty"`
	// Most, KeptN: a grandfathered list's limit and the rows kept beside it
	// (invList.most, keptN, itemlists.go)
	Most  int `json:"most,omitempty"`
	KeptN int `json:"keptn,omitempty"`
}

// KeptListRec is one of a KeptList's records.
type KeptListRec struct {
	Key     uint32 `json:"key"`
	Item    int    `json:"item"`
	Pattern int    `json:"pattern"`
	Qty     int    `json:"qty"`
}

func keptList(l *invList) *KeptList {
	if l == nil {
		return nil
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	k := &KeptList{Next: l.next, Recs: make([]KeptListRec, 0, len(l.recs)), Cap: l.cap, Page: l.page, Most: l.most, KeptN: l.keptN}
	for _, r := range l.recs {
		k.Recs = append(k.Recs, KeptListRec{Key: r.key, Item: r.itemID, Pattern: r.patternID, Qty: r.qty})
	}
	for id := range l.kept {
		k.Kept = append(k.Kept, id)
	}
	sort.Ints(k.Kept)
	return k
}

func (k *KeptList) list() *invList {
	if k == nil {
		return nil
	}
	l := &invList{next: k.Next, recs: make([]invRec, 0, len(k.Recs)), cap: k.Cap, page: k.Page, most: k.Most, keptN: k.KeptN}
	for _, r := range k.Recs {
		l.recs = append(l.recs, invRec{key: r.Key, itemID: r.Item, patternID: r.Pattern, qty: r.Qty})
	}
	if len(k.Kept) > 0 {
		l.kept = make(map[int]bool, len(k.Kept))
		for _, id := range k.Kept {
			l.kept[id] = true
		}
	}
	return l
}

// KeepExtras is what the handlers keep of sess; p is its player (nil before
// one).
func KeepExtras(sess *session.Session, p *entity.Player) KeptExtras {
	k := KeptExtras{Inventory: keptList(sessionInvList(sess)), Bank: keptList(sessionBankList(sess))}
	if h := keepChars.Load(); h != nil && h.auction != nil {
		h.auction.formMu.Lock()
		k.AuctionForm = h.auction.form[sess]
		h.auction.formMu.Unlock()
	}
	if q := Quests(); q != nil && p != nil {
		k.QuestMarks, k.QuestProgress, k.QuestMarkFilter = q.keptFlags(p)
		k.QuestHeadMarks = q.headMarksOn(p)
		k.QuestHeadRepeats = k.QuestHeadMarks && q.gw.QuestHeadRepeatsKnown(p)
		k.QuestSpawns = q.standingSpawns(p.CharServerID)
		k.QuestSpawnRetries = q.keepSpawnRetries(p.CharServerID)
		k.QuestPorts = q.standingPorts(p.CharServerID)
		k.QuestHeld = q.keptHeld(p.CharServerID)
	}
	if h := keepWindows.Load(); h != nil {
		ls := h.loots()
		ls.mu.Lock()
		_, k.LootOpen = ls.open[sess]
		ls.mu.Unlock()
	}
	if h := keepTrades.Load(); h != nil {
		k.Trading = h.trading(sess) // a player's or a merc's (merctrade.go)
	}
	if c := keepChat.Load(); c != nil && p != nil {
		k.Silenced = c.silencedChar(p.CharServerID) // keepgm.go
	}
	return k
}

// keptFlags is whether p's client asked for the quest marks and the tracker,
// and the marks' filter (questmarksfilter.go).
func (q *QuestEngine) keptFlags(p *entity.Player) (marks, progress bool, filter uint8) {
	q.mu.Lock()
	defer q.mu.Unlock()
	c := q.namedLocked(p.CharServerID, p.Name)
	return c.marksOn, c.progressOn, c.marksFilter
}

// KeptCorpse is what a corpse holds as a restart carries it, for the creature the
// World carries dead (entity.KeptNPC). A corpse no one has opened has nothing to
// keep: its contents are rolled when it first is, in whichever process. One that
// has been must be kept, even with nothing left on it: forgotten, its next opener
// would roll it all again, coins too (they went to the first opener: a corpse
// here holds none but one rolled at its death and not looked into: Unseen). A loot step's drops lie on it from the kill, opened or not.
// A window open on one is closed at the resume: the dump tells its client it holds
// no corpse (CLIENT's HaveCorpse, Msg000D) and the window would stand there saying
// "Empty" over a corpse that is not; the client opens it again.
type KeptCorpse struct {
	ID     uint32                        `json:"id"`
	Died   time.Time                     `json:"died"`
	Opened bool                          `json:"opened,omitempty"`
	Items  []database.CharInventoryEntry `json:"items,omitempty"`
	// Unseen is one no one has looked into, known all the same for its kill was rolled (a
	// raid's, a group's under need before greed: raidloot.go), Tunar the coins it holds until
	// someone does (corpsecoins.go)
	Unseen bool `json:"unseen,omitempty"`
	Tunar  int  `json:"tunar,omitempty"`
	// Drops are its loot steps' drops, all under keptDropsKey (questloot.go's restoreDrops)
	Drops map[uint32][]database.CharInventoryEntry `json:"drops,omitempty"`
	// Raid is its raid's hold (raidloot.go: keepRaid), nil for none
	Raid *KeptRaidCorpse `json:"raid,omitempty"`
	// Shares are its No Trade stacks shared one to a character (lootshare.go)
	Shares []KeptShare `json:"shares,omitempty"`
	// Right is its kill group (lootrights.go), nil for none: the corpse anyone's.
	// Without it every corpse lay open to all after a restart, a stranger's
	// first opening taking the coins and the items (the owner, 2026-11-12).
	Right *KeptRight `json:"right,omitempty"`
}

// KeptRight is a corpse's kill group: the characters the kill counted for and
// the killer's group (kept by its id: RestoreGroups forms each again under it).
type KeptRight struct {
	Chars []uint32 `json:"chars"`
	Group uint32   `json:"group,omitempty"`
	// OpenAt is when the corpse is anyone's (lootrights.go), absent never
	OpenAt *time.Time `json:"open_at,omitempty"`
	// Fought are a Heroic Raid's fighters (lootrights.go), absent for any other
	Fought []uint32 `json:"fought,omitempty"`
}

// keptRight is the kill group h holds for the corpse of the death died, nil
// for none.
func (h *NPCWindowHandler) keptRight(id entity.EntityID, died time.Time) *KeptRight {
	v, ok := h.killRights.Load(id)
	if !ok {
		return nil
	}
	r := v.(lootRight)
	if !r.died.Equal(died) {
		return nil
	}
	k := &KeptRight{Group: r.group}
	if !r.openAt.IsZero() {
		at := r.openAt
		k.OpenAt = &at
	}
	for c := range r.chars {
		k.Chars = append(k.Chars, c)
	}
	sort.Slice(k.Chars, func(i, j int) bool { return k.Chars[i] < k.Chars[j] })
	for c := range r.fought {
		k.Fought = append(k.Fought, c)
	}
	sort.Slice(k.Fought, func(i, j int) bool { return k.Fought[i] < k.Fought[j] })
	return k
}

// KeepCorpses is what the corpses that lie now hold (KeptCorpse).
func KeepCorpses() []KeptCorpse {
	h := keepWindows.Load()
	if h == nil || h.corpseLies == nil {
		return nil
	}
	ls := h.loots()
	ls.mu.Lock()
	defer ls.mu.Unlock()
	ids := make(map[entity.EntityID]bool, len(ls.corpses)+len(ls.drops))
	for id := range ls.corpses {
		ids[id] = true
	}
	for id := range ls.drops {
		ids[id] = true
	}
	h.killRights.Range(func(key, _ any) bool {
		ids[key.(entity.EntityID)] = true // a corpse no one opened is still its kill group's
		return true
	})
	var out []KeptCorpse
	for id := range ids {
		died, lies := h.corpseLies(id)
		if !lies {
			continue
		}
		k := KeptCorpse{ID: uint32(id), Died: died}
		if c := ls.corpses[id]; c != nil && c.died.Equal(died) {
			k.Opened, k.Items, k.Unseen, k.Tunar = true, c.items, !c.opened, c.tunar
			k.Raid = keepRaid(ls, c, h.raidClock())
			k.Shares = keepShares(c.shares)
		}
		if d := ls.drops[id]; d != nil && d.died.Equal(died) {
			k.Drops = d.kept()
		}
		k.Right = h.keptRight(id, died)
		if k.Opened || len(k.Drops) > 0 || k.Right != nil {
			out = append(out, k)
		}
	}
	return out
}

// RestoreCorpses puts back what the corpses hold, once the World has its dead
// again, and reports how many it did: one whose creature does not lie dead of the
// same death (its row gone, or a data step made it another) is passed over.
func RestoreCorpses(kept []KeptCorpse) int {
	return RestoreCorpsesAs(kept, nil)
}

// RestoreCorpsesAs is RestoreCorpses with the copies' corpses the World made
// again under new ids (entity.RestoreCopies: old id to new; an id not in it
// is its own).
func RestoreCorpsesAs(kept []KeptCorpse, ids map[entity.EntityID]entity.EntityID) int {
	h := keepWindows.Load()
	if h == nil || h.corpseLies == nil {
		return 0
	}
	ls := h.loots()
	ls.mu.Lock()
	defer ls.mu.Unlock()
	n := 0
	for _, k := range kept {
		id := entity.EntityID(k.ID)
		if to, ok := ids[id]; ok {
			id = to
		}
		died, lies := h.corpseLies(id)
		if !lies || !died.Equal(k.Died) {
			continue
		}
		if k.Opened {
			c := &corpse{died: died, items: k.Items, tunar: k.Tunar, opened: !k.Unseen, shares: restoreShares(k.Shares)}
			ls.corpses[id] = c
			if restoreRaid(ls, id, c, k.Raid, h.raidClock()) {
				h.startRaidWorker() // its rolls and holds end on time
			}
		}
		if len(k.Drops) > 0 {
			ls.drops[id] = restoreDrops(died, k.Drops)
		}
		if k.Right != nil {
			r := lootRight{died: died, chars: make(map[uint32]bool, len(k.Right.Chars)), group: k.Right.Group}
			if k.Right.OpenAt != nil {
				r.openAt = *k.Right.OpenAt
			}
			for _, c := range k.Right.Chars {
				r.chars[c] = true
			}
			for _, c := range k.Right.Fought {
				if r.fought == nil {
					r.fought = map[uint32]bool{}
				}
				r.fought[c] = true
			}
			h.killRights.Store(id, r)
		}
		n++
	}
	return n
}

// resumeMoved is whether loginSpawn put a resumed character elsewhere than where it was saved (where its client
// stands): another world, or more than a step's worth away.
func resumeMoved(saved, now *database.CharacterRecord) bool {
	if saved.World != now.World {
		return true
	}
	dx, dz := float64(saved.X-now.X), float64(saved.Z-now.Z)
	return dx*dx+dz*dz > 25*25
}

// ResumeCharacter builds the character of a session carried through a restart
// from its row, as a login does, and gives it what was kept: the handlers' and
// the World's (entity.KeptPlayer). Its client is in the world already; its
// dump comes later (ResumeDump). The session must name the character of its
// own account.
func ResumeCharacter(sess *session.Session, ex KeptExtras, kp entity.KeptPlayer, now time.Time) (*entity.Player, error) {
	h := keepChars.Load()
	if h == nil || h.gameWorld == nil || h.store == nil {
		return nil, errors.New("no character handler")
	}
	record, err := h.store.GetByServerID(sess.CharacterServerID())
	if err != nil {
		return nil, fmt.Errorf("character %d: %w", sess.CharacterServerID(), err)
	}
	if acct := sess.AccountID(); acct == 0 || record.AccountID != acct {
		return nil, fmt.Errorf("character %d ('%s') is account %d's, the session's is %d", record.ServerID, record.CharName, record.AccountID, acct)
	}
	if h.store.DB() != nil {
		// a fallen Hardcore character is never put back (hardcore.go): its
		// client is told the server went down, and its login refuses it
		if st, err := h.store.DB().HardcoreOf(uint32(record.ServerID)); err == nil && st.Fallen() {
			return nil, fmt.Errorf("character %d ('%s') is a fallen Hardcore character", record.ServerID, record.CharName)
		}
	}
	if record.CharName != kp.Name && kp.Name != "" {
		return nil, fmt.Errorf("character %d is '%s' now, it was '%s'", record.ServerID, record.CharName, kp.Name)
	}
	saved := *record // where it was saved, where its client stands
	player := h.enterFromRecord(sess, record)
	if player == nil {
		return nil, fmt.Errorf("character %d: no player made", record.ServerID)
	}
	if resumeMoved(&saved, record) || (kp.World == entity.DuelArenaWorld && record.World != int(kp.World)) {
		// loginSpawn put it elsewhere (a dungeon's instance gone with the restart, a home it may not stand in, a
		// server world rebuilt): its client's reports are of the old place until its dump moves it
		sess.SetResumeMoved(true)
		log.Printf("Keep: '%s' was at (%.1f, %.1f, %.1f) world=%d, resumes at (%.1f, %.1f, %.1f) world=%d: its dump moves it there",
			record.CharName, saved.X, saved.Y, saved.Z, saved.World, record.X, record.Y, record.Z, record.World)
	}
	h.gameWorld.RestoreKeptPlayer(sess, kp, now)
	ReofferServerWorlds(sess) // a world the restart added or rebuilt, built by its client in the world (serverworlds.go)
	if kp.Pet != nil {
		h.restorePet(sess, *kp.Pet, now) // its pet, summoned or charmed (entity/keeppet.go)
	}
	if kp.SidePet != nil {
		h.restorePet(sess, *kp.SidePet, now) // the animal beside it (entity/stackcharm.go)
	}
	for _, km := range entity.KeptMercsOf(&kp) {
		mercsH.Load().Restore(sess, player, km, now) // its mercenaries, out and on standby (merc.go, entity/keepmerc.go)
	}
	if kp.Familiar != nil {
		familiarsH.Load().Restore(sess, *kp.Familiar, now) // its familiar (familiar.go)
	}
	if len(kp.Totems) > 0 {
		h.gameWorld.RestoreTotems(sess, kp.Totems, now) // its totems, where they stood (entity/totem.go)
	}
	resumeRecord(player.CharServerID) // its target window's record lines (combatrecord.go)
	if kp.Jumps && !h.gameWorld.JumpsAllowed() {
		// offered the jump before a restart into a server without them (jump.go)
		SendJumpsOff(sess)
	}
	if kp.ClassLabels {
		sess.SetClassLabels(true) // the session's (classlabels.go)
	}
	// its client keeps the race labels', the class labels' and the race looks'
	// lists; a data step in the hold may have changed them (keepbatch.go: read
	// once for everyone a restart puts back)
	h.resumeLists(sess, kp.RaceLabels, kp.ClassLabels)
	// and the NPCs' body tints, to a client that asked (npctint.go)
	h.gameWorld.RefreshNPCTints(sess)
	// and the decoration lights, the same (decorlights.go)
	h.gameWorld.RefreshDecorLights(sess)
	// the lists the client has, until its dump sends them anew
	pack, bank := ex.Inventory.list(), ex.Bank.list()
	// held to the limits as this server has them for the session now (its
	// dump, ResumeDump, makes the lists anew): a file from before the lists
	// were grandfathered (the restart that turns world.grandfather_pack_slots
	// on), or from a server whose limits differ (world.og_pack_slots: an [OG]
	// account's are its own, entity/itemslots.go), holds to it from now, and a
	// list no longer grandfathered holds to its size alone
	og := sessionOG(sess)
	regrand := func(l *invList, isBank bool) bool {
		if l == nil {
			return false
		}
		on, lim := listGrandfathered(isBank, og, sharedBank(player))
		if !on {
			l.most, l.keptN = 0, 0
			return false
		}
		return l.most != lim
	}
	needPack, needBank := regrand(pack, false), regrand(bank, true)
	if (needPack || needBank) && h.inventoryStore != nil {
		if kp, kb, err := h.inventoryStore.KeptItemRows(player.CharServerID); err == nil {
			if needPack {
				grandfatherList(pack, false, kp, og, sharedBank(player))
			}
			if needBank {
				grandfatherList(bank, true, kb, og, sharedBank(player))
			}
		} else {
			log.Printf("Keep: character %d's kept rows: %v", player.CharServerID, err)
		}
	}
	if pack != nil {
		pack.bank = bank                     // a Lore item in the bank is one held (itemlist.go's loreRoom)
		pack.bankShared = sharedBank(player) // but not one in the account's (petition 2453)
	}
	sess.SetInventoryList(pack)
	sess.SetBankList(bank)
	if ex.AuctionForm && h.auction != nil {
		h.auction.formMu.Lock()
		h.auction.form[sess] = true
		h.auction.formMu.Unlock()
	}
	// a resume into world.vanilla_ui: what the client had asked for ends,
	// and it is told what is off (vanillaui.go)
	stopKeptQoL(h.gameWorld, sess)
	SendVanillaUI(sess)
	if !sess.MemoryBoard() {
		// its client may show the Board of Memories' window, its answer lost: a server from before it was kept wrote
		// the session down. One that shows none ignores the offer, as at the world entry.
		SendMemoryBoardOffer(sess)
	}
	if !sess.LoreBooks() {
		SendLoreBooksOffer(sess) // its answer lost with a session kept before it (librarian.go)
	}
	if !sess.GuildWindow() {
		SendGuildFinderOffer(sess) // a server from before the list kept no answer
	}
	if has, _ := sess.GroupFinder(); !has {
		SendGroupFinderOffer(sess) // the same (groupfinder.go)
	}
	if has, _ := sess.Chess(); !has {
		SendChessOffer(sess) // the same (chess.go)
	}
	// its map's quest marks and its tracker, by the record not asked for: offered
	// again, as at a world entry. A client with its Quest Helper off answers
	// nothing; one whose ask the server before this lost (ReloadCharacter forgot
	// both until 2026-12-27) asks afresh.
	if !ex.QuestMarks {
		SendQuestMarkersOffer(sess)
	}
	if !ex.QuestProgress {
		SendQuestProgressOffer(sess)
	}
	resumeMailOffer(sess)
	// what its box holds now: a data step in the hold may have added to it,
	// and a server from before the icon never said (mailstatus.go)
	refreshMailStatus(sess, player)
	if q := Quests(); q != nil {
		q.oweSpawns(player.CharServerID, ex.QuestSpawns)
		q.restoreSpawnRetries(player.CharServerID, ex.QuestSpawnRetries)
		q.owePorts(player.CharServerID, ex.QuestPorts)
		q.restoreHeld(player.CharServerID, ex.QuestHeld)
	}
	if q := Quests(); q != nil && QoLOnFor(sess) {
		if ex.QuestMarks {
			q.SetMarkersFiltered(sess, player, true, ex.QuestMarkFilter)
		}
		if ex.QuestProgress {
			q.SetProgress(sess, player, true)
		}
		if ex.QuestHeadMarks {
			q.resumeHeadMarks(player, ex.QuestHeadRepeats)
		}
	}
	resumeWindows(sess, ex)
	if c := keepChat.Load(); c != nil && ex.Silenced {
		c.silenceChar(player.CharServerID) // keepgm.go
	}
	return player, nil
}

// resumeWindows closes what a resumed client has open over state that did not
// come through: a corpse's window (its corpse is still there to open again) and
// a trade's.
func resumeWindows(sess *session.Session, ex KeptExtras) {
	if ex.LootOpen {
		queueReliable(sess, protocol.OpcodeClientCloseLoot, closeLootPayload())
	}
	if ex.Trading {
		queueReliable(sess, protocol.OpcodeTradeUI, tradeSub(1, 0, nil))
		SendClientMessage(sess, ResumeTradeLine)
	}
}

// ResumeLine is what a player carried through a restart is told once back.
const ResumeLine = "The server was updated. You stayed in the world."

// updateRGB is the colour of the server's words about its own update (the
// minute's warning, the update begun, the update over): a turquoise nothing
// else is said in, as in white they were lost among the experience and the
// standings (Live petition 7405).
var updateRGB = [3]byte{0x40, 0xFF, 0xD0}

// SendUpdateLine says text, a line about the server's own update, to sess.
func SendUpdateLine(sess *session.Session, text string) {
	SendColoredChat(sess, text, updateRGB[0], updateRGB[1], updateRGB[2])
}

// ResumeDump sends a resumed session's client its MemoryDump where its
// character stands now (respawned home if it was dead when the restart came),
// with what the dump leaves out: the run speed its effects give, its lockouts
// and, for a GM's client, the GM channel and its flight; and the line that says
// what happened. It reports whether the session has a character.
func ResumeDump(sess *session.Session, dead bool) bool {
	if h := keepChars.Load(); h != nil && h.gameWorld != nil && h.store != nil {
		if p := h.gameWorld.SessionPlayer(sess); p != nil {
			changed, err := h.store.DB().ReturnIcetombRelic(p.CharServerID, 0)
			if err != nil {
				log.Printf("Icetomb: could not restore character %d's equipment on resume: %v", p.CharServerID, err)
			} else if changed {
				h.applyEquipmentFromDB(p, p.CharServerID, false)
			}
		}
	}
	if !dumpWhereItStands(sess, dead) {
		return false
	}
	SendUpdateLine(sess, ResumeLine)
	return true
}

// dumpWhereItStands is ResumeDump without its line: the session's MemoryDump
// where its character stands (home, respawned, when dead) and what the dump
// leaves out. It reports whether the session has a character.
func dumpWhereItStands(sess *session.Session, dead bool) bool {
	h := keepChars.Load()
	if h == nil || h.gameWorld == nil {
		return false
	}
	gw := h.gameWorld
	p := gw.SessionPlayer(sess)
	if p == nil {
		return false
	}
	if dead {
		// what the respawn it was waiting for does: home, whole, a dump
		h.respawnPlayer(sess, p)
	} else {
		gw.SyncSelfChannels(sess)
		snap, ok := gw.PlayerSnapshot(p.ServerID)
		if !ok {
			return false
		}
		h.queueMemoryDump(sess, &snap)
	}
	h.SendPlayerSpeed(sess, gw.PlayerSpeed(sess, entity.RunSpeed))
	// the weather again in full, after the dump that reset the client's
	// atmosphere: its byte at once (0x00C7) and, to a client that draws them,
	// the timelines (0x7E94), a GM's weather put back by the restart among them
	gw.WeatherResend(sess)
	// its client may swing on through the restart with no 0x000F: the hands'
	// swing for that (entity/attack.go pressUnsentLocked)
	handsChanged(gw, h.inventoryStore, sess, p)
	if dead {
		gw.SendPvPStill(sess) // its lockouts went with the respawn's dump
	} else if n := gw.SendTakenOver(sess, time.Now()); n > 0 {
		log.Printf("Keep: '%s' told its %d lockouts", p.Name, n)
	}
	if h.gmChannel != nil {
		h.gmChannel(sess)
	}
	// and a GM in the air is still in the air: the dump stood it where it is
	// and said nothing of flight (fly.go)
	if on, _ := gw.Flying(sess); on {
		SendFlying(sess, true)
		if nc, _ := gw.Noclip(sess); nc {
			SendNoclip(sess, true) // and through walls (noclip.go)
		}
	}
	return true
}

// restorePet gives the resumed player back the pet the restart carried
// (entity/keeppet.go, petition 1363): a summoned one by its spell's record as
// the database has it now, a charmed one by its creature.
func (h *CharacterHandler) restorePet(sess *session.Session, k entity.KeptPet, now time.Time) {
	var spell *entity.CastSpell
	if k.Spell != 0 && h.spellbookStore != nil {
		sp, err := h.spellbookStore.SpellPattern(k.Spell)
		row, _, err2 := h.spellbookStore.SpellEffectRow(k.Spell)
		if err == nil && err2 == nil && sp != nil {
			s := castSpellRow(&database.CharSpellEntry{Pattern: *sp}, row)
			spell = &s
		} else {
			log.Printf("Keep: the pet %q's spell %d: %v %v", k.Name, k.Spell, err, err2)
		}
	}
	h.gameWorld.RestorePet(sess, k, spell, now)
}
