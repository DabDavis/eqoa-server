package handlers

import (
	"fmt"
	"log"
	"sync"

	"github.com/eqoa/pkg/pkg/buffer"
	"github.com/eqoa/server/internal/database"
	"github.com/eqoa/server/internal/economy"
	"github.com/eqoa/server/internal/entity"
	"github.com/eqoa/server/internal/protocol"
	"github.com/eqoa/server/internal/session"
)

// Trading between two players, as CLIENT runs it (VIClient's trade half and
// VIWndTrade, viwndtrade.cpp):
//
//   - 0x0057 {u32 target} (RequestTrade 0x00BDA028, SendOpU32(87)): A asks B.
//     B gets 0x0057 {u32 partner, u32 id} (Msg0057 0x00BDA1A8): the id every
//     0x0056 it sends and receives carries, and the entity it names the asker
//     by. Both are the asker, as the target's client knows it.
//   - Every other message is 0x0056 {u8 sub, u32 id, ...}. CLIENT drops one
//     whose id is not its partner's, but for subs 1, 2 and 20.
//     From the client: 1 cancel (TradeCancel), 2 yes (the asked side's
//     TradeSend2), 20 busy (Msg0057 outside play), 3 {u32 key, zz n} offer
//     n of the inventory record with that key (TradeSend3), 4 {u32 id} take
//     an offered entry back by its running id (TradeSend4), 5 {zz x} the
//     money offered (TradeSend5), 6 accept (TradeSend6), 7 unaccept
//     (TradeSend7).
//     To the client: 1 cancelled (Trade01), 2 {id} the other said yes
//     (Trade02: the asker sets its partner from it and opens the window), 16
//     done (Trade16), 17/21/22 refused (words 733/734/735: "you" have no
//     room for that many items, can't stack enough of one, already have an
//     offered lore item), 20 busy
//     (Trade20, word 651), 6 the other accepted, 7 the accepts cleared, and
//     the offer changes. Those are numbered by WHOSE change it is: the
//     asker's are 3/4/5 to both sides, the asked side's 8/9/10 to both
//     (TradeA 0x00BDA528 reads 3 as its own slot {u32 key, zz n} and 8 as
//     the other's item, a whole record; TradeB 0x00BDA688 the other way
//     round). 4/9 carry the running id, 5/10 the sum (zz).
//
// The running ids are the client's: each side numbers its own new entries
// from 0 (TradeAddSlot, m_p2BAF8) and the other's the same way
// (TradeAddItem, m_p2BAFC); an offer onto an entry from the same inventory
// record joins it and takes no id, and a side holds four entries at most.
// The server keeps the same count so a 4/9 names the same entry on both.
//
// Any change clears both accepts (7 to both). When both have accepted, the
// items and the money move (0x003C off the giver, 0x003B onto the taker,
// 0x0052 each purse) and 16 closes both windows.

// tradeMax is the entries a side of a trade holds (m_tradeA/m_tradeB[4]).
const tradeMax = 4

// tradeOffer is one entry of a side's offer.
type tradeOffer struct {
	key uint32 // the inventory record's key
	n   int
	id  int // the running id
}

// tradeSide is one player's half of a trade.
type tradeSide struct {
	sess     *session.Session
	player   *entity.Player
	asker    bool
	offers   []tradeOffer
	nextID   int
	money    int
	accepted bool
}

// trade is a trade, asked for (open false) or under way.
type trade struct {
	a, b *tradeSide
	open bool
}

func (t *trade) other(s *tradeSide) *tradeSide {
	if s == t.a {
		return t.b
	}
	return t.a
}

// TradeHandler runs the trades.
type TradeHandler struct {
	sessionManager *session.Manager
	gameWorld      *entity.World
	items          *NPCWindowHandler // giveItem, takeItem, saveTunar
	// received is told of each side that took items in (QuestEngine.Received:
	// a loot step counts an item handed over; Live petition 5248)
	received func(sess *session.Session, p *entity.Player)

	// mercs gives a player's own merc what he trades it (merctrade.go)
	mercs *Mercs

	mu     sync.Mutex
	trades map[*session.Session]*trade
	// mercTrades is each player's trade with his own merc (merctrade.go)
	mercTrades map[*session.Session]*mercTrade
}

