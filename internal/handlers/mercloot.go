package handlers

import (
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
// menu").
//
// /merc loot on|off and /merc loot full stop|delete (a PS2's "/t merc loot
// ..."), and the same as Looting in each merc's own menu (mercmenu.go), kept
// per character in table charmercloot: off and stop until chosen. With it on,
// once a second (mercLootEvery), a corpse lying within entity.MercLootReach of
// the player that its group may open (the corpse's own rule, mayLoot) and that
// no window holds is given to one of its mercs out of a fight
// (World.SendMercToLoot); the merc walks there (entity/mercloot.go) and the
// corpse is looted for its owner as the owner's Loot All would take it (its
// coins shared with the group as an opener's, each item into the owner's pack,
// the quests told, the group told), without a window. Never looted by a merc:
// a raid's corpse (its rolls and master looter are its raid's), a corpse with a
// loot lockout's item (the item stays: its warning is the owner's to answer),
// one another's window holds, or the owner's own window. A corpse emptied goes
// as one whose window closed empty.
//
// A full pack: stop leaves the rest on the corpse, said once a corpse; delete
// destroys the pack's cheapest item (merchantWouldPay for the whole stack, a
// worthless one first) when the new item is worth more, never a worn item, a
// No Trade or No Rent one, a Lore one, a quest's item, a spell scroll, or an
// Heirloom, Ascended or Legacy record. A destroyed item goes to its owner's
// buy-back as a Destroy's does (buyback.go), and the log keeps its item id.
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
	mercLootOnLine     = "Your mercenaries loot your group's kills for you. When your pack is full they %s. (/merc loot off stops them; /merc loot full stop|delete)"
	mercLootOffLine    = "Your mercenaries leave the looting to you. (/merc loot on)"
	mercLootFullStop   = "stop looting"
	mercLootFullDelete = "destroy your cheapest item for a better one"
	mercLootHelp       = "/merc loot on|off, /merc loot full stop|delete (when your pack is full: stop, or destroy your cheapest item for a better one)."
	mercLootHelpLine   = "  /merc loot on|off - your mercs loot your group's kills for you; /merc loot full stop|delete - a full pack stops them, or loses its cheapest item for a better one (also in a merc's menu)"
	mercLootAsk        = "Looting: your mercenaries %s your group's kills for you; when your pack is full they %s."
)

// mercLooter is the looting's state.
type mercLooter struct {
	mu    sync.Mutex
	prefs map[uint32]database.MercLootPref // the characters in the world with a choice made (loaded at entry)
	// tried is each character's corpses tried, by creature: the death tried
	tried map[uint32]map[entity.EntityID]time.Time
	turn  int
	next  int // the round's place among the players
}

