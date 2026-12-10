package handlers

import (
	"database/sql"
	"errors"
	"log"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/eqoa/server/internal/database"
	"github.com/eqoa/server/internal/entity"
	"github.com/eqoa/server/internal/protocol"
	"github.com/eqoa/server/internal/session"
)

// genie.go — the Genie's Lamp (the user, 2026-11-06: "lets give players a
// heirloom shop and bank NPC(doesnt replace pet slot) make it a genie. the
// item is a lamp in their inventory, infinite uses. when the player prompts,
// choice for bank and choice to buy/sell at shop. genie disappears after the
// prompt is gone", then "also give third option to genie for blacksmith", then,
// 2026-11-07, "lets add rehab to genie from lamp heirloom", then, 2026-11-08,
// "add an armor dyer near dabrish too and on genie").
//
// The lamp is an item record of CLIENT's usable type named GenieLampName
// (tools/seed_genie_lamp.py makes it and puts it among every combo's starting
// items; a character with none is given one at its login, giveGenieLamp).
// Its Use (the item menu's or a quick slot's 0x003E, equip.go) is never
// spent: it brings the player's genie (entity/genie.go), which asks at once,
// in a box under mark genieBoxMark, what its master wishes: the bank, its
// wares or the forge, or nothing. Talking to it asks again (a window may be
// swapped for another: the bank for the shop, with no second rub of the
// lamp); anyone else is answered one line. It lingers (the owner, 2026-11-16:
// "the genie disappears too quick let him linger heirloom genie lamp"; it had
// gone at any answer): while a window it opened holds, and GenieLinger after
// any answer or the box closed (a box CLIENT declines at once, because a menu
// was up when it came, leaves its GenieWait as it was: the genie waits to be
// talked to). Rehabilitation is a rehabilitator's
// menu under the genie's name (rehab.go), its boxes the same and owing nothing to
// the genie, which lingers by; "Dye my armor" is an Armor Dyer's questions so
// (Dyer.Offer, dyer.go), the sixth answer filling CLIENT's box. The windows are
// CLIENT's own:
//   - the bank: 0x124D, empty (the dispatcher's case opens it from the game
//     screen, which an answered box returns to: VIWndGame's 276, mode 0); its
//     moves carry CLIENT's target, whatever it is (VIBankControl), so any id
//     is the genie's while the window is the player's;
//   - its wares: 0x00B7 with GenieWindowID as the merchant, which CLIENT
//     hands back with each buy and sale (m_p1B300): an Heirloom Outfitter's
//     catalog (genieShop: the one selling the player's class's heirlooms with
//     the fewest other classes), the buyer's own view of each heirloom; buying
//     and selling are any merchant's (merchant.go);
//   - the forge: 0x0061 with GenieWindowID as the blacksmith (m_p22B78, handed
//     back with each repair), repairs at a blacksmith's price (blacksmith.go:
//     the item's value by its wear; heirlooms, worth nothing, mend free).
// On a server with capes (world.capes; capes.go) its wares are two shops to a
// client that draws capes (the user, 2026-11-09: "add heirloom capes to the
// genie and heirloom vendors"): "Your wares" asks again, "Heirloom gear" (the
// outfitter's catalog as before) or "Heirloom capes" (every heirloom cape, the
// npcitem list capeStock, which no outfitter's 40 has room for: a ranger's and
// a rogue's lists hold 37 already). Every other client is shown the gear at
// once, as it always was.
// windowNPC takes a window request as the genie's while the player holds the
// window (World.GenieWindowNPC: GenieReach from where the genie stood, in its
// world, alive, used within GenieWindowIdle). CLIENT sends nothing when the
// bank or the merchant window closes, so the window ends by those limits; the
// forge's close (0x0063) ends it at once. The genie stands while its window
// holds and leaves when it ends (the forge's close: GenieLinger after).

// GenieLampName is the lamp's record's name.
const GenieLampName = "Genie's Lamp"

// genieBoxMark marks a genie's question's id (beside the quests' 0x51, the
// triggers' 0x52, the duels' 0x53, the rehabilitators' 0x54, the advisors'
// 0x55, the dyers' 0x56 and the coachmen's ledgers' 0x57).
const genieBoxMark = 0x58000000

