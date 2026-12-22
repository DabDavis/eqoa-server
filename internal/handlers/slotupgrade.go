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

// slotupgrade.go — more pack and bank records for tunar, sold by Gardabrish
// (an owner's ruling: "50/80 expansion, then additional upgrades for tunar";
// world.slot_upgrade_size, world.slot_upgrade_prices, none sold unless prices
// are set). Talked to, he says what the character's pack and bank hold and
// offers the next upgrade of each at its price, each sold one time per
// character (slotTerms); a second box asks yes or no.
// The first upgrade of a list costs the first price, the next the next, as
// many of each as there are prices.
//
// An upgrade adds to how many records a list may hold and to nothing else: no
// item is made, moved or written by it, only the character's charslots row
// and its purse, in one transaction (database.BuyCharSlots), the tunar taken
// under the World's lock first and given back when that is not saved. The
// lists grow at the character's next MemoryDump (a login, a respawn, a zone's
// load), where a client is told its lists' sizes and its lists are made, so a
// session's lists and its client's always hold the same; until then the room
// a session's list has is the dump's (itemlist.go's roomBound). Should the
// sizes ever come down (prices taken away), what a list cannot show is kept
// beside it untouched and given back when it can be (itemlists.go): never lost
// and never twice.
//
// He sells nothing to a client that holds CLIENT's 40, which could never show
// them, nor past the size a client answered the offer with; no bank to a character whose bank is the account's (it is paged, its
// size not the character's); nothing where a list is grandfathered, or to an
// [OG] character on a server that gives those lists sizes of their own. His
// questions go under slotBoxMark and are answered only within slotVendorReach
// of him. The words are ours.

// SlotVendorName is the NPC who sells them.
const SlotVendorName = "Gardabrish"

const (
	slotBoxMark     = 0x70000000
	slotVendorReach = 30
	slotAskFor      = 2 * time.Minute // a box older is asked again
)

// slotTerms is what an upgrade is, said before each offer (the owner,
// 2026-12-22: "explain they are one time upgrades per character").
const slotTerms = "Each upgrade is sold one time per character. Pay once and this character keeps it, but your other characters must buy their own. Each costs more than the last."

// IsSlotBox reports a box he asked.
func IsSlotBox(id uint32) bool { return id&0xFF000000 == slotBoxMark }

// The stages of his questions.
const (
	slotStageWhich = iota + 1 // the pack or the bank
	slotStageBuy              // yes or no, at a price
)

type slotAsk struct {
	box   uint32
	stage int
	npc   entity.EntityID
	at    time.Time
	lists []bool // slotStageWhich: what each answer is (true the bank)
	bank  bool   // slotStageBuy: what is bought, and on what terms
	was   database.CharSlots
	price int
}

// SlotUpgrades sells them.
type SlotUpgrades struct {
	db     *database.SQLiteDB
	gw     *entity.World
	size   int
	prices []int
	now    func() time.Time

	mu    sync.Mutex
	seq   uint32
	asked map[uint32]slotAsk // by the character's serverid
}

var slotUpgrades struct {
	sync.RWMutex
	s *SlotUpgrades
}

// slotShop is the running one; nil where none are sold.
func slotShop() *SlotUpgrades {
	slotUpgrades.RLock()
	defer slotUpgrades.RUnlock()
	return slotUpgrades.s
}

// SetSlotUpgrades sells upgrades of size records, the first at prices[0], the
// next at prices[1]: as many as there are prices, of the pack and of the bank
// each. No prices: none sold. Called at the start, after the lists' sizes.
func SetSlotUpgrades(db *database.SQLiteDB, gw *entity.World, size int, prices []int) error {
	entity.SetItemSlotsSold(0)
	slotUpgrades.Lock()
	defer slotUpgrades.Unlock()
	slotUpgrades.s = nil
	if len(prices) == 0 {
		return nil
	}
	if size <= 0 {
		return errors.New("world.slot_upgrade_size: say how many records an upgrade adds")
	}
	for _, p := range prices {
		if p <= 0 {
			return fmt.Errorf("world.slot_upgrade_prices: %d is no price", p)
		}
	}
	if p, b := entity.ItemSlotsGrandfathered(); p > 0 || b > 0 {
		return errors.New("world.slot_upgrade_prices: not with a grandfathered pack or bank")
	}
	entity.SetItemSlotsSold(size * len(prices))
	u := &SlotUpgrades{db: db, gw: gw, size: size, prices: append([]int(nil), prices...), now: time.Now, asked: map[uint32]slotAsk{}}
	if gw != nil {
		gw.OnPlayerLeaving(func(p *entity.Player) {
			u.mu.Lock()
			delete(u.asked, p.CharServerID)
			u.mu.Unlock()
		})
	}
	slotUpgrades.s = u
	return nil
}

// ownLists is whether the session's lists are an [OG] character's own.
func ownLists(sess *session.Session) bool {
	p, b := entity.OGItemSlots()
	return sess.OG() && (p > 0 || b > 0)
}

