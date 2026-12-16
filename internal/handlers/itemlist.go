package handlers

import (
	"sync"

	"github.com/eqoa/server/internal/database"
	"github.com/eqoa/server/internal/entity"
	"github.com/eqoa/server/internal/session"
)

// invListCap is the records CLIENT's item lists hold (VIItemList's
// ItemInternal[40]; AddItem is called with 40 at every site): every list of a
// client that has not said it holds more (itemlists.go), and the merchant's,
// the corpse's and the trade's on every client.
const invListCap = entity.ClientItemSlots

// merchantListCap is the records a merchant's 0x00B7 list holds, its wares and
// buy-back lines together (VIClient's m_merchant, a VIItemList of 40, on every
// client: the larger pack and bank of itemlists.go are not the merchant's).
const merchantListCap = entity.ClientItemSlots

// invList is the server's copy of the client's inventory list
// (VIClient+0xC428, a VIItemList): which record sits at each list index, the
// key the client files it under, and the counter VIItemList::AddItem
// (0x00BBD130) numbers the next new record from.
//
// The client asks for an item by KEY (VIItemList::GetSlotId, the record's
// +0x2F8: UseItem's 0x003E, SwapItems' 0x003D, Send0062 and the rest) and the
// server answers by LIST INDEX (0x003C, 0x003D, 0x003E, 0x003F). The two agree
// only until a record leaves: VIItemList::Took (0x00BBD430) packs the list and
// never renumbers, and AddItem gives a new record the counter, not the key it
// arrived with. SendMemoryDump fills the list the way it writes it (key =
// position, counter = the count); every record the server adds or takes after
// that must go through add and took so the two copies stay in step.
type invList struct {
	mu   sync.Mutex
	recs []invRec // list order: recs[i] is the record at list index i
	next uint32   // VIItemList's counter (+4)
	// cap is the records the client's list holds (AddItem's capacity): 0 is
	// CLIENT's invListCap; more for a client that took the item lists' offer
	// (itemlists.go), as the dump that made the list told it.
	cap int
	// kept is the items of the rows kept for the character beside this list
	// (the pack's and the bank's keeping, itemlists.go), which its client was
	// never sent: a Lore item there is one held (loreRoom), and nothing else
	// reads them.
	kept map[int]bool
	// bank is the session's bank list beside its pack's (the pack's own; nil
	// for the bank and before a dump): a Lore item there is one held too,
	// unless bankShared
	bank *invList
	// bankShared is whether that bank is the account's (accountbank.go), whose
	// items are every one of the account's characters'. From petition 2453
	// (2026-11-20) a Lore item there was none held by this one; the owner,
	// 2026-11-22 (petition 2613), made it count again, as the character's own
	// bank does. Taking one out is refused while one is held (bank.go)
	bankShared bool
	// page is, for a bank list with the account bank, the row of the account's
	// bank its page starts at (accountbank.go); its kept the items of the rows
	// not on the page
	page int
	// most is, for a grandfathered list (world.grandfather_pack_slots,
	// entity/itemslots.go), the limit a new record may fill it to, its rows
	// and keptN (the rows kept beside it, which its client was never sent)
	// together: a character holding the limit or more takes no new record, so
	// the room it frees above it is gone. 0: the list's capacity alone.
	most, keptN int
}

