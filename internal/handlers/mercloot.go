package handlers

import (
	"errors"
	"fmt"
	"log"
	"strings"
	"sync"
	"time"

	"github.com/eqoa/server/internal/database"
	"github.com/eqoa/server/internal/economy"
	"github.com/eqoa/server/internal/entity"
	"github.com/eqoa/server/internal/protocol"
	"github.com/eqoa/server/internal/session"
)

// mercloot.go — mercs loot their owner's kills (the owner, 2026-12-19: "lets
// add the ability to toggle mercs to loot for players if the group has the
// kill. if they are full they will delete worthless items first, then next
// cheapest, etc. or they will stop looting (a toggle) if we can optimize mercs
// to be efficient also if server is taxed"; then "put it in merc options in
// menu"; then "for mercs let the loot fill the mercs own inventory").
//
// /merc loot on|off, /merc loot full stop|delete and /merc loot take (a PS2's
// "/t merc loot ..."), and the same as Looting in each merc's own menu
// (mercmenu.go), kept per character in table charmercloot: off and stop until
// chosen. With it on, once a second (mercLootEvery), a corpse lying within
// entity.MercLootReach of the player that its group may open (the corpse's own
// rule, mayLoot) and that no window holds is given to one of its mercs out of a
// fight (World.SendMercToLoot); the merc walks there (entity/mercloot.go) and
// loots the corpse without a window: its coins to the owner, shared with the
// group as an opener's; each item into the looting merc's OWN pack
// (charmercitem, marked looted: LootToMerc), else another of the owner's mercs
// out with room; a quest's item, and a No Rent item that vanishes at a logout,
// into the owner's pack as the owner's Loot All would (the quests told), or
// left on the corpse when that is full. The group is told as for any loot.
// Never looted by a merc: a raid's corpse (its rolls and master looter are its
// raid's), a corpse with a loot lockout's item (the item stays: its warning is
// the owner's to answer), one another's window holds, or the owner's own
// window. A corpse emptied goes as one whose window closed empty.
//
// Every merc full: stop leaves the rest on the corpse (and sends none while
// every merc out is full, said once); delete destroys the looting merc's
// cheapest LOOTED carried record (merchantWouldPay for the whole stack, a
// worthless one first) when the new item is worth more: never a worn record,
// one its owner gave it, a No Trade or No Rent one, a Lore one, a quest's
// item, a spell scroll, or an Heirloom, Ascended or Legacy record. A destroyed
// item goes to its owner's buy-back as a Destroy's does (buyback.go), and the
// log keeps its merc record's id. /merc loot take (Looting > Hand me what you
// looted) brings everything looted into the owner's pack as it has room; one
// at a time, a merc's Inventory's Take back.
//
// Load: the round skips a turn while the tick is busy (World.TickLoad over
// mercLootBusy) and runs every third turn while it is warm (mercLootWarm), and
// each turn sends at most mercLootPlayers players' mercs. Mercs are Heirloom's
// alone: with world.mercs off nothing here runs.

const (
	mercLootEvery   = time.Second
	mercLootBusy    = 0.9
	mercLootWarm    = 0.6
	mercLootPlayers = 40
	mercLootTried   = 15 * time.Minute // a corpse not to be tried again within
)