// boughtSlots is the records the session's character adds to the server's.
func boughtSlots(sess *session.Session) (pack, bank int) {
	if slotShop() == nil || sess == nil || ownLists(sess) {
		return 0, 0
	}
	return sess.BoughtSlots()
}

// readBoughtSlots gives a session its character's, as it is chosen.
func readBoughtSlots(db *database.SQLiteDB, sess *session.Session, serverID uint32) {
	sess.SetBoughtSlots(0, 0)
	if db == nil || slotShop() == nil {
		return
	}
	s, err := db.CharSlotsOf(serverID)
	if err != nil {
		log.Printf("Slots: character %d's: %v", serverID, err)
		return
	}
	sess.SetBoughtSlots(s.Pack, s.Bank)
}

func slotWord(bank bool) string {
	if bank {
		return "bank"
	}
	return "pack"
}

// next is the price of a character's next upgrade of a list, false when it
// has them all.
func (u *SlotUpgrades) next(s database.CharSlots, bank bool) (int, bool) {
	step, extra := s.PackSteps, s.Pack
	base, _ := entity.ItemSlots()
	if bank {
		step, extra = s.BankSteps, s.Bank
		_, base = entity.ItemSlots()
	}
	if step >= len(u.prices) || base+extra+u.size > entity.MaxItemSlots {
		return 0, false
	}
	return u.prices[step], true
}

// shows is whether the session's client can show a list of n records: the
// size it answered the offer with (itemlists.go) at least n.
func shows(sess *session.Session, bank bool, n int) bool {
	a, b := sess.ItemLists()
	if bank {
		a = b
	}
	return a >= n
}

// then is what a list holds after its next upgrade.
func (u *SlotUpgrades) then(s database.CharSlots, bank bool) int {
	pack, bnk := u.holds(s)
	if bank {
		return bnk + u.size
	}
	return pack + u.size
}

// holds is what a character's lists hold with what it bought.
func (u *SlotUpgrades) holds(s database.CharSlots) (pack, bank int) {
	pack, bank = entity.ItemSlots()
	return pack + s.Pack, bank + s.Bank
}

func (u *SlotUpgrades) say(sess *session.Session, line string) {
	for _, part := range splitSay(SlotVendorName+": "+line, questBoxChars) {
		SendDialogueBox(sess, 0, part)
	}
}

func (u *SlotUpgrades) ask(sess *session.Session, p *entity.Player, a slotAsk, question string, answers []string) {
	u.mu.Lock()
	u.seq++
	a.box = slotBoxMark | (u.seq & 0xFFFFFF)
	a.at = u.now()
	u.asked[p.CharServerID] = a
	u.mu.Unlock()
	for i := range answers {
		answers[i] = clipRunes(answers[i], questAnswerChars)
	}
	SendQuestPopupMulti(sess, a.box, clipRunes(question, questAskChars), answers)
}

// near is whether p stands within slotVendorReach of him, in his world.
func (u *SlotUpgrades) near(p *entity.Player, id entity.EntityID) bool {
	world, x, _, z, ok := u.gw.NPCSpot(id)
	return ok && world == p.World && (x-p.X)*(x-p.X)+(z-p.Z)*(z-p.Z) <= slotVendorReach*slotVendorReach
}

// sharedBank is whether the character's bank is the account's.
func (u *SlotUpgrades) sharedBank(serverID uint32) bool {
	return database.AccountBankOn() && database.NewInventoryStore(u.db).SharesAccountBank(serverID)
}

// Talk is a talk to npc: his offer when npc is him; else false.
func (u *SlotUpgrades) Talk(sess *session.Session, p *entity.Player, npc *entity.NPC) bool {
	if u == nil || sess == nil || p == nil || npc == nil || npc.Dead || !strings.EqualFold(strings.TrimSpace(npc.Name), SlotVendorName) {
		return false
	}
	if a, b := sess.ItemLists(); a <= entity.ClientItemSlots && b <= entity.ClientItemSlots {
		u.say(sess, "Your game holds forty things in a pack and forty in a bank, and no more. I cannot help it hold more.")
		return true
	}
	if ownLists(sess) {
		u.say(sess, "An [OG] adventurer's pack and bank keep their old size. I have nothing for you.")
		return true
	}
	s, err := u.db.CharSlotsOf(p.CharServerID)
	if err != nil {
		log.Printf("Slots: %s's: %v", p.Name, err)
		u.say(sess, "My ledger is a mess just now. Come back in a little while.")
		return true
	}
	pack, bank := u.holds(s)
	u.say(sess, fmt.Sprintf("Your pack holds %d and your bank %d.", pack, bank))
	var lists []bool
	var answers []string
	for _, isBank := range []bool{false, true} {
		price, ok := u.next(s, isBank)
		switch {
		case isBank && u.sharedBank(p.CharServerID):
			continue
		case !ok:
			u.say(sess, fmt.Sprintf("Your %s is as large as I can make it.", slotWord(isBank)))
			continue
		case !shows(sess, isBank, u.then(s, isBank)):
			u.say(sess, fmt.Sprintf("Your game cannot show a larger %s than it has now.", slotWord(isBank)))
			continue
		}
		lists = append(lists, isBank)
		step := s.PackSteps
		if isBank {
			step = s.BankSteps
		}
		answers = append(answers, fmt.Sprintf("%d more %s slots (%d of %d): %s", u.size, slotWord(isBank), step+1, len(u.prices), tunarText(price)))
	}
	if len(lists) == 0 {
		return true
	}
	u.say(sess, slotTerms)
	u.ask(sess, p, slotAsk{stage: slotStageWhich, npc: npc.ServerID, lists: lists}, "What shall I make larger?", append(answers, "Nothing today"))
	return true
}