// genieDeclinedWithin is how soon a closed box counts as one CLIENT declined
// itself (Msg0034: a box that comes while a menu is up is answered 255 at
// once) rather than one the player closed.
const genieDeclinedWithin = 1500 * time.Millisecond

// The genie's answers, in the box's order.
const (
	genieBank = iota
	genieShop
	genieSmith
	genieRehab
	genieDye
	genieNothing
	// genieDismiss sends the genie away at once (Heirloom petition 4334, the owner's
	// yes of 2026-12-10, board 1627: "a menu option where it will dismiss him
	// immediately", so it is not targeted by mistake in a group). It is the
	// seventh answer, past CLIENT's six (RetailDialogRoom): a PS2's box is as it
	// was, and a client that shows more (vanilla's twelve) offers it.
	genieDismiss
)

var genieAnswers = []string{"My bank", "Your wares", "Mend my gear", "Rehabilitation", "Dye my equipment", "Nothing, thank you",
	"Dismiss the genie"}

// The genie's words (ours).
const (
	genieGreeting   = "Your wish is my command, master."
	genieQuestion   = "What do you wish?"
	genieNotYours   = "I answer only to the one who holds my lamp."
	genieFarewell   = "Until you rub the lamp again."
	genieNoWares    = "I have no wares for one of your calling."
	genieShopGreets = "Heirlooms for you, master."
	genieDismissed  = "As you wish, master."
	genieNoGenie    = "The lamp is cold. Try again in a moment."
	// a client that draws capes: which of its wares (capes.go)
	genieWaresQuestion = "Which wares, master?"
	genieCapesGreets   = "Heirloom capes for you, master."
)

// genieWares are the answers to genieWaresQuestion, in its box's order.
var genieWares = []string{"Heirloom gear", "Heirloom capes"}

// The genie's questions: its first (genieAnswers), and which wares
// (genieWares).
const (
	genieAskWhat = iota
	genieAskWares
)

// IsGenieBox reports a box a genie asked.
func IsGenieBox(id uint32) bool { return id&0xFF000000 == genieBoxMark }

// IsGenieLamp is whether an item record is the lamp: worn nowhere and so
// named.
func IsGenieLamp(p *database.ItemPatternRecord) bool {
	return p != nil && p.EquipSlot == -1 && strings.EqualFold(strings.TrimSpace(p.ItemName), GenieLampName)
}

// Genie runs the lamps' genies.
type Genie struct {
	gw      *entity.World
	db      *database.SQLiteDB
	windows *NPCWindowHandler
	now     func() time.Time

	mu    sync.Mutex
	seq   uint32
	asked map[uint32]genieAsk // by the character's serverid
	shops map[int]genieShopAt // the shop's catalog by class
	rehab *Rehab              // the rehabilitators' menu it offers (rehab.go)
	dyer  *Dyer               // the Armor Dyers' questions it offers (dyer.go)
}

type genieAsk struct {
	id    uint32
	at    time.Time
	stage int // genieAskWhat, genieAskWares
}

type genieShopAt struct {
	npcid int
	at    time.Time
}

// genieShopTTL is how long a class's shop is kept before it is looked for
// again (the outfitters' stock may change: tools/heirloom_epics.py).
const genieShopTTL = 10 * time.Minute

// NewGenie makes the genies over the world, the database (the outfitters'
// stock) and the window handler (the bank, the merchant, the blacksmith).
func NewGenie(gw *entity.World, db *database.SQLiteDB, windows *NPCWindowHandler) *Genie {
	g := &Genie{gw: gw, db: db, windows: windows, now: time.Now, asked: map[uint32]genieAsk{}, shops: map[int]genieShopAt{}}
	if windows != nil {
		windows.genie = g
	}
	return g
}

func (g *Genie) say(sess *session.Session, line string) {
	for _, part := range splitSay(entity.GenieName+": "+line, questBoxChars) {
		SendDialogueBox(sess, 0, part)
	}
}

func (g *Genie) ask(sess *session.Session, p *entity.Player) {
	g.askStage(sess, p, genieAskWhat, genieQuestion, genieAnswers)
}

// askStage asks the player one of the genie's questions.
func (g *Genie) askStage(sess *session.Session, p *entity.Player, stage int, question string, answers []string) {
	g.mu.Lock()
	g.seq++
	a := genieAsk{id: genieBoxMark | (g.seq & 0xFFFFFF), at: g.now(), stage: stage}
	g.asked[p.CharServerID] = a
	g.mu.Unlock()
	SendQuestPopupMulti(sess, a.id, question, answers)
}