const (
	mercLootOnLine         = "Your mercenaries loot your group's kills and carry what they find. When they are full they %s. (/merc loot off stops them; /merc loot full stop|delete; /merc loot take hands you what they looted)"
	mercLootOffLine        = "Your mercenaries leave the looting to you. (/merc loot on)"
	mercLootFullStop       = "stop looting"
	mercLootFullDelete     = "destroy the cheapest thing they looted for a better one"
	mercLootHelp           = "/merc loot on|off, /merc loot full stop|delete (when your mercenaries are full: stop, or destroy the cheapest thing they looted for a better one), /merc loot take (they hand you what they looted)."
	mercLootHelpLine       = "  /merc loot on|off - your mercs loot your group's kills and carry the items; /merc loot full stop|delete - full, they stop or destroy their cheapest loot for better; /merc loot take - they hand it to you (also in a merc's menu)"
	mercLootAsk            = "Looting: your mercenaries %s your group's kills and carry what they find; when they are full they %s."
	mercLootFullStopLine   = "%s has no room for more and leaves the rest on the corpse. (/merc loot take hands you what your mercenaries looted)"
	mercLootFullDeleteLine = "%s has nothing cheaper to destroy and leaves some on the corpse."
	mercLootAllFullLine    = "Your mercenaries are full and stop looting. /merc loot take (or a merc's menu: Looting) hands you what they looted."
	mercLootNoneLine       = "Your mercenaries carry nothing they looted for you."
	mercLootBackLine       = "Your mercenaries hand you %d items they looted."
	mercLootLeftLine       = "Your pack is full: %d items stay with your mercenaries."
)

// mercLooter is the looting's state.
type mercLooter struct {
	mu    sync.Mutex
	prefs map[uint32]database.MercLootPref // the characters in the world with a choice made (loaded at entry)
	// tried is each character's corpses tried, by creature: the death tried
	tried map[uint32]map[entity.EntityID]time.Time
	// fullTold is the characters told every merc out is full (mercsFull)
	fullTold map[uint32]bool
	turn     int
	next     int // the round's place among the players
}

func (m *Mercs) looter() *mercLooter {
	m.lootOnce.Do(func() {
		m.lootSt = &mercLooter{prefs: map[uint32]database.MercLootPref{}, tried: map[uint32]map[entity.EntityID]time.Time{},
			fullTold: map[uint32]bool{}}
	})
	return m.lootSt
}

// lootPref is the character's choice (the database's, kept once read).
func (m *Mercs) lootPref(serverID uint32) database.MercLootPref {
	l := m.looter()
	l.mu.Lock()
	p, ok := l.prefs[serverID]
	l.mu.Unlock()
	if ok || m.db == nil {
		return p
	}
	p, err := m.db.MercLoot(serverID)
	if err != nil {
		log.Printf("MercLoot: reading %d's choice: %v", serverID, err)
		return p
	}
	l.mu.Lock()
	l.prefs[serverID] = p
	l.mu.Unlock()
	return p
}

// setLootPref keeps the character's choice.
func (m *Mercs) setLootPref(serverID uint32, p database.MercLootPref) error {
	if m.db != nil {
		if err := m.db.SetMercLoot(serverID, p); err != nil {
			return err
		}
	}
	l := m.looter()
	l.mu.Lock()
	l.prefs[serverID] = p
	l.mu.Unlock()
	return nil
}

// lootCommand is /merc loot [on|off|full stop|delete].
func (m *Mercs) lootCommand(sess *session.Session, p *entity.Player, words []string) {
	pref := m.lootPref(p.CharServerID)
	switch {
	case len(words) == 0:
	case len(words) == 1 && (words[0] == "on" || words[0] == "off"):
		pref.On = words[0] == "on"
	case len(words) == 1 && (words[0] == "take" || words[0] == "hand" || words[0] == "back"):
		m.handLoot(sess, p)
		return
	case len(words) == 2 && words[0] == "full" && (words[1] == "stop" || words[1] == "delete" || words[1] == "destroy"):
		pref.Delete = words[1] != "stop"
	default:
		SendErrorMessage(sess, mercLootHelp)
		return
	}
	if len(words) > 0 {
		if err := m.setLootPref(p.CharServerID, pref); err != nil {
			log.Printf("MercLoot: %s's choice not kept: %v", p.Name, err)
			SendErrorMessage(sess, "Your mercenaries' looting could not be set just now: try again.")
			return
		}
		log.Printf("MercLoot: %s sets looting on=%v delete=%v", p.Name, pref.On, pref.Delete)
	}
	SendClientMessage(sess, mercLootLine(pref))
}