// NewTradeHandler creates the handler; items moves what is traded.
func NewTradeHandler(sessionMgr *session.Manager, items *NPCWindowHandler) *TradeHandler {
	return &TradeHandler{sessionManager: sessionMgr, items: items, trades: map[*session.Session]*trade{},
		mercTrades: map[*session.Session]*mercTrade{}}
}

// SetGameWorld sets the game world reference.
func (h *TradeHandler) SetGameWorld(gw *entity.World) {
	h.gameWorld = gw
}

// RegisterHandlers registers 0x0057 and 0x0056.
func (h *TradeHandler) RegisterHandlers(r *Registry) {
	r.Register(protocol.OpcodeTradeRequest, h.HandleTradeRequest)
	r.Register(protocol.OpcodeTradeUI, h.HandleTradeUI)
}

// tradeSub is 0x0056 {u8 sub, u32 id} and what fill writes after it.
func tradeSub(sub byte, id uint32, fill func(w *buffer.Writer)) []byte {
	return build(protocol.OpcodeTradeUI, 1024, func(w *buffer.Writer) {
		w.WriteByte(sub)
		w.WriteUint32(id)
		if fill != nil {
			fill(w)
		}
	})
}

// seen is the id side s's client knows player p by (ids are per session).
func (h *TradeHandler) seen(s *tradeSide, p *entity.Player) uint32 {
	return h.gameWorld.IDSeenBy(s.sess, p)
}

func (h *TradeHandler) send(s *tradeSide, sub byte, id uint32, fill func(w *buffer.Writer)) {
	queueReliable(s.sess, protocol.OpcodeTradeUI, tradeSub(sub, id, fill))
}

// tradeOutOfReachLine is the live game's answer to a trade asked for from out
// of reach ("can not" as two words, as filmed).
const tradeOutOfReachLine = "You can not trade with your target from there."

