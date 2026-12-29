package handlers

import (
	"fmt"
	"log"
	"sync"

	"github.com/eqoa/pkg/pkg/buffer"
	"github.com/eqoa/server/internal/database"
	"github.com/eqoa/server/internal/entity"
	"github.com/eqoa/server/internal/protocol"
	"github.com/eqoa/server/internal/session"
)

// The bank window. The client has the bank's contents already — the
// MemoryDump carries the list (VIBankControl +8) and the bank's tunar
// (VIPlayer +0x38) — so the server only opens the window and carries out
// moves. No capture holds a bank session: the formats are CLIENT's [A].
//
//	C>S 0x124D  u32 the banker                         InteractWithTarget [V]
//	S>C 0x124D  (empty): open                          the dispatcher's case: VIWndGame
//	            0x00C55888 (named BankClose, provisionally — it plays sound 15, makes the bank
//	            panel +0x6AC the active window, mode 11) and VIBankControl::Close (pending ← 0)
//	C>S 0x1254  u32 the banker, u8 from the bank, u32 key, zz count     func_00BB9A18
//	C>S 0x1255  u32 the banker, u8 0 deposit / 1 withdraw, zz amount    func_00BB9B78
//	S>C 0x1250  u8 bank index, zz count: the bank's Took               func_00BB9F68
//	S>C 0x1251  a record: the bank's AddItem(maxStack, 40)             func_00BB9EE8
//	S>C 0x1253  zz: the bank's tunar (SetPlayerP38)                    VIBankControl::Recv
//
// 0x1250, 0x1251 and 0x1253 each clear the bank's pending flag (+0x78C8,
// which the two requests set to 2 and 1); an inventory move pairs one with
// 0x003C or 0x003B, a tunar move with 0x0052. The direction of 0x1255 is
// the tunar window's (func_00C196B0): mode 1 deposits, bounded by the purse,
// and sends 0; mode 2 withdraws, bounded by the bank, and sends 1.

// bankMu serializes the bank: the session's copy of its list (invList), its
// tunar as the game holds it (Player.BankTunar) and the rows of both, so a
// move of the bank's (here), the auction house's (auction.go) and a
// MemoryDump's reading of them (character.go) never interleave. Nothing takes
// it with the World's lock held; the auction house takes its own first.
var bankMu sync.Mutex

// bankTookPayload is 0x1250: n off the bank record at index.
func bankTookPayload(index, n int) []byte {
	return build(protocol.OpcodeRemoveBankItem, 16, func(w *buffer.Writer) {
		w.WriteByte(byte(index))
		w.Write7BitEncodedInt64(int64(n))
	})
}

// bankAddPayload is 0x1251: one record for the bank's list (capes: the
// client draws capes, capes.go).
func bankAddPayload(e *database.CharInventoryEntry, key uint32, capes bool) []byte {
	return build(protocol.OpcodeAddBankItem, 1024, func(w *buffer.Writer) {
		writeSingleItem(w, e, int(key), capes)
	})
}

// bankTunarPayload is 0x1253: the bank's tunar.
func bankTunarPayload(tunar int) []byte {
	return build(protocol.OpcodeConfirmBankTunar, 16, func(w *buffer.Writer) {
		w.Write7BitEncodedInt64(int64(tunar))
	})
}

// HandleBankOpen is 0x124D, u32 the banker: the same opcode back opens the
// window.
func (h *NPCWindowHandler) HandleBankOpen(sess *session.Session, msg *protocol.Message) error {
	id, err := buffer.NewReader(msg.Data()).ReadUint32()
	if err != nil {
		return nil
	}
	player, npc, ok := h.windowNPC(sess, id, npcFlagBank, "Bank")
	if !ok {
		refuse(sess)
		return nil
	}
	// a banker of a people who will not speak to the player (talkrefusal.go)
	if h.windowRefuses(sess, player, npc) {
		refuse(sess)
		return nil
	}
	// a quest's step to do at it is done first (questevents.go: CLIENT
	// never talks to an NPC with a window)
	if questsAtWindow(sess, player, npc) {
		return nil
	}
	queueReliable(sess, protocol.OpcodeBankUI, build(protocol.OpcodeBankUI, 2, nil))
	log.Printf("Bank: %s opened %q", player.Name, npc.Name)
	// what the auction house holds for it, filed if there is room now
	if h.auction != nil {
		h.auction.bankOpened(sess, player)
	}
	return nil
}