// sellsCapes is whether the genie offers its capes to sess's client: one that
// draws capes (readsCapes), with capes in the capes' list (capeStock).
func (g *Genie) sellsCapes(sess *session.Session) bool {
	if !readsCapes(sess) || g.windows == nil || g.windows.inv == nil {
		return false
	}
	wares, err := g.windows.inv.GetNPCItems(capeStock)
	if err != nil {
		log.Printf("Genie: the capes' list: %v", err)
	}
	for _, w := range wares {
		if isCape(&w.Pattern) {
			return true
		}
	}
	return false
}

// openShop opens the genie's shop on the npcitem list catalog, greeting with
// greets (its record's NPCID set to it: the shop's requests are served from
// it, and a genie lingering may be asked for its gear after its capes). With
// no catalog it has no wares and lingers.
func (g *Genie) openShop(sess *session.Session, p *entity.Player, catalog int, greets string, now time.Time) {
	npc, id, ok := g.window(sess, entity.GenieShop, now)
	if !ok {
		return
	}
	g.gw.SetGenieCatalog(sess, catalog)
	if npc.NPCID == 0 || g.windows == nil {
		g.gw.EndGenieWindow(sess, entity.GenieShop, now)
		g.say(sess, genieNoWares)
		return
	}
	g.windows.openMerchant(sess, p, npc, id, greets)
}

// Summon is the lamp used: the player's genie comes and asks.
func (g *Genie) Summon(sess *session.Session, p *entity.Player) {
	if g == nil || g.gw == nil || p == nil {
		return
	}
	if _, err := g.gw.SummonGenie(sess, g.shopOf(int(p.Class)), g.now()); err != nil {
		log.Printf("Genie: %s's lamp: %v", p.Name, err)
		if !errors.Is(err, entity.ErrGenieNoPlayer) {
			g.say(sess, genieNoGenie)
		}
		return
	}
	g.say(sess, genieGreeting)
	g.ask(sess, p)
}

// Talk is a genie talked to: its master is asked again, anyone else told it
// is not theirs. It reports whether the NPC was a genie.
func (g *Genie) Talk(sess *session.Session, p *entity.Player, npc *entity.NPC) bool {
	if g == nil || g.gw == nil || p == nil || npc == nil {
		return false
	}
	genie, mine := g.gw.GenieOf(sess, npc)
	if !genie {
		return false
	}
	forgetDialogs(p)
	if !mine {
		g.say(sess, genieNotYours)
		return true
	}
	g.gw.GenieLingers(sess, entity.GenieWait, g.now()) // its time to be answered
	g.ask(sess, p)
	return true
}