// mercLootLine is what a choice is said as.
func mercLootLine(p database.MercLootPref) string {
	if !p.On {
		return mercLootOffLine
	}
	return fmt.Sprintf(mercLootOnLine, mercLootFullWords(p))
}

func mercLootFullWords(p database.MercLootPref) string {
	if p.Delete {
		return mercLootFullDelete
	}
	return mercLootFullStop
}

// loopLoot is the looting's round (the file's doc), until the process ends.
func (m *Mercs) loopLoot() {
	t := time.NewTicker(mercLootEvery)
	defer t.Stop()
	for range t.C {
		if mercsH.Load() != m { // a keep restart's new handler took over
			return
		}
		m.lootTurn(m.now())
	}
}

// lootTurn is one turn of the round.
func (m *Mercs) lootTurn(now time.Time) {
	if !MercsOn() || m.gw == nil || m.lootH == nil || m.sm == nil {
		return
	}
	l := m.looter()
	l.mu.Lock()
	l.turn++
	turn := l.turn
	var chars []uint32
	for id, p := range l.prefs {
		if p.On {
			chars = append(chars, id)
		}
	}
	l.mu.Unlock()
	if len(chars) == 0 {
		return
	}
	switch load := m.gw.TickLoad(); {
	case load > mercLootBusy:
		return
	case load > mercLootWarm && turn%3 != 0:
		return
	}
	sortUint32(chars)
	l.mu.Lock()
	start := l.next % len(chars)
	l.next = start + mercLootPlayers
	l.mu.Unlock()
	for i := 0; i < min(len(chars), mercLootPlayers); i++ {
		id := chars[(start+i)%len(chars)]
		sess := SessionOfCharacter(m.gw, m.sm, id)
		if sess == nil {
			m.forgetLoot(id) // read again at its next entry
			continue
		}
		m.lootFor(sess, id, now)
	}
}

func sortUint32(a []uint32) {
	for i := 1; i < len(a); i++ {
		for j := i; j > 0 && a[j] < a[j-1]; j-- {
			a[j], a[j-1] = a[j-1], a[j]
		}
	}
}

// lootFor is one player's turn: a merc at its corpse loots it, else, none on
// its way, one is sent to the nearest corpse the group may open.
func (m *Mercs) lootFor(sess *session.Session, char uint32, now time.Time) {
	p := m.gw.SessionPlayer(sess)
	if p == nil || p.CharServerID != char {
		return
	}
	if c, merc, slot, ok := m.gw.MercLootArrived(sess); ok {
		pref := m.lootPref(char)
		carry := &mercCarry{m: m, slot: slot, name: merc, outs: m.gw.MercsOut(sess)}
		m.lootH.mercLoot(sess, p, m.gw.NPCByID(c.ID), c, carry, pref.Delete)
		m.gw.MercLootDone(sess, c.ID)
		m.markTried(char, c, now)
		m.carried(sess, p, carry)
		return
	}
	if m.gw.MercLooting(sess) || m.gw.AFKLootHeld(p, now) { // nobody there to loot for (entity/attend.go)
		return
	}
	if pref := m.lootPref(char); !pref.Delete && m.mercsFull(sess, p) {
		return // stop: every merc out full, none sent (told once)
	}
	for _, c := range m.gw.MercLootCandidates(sess, entity.MercLootReach, 6, now) {
		if m.wasTried(char, c, now) {
			continue
		}
		if !m.lootH.mercMayLoot(sess, p, m.gw.NPCByID(c.ID), c) {
			m.markTried(char, c, now)
			continue
		}
		if _, ok := m.gw.SendMercToLoot(sess, c, now); ok {
			m.markTried(char, c, now)
		}
		return
	}
}

func (m *Mercs) wasTried(char uint32, c entity.MercLootCorpse, now time.Time) bool {
	l := m.looter()
	l.mu.Lock()
	defer l.mu.Unlock()
	died, ok := l.tried[char][c.ID]
	return ok && died.Equal(c.Died)
}