// The lines of a move refused for want of room (ours).
const (
	bankFull     = "Your bank is full."
	bankPackFull = "Your inventory is full."
)

// HandleBankItem is 0x1254: an item into the bank (from the inventory, the
// byte 0) or out of it (non-zero), by its key in the list it leaves.
func (h *NPCWindowHandler) HandleBankItem(sess *session.Session, msg *protocol.Message) error {
	r := buffer.NewReader(msg.Data())
	id, e1 := r.ReadUint32()
	fromBank, e2 := r.ReadByte()
	key, e3 := r.ReadUint32()
	n, e4 := r.Read7BitEncodedInt64()
	if e1 != nil || e2 != nil || e3 != nil || e4 != nil {
		return nil
	}
	if !h.bankItem(sess, id, fromBank != 0, key, int(n)) {
		refuse(sess)
		return nil
	}
	// an item taken out of the bank counts on a loot step under way, as one
	// handed over in a trade does (QuestEngine.Received; petition 2396: a
	// Tunneler's Ore farmed ahead and banked never counted once its step came)
	if fromBank != 0 && h.gameWorld != nil {
		if p := h.gameWorld.SessionPlayer(sess); p != nil {
			Quests().Received(sess, p)
		}
	}
	return nil
}

func (h *NPCWindowHandler) bankItem(sess *session.Session, id uint32, fromBank bool, key uint32, n int) bool {
	player, _, ok := h.windowNPC(sess, id, npcFlagBank, "BankItem")
	inv, bank := sessionInvList(sess), sessionBankList(sess)
	if !ok || h.inv == nil || inv == nil || bank == nil || n < 1 {
		return false
	}
	bankMu.Lock()
	defer bankMu.Unlock()
	src, dst, dstLoc := inv, bank, 1
	if fromBank {
		src, dst, dstLoc = bank, inv, 0
	}
	i := src.index(key)
	rec, found := src.at(i)
	if !found || rec.qty < n {
		log.Printf("BankItem: %s moves %d of key %d, which the list does not hold", player.Name, n, key)
		return false
	}
	row, err := h.inv.GetCharItem(player.CharServerID, rec.itemID)
	if err != nil {
		log.Printf("BankItem: %s: %v", player.Name, err)
		return false
	}
	if !fromBank && sharedBank(player) && database.HeroicPersonalPattern(row.Pattern.PatternID) {
		SendErrorMessage(sess, "Heroic marks and rewards stay with this character.")
		return false
	}
	if row.EquipLoc != -1 && (h.takeOff == nil || !h.takeOff(sess, player, &row)) {
		log.Printf("BankItem: %s tried to bank %q while wearing it", player.Name, row.Pattern.ItemName)
		return false
	}
	p := &row.Pattern
	if fromBank && p.GibletStack() {
		held, err := h.inv.GibletPackCount(player.CharServerID, p.PatternID)
		if err != nil || held >= database.GibletRewardLimit {
			SendErrorMessage(sess, fmt.Sprintf("You can carry only two copies of %s.", p.ItemName))
			return false
		}
		n = min(n, database.GibletRewardLimit-held)
	} else if fromBank && p.Lore != 0 && (dst.held(p.PatternID) > 0 || dst.keptHas(p.PatternID)) {
		// a Lore item one of the account's characters banked, out to one that
		// holds one already (itemlist.go's bankShared, petition 2453)
		log.Printf("BankItem: %s takes out Lore %q, holding one", player.Name, p.ItemName)
		SendErrorMessage(sess, fmt.Sprintf("You already have %s, a LORE item: you can hold only one.", p.ItemName))
		return false
	}
	took := dst.wouldAdd(p.PatternID, n, p.MaxStack)
	if !fromBank && sharedBank(player) {
		// the account's bank (accountbank.go): never a record past its size,
		// and one past the page goes in unshown, onto the bank's stack of it
		// when it has one with room (bankDepositUnshown). A page with room
		// shows every record (syncBankPage fills it round from its place), so
		// a stack the page does not show is only ever one past a full page.
		if took == 0 {
			return h.bankDepositUnshown(sess, player, src, i, rec, row, n)
		}
		have, err := h.inv.BankRowCount(player.CharServerID)
		if err != nil {
			log.Printf("BankItem: %s's bank: %v", player.Name, err)
			return false
		}
		if dst.stackOnto(p.PatternID, p.MaxStack) < 0 && have >= database.AccountBankSlots() {
			log.Printf("BankItem: %s: the account's bank holds %d, its most", player.Name, have)
			SendErrorMessage(sess, fmt.Sprintf("Your account's bank is full: it holds %d items.", database.AccountBankSlots()))
			return false
		}
	}
	if took == 0 {
		log.Printf("BankItem: %s: no room for %q", player.Name, p.ItemName)
		// said (Live petition 5267: "When depositing items in the bank, there
		// is no message indicating your bank inventory is full"): CLIENT checks no room
		// before its 0x1254 (VIBankControl::Move) and has no word of a full bank, so the
		// line is ours, as the account bank's (above)
		if fromBank {
			SendErrorMessage(sess, bankPackFull)
		} else {
			SendErrorMessage(sess, bankFull)
		}
		return false
	}
	var out *database.CharInventoryEntry
	var dstKey uint32
	if took == rec.qty && dst.stackOnto(p.PatternID, p.MaxStack) < 0 {
		// The whole record crosses as it is: the row changes location.
		if err := h.inv.MoveCharItem(player.CharServerID, rec.itemID, dstLoc); err != nil {
			log.Printf("BankItem: %s: %v", player.Name, err)
			return false
		}
		src.took(i, took)
		dstKey, _ = dst.add(rec.itemID, p.PatternID, took, p.MaxStack)
		w := wireRecord(row)
		w.StackLeft = took
		out = &w
	} else if p.GibletStack() {
		part := database.GibletBankPart{Count: took}
		if j := dst.stackOnto(p.PatternID, p.MaxStack); j >= 0 {
			onto, _ := dst.at(j)
			part.ItemID = onto.itemID
		}
		moved, err := h.inv.MoveGibletCopies(player.CharServerID, row, dstLoc, []database.GibletBankPart{part})
		if err != nil {
			log.Printf("BankItem: %s: %v", player.Name, err)
			return false
		}
		src.took(i, took)
		dstKey, _ = dst.add(moved.ItemID, p.PatternID, took, p.MaxStack)
		if took == rec.qty {
			h.carryInstanceAura(rec.itemID, moved.ItemID)
		}
		w := wireRecord(moved)
		out = &w
	} else {
		// Part of a stack, or onto a stack already there.
		if err := h.takeItem(player, src, i, rec, took); err != nil {
			log.Printf("BankItem: %s: %v", player.Name, err)
			return false
		}
		if out, dstKey, err = h.giveItem(player, dst, row, took, dstLoc); err == nil && took == rec.qty {
			h.carryInstanceAura(rec.itemID, out.ItemID) // the copy's own aura goes with it
		}
		if err != nil {
			log.Printf("BankItem: %s: %v (%d %q left the list and arrived nowhere)", player.Name, err, took, p.ItemName)
			return false
		}
	}
	if fromBank {
		queueReliable(sess, protocol.OpcodeRemoveBankItem, bankTookPayload(i, took))
		queueReliable(sess, protocol.OpcodeAddInvItem, addInvItemPayload(out, dstKey, readsCapes(sess)))
	} else {
		queueReliable(sess, protocol.OpcodeRemoveInvItem, removeInvItemPayload(i, 0, took))
		queueReliable(sess, protocol.OpcodeAddBankItem, bankAddPayload(out, dstKey, readsCapes(sess)))
	}
	log.Printf("BankItem: %s moved %d %q %s", player.Name, took, p.ItemName,
		map[bool]string{true: "out of the bank", false: "into the bank"}[fromBank])
	syncAccountBankOf(player.CharServerID) // the account's other characters see it (accountbank.go)
	return true
}