// keptHas is whether a row kept beside the list is of the item.
func (l *invList) keptHas(patternID int) bool {
	if l == nil {
		return false
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.kept[patternID]
}

// capacity is the records the list holds (cap, else CLIENT's 40).
func (l *invList) capacity() int {
	if l.cap <= 0 {
		return invListCap
	}
	return l.cap
}

// roomBound is the records a new record may fill the list to: its capacity,
// and for a grandfathered list (most) at most the limit less the rows kept
// beside it. A list at or past it takes nothing new (a stack still tops up).
func (l *invList) roomBound() int {
	n := l.capacity()
	if l.most > 0 {
		n = min(n, l.most-l.keptN)
	}
	return n
}

// invRec is one record of an invList.
type invRec struct {
	key       uint32 // what the client sends to name it
	itemID    int    // charinventory.itemid
	patternID int    // the item it is (AddItem stacks onto the same item id)
	qty       int    // the stack
	// hp is the item's hit points its client was last told (the dump's row, or a
	// wear's 0x0060: itemwear.go), when hpTold
	hp     int
	hpTold bool
}

// newInvList is the list SendMemoryDump describes: the inventory rows in the
// order it writes them, each keyed by its position, the counter the count, in
// a list of CLIENT's 40 (newInvListCap: another).
func newInvList(rows []database.CharInventoryEntry) *invList {
	return newInvListCap(rows, 0)
}

// newInvListCap is newInvList for a list that holds cap records (0: CLIENT's
// 40), as the dump that makes it tells its client (itemlists.go).
func newInvListCap(rows []database.CharInventoryEntry, cap int) *invList {
	l := &invList{recs: make([]invRec, 0, len(rows)), next: uint32(len(rows)), cap: cap}
	for i := range rows {
		l.recs = append(l.recs, invRec{
			key:       uint32(i),
			itemID:    rows[i].ItemID,
			patternID: rows[i].Pattern.PatternID,
			qty:       rows[i].StackLeft,
			hp:        rows[i].RemainHP,
			hpTold:    true,
		})
	}
	return l
}

// sessionInvList is the session's copy, or nil before its MemoryDump.
func sessionInvList(sess *session.Session) *invList {
	if sess == nil {
		return nil
	}
	l, _ := sess.InventoryList().(*invList)
	return l
}

// held is how many of an item the list holds, all its stacks (the quest
// tracker's count, questprogress.go: the list, not the database).
func (l *invList) held(patternID int) int {
	if l == nil {
		return 0
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	n := 0
	for _, r := range l.recs {
		if r.patternID == patternID {
			n += r.qty
		}
	}
	return n
}

// index is VIItemList::Find (0x00BDFFA8): the list index of the record with
// that key, or -1.
func (l *invList) index(key uint32) int {
	l.mu.Lock()
	defer l.mu.Unlock()
	for i := range l.recs {
		if l.recs[i].key == key {
			return i
		}
	}
	return -1
}

// move is VIItemList::Op003D (0x00BE02F0): the record at list index a moves
// to index b, the ones between sliding along by one. Out of range: false,
// nothing moved.
func (l *invList) move(a, b int) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	if a < 0 || b < 0 || a >= len(l.recs) || b >= len(l.recs) {
		return false
	}
	r := l.recs[a]
	step := 1
	if a > b {
		step = -1
	}
	for i := a; i != b; i += step {
		l.recs[i] = l.recs[i+step]
	}
	l.recs[b] = r
	return true
}

// itemIDs are the records' charinventory rows, in list order.
func (l *invList) itemIDs() []int {
	l.mu.Lock()
	defer l.mu.Unlock()
	out := make([]int, len(l.recs))
	for i, r := range l.recs {
		out[i] = r.itemID
	}
	return out
}

// at is the record at list index i.
func (l *invList) at(i int) (invRec, bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if i < 0 || i >= len(l.recs) {
		return invRec{}, false
	}
	return l.recs[i], true
}

// stackRoom is how many more a stack of have may take, at most maxStack in
// all, never below 0 (a stack kept from before a smaller maxStack).
func stackRoom(have, maxStack int) int {
	return max(0, maxStack-have)
}

// add is VIItemList::AddItem (0x00BBD130) for a record the server is about to
// send: a stackable item (maxStack 2 or more) goes onto the FIRST record of the
// same item, clamped at maxStack (what does not fit is dropped); anything else,
// or a stackable item with no record yet, takes a new record at the end under
// the counter, its quantity clamped (stackable) or 1. A full list (its
// capacity: the client's) takes nothing. It returns the key the client filed it
// under and how many it took.
func (l *invList) add(itemID, patternID, qty, maxStack int) (key uint32, took int) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if maxStack >= 2 {
		for i := range l.recs {
			if l.recs[i].patternID != patternID {
				continue
			}
			took = min(qty, stackRoom(l.recs[i].qty, maxStack))
			l.recs[i].qty += took
			return l.recs[i].key, took
		}
	}
	if len(l.recs) >= l.roomBound() {
		return 0, 0
	}
	took = 1
	if maxStack >= 2 {
		took = qty
		if maxStack < took {
			took = maxStack
		}
	}
	key = l.next
	l.next++
	l.recs = append(l.recs, invRec{key: key, itemID: itemID, patternID: patternID, qty: took})
	return key, took
}

// took is VIItemList::Took (0x00BBD430): n off the record at list index i, and
// the record leaves the list, the rest moving down with their keys, when none
// is left. The client asserts a slot in range holding at least n (and then
// never recovers), so a request that breaks that is refused here.
func (l *invList) took(i, n int) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	if i < 0 || i >= len(l.recs) || l.recs[i].qty < n {
		return false
	}
	l.recs[i].qty -= n
	if l.recs[i].qty == 0 {
		l.recs = append(l.recs[:i], l.recs[i+1:]...)
	}
	return true
}

// sessionBankList is the session's copy of the client's bank list
// (VIBankControl+8), or nil before its MemoryDump.
func sessionBankList(sess *session.Session) *invList {
	if sess == nil {
		return nil
	}
	l, _ := sess.BankList().(*invList)
	return l
}