func (m *Mercs) markTried(char uint32, c entity.MercLootCorpse, now time.Time) {
	l := m.looter()
	l.mu.Lock()
	defer l.mu.Unlock()
	t := l.tried[char]
	if t == nil {
		t = map[entity.EntityID]time.Time{}
		l.tried[char] = t
	}
	for id, died := range t {
		if now.Sub(died) > mercLootTried {
			delete(t, id)
		}
	}
	t[c.ID] = c.Died
}

// forgetLoot lets a character's kept choice and tried corpses go (it left the
// world); its row stays.
func (m *Mercs) forgetLoot(char uint32) {
	l := m.looter()
	l.mu.Lock()
	delete(l.prefs, char)
	delete(l.tried, char)
	l.mu.Unlock()
}

// mercMayLoot reports a corpse the player's merc may loot for it: lying, the
// creature's own (no pet's, no add's, none the guards made), no duel's, the
// player's group's to open (mayLoot), no raid's, and no window on it.
func (h *NPCWindowHandler) mercMayLoot(sess *session.Session, player *entity.Player, npc *entity.NPC, c entity.MercLootCorpse) bool {
	if h.inv == nil || npc == nil || npc.ServerID != c.ID || !npc.Dead || npc.Owner != 0 || npc.CorpseBlocked() {
		return false
	}
	died, lies := h.corpseOf(npc)
	if !lies || !died.Equal(c.Died) {
		return false
	}
	if h.guardsKill != nil && h.guardsKill(npc.ServerID) {
		return false
	}
	if h.duelLoot != nil {
		if duel, _, _ := h.duelLoot(sess, npc); duel {
			return false
		}
	}
	if _, raid := h.raids.kills.Load(npc.ServerID); raid {
		return false
	}
	if !h.mayLoot(player, npc.ServerID, died) {
		return false
	}
	ls := h.loots()
	ls.mu.Lock()
	defer ls.mu.Unlock()
	if cp := ls.corpses[npc.ServerID]; cp != nil && cp.died.Equal(died) && cp.raid != nil {
		return false
	}
	for _, open := range ls.open {
		if open == npc.ServerID {
			return false
		}
	}
	return true
}

// mercCarry is where a merc's loot goes (the owner, 2026-12-19: "for mercs let
// the loot fill the mercs own inventory"): the looting merc's own pack, else
// another of its owner's mercs out with room; changed is the slots given to.
type mercCarry struct {
	m       *Mercs
	slot    int
	name    string
	outs    []entity.MercOut
	changed map[int]bool
}

// put puts n of rec onto the looter, else another merc out with room
// (LootToMerc); it returns the name of the merc that carries it, "" none
// had room.
func (c *mercCarry) put(player *entity.Player, rec database.CharInventoryEntry, n int) (string, error) {
	order := []entity.MercOut{{Slot: c.slot, Name: c.name}}
	for _, o := range c.outs {
		if o.Slot != c.slot {
			order = append(order, o)
		}
	}
	for _, o := range order {
		_, err := c.m.db.LootToMerc(player.CharServerID, o.Slot, rec.Pattern.PatternID, n, rec.RemainHP, rec.Charges, rec.Pattern.MaxStack)
		if errors.Is(err, database.ErrMercFull) {
			continue
		}
		if err != nil {
			return "", err
		}
		if c.changed == nil {
			c.changed = map[int]bool{}
		}
		c.changed[o.Slot] = true
		return o.Name, nil
	}
	return "", nil
}

// toOwner reports an item a merc loots into its owner's pack, not its own: a
// quest's item (the quests count what their owner holds: QuestItem names every
// item a step names) and a No Rent item that vanishes at a logout (a merc may
// hold none: giveRefusal).
func (h *NPCWindowHandler) toOwner(carry *mercCarry, p *database.ItemPatternRecord) bool {
	return h.questItem != nil && h.questItem(p.PatternID) || carry.m.db != nil && carry.m.vanishes(p.PatternID)
}