// Answer is HandleDialogueOption's question for a genie's box. It reports
// whether the box was a genie's (an old one does nothing).
func (g *Genie) Answer(sess *session.Session, p *entity.Player, box uint32, option byte) bool {
	if !IsGenieBox(box) {
		return false
	}
	if g == nil || g.gw == nil || p == nil {
		return true
	}
	g.mu.Lock()
	a, ok := g.asked[p.CharServerID]
	if ok && a.id == box {
		delete(g.asked, p.CharServerID)
	}
	g.mu.Unlock()
	if !ok || a.id != box {
		return true
	}
	now := g.now()
	if a.stage == genieAskWares {
		switch int(option) {
		case 0: // Heirloom gear: its class's outfitter's catalog
			g.openShop(sess, p, g.shopOf(int(p.Class)), genieShopGreets, now)
		case 1: // Heirloom capes (capes.go)
			g.openShop(sess, p, capeStock, genieCapesGreets, now)
		case 255:
			if now.Sub(a.at) < genieDeclinedWithin {
				log.Printf("Genie: %s's client declined the box at once: the genie waits", p.Name)
				return true
			}
			g.gw.GenieLingers(sess, entity.GenieLinger, now)
		default:
			g.gw.GenieLingers(sess, entity.GenieLinger, now)
			g.say(sess, genieFarewell)
		}
		return true
	}
	switch int(option) {
	case genieBank:
		if !g.gw.GenieOpened(sess, entity.GenieBank, 0, now) {
			return true
		}
		queueReliable(sess, protocol.OpcodeBankUI, build(protocol.OpcodeBankUI, 2, nil))
		if g.windows != nil && g.windows.auction != nil { // what the auction house holds, filed (auction.go)
			g.windows.auction.bankOpened(sess, p)
		}
		log.Printf("Genie: %s opened the bank", p.Name)
	case genieShop:
		// a client that draws capes chooses its gear or its capes (capes.go);
		// every other is shown the gear at once
		if g.sellsCapes(sess) {
			g.askStage(sess, p, genieAskWares, genieWaresQuestion, genieWares)
			return true
		}
		g.openShop(sess, p, g.shopOf(int(p.Class)), genieShopGreets, now)
	case genieSmith:
		if _, id, ok := g.window(sess, entity.GenieSmith, now); ok {
			queueReliable(sess, protocol.OpcodeBlackSmithMenu, blacksmithPayload(id))
			log.Printf("Genie: %s opened the forge", p.Name)
		}
	case genieRehab:
		g.gw.GenieLingers(sess, entity.GenieLinger, now)
		if g.rehab == nil {
			g.say(sess, genieFarewell)
			return true
		}
		g.rehab.Offer(sess, p, entity.GenieName)
	case genieDye:
		g.gw.GenieLingers(sess, entity.GenieLinger, now)
		if g.dyer == nil {
			g.say(sess, genieFarewell)
			return true
		}
		g.dyer.Offer(sess, p, entity.GenieName)
	case genieDismiss:
		g.say(sess, genieDismissed)
		g.gw.DismissGenie(sess) // gone at once, its window with it
		log.Printf("Genie: %s dismissed the genie", p.Name)
	case 255:
		if now.Sub(a.at) < genieDeclinedWithin {
			// CLIENT's own: the box came while a menu was up; the genie
			// stays to be talked to
			log.Printf("Genie: %s's client declined the box at once: the genie waits", p.Name)
			return true
		}
		g.gw.GenieLingers(sess, entity.GenieLinger, now)
	default: // nothing, thank you
		g.gw.GenieLingers(sess, entity.GenieLinger, now)
		g.say(sess, genieFarewell)
	}
	return true
}

// window opens the genie's window of the kind, the genie standing while it
// holds; the window's id is its GenieWindowID.
func (g *Genie) window(sess *session.Session, kind entity.GenieWindow, now time.Time) (*entity.NPC, uint32, bool) {
	npc, ok := g.gw.GenieNPC(sess)
	if !ok {
		return nil, 0, false
	}
	id := entity.GenieWindowID(npc.ServerID)
	if !g.gw.GenieOpened(sess, kind, id, now) {
		return nil, 0, false
	}
	return npc, id, true
}

// windowNPC is windowNPC's question for the genie: the stand-in NPC when the
// request is the session's genie's window of that flag (GenieWindowNPC).
func (g *Genie) windowNPC(sess *session.Session, id uint32, flag int) (*entity.NPC, bool) {
	if g == nil || g.gw == nil {
		return nil, false
	}
	kind := entity.GenieNoWindow
	switch flag {
	case npcFlagBank:
		kind = entity.GenieBank
	case npcFlagMerchant:
		kind = entity.GenieShop
	case npcFlagBlacksmith:
		kind = entity.GenieSmith
	}
	if kind == entity.GenieNoWindow {
		return nil, false
	}
	return g.gw.GenieWindowNPC(sess, kind, id, g.now())
}

// shopOf is the npcitem list a genie sells a class: the Heirloom Outfitter's
// selling that class's heirlooms whose stock holds the fewest other classes'
// (the lowest id of those), 0 when none does; kept genieShopTTL.
func (g *Genie) shopOf(class int) int {
	if g.db == nil {
		return 0
	}
	g.mu.Lock()
	s, ok := g.shops[class]
	g.mu.Unlock()
	if ok && g.now().Sub(s.at) <= genieShopTTL {
		return s.npcid
	}
	var npcid int
	err := g.db.QueryRow(`SELECT i.npcid FROM npcitem i
		JOIN npcs n ON n.npc_id = i.npcid
		JOIN heirlooms h ON h.patternid = i.patternid
		WHERE n.npc_name = 'Heirloom Outfitter'
		GROUP BY i.npcid
		HAVING SUM(h.class = ?) > 0
		ORDER BY COUNT(DISTINCT h.class), i.npcid
		LIMIT 1`, class).Scan(&npcid)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		log.Printf("Genie: the shop of class %d: %v", class, err)
	}
	g.mu.Lock()
	g.shops[class] = genieShopAt{npcid: npcid, at: g.now()}
	g.mu.Unlock()
	return npcid
}