// bankStackTop is n more onto a bank row's stack (bankStackRoom).
type bankStackTop struct{ itemID, now, add int }

// bankStackRoom is how up to n of a stackable item join the account bank's
// stacks of it that have room, in list order (each topped up to maxStack):
// the bank keeps a stack whole, as the pack does (VIItemList::AddItem joins a
// record of the same item), and a deposit past the page joins one too
// (petition 2804). None for an item that does not stack.
func bankStackRoom(rows []database.CharInventoryEntry, patternID, maxStack, n int) []bankStackTop {
	if maxStack < 2 || n < 1 {
		return nil
	}
	var out []bankStackTop
	for k := range rows {
		e := &rows[k]
		if e.Pattern.PatternID != patternID || e.EquipLoc >= 0 || e.StackLeft < 1 || e.StackLeft >= maxStack {
			continue
		}
		add := min(n, maxStack-e.StackLeft)
		out = append(out, bankStackTop{itemID: e.ItemID, now: e.StackLeft + add, add: add})
		if n -= add; n == 0 {
			break
		}
	}
	return out
}

// bankDepositUnshown is a deposit into the account's bank that the page does
// not show (accountbank.go): its page has no room for it, or the item's stack
// with room is elsewhere in the bank. n of the pack's record at i go onto the
// bank's stacks of the item with room (bankStackRoom), and what is left into a
// new row (the whole row when it is all of the record) while the bank holds
// fewer than AccountBankSlots records (what does not fit stays in the pack);
// the pack told (0x003C) and the bank's wait ended (0x1253, its tunar as it
// is), and the player told where it went. With bankMu held.
func (h *NPCWindowHandler) bankDepositUnshown(sess *session.Session, player *entity.Player, inv *invList, i int, rec invRec, row database.CharInventoryEntry, n int) bool {
	p := &row.Pattern
	if p.MaxStack < 2 || n > rec.qty {
		n = rec.qty // a record of an item that does not stack crosses whole
	}
	var tops []bankStackTop
	if p.MaxStack >= 2 {
		rows, err := h.inv.GetBankItems(player.CharServerID)
		if err != nil {
			log.Printf("BankItem: %s's bank: %v", player.Name, err)
			return false
		}
		tops = bankStackRoom(rows, p.PatternID, p.MaxStack, n)
	}
	left := n
	for _, t := range tops {
		left -= t.add
	}
	have, err := h.inv.BankRowCount(player.CharServerID)
	if err != nil {
		log.Printf("BankItem: %s's bank: %v", player.Name, err)
		return false
	}
	if left > 0 && have >= database.AccountBankSlots() {
		if len(tops) == 0 {
			log.Printf("BankItem: %s: the account's bank holds %d, its most", player.Name, have)
			SendErrorMessage(sess, fmt.Sprintf("Your account's bank is full: it holds %d items.", database.AccountBankSlots()))
			return false
		}
		n -= left // the stacks take what they have room for; the rest stays in the pack
		left = 0
	}
	if len(tops) == 0 && n == rec.qty {
		// the whole record crosses as it is: the row changes location
		if err := h.inv.MoveCharItem(player.CharServerID, rec.itemID, database.LocBank); err != nil {
			log.Printf("BankItem: %s: %v", player.Name, err)
			return false
		}
		inv.took(i, n)
	} else if p.GibletStack() {
		var parts []database.GibletBankPart
		for _, top := range tops {
			parts = append(parts, database.GibletBankPart{ItemID: top.itemID, Count: top.add})
		}
		if left > 0 {
			parts = append(parts, database.GibletBankPart{Count: left})
		}
		if _, err := h.inv.MoveGibletCopies(player.CharServerID, row, database.LocBank, parts); err != nil {
			log.Printf("BankItem: %s: %v", player.Name, err)
			return false
		}
		inv.took(i, n)
	} else {
		if err := h.takeItem(player, inv, i, rec, n); err != nil {
			log.Printf("BankItem: %s: %v", player.Name, err)
			return false
		}
		for _, t := range tops {
			if err := h.inv.AddToStack(player.CharServerID, t.itemID, t.add); err != nil {
				log.Printf("BankItem: %s: %v (%d %q left the pack and arrived nowhere)", player.Name, err, t.add, p.ItemName)
				return false
			}
		}
		if left > 0 {
			if _, err := h.inv.AddCharItem(player.CharServerID, p.PatternID, left, row.RemainHP, row.Charges, database.LocBank); err != nil {
				log.Printf("BankItem: %s: %v (%d %q left the pack and arrived nowhere)", player.Name, err, left, p.ItemName)
				return false
			}
		}
	}
	queueReliable(sess, protocol.OpcodeRemoveInvItem, removeInvItemPayload(i, 0, n))
	queueReliable(sess, protocol.OpcodeConfirmBankTunar, bankTunarPayload(player.BankTunar))
	have, _ = h.inv.BankRowCount(player.CharServerID)
	if left == 0 {
		SendColoredChat(sess, fmt.Sprintf("%s went onto your stack of it in your account's bank (now %d), past the page you see: /bank next or /bank <page> to see it.",
			p.ItemName, tops[len(tops)-1].now), 255, 255, 0)
	} else {
		SendColoredChat(sess, fmt.Sprintf("%s went into your account's bank (%d of %d items) past the page you see: /bank last to see it.",
			p.ItemName, have, database.AccountBankSlots()), 255, 255, 0)
	}
	log.Printf("BankItem: %s moved %d %q into the account's bank, past its page (%d onto %d stacks; %d records)",
		player.Name, n, p.ItemName, n-left, len(tops), have)
	syncAccountBankOf(player.CharServerID)
	return true
}