// mercLoot loots the corpse for the player, its merc carry.name of slot
// carry.slot having reached it (the file's doc): coins to the owner (and the
// group), items into the merc's own pack (toOwner's into the owner's). del: a
// full merc makes room.
func (h *NPCWindowHandler) mercLoot(sess *session.Session, player *entity.Player, npc *entity.NPC, mc entity.MercLootCorpse, carry *mercCarry, del bool) {
	if !h.mercMayLoot(sess, player, npc, mc) {
		return
	}
	inv := sessionInvList(sess)
	if inv == nil {
		return
	}
	merc := carry.name
	ls := h.loots()
	h.workPendingKill(ls, npc.ServerID, mc.Died) // its quest drops on it first (questloot.go)
	var looted []lootTake
	defer func() { tellQuestsLooted(sess, player, looted) }() // after the lock
	ls.mu.Lock()
	defer ls.mu.Unlock()
	if _, busy := ls.open[sess]; busy { // the owner's own window open: the owner loots
		return
	}
	for _, open := range ls.open {
		if open == npc.ServerID {
			return
		}
	}
	if current, present := h.corpseOf(npc); !present || !current.Equal(mc.Died) {
		return
	}
	id, char := npc.ServerID, player.CharServerID
	c := ls.corpses[id]
	if c == nil || !c.died.Equal(mc.Died) {
		c = h.rollCorpse(npc, mc.Died, npc.Level)
		ls.corpses[id] = c
	}
	if c.raid != nil {
		return
	}
	h.servedHoldersLocked(c, sess, char, inv)
	c.opened = true
	if c.tunar > 0 {
		h.mercCoins(sess, player, npc, c.tunar, merc)
		c.tunar = 0
	}
	now := h.lootClock()
	full, packFull, taken := false, false, 0
	for i := 0; ; {
		view := ls.viewLocked(id, c, char)
		if i >= len(view) {
			break
		}
		rec := view[i]
		if lootLockoutFor(rec.Pattern.PatternID).Key != "" { // its warning is the owner's to answer
			i++
			continue
		}
		if rec.Charges == 0 {
			rec.Charges = h.inv.ItemCharges(rec.Pattern.PatternID) // a new one holds them all
		}
		n := max(rec.StackLeft, 1)
		if h.toOwner(carry, &rec.Pattern) {
			// the owner's pack as the owner's Loot All, or left on the corpse
			took := inv.loreRoom(&rec.Pattern, inv.wouldAdd(rec.Pattern.PatternID, rec.StackLeft, rec.Pattern.MaxStack))
			if took == 0 {
				packFull = true
				i++
				continue
			}
			out, k, err := h.giveItem(player, inv, rec, took, 0)
			if err != nil {
				log.Printf("MercLoot: %s: %v", player.Name, err)
				i++
				continue
			}
			queueReliable(sess, protocol.OpcodeAddInvItem, addInvItemPayload(out, k, readsCapes(sess)))
			ls.tookLocked(id, c, char, i, took)
			looted = append(looted, lootTake{rec.Pattern.PatternID, took})
			taken++
			if !sess.LootMessagesOff() {
				h.linkedf(player.Name, "%s loots %s for you.", merc, lootItem(rec, took)).client(sess)
			}
			h.tellGroupLooted(player, rec, took)
			log.Printf("MercLoot: %s's %s took %d of %q (pattern %d) from %q into their pack",
				player.Name, merc, took, rec.Pattern.ItemName, rec.Pattern.PatternID, npc.Name)
			if took != rec.StackLeft {
				i++
			}
			continue
		}
		who, err := carry.put(player, rec, n)
		if who == "" && err == nil && del && h.mercMakeRoom(sess, player, carry, rec) {
			who, err = carry.put(player, rec, n)
		}
		if err != nil {
			log.Printf("MercLoot: %s's %s, %q: %v", player.Name, merc, rec.Pattern.ItemName, err)
			i++
			continue
		}
		if who == "" {
			full = true
			if !del {
				break // stop: the rest stays for the owner
			}
			i++ // nothing it may destroy is worth less: this one stays
			continue
		}
		ls.tookLocked(id, c, char, i, n)
		taken++
		if !sess.LootMessagesOff() {
			whose := "it"
			if who != merc {
				whose = who
			}
			h.linkedf(player.Name, "%s loots %s (%s carries it).", merc, lootItem(rec, n), whose).client(sess)
		}
		h.tellGroupLooted(player, rec, n)
		log.Printf("MercLoot: %s's %s took %d of %q (pattern %d) from %q; %s carries it",
			player.Name, merc, n, rec.Pattern.ItemName, rec.Pattern.PatternID, npc.Name, who)
	}
	switch {
	case full && del:
		SendClientMessage(sess, fmt.Sprintf(mercLootFullDeleteLine, merc))
	case full:
		SendClientMessage(sess, fmt.Sprintf(mercLootFullStopLine, merc))
	}
	if packFull {
		SendClientMessage(sess, fmt.Sprintf("%s leaves a quest's item on the corpse: your pack is full.", merc))
	}
	h.servedHoldersLocked(c, nil, 0, nil)
	if ls.emptyLocked(id, c, now) {
		h.emptiedLocked(ls, id, c)
	} else {
		h.keepAheadLocked(ls, id, c, now)
	}
	log.Printf("MercLoot: %s's %s looted %q: %d records taken, %d left", player.Name, merc, npc.Name, taken, len(ls.viewLocked(id, c, char)))
}