func (m *Mercs) looter() *mercLooter {
	m.lootOnce.Do(func() {
		m.lootSt = &mercLooter{prefs: map[uint32]database.MercLootPref{}, tried: map[uint32]map[entity.EntityID]time.Time{}}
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
	if c, merc, ok := m.gw.MercLootArrived(sess); ok {
		pref := m.lootPref(char)
		m.lootH.mercLoot(sess, p, m.gw.NPCByID(c.ID), c, merc, pref.Delete)
		m.gw.MercLootDone(sess, c.ID)
		m.markTried(char, c, now)
		return
	}
	if m.gw.MercLooting(sess) {
		return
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

// mercLoot loots the corpse for the player, its merc named merc having
// reached it (the file's doc). del: a full pack makes room.
func (h *NPCWindowHandler) mercLoot(sess *session.Session, player *entity.Player, npc *entity.NPC, mc entity.MercLootCorpse, merc string, del bool) {
	if !h.mercMayLoot(sess, player, npc, mc) {
		return
	}
	inv := sessionInvList(sess)
	if inv == nil {
		return
	}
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
	if c.tunar > 0 {
		h.mercCoins(sess, player, npc, c.tunar, merc)
		c.tunar = 0
	}
	now := h.lootClock()
	full, said := false, map[int]bool{}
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
		room := inv.wouldAdd(rec.Pattern.PatternID, rec.StackLeft, rec.Pattern.MaxStack)
		if room == 0 && del && h.mercMakeRoom(sess, player, inv, rec, merc) {
			room = inv.wouldAdd(rec.Pattern.PatternID, rec.StackLeft, rec.Pattern.MaxStack)
		}
		took := inv.loreRoom(&rec.Pattern, room)
		if room == 0 {
			full = true
			if !del {
				break // stop: the rest stays for the owner
			}
		}
		if took == 0 && room > 0 && !said[rec.Pattern.PatternID] {
			said[rec.Pattern.PatternID] = true
			SendClientMessage(sess, fmt.Sprintf(loreLine, rec.Pattern.ItemName))
		}
		if took > 0 {
			out, k, err := h.giveItem(player, inv, rec, took, 0)
			if err != nil {
				log.Printf("MercLoot: %s: %v", player.Name, err)
				took = 0
			} else {
				queueReliable(sess, protocol.OpcodeAddInvItem, addInvItemPayload(out, k, readsCapes(sess)))
				ls.tookLocked(id, c, char, i, took)
				looted = append(looted, lootTake{rec.Pattern.PatternID, took})
				if !sess.LootMessagesOff() {
					h.linkedf(player.Name, "%s loots %s for you.", merc, lootItem(rec, took)).client(sess)
				}
				h.tellGroupLooted(player, rec, took)
				log.Printf("MercLoot: %s's %s took %d of %q (pattern %d) from %q for them",
					player.Name, merc, took, rec.Pattern.ItemName, rec.Pattern.PatternID, npc.Name)
			}
		}
		if took != rec.StackLeft {
			i++
		}
	}
	if full {
		SendClientMessage(sess, fmt.Sprintf("%s finds your pack full and leaves the rest on the corpse.", merc))
	}
	h.servedHoldersLocked(c, nil, 0, nil)
	if ls.emptyLocked(id, c, now) {
		h.emptiedLocked(ls, id, c)
	} else {
		h.keepAheadLocked(ls, id, c, now)
	}
	log.Printf("MercLoot: %s's %s looted %q: %d records taken, %d left", player.Name, merc, npc.Name, len(looted), len(ls.viewLocked(id, c, char)))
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

// mercMakeRoom destroys the pack's cheapest item a merc may (mercKeeps) when
// rec is worth more (a quest's item always is), its owner told and the item
// kept for buying back; false when nothing went.
func (h *NPCWindowHandler) mercMakeRoom(sess *session.Session, player *entity.Player, inv *invList, rec database.CharInventoryEntry, merc string) bool {
	rows, err := h.inv.GetCharacterItems(player.CharServerID)
	if err != nil {
		log.Printf("MercLoot: %s's inventory: %v", player.Name, err)
		return false
	}
	byID := map[int]*database.CharInventoryEntry{}
	for i := range rows {
		byID[rows[i].ItemID] = &rows[i]
	}
	worth := merchantWouldPay(&rec) * max(rec.StackLeft, 1)
	if h.questItem != nil && h.questItem(rec.Pattern.PatternID) {
		worth = int(^uint(0) >> 1)
	}
	best, bestWorth := -1, 0
	var bestRow *database.CharInventoryEntry
	for i, id := range inv.itemIDs() {
		row := byID[id]
		if row == nil || h.mercKeeps(row) {
			continue
		}
		r, ok := inv.at(i)
		if !ok {
			continue
		}
		v := merchantWouldPay(row) * max(r.qty, 1)
		if best < 0 || v < bestWorth {
			best, bestWorth, bestRow = i, v, row
		}
	}
	if best < 0 || bestWorth >= worth {
		return false
	}
	r, _ := inv.at(best)
	n := r.qty
	if err := h.inv.TakeItems(player.CharServerID, bestRow.ItemID, n); err != nil {
		log.Printf("MercLoot: %s, destroying %q: %v", player.Name, bestRow.Pattern.ItemName, err)
		return false
	}
	inv.took(best, n)
	queueReliable(sess, protocol.OpcodeRemoveInvItem, removeInvItemPayload(best, 0, n))
	keepBuyBack(h.inv, player, bestRow, n, n*merchantWouldPay(bestRow), database.BuyBackDestroyed)
	SendClientMessage(sess, fmt.Sprintf("%s destroys %s (worth %d) to make room for %s.", merc, mercStackName(bestRow.Pattern.ItemName, n), bestWorth, rec.Pattern.ItemName))
	log.Printf("MercLoot: %s's %s destroyed %d of %q (item %d, pattern %d, worth %d) to make room for %q (worth %d)",
		player.Name, merc, n, bestRow.Pattern.ItemName, bestRow.ItemID, bestRow.Pattern.PatternID, bestWorth, rec.Pattern.ItemName, worth)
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
		"When full: destroy my cheapest" + now(pref.Delete),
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
	}
}