// HandleBankTunar is 0x1255: tunar into the bank (0) or out of it (1).
func (h *NPCWindowHandler) HandleBankTunar(sess *session.Session, msg *protocol.Message) error {
	r := buffer.NewReader(msg.Data())
	id, e1 := r.ReadUint32()
	dir, e2 := r.ReadByte()
	amount, e3 := r.Read7BitEncodedInt64()
	if e1 != nil || e2 != nil || e3 != nil {
		return nil
	}
	player, _, ok := h.windowNPC(sess, id, npcFlagBank, "BankTunar")
	if !ok || amount < 1 || dir > 1 || (h.gameWorld != nil && !h.gameWorld.IsLivePlayer(player)) {
		refuse(sess)
		return nil
	}
	bankMu.Lock()
	defer bankMu.Unlock()
	if sharedBank(player) && h.inv != nil {
		// the account's, as kept (another of its characters may have moved it: accountbank.go)
		if bank, ok, err := h.inv.BankTunarOf(player.CharServerID); err == nil && ok {
			player.BankTunar = bank
		}
	}
	a := int(amount) // into the bank
	if dir == 1 {
		a = -a
	}
	defer lockPurse(player.CharServerID)() // purse.go
	moved := player.BankTunar+a >= 0
	if moved {
		_, moved = changePurse(h.gameWorld, player, -a)
	}
	if !moved {
		log.Printf("BankTunar: %s moves %d (dir %d) with %d / %d", player.Name, a, dir, player.Tunar, player.BankTunar)
		refuse(sess)
		return nil
	}
	player.BankTunar += a
	// the purse and the bank both moved: both kept, or neither moves
	// (saveTunar keeps the purse alone; the bank's tunar is written only
	// under bankMu)
	if h.inv != nil {
		if err := h.inv.SetTunar(player.CharServerID, heldPurse(h.gameWorld, player), player.BankTunar); err != nil {
			log.Printf("BankTunar: saving %s's %d / %d: %v", player.Name, player.Tunar, player.BankTunar, err)
			player.BankTunar -= a
			changePurse(h.gameWorld, player, a)
			refuse(sess)
			return nil
		}
	}
	queueReliable(sess, protocol.OpcodePlayerTunar, tunarPayload(player.Tunar))
	queueReliable(sess, protocol.OpcodeConfirmBankTunar, bankTunarPayload(player.BankTunar))
	log.Printf("BankTunar: %s now %d carried, %d banked", player.Name, player.Tunar, player.BankTunar)
	syncAccountBankOf(player.CharServerID) // the account's other characters (accountbank.go)
	return nil
}