// mercCoins is a corpse's coins as its opener's are (giveCorpseCoins): shared
// with the group's sharers, through the World's lock (the round is not the
// owner's own goroutine).
func (h *NPCWindowHandler) mercCoins(sess *session.Session, player *entity.Player, npc *entity.NPC, n int, merc string) {
	if h.gameWorld == nil {
		return
	}
	sharers, sessions := []*entity.Player{player}, []*session.Session{sess}
	if s, ss := h.gameWorld.CoinSharers(player, npc); len(s) > 0 {
		sharers, sessions = s, ss
	}
	each := n / len(sharers)
	mine := n - each*(len(sharers)-1)
	for i, m := range sharers {
		share := each
		if m.CharServerID == player.CharServerID {
			share = mine
		}
		if share <= 0 {
			continue
		}
		if m.CharServerID != player.CharServerID {
			h.giveCoinSplit(sessions[i], m, npc, share)
			continue
		}
		purse, ok := h.gameWorld.TakeTunar(m.CharServerID, -share)
		if !ok {
			continue
		}
		economy.Made(economy.Loot, m.CharServerID, m.Name, share)
		if h.inv != nil {
			if err := h.inv.SetPurse(m.CharServerID, purse); err != nil {
				log.Printf("tunar: saving %s's purse %d: %v", m.Name, purse, err)
			}
		}
		queueReliable(sess, protocol.OpcodePlayerTunar, tunarPayload(purse))
		if !sess.LootMessagesOff() {
			sess.Queue().AddWithSequence(buildClientMessage(fmt.Sprintf("%s loots %d tunar for you.", merc, share)))
		}
		log.Printf("MercLoot: %s's %s took %d tunar from %q's corpse for them (%d now)", m.Name, merc, share, npc.Name, purse)
	}
}

// mercKeeps reports a pack row a merc never destroys to make room (the file's doc).
func (h *NPCWindowHandler) mercKeeps(row *database.CharInventoryEntry) bool {
	p := &row.Pattern
	name := strings.ToLower(p.ItemName)
	return row.EquipLoc >= 0 || row.Location != 0 || p.Trade != 0 || p.Rent == 0 || p.Lore != 0 ||
		classSpellScroll(p) || h.questItem != nil && h.questItem(p.PatternID) ||
		strings.HasPrefix(name, "heirloom ") || strings.HasPrefix(name, "ascended ") || strings.HasPrefix(name, "legacy ") ||
		p.PatternID == database.RoseOfRehabilitation
}