// genieLampID is the lamp's record, 0 when there is none.
func genieLampID(db *database.SQLiteDB) int { return keptItemID(db, GenieLampName, "Genie") }

// keptItemID is the record of an item every character keeps (the lamp, the
// fang: wolffang.go), worn nowhere and so named, 0 when there is none.
func keptItemID(db *database.SQLiteDB, name, tag string) int {
	var id int
	if err := db.QueryRow(`SELECT patternid FROM itempattern WHERE itemname = ? AND equipslot = -1 ORDER BY patternid LIMIT 1`,
		name).Scan(&id); err != nil && !errors.Is(err, sql.ErrNoRows) {
		log.Printf("%s: the record of %s: %v", tag, name, err)
	}
	return id
}

// heirloomsGiven is world.heirlooms: whether a login gives the kept items
// (giveGenieLamp, giveWolfFang, giveSummoningPortal). On unless told, so a
// server's characters keep what they were given.
var heirloomsGiven = func() *atomic.Bool {
	var b atomic.Bool
	b.Store(true)
	return &b
}()

// SetHeirloomsGiven turns the kept items' gift at a login on or off.
func SetHeirloomsGiven(on bool) {
	heirloomsGiven.Store(on)
}

// giveKeptItems is a login's gift, on a server that gives them: a character with
// no Genie's Lamp gets one, one with no Heirloom Fang of the Wolf that
// (wolffang.go), one with no Summoning Portal that (summonportal.go), and one
// with no Heirloom Jar of Breath that (jarofbreath.go). room
// is the records its client's pack and bank hold (itemlists.go's listCaps).
func (h *CharacterHandler) giveKeptItems(serverID uint32, room listSizes) {
	if !heirloomsGiven.Load() {
		return
	}
	h.giveGenieLamp(serverID, room)
	h.giveWolfFang(serverID, room)
	h.giveSummoningPortal(serverID, room)
	h.giveJarOfBreath(serverID, room)
}

// giveGenieLamp gives a character with no lamp one at its login, before its
// items are read: in the pack while it holds fewer records than its client's
// pack holds (room: worn ones among them), else the bank while it holds fewer
// than its client's bank, else none (the next login tries again). Nothing when
// there is no lamp record. A lamp kept for the character (itemlists.go) is one
// held: none is made twice.
func (h *CharacterHandler) giveGenieLamp(serverID uint32, room listSizes) {
	if h.store == nil || h.inventoryStore == nil {
		return
	}
	h.giveKeptItem(serverID, genieLampID(h.store.DB()), "Genie", "lamp", room)
}

// giveKeptItem gives a character holding no item of record id one at its
// login, as giveGenieLamp says (tag the log's word, noun the item's). Nothing
// for record 0.
func (h *CharacterHandler) giveKeptItem(serverID uint32, id int, tag, noun string, room listSizes) {
	if id == 0 || h.store == nil || h.inventoryStore == nil {
		return
	}
	db := h.store.DB()
	var held, pack, bank int
	if err := db.QueryRow(`SELECT COALESCE(SUM(patternid = ?), 0), COALESCE(SUM(location = 0), 0), COALESCE(SUM(location = 1), 0)
		FROM charinventory WHERE serverid = ?`, id, serverID).Scan(&held, &pack, &bank); err != nil {
		log.Printf("%s: character %d's items: %v", tag, serverID, err)
		return
	}
	if held > 0 {
		return
	}
	location := 0
	switch {
	case pack < room.packOf():
	case bank < room.bankOf():
		location = 1
	default:
		log.Printf("%s: character %d's pack and bank are full: no %s this login", tag, serverID, noun)
		return
	}
	var hp int
	_ = db.QueryRow(`SELECT maxhp FROM itempattern WHERE patternid = ?`, id).Scan(&hp)
	if _, err := h.inventoryStore.AddCharItem(serverID, id, 1, hp, 0, location); err != nil {
		log.Printf("%s: character %d's %s: %v", tag, serverID, noun, err)
		return
	}
	log.Printf("%s: character %d given its %s (location %d)", tag, serverID, noun, location)
}