// wouldAdd is add without the change: how many of qty the client would keep.
func (l *invList) wouldAdd(patternID, qty, maxStack int) int {
	l.mu.Lock()
	defer l.mu.Unlock()
	if maxStack >= 2 {
		for i := range l.recs {
			if l.recs[i].patternID != patternID {
				continue
			}
			return min(qty, stackRoom(l.recs[i].qty, maxStack))
		}
	}
	if len(l.recs) >= l.roomBound() {
		return 0
	}
	if maxStack >= 2 {
		return min(qty, maxStack)
	}
	return 1
}

// loreLine is said when a Lore item cannot come: one is held already.
const loreLine = "You can hold only one %s."

// loreRoom is wouldAdd's room for an item under its Lore flag (itempattern.lore:
// the user, 2026-11-07, Dasher: "reconstruction should be Lore, so only one
// possessible at a time"): none while the list holds one, else at most one.
// Every way an item comes to a character asks it (a summon, a quest's reward or a
// GM's give through GiveItemNow, loot, a merchant, a buyback, a trade, a craft);
// a move between its own bank and pack does not. Before it the flag was only
// shown. One kept for the character (a client that holds fewer records was
// not sent it: itemlists.go) is held as well, and so is one in the bank.
func (l *invList) loreRoom(p *database.ItemPatternRecord, room int) int {
	if p == nil || p.Lore == 0 || room <= 0 {
		return room
	}
	if l.loreHeld(p.PatternID) {
		return 0
	}
	return 1
}

// loreHeld is whether the character holds one of an item anywhere a Lore item
// counts: worn or in the pack (the list), kept beside the lists, or in its own
// bank (a GM's PR #1: a lore item "held once", worn, in the inventory or the
// bank; until 2026-11-10 the bank's was not counted), the account's shared bank
// too (petition 2613, 2026-11-22; from petition 2453 it had not counted).
func (l *invList) loreHeld(patternID int) bool {
	if l == nil {
		return false
	}
	if l.held(patternID) > 0 || l.keptHas(patternID) {
		return true
	}
	// the account's shared bank counts too (the owner, 2026-11-22, Heirloom petition
	// 2613: "make the shared bank block lore too"; it did not from petition 2453)
	return l.bank.held(patternID) > 0 || l.bank.keptHas(patternID)
}

// stackOnto is the list index of the record a stackable item would join
// (AddItem's first record of the same item), or -1 for a new record.
func (l *invList) stackOnto(patternID, maxStack int) int {
	l.mu.Lock()
	defer l.mu.Unlock()
	if maxStack < 2 {
		return -1
	}
	for i := range l.recs {
		if l.recs[i].patternID == patternID {
			return i
		}
	}
	return -1
}

// nextKey is the key AddItem would give a new record (VIItemList +4).
func (l *invList) nextKey() uint32 {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.next
}

// invTake is n taken off the record of a charinventory row (roomFor).
type invTake struct {
	itemID, n int
}

// invGive is n of an item to be given, stacking to maxStack (roomFor).
type invGive struct {
	patternID, n, maxStack int
}

// roomFor is the gives that would not go in whole once the takes are taken,
// changing nothing: a take lessens its record's stack and the record leaves
// at none (Took); then each give is filed as VIItemList::AddItem files it
// (0x00BBD130, AddItem(item, maxStack, 40) at every site): a stackable item
// onto the FIRST record of its item, up to maxStack (what does not fit is
// dropped by CLIENT, so it does not go in whole), else a new record while
// fewer than the list's capacity are held (CLIENT's 40, or what the client
// said it holds; worn items are records of the same list), one a record for an
// item that does not stack. None: everything fits.
func (l *invList) roomFor(takes []invTake, gives []invGive) []invGive {
	l.mu.Lock()
	recs := append([]invRec(nil), l.recs...)
	most := l.roomBound()
	l.mu.Unlock()
	for _, t := range takes {
		for i := range recs {
			if recs[i].itemID != t.itemID {
				continue
			}
			if recs[i].qty -= t.n; recs[i].qty <= 0 {
				recs = append(recs[:i], recs[i+1:]...)
			}
			break
		}
	}
	var short []invGive
	for _, g := range gives {
		if g.n < 1 {
			continue
		}
		if g.maxStack >= 2 {
			at := -1
			for i := range recs {
				if recs[i].patternID == g.patternID {
					at = i
					break
				}
			}
			switch {
			case at >= 0 && recs[at].qty+g.n <= g.maxStack:
				recs[at].qty += g.n
			case at < 0 && len(recs) < most && g.n <= g.maxStack:
				recs = append(recs, invRec{patternID: g.patternID, qty: g.n})
			default:
				short = append(short, g)
			}
			continue
		}
		if len(recs)+g.n > most {
			short = append(short, g)
			continue
		}
		for k := 0; k < g.n; k++ {
			recs = append(recs, invRec{patternID: g.patternID, qty: 1})
		}
	}
	return short
}