// mercMakeRoom destroys the cheapest item the looting merc carries that it
// looted (never one its owner gave it, never one it wears) and a merc may
// destroy (mercKeeps), when rec is worth more; the owner told, the item kept
// for the owner's buy-back as a Destroy's, the log keeping its record's id.
// False when nothing went.
func (h *NPCWindowHandler) mercMakeRoom(sess *session.Session, player *entity.Player, carry *mercCarry, rec database.CharInventoryEntry) bool {
	items, err := carry.m.db.MercItems(player.CharServerID, carry.slot)
	if err != nil {
		log.Printf("MercLoot: %s's %s's items: %v", player.Name, carry.name, err)
		return false
	}
	worth := merchantWouldPay(&rec) * max(rec.StackLeft, 1)
	var best *database.CharInventoryEntry
	var bestIt database.MercItem
	bestWorth := 0
	for _, it := range items {
		if it.EquipLoc >= 0 || !it.Looted {
			continue
		}
		row := &database.CharInventoryEntry{ItemID: it.ID, StackLeft: max(it.Stack, 1), RemainHP: it.RemainHP, Charges: it.Charges,
			EquipLoc: -1, Pattern: it.Pattern}
		if h.mercKeeps(row) {
			continue
		}
		if v := merchantWouldPay(row) * row.StackLeft; best == nil || v < bestWorth {
			best, bestIt, bestWorth = row, it, v
		}
	}
	if best == nil || bestWorth >= worth {
		return false
	}
	n := best.StackLeft
	if err := carry.m.db.UseMercItem(player.CharServerID, bestIt.ID, n); err != nil {
		log.Printf("MercLoot: %s's %s, destroying %q: %v", player.Name, carry.name, best.Pattern.ItemName, err)
		return false
	}
	if carry.changed == nil {
		carry.changed = map[int]bool{}
	}
	carry.changed[carry.slot] = true
	keepBuyBack(h.inv, player, best, n, n*merchantWouldPay(best), database.BuyBackDestroyed)
	SendClientMessage(sess, fmt.Sprintf("%s destroys %s (worth %d) to make room for %s.", carry.name, mercStackName(best.Pattern.ItemName, n), bestWorth, rec.Pattern.ItemName))
	log.Printf("MercLoot: %s's %s destroyed %d of %q (merc record %d, slot %d, pattern %d, worth %d) to make room for %q (worth %d)",
		player.Name, carry.name, n, best.Pattern.ItemName, bestIt.ID, carry.slot, best.Pattern.PatternID, bestWorth, rec.Pattern.ItemName, worth)
	return true
}

func mercStackName(name string, n int) string {
	if n > 1 {
		return fmt.Sprintf("%d %s", n, name)
	}
	return name
}

// menuLootLabel is the merc menu's Looting answer (mercmenu.go).
func (m *Mercs) menuLootLabel(p *entity.Player) string {
	pref := m.lootPref(p.CharServerID)
	if !pref.On {
		return "Looting: off"
	}
	if pref.Delete {
		return "Looting: on, full: destroy"
	}
	return "Looting: on, full: stop"
}