// HandleTradeRequest is 0x0057 {u32 target}: the target is asked (0x0057 to
// it), or told the asker is busy when it is trading already.
func (h *TradeHandler) HandleTradeRequest(sess *session.Session, msg *protocol.Message) error {
	r := buffer.NewReader(msg.Data())
	target, err := r.ReadUint32()
	if err != nil || h.gameWorld == nil {
		return nil
	}
	me := h.gameWorld.SessionPlayer(sess)
	if me == nil {
		return nil
	}
	them := h.gameWorld.PlayerSeenBy(sess, target)
	if them == nil {
		// no player: the asker's own merc (vanilla asks it; Heirloom
		// petition 3306), or refused (merctrade.go)
		if target != sess.PlayerObjectID() {
			h.mercTradeRequest(sess, me, target)
		}
		return nil
	}
	if them == me {
		return nil
	}
	// out of reach: the live game's red line (filmed), and the other player
	// is not asked; the reach is a talk's (interact.go), the live one unmeasured
	if !entity.InRange(me, them, entity.InteractRange) {
		SendColoredChat(sess, tradeOutOfReachLine, 255, 63, 63)
		return nil
	}
	// a Hardcore character trades with no one, Hardcore or not (hcitems.go)
	if hardcoreNoTrade(sess, me, them) {
		return nil
	}
	theirSess := h.gameWorld.FindSessionByEntityID(them.ServerID)
	if theirSess == nil {
		return nil
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	h.endAllLocked(sess)
	a := &tradeSide{sess: sess, player: me, asker: true}
	if busy := h.trades[theirSess]; busy != nil && h.heldLocked(busy) || h.mercTrades[theirSess] != nil {
		// Trade20: busy
		h.send(a, 20, h.seen(a, them), nil)
		return nil
	}
	b := &tradeSide{sess: theirSess, player: them}
	t := &trade{a: a, b: b}
	h.trades[sess] = t
	h.trades[theirSess] = t
	queueReliable(theirSess, protocol.OpcodeTradeRequest, build(protocol.OpcodeTradeRequest, 16, func(w *buffer.Writer) {
		id := h.gameWorld.IDSeenBy(theirSess, me)
		w.WriteUint32(id)
		w.WriteUint32(id)
	}))
	log.Printf("Trade: %s asks %s", me.Name, them.Name)
	return nil
}

// heldLocked reports whether each side's session still has the player it
// traded as. A character taken over by another login of its account
// (entity/takeover.go), or whose session ended, trades no more: its client is
// gone, and an accept already given would move items and tunar on the live
// character behind the new client's back. The trade is called off, the side
// still there told as a cancel (1). Must be called with h.mu held.
func (h *TradeHandler) heldLocked(t *trade) bool {
	if h.gameWorld == nil {
		return true
	}
	for _, s := range []*tradeSide{t.a, t.b} {
		if h.gameWorld.SessionPlayer(s.sess) == s.player {
			continue
		}
		you := t.other(s)
		if h.gameWorld.SessionPlayer(you.sess) == you.player {
			h.send(you, 1, h.seen(you, s.player), nil)
		}
		h.endLocked(t)
		log.Printf("Trade: %s's session no longer has it: the trade with %s is off", s.player.Name, you.player.Name)
		return false
	}
	return true
}

// endLocked forgets a trade.
func (h *TradeHandler) endLocked(t *trade) {
	if h.trades[t.a.sess] == t {
		delete(h.trades, t.a.sess)
	}
	if h.trades[t.b.sess] == t {
		delete(h.trades, t.b.sess)
	}
}

// HandleTradeUI is 0x0056 {u8 sub, u32 id, ...} from either side.
func (h *TradeHandler) HandleTradeUI(sess *session.Session, msg *protocol.Message) error {
	r := buffer.NewReader(msg.Data())
	sub, e1 := r.ReadByte()
	_, e2 := r.ReadUint32()
	if e1 != nil || e2 != nil {
		return nil
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	if mt := h.mercTrades[sess]; mt != nil {
		h.mercTradeUILocked(mt, sub, r)
		return nil
	}
	t := h.trades[sess]
	if t == nil || !h.heldLocked(t) {
		return nil
	}
	me := t.a
	if t.b.sess == sess {
		me = t.b
	}
	you := t.other(me)
	switch sub {
	case 1: // cancel
		h.send(you, 1, h.seen(you, me.player), nil)
		h.endLocked(t)
		log.Printf("Trade: %s cancelled", me.player.Name)
	case 20: // busy
		h.send(you, 20, h.seen(you, me.player), nil)
		h.endLocked(t)
	case 2: // the asked side said yes
		if me.asker || t.open {
			return nil
		}
		t.open = true
		h.send(you, 2, h.seen(you, me.player), nil)
		log.Printf("Trade: %s and %s trade", t.a.player.Name, t.b.player.Name)
	case 3:
		key, ea := r.ReadUint32()
		n, eb := r.Read7BitEncodedInt64()
		if ea != nil || eb != nil || !t.open {
			return nil
		}
		h.offerLocked(t, me, you, key, int(n))
	case 4:
		id, ea := r.ReadUint32()
		if ea != nil || !t.open {
			return nil
		}
		h.withdrawLocked(t, me, you, int(id))
	case 5:
		x, ea := r.Read7BitEncodedInt64()
		if ea != nil || !t.open || x < 0 || int(x) > me.player.Tunar {
			return nil
		}
		me.money = int(x)
		sub := byte(10)
		if me.asker {
			sub = 5
		}
		h.send(me, sub, h.seen(me, you.player), func(w *buffer.Writer) { w.Write7BitEncodedInt64(x) })
		h.send(you, sub, h.seen(you, me.player), func(w *buffer.Writer) { w.Write7BitEncodedInt64(x) })
		h.clearAcceptsLocked(t)
	case 6:
		if !t.open {
			return nil
		}
		me.accepted = true
		h.send(you, 6, h.seen(you, me.player), nil)
		if you.accepted {
			h.completeLocked(t)
		}
	case 7:
		me.accepted = false
		h.send(you, 7, h.seen(you, me.player), nil)
	}
	return nil
}

// clearAcceptsLocked is a change: both accepts cleared, 7 to both.
func (h *TradeHandler) clearAcceptsLocked(t *trade) {
	t.a.accepted = false
	t.b.accepted = false
	h.send(t.a, 7, h.seen(t.a, t.b.player), nil)
	h.send(t.b, 7, h.seen(t.b, t.a.player), nil)
}

// offered is how many of the record with that key the side has offered.
func (s *tradeSide) offered(key uint32) int {
	for _, o := range s.offers {
		if o.key == key {
			return o.n
		}
	}
	return 0
}

// offerLocked is sub 3: n of me's record `key` onto its offer, as
// TradeAddSlot files it, echoed to me as its own slot and to the other as
// the whole record.
func (h *TradeHandler) offerLocked(t *trade, me, you *tradeSide, key uint32, n int) {
	inv := sessionInvList(me.sess)
	if inv == nil || h.items == nil || h.items.inv == nil || n < 1 {
		return
	}
	rec, ok := inv.at(inv.index(key))
	if !ok || rec.qty-me.offered(key) < n {
		return
	}
	row, err := h.items.inv.GetCharItem(me.player.CharServerID, rec.itemID)
	if err != nil {
		log.Printf("Trade: %s offers key %d: %v", me.player.Name, key, err)
		return
	}
	if row.EquipLoc != -1 && h.items.takeOff == nil {
		log.Printf("Trade: %s offers %q while wearing it", me.player.Name, row.Pattern.ItemName)
		return
	}
	if row.Pattern.Trade > 0 {
		// itempattern.trade is CLIENT's m_noTrade (VIItem +0x1C): its info
		// window says NO TRADE, and such an item stays its owner's
		log.Printf("Trade: %s offers %q, which is no trade", me.player.Name, row.Pattern.ItemName)
		return
	}
	at := -1
	for i, o := range me.offers {
		if o.key == key {
			at = i
		}
	}
	if at == -1 {
		if len(me.offers) == tradeMax {
			return
		}
		me.offers = append(me.offers, tradeOffer{key: key, n: n, id: me.nextID})
		me.nextID++
	} else {
		me.offers[at].n += n
	}
	sub := byte(8)
	if me.asker {
		sub = 3
	}
	h.send(me, sub, h.seen(me, you.player), func(w *buffer.Writer) {
		w.WriteUint32(key)
		w.Write7BitEncodedInt64(int64(n))
	})
	out := wireRecord(row)
	out.StackLeft = n
	h.send(you, sub, h.seen(you, me.player), func(w *buffer.Writer) { writeSingleItem(w, &out, int(key), readsCapes(you.sess)) })
	h.clearAcceptsLocked(t)
	log.Printf("Trade: %s offers %d %q", me.player.Name, n, row.Pattern.ItemName)
}

// withdrawLocked is sub 4: me's entry with running id `id` taken back.
func (h *TradeHandler) withdrawLocked(t *trade, me, you *tradeSide, id int) {
	at := -1
	for i, o := range me.offers {
		if o.id == id {
			at = i
		}
	}
	if at == -1 {
		return
	}
	me.offers = append(me.offers[:at], me.offers[at+1:]...)
	sub := byte(9)
	if me.asker {
		sub = 4
	}
	h.send(me, sub, h.seen(me, you.player), func(w *buffer.Writer) { w.WriteUint32(uint32(id)) })
	h.send(you, sub, h.seen(you, me.player), func(w *buffer.Writer) { w.WriteUint32(uint32(id)) })
	h.clearAcceptsLocked(t)
}

// The other side's line when a trade is refused over what one side can take: the
// client's own three words (17, 21, 22) speak only to that side ("you").
const (
	tradeTheyHaveLore = "Trade invalid: %s already has an offered lore item."
	tradeTheyHaveFull = "Trade invalid: %s doesn't have enough inventory space for that many items."
)

// completeLocked moves both offers and both sums, then closes both windows
// (16). An offer the giver no longer holds refuses the trade (17 to both, the
// accepts cleared) before anything moves; so does one the taker has no room for
// (17) or, a Lore item, holds already (22), each told to that side, the other
// told whose it is.
func (h *TradeHandler) completeLocked(t *trade) {
	type move struct {
		from, to *tradeSide
		key      uint32
		n        int
		row      database.CharInventoryEntry
	}
	var moves []move
	for _, s := range []*tradeSide{t.a, t.b} {
		inv := sessionInvList(s.sess)
		for _, o := range s.offers {
			rec, ok := inv.at(inv.index(o.key))
			if !ok || rec.qty < o.n {
				h.refuseLocked(t)
				return
			}
			row, err := h.items.inv.GetCharItem(s.player.CharServerID, rec.itemID)
			if err != nil || row.Pattern.Trade > 0 || row.EquipLoc != -1 && h.items.takeOff == nil {
				h.refuseLocked(t)
				return
			}
			moves = append(moves, move{from: s, to: t.other(s), key: o.key, n: o.n, row: row})
		}
		if s.money > s.player.Tunar {
			h.refuseLocked(t)
			return
		}
	}
	gives := map[*tradeSide][]invGive{}
	takes := map[*tradeSide][]invTake{}
	for _, m := range moves {
		toInv := sessionInvList(m.to.sess)
		// a Lore item it holds already: refused; its room is asked below, with
		// what the side gives away taken out first
		if toInv.loreRoom(&m.row.Pattern, m.n) < m.n {
			h.refuseForLocked(t, m.to, tradeRefusedLore, tradeTheyHaveLore)
			return
		}
		gives[m.to] = append(gives[m.to], invGive{patternID: m.row.Pattern.PatternID, n: m.n, maxStack: m.row.Pattern.MaxStack})
		takes[m.from] = append(takes[m.from], invTake{itemID: m.row.ItemID, n: m.n})
	}
	// and all a side takes in, together, as its client files them, in the
	// records its list holds (itemlists.go: CLIENT's 40 or a larger client's):
	// each offer alone could fit where all four do not. What the side gives
	// away leaves first (Heirloom petition 3570: a four for four swap with a
	// pack two short of full was refused "not enough room" every time, the
	// four going out not counted)
	for side, g := range gives {
		if short := sessionInvList(side.sess).roomFor(takes[side], g); len(short) > 0 {
			log.Printf("Trade: %s has no room for all %d offers", side.player.Name, len(g))
			h.refuseForLocked(t, side, tradeRefusedRoom, tradeTheyHaveFull)
			return
		}
	}
	// what is worn comes off first, once both sides can take it all
	for i := range moves {
		if m := &moves[i]; m.row.EquipLoc != -1 && !h.items.takeOff(m.from.sess, m.from.player, &m.row) {
			h.refuseLocked(t)
			return
		}
	}
	// The money first, each purse checked as it is taken from (purse.go).
	if t.a.money != 0 || t.b.money != 0 {
		if !h.tradeMoney(t) {
			h.refuseLocked(t)
			return
		}
	}
	// Everything leaves before anything arrives: a client drops an item sent
	// into a full list (itemlists.go), so a swap with a full pack lost the
	// incoming item off the screen until the next login when one side's item
	// came in before its own had gone (Slagbreath petition 6492).
	held := make([]int, len(moves)) // what each giver's record held; 0: not taken
	for i, m := range moves {
		fromInv := sessionInvList(m.from.sess)
		at := fromInv.index(m.key)
		rec, _ := fromInv.at(at)
		if err := h.items.takeItem(m.from.player, fromInv, at, rec, m.n); err != nil {
			log.Printf("Trade: taking from %s: %v", m.from.player.Name, err)
			continue
		}
		held[i] = rec.qty
		queueReliable(m.from.sess, protocol.OpcodeRemoveInvItem, removeInvItemPayload(at, 0, m.n))
	}
	for i, m := range moves {
		if held[i] == 0 {
			continue
		}
		out, key, err := h.items.giveItem(m.to.player, sessionInvList(m.to.sess), m.row, m.n, 0)
		if err != nil {
			log.Printf("Trade: giving to %s: %v", m.to.player.Name, err)
			continue
		}
		if m.n == held[i] {
			h.items.carryInstanceAura(m.row.ItemID, out.ItemID) // the copy's own aura goes with it
		}
		queueReliable(m.to.sess, protocol.OpcodeAddInvItem, addInvItemPayload(out, key, readsCapes(m.to.sess)))
		log.Printf("Trade: %d %q from %s to %s", m.n, m.row.Pattern.ItemName, m.from.player.Name, m.to.player.Name)
	}
	if t.a.money != 0 || t.b.money != 0 {
		for _, s := range []*tradeSide{t.a, t.b} {
			o := t.other(s).player
			economy.Moved(economy.Trade, s.player.CharServerID, s.player.Name, o.CharServerID, o.Name, s.money)
		}
		for _, s := range []*tradeSide{t.a, t.b} {
			sendPurse(s.sess, h.items.gameWorld, s.player)
		}
	}
	h.send(t.a, 16, h.seen(t.a, t.b.player), nil)
	h.send(t.b, 16, h.seen(t.b, t.a.player), nil)
	h.endLocked(t)
	if h.received != nil {
		for side := range gives {
			h.received(side.sess, side.player)
		}
	}
}

// tradeMoney moves both sides' money and keeps the purses;
// false with nothing moved when a side no longer holds what it offers.
func (h *TradeHandler) tradeMoney(t *trade) bool {
	a, b, gw := t.a, t.b, h.items.gameWorld
	defer lockPurses(a.player.CharServerID, b.player.CharServerID)()
	if _, ok := changePurse(gw, a.player, -a.money); !ok {
		return false
	}
	if _, ok := changePurse(gw, b.player, -b.money); !ok {
		changePurse(gw, a.player, a.money)
		return false
	}
	for _, s := range []*tradeSide{a, b} {
		changePurse(gw, s.player, t.other(s).money)
		savePurseLocked(h.items.inv, gw, s.player)
	}
	return true
}

// The refusals the client has a line of its own for (Trade17, Trade22), each of
// which clears the accepts as 7 does.
const (
	tradeRefusedRoom = 17 // word 733
	tradeRefusedLore = 22 // word 735
)

// refuseLocked is 17 to both: the trade stays, the accepts cleared.
func (h *TradeHandler) refuseLocked(t *trade) {
	t.a.accepted = false
	t.b.accepted = false
	h.send(t.a, tradeRefusedRoom, h.seen(t.a, t.b.player), nil)
	h.send(t.b, tradeRefusedRoom, h.seen(t.b, t.a.player), nil)
	log.Printf("Trade: %s and %s refused", t.a.player.Name, t.b.player.Name)
}

// refuseForLocked refuses a trade over what one side can take in (Live petition
// 7830: a Lore item the other player had already was refused with "you don't have
// enough inventory space", to both): that side is told so in the client's own
// line (sub), the other whose fault it is (line, with that side's name), its
// accept cleared by a 7. The trade stays.
func (h *TradeHandler) refuseForLocked(t *trade, side *tradeSide, sub byte, line string) {
	other := t.other(side)
	t.a.accepted = false
	t.b.accepted = false
	h.send(side, sub, h.seen(side, other.player), nil)
	h.send(other, 7, h.seen(other, side.player), nil)
	SendColoredChat(other.sess, fmt.Sprintf(line, side.player.Name), 255, 63, 63)
	log.Printf("Trade: %s and %s refused (%d, %s's)", t.a.player.Name, t.b.player.Name, sub, side.player.Name)
}