// Answer is an answer to one of his boxes: true when the box was his.
func (u *SlotUpgrades) Answer(sess *session.Session, p *entity.Player, box uint32, option byte) bool {
	if !IsSlotBox(box) {
		return false
	}
	if u == nil || p == nil || option == 255 {
		return true // a close is not the last word (interact.go)
	}
	u.mu.Lock()
	a, ok := u.asked[p.CharServerID]
	if !ok || a.box != box {
		u.mu.Unlock()
		return true
	}
	delete(u.asked, p.CharServerID) // one answer to one box
	u.mu.Unlock()
	if u.now().Sub(a.at) > slotAskFor || !u.near(p, a.npc) {
		return true
	}
	switch a.stage {
	case slotStageWhich:
		if int(option) < len(a.lists) {
			u.offer(sess, p, a.npc, a.lists[option])
		}
	case slotStageBuy:
		if option == 0 {
			u.buy(sess, p, a)
		}
	}
	return true
}

// offer asks yes or no to the next upgrade of a list.
func (u *SlotUpgrades) offer(sess *session.Session, p *entity.Player, npc entity.EntityID, bank bool) {
	s, err := u.db.CharSlotsOf(p.CharServerID)
	if err != nil {
		log.Printf("Slots: %s's: %v", p.Name, err)
		return
	}
	price, ok := u.next(s, bank)
	if !ok || bank && u.sharedBank(p.CharServerID) || !shows(sess, bank, u.then(s, bank)) {
		u.say(sess, fmt.Sprintf("Your %s is as large as I can make it.", slotWord(bank)))
		return
	}
	if p.Tunar < price {
		u.say(sess, fmt.Sprintf("That is %s, and you carry %s.", tunarText(price), tunarText(p.Tunar)))
		return
	}
	then := u.then(s, bank)
	u.ask(sess, p, slotAsk{stage: slotStageBuy, npc: npc, bank: bank, was: s, price: price},
		fmt.Sprintf("%s for %d more %s slots? A one-time upgrade for this character. From your next login your %s holds %d.", tunarText(price), u.size, slotWord(bank), slotWord(bank), then),
		[]string{"Yes, pay " + tunarText(price), "Not now"})
}

// buy makes the upgrade asked about, on the terms asked: the row must still be
// what it was and the price still the next.
func (u *SlotUpgrades) buy(sess *session.Session, p *entity.Player, a slotAsk) {
	s, err := u.db.CharSlotsOf(p.CharServerID)
	if err != nil {
		log.Printf("Slots: %s's: %v", p.Name, err)
		return
	}
	price, ok := u.next(s, a.bank)
	if s != a.was || !ok || price != a.price || !shows(sess, a.bank, u.then(s, a.bank)) {
		u.offer(sess, p, a.npc, a.bank) // things moved: asked again
		return
	}
	purse, paid := u.gw.TakeTunar(p.CharServerID, price)
	if !paid {
		u.say(sess, fmt.Sprintf("That is %s, and you carry %s.", tunarText(price), tunarText(p.Tunar)))
		return
	}
	n := s
	if a.bank {
		n.Bank, n.BankSteps = s.Bank+u.size, s.BankSteps+1
	} else {
		n.Pack, n.PackSteps = s.Pack+u.size, s.PackSteps+1
	}
	if err := u.db.BuyCharSlots(p.CharServerID, s, n, purse, u.now()); err != nil {
		log.Printf("Slots: %s's %s upgrade not saved, its tunar given back: %v", p.Name, slotWord(a.bank), err)
		if back, ok := u.gw.TakeTunar(p.CharServerID, -price); ok {
			queueReliable(sess, protocol.OpcodePlayerTunar, tunarPayload(back))
		} else {
			log.Printf("Slots: %s left before %d tunar was given back", p.Name, price)
		}
		u.say(sess, "Something went wrong in my ledger. Nothing was bought and nothing was taken.")
		return
	}
	economy.Spent(economy.SlotUpgrade, p.CharServerID, p.Name, price)
	sess.SetBoughtSlots(n.Pack, n.Bank)
	queueReliable(sess, protocol.OpcodePlayerTunar, tunarPayload(purse))
	pack, bank := u.holds(n)
	u.say(sess, fmt.Sprintf("Done. From your next login your pack holds %d and your bank %d.", pack, bank))
	log.Printf("Slots: %s bought %d %s slots for %d (now +%d pack, +%d bank)", p.Name, u.size, slotWord(a.bank), price, n.Pack, n.Bank)
}