// menuLoot asks the Looting box: on or off, and what a full pack does.
func (m *Mercs) menuLoot(sess *session.Session, p *entity.Player, a mercAsk) {
	pref := m.lootPref(p.CharServerID)
	now := func(b bool) string {
		if b {
			return " (now)"
		}
		return ""
	}
	verb := "leave"
	if pref.On {
		verb = "loot"
	}
	a.stage = mercStageLoot
	answers := []string{
		"Loot for me" + now(pref.On),
		"Leave the looting to me" + now(!pref.On),
		"When full: stop looting" + now(!pref.Delete),
		"When full: destroy cheapest loot" + now(pref.Delete),
	}
	if items, err := m.db.MercLooted(p.CharServerID); err == nil && len(items) > 0 {
		answers = append(answers, fmt.Sprintf("Hand me what you looted (%d)", len(items)))
	}
	m.mu.Lock()
	m.askLocked(sess, p, a, fmt.Sprintf(mercLootAsk, verb, mercLootFullWords(pref)), answers)
	m.mu.Unlock()
}

// menuLootAnswer is a choice in the Looting box.
func (m *Mercs) menuLootAnswer(sess *session.Session, p *entity.Player, n int) {
	switch n {
	case 0:
		m.lootCommand(sess, p, []string{"on"})
	case 1:
		m.lootCommand(sess, p, []string{"off"})
	case 2:
		m.lootCommand(sess, p, []string{"full", "stop"})
	case 3:
		m.lootCommand(sess, p, []string{"full", "delete"})
	case 4:
		m.handLoot(sess, p)
	}
}

// carried makes again the kits and vanilla's windows of the mercs given loot.
func (m *Mercs) carried(sess *session.Session, p *entity.Player, carry *mercCarry) {
	if m.gw == nil {
		return
	}
	for slot := range carry.changed {
		m.rekitSlot(p, slot)
		m.pushWindow(sess, p, slot)
	}
}

// mercsFull reports every merc the player has out holding MercItemsMax
// records (stop: none is sent), the owner told once while it lasts.
func (m *Mercs) mercsFull(sess *session.Session, p *entity.Player) bool {
	outs := m.gw.MercsOut(sess)
	full := len(outs) > 0
	for _, o := range outs {
		if n, err := m.db.MercItemCount(p.CharServerID, o.Slot); err != nil || n < database.MercItemsMax {
			full = false
			break
		}
	}
	l := m.looter()
	l.mu.Lock()
	told := l.fullTold[p.CharServerID]
	if full {
		l.fullTold[p.CharServerID] = true
	} else {
		delete(l.fullTold, p.CharServerID)
	}
	l.mu.Unlock()
	if full && !told {
		SendClientMessage(sess, mercLootAllFullLine)
	}
	return full
}

// handLoot moves what the player's mercs carry that they looted for it into
// its pack, as the pack has room (/merc loot take; the Looting box's Hand me
// what you looted).
func (m *Mercs) handLoot(sess *session.Session, p *entity.Player) {
	if m.db == nil {
		return
	}
	items, err := m.db.MercLooted(p.CharServerID)
	if err != nil {
		log.Printf("MercLoot: %s's looted items: %v", p.Name, err)
		SendErrorMessage(sess, mercKitFailed)
		return
	}
	if len(items) == 0 {
		SendClientMessage(sess, mercLootNoneLine)
		return
	}
	names := map[int]string{}
	changed := &mercCarry{m: m, changed: map[int]bool{}}
	came, left := 0, 0
	for _, it := range items {
		name, ok := names[it.Slot]
		if !ok {
			name = "your mercenary"
			if row, ok, err := m.db.Merc(p.CharServerID, it.Slot); err == nil && ok {
				name = row.Name
			}
			names[it.Slot] = name
		}
		n, _ := m.toPack(sess, p, it, name)
		if n > 0 {
			came++
			changed.changed[it.Slot] = true
			log.Printf("MercLoot: %s takes %d %q (merc record %d) back from %q", p.Name, n, it.Pattern.ItemName, it.ID, name)
		}
		if n < max(it.Stack, 1) {
			left++
		}
	}
	SendClientMessage(sess, fmt.Sprintf(mercLootBackLine, came))
	if left > 0 {
		SendErrorMessage(sess, fmt.Sprintf(mercLootLeftLine, left))
	}
	m.carried(sess, p, changed)
}
