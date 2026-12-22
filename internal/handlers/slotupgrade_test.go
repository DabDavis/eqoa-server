package handlers

import (
	"maps"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/eqoa/server/internal/database"
	"github.com/eqoa/server/internal/entity"
	"github.com/eqoa/server/internal/session"
)

// The tiers as sold: five of five records each, the same for the pack and the
// bank.
var slotTestPrices = []int{20000, 50000, 125000, 250000, 500000}

type slotFixture struct {
	*rehabFixture
	him uint32 // the object id the session knows Gardabrish by
}

func newSlotFixture(t *testing.T, purse int) *slotFixture {
	f := newRehabFixture(t)
	entity.SetItemSlots(50, 80)
	if err := SetSlotUpgrades(f.db, f.tw.w, 5, slotTestPrices); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		SetSlotUpgrades(nil, nil, 0, nil)
		entity.SetItemSlots(40, 40)
	})
	f.tw.s.SetItemLists(entity.MaxItemSlots, entity.MaxItemSlots)
	f.purse(purse)
	him := f.tw.add(2, &entity.NPC{ServerID: 2206, Name: SlotVendorName, NPCType: 0x80,
		SpawnX: 23433, SpawnY: 54, SpawnZ: 19603})
	return &slotFixture{rehabFixture: f, him: him}
}

var slotAskRe = regexp.MustCompile(`^ask#(\d+):([^|]*)\|(.*)$`)

// talk talks to him: what he said and his box's id and answers (0 none).
func (f *slotFixture) talk() (said []string, box uint32, answers []string) {
	f.t.Helper()
	f.tw.talk(f.him)
	return f.heard()
}

// pick answers a box: what came of it.
func (f *slotFixture) pick(box uint32, n byte) (said []string, next uint32, answers []string) {
	f.t.Helper()
	f.tw.pick(box, n)
	return f.heard()
}

func (f *slotFixture) heard() (said []string, box uint32, answers []string) {
	for _, m := range questMsgs(f.tw.s) {
		if g := slotAskRe.FindStringSubmatch(m); g != nil {
			id, _ := strconv.ParseUint(g[1], 10, 32)
			box, answers = uint32(id), strings.Split(g[3], "|")
			said = append(said, "ask:"+g[2])
			continue
		}
		said = append(said, m)
	}
	return said, box, answers
}

// buy talks to him and buys the next of a list: the price asked.
func (f *slotFixture) buy(bank bool) int {
	f.t.Helper()
	said, box, answers := f.talk()
	want := "more pack slots"
	if bank {
		want = "more bank slots"
	}
	pick := -1
	for i, a := range answers {
		if strings.Contains(a, want) {
			pick = i
		}
	}
	if box == 0 || pick < 0 {
		f.t.Fatalf("no %q offered: %q %q", want, said, answers)
	}
	said, box, answers = f.pick(box, byte(pick))
	if box == 0 || len(answers) != 2 {
		f.t.Fatalf("no yes or no: %q", said)
	}
	price := 0
	if m := regexp.MustCompile(`^ask:([\d,]+) tunar`).FindStringSubmatch(said[len(said)-1]); m != nil {
		price, _ = strconv.Atoi(strings.ReplaceAll(m[1], ",", ""))
	}
	f.pick(box, 0)
	return price
}

func (f *slotFixture) bought() database.CharSlots {
	f.t.Helper()
	s, err := f.db.CharSlotsOf(f.sid)
	if err != nil {
		f.t.Fatal(err)
	}
	return s
}

func (f *slotFixture) holds(pack, bank int) {
	f.t.Helper()
	if p, b := listCaps(f.tw.s); p != pack || b != bank {
		f.t.Fatalf("the lists hold %d and %d, want %d and %d", p, b, pack, bank)
	}
}

// Five tiers of five each, the pack's and the bank's, at the five prices in
// order, each paid once and saved with the purse; no sixth.
func TestGardabrishSellsFiveTiersOfEach(t *testing.T) {
	f := newSlotFixture(t, 2_000_000)
	if p, b := entity.ItemListsMost(); p != 75 || b != 105 {
		t.Fatalf("the offer names %d and %d, want the most a character can reach, 75 and 105", p, b)
	}
	f.holds(50, 80)
	purse := 2_000_000
	for i, want := range slotTestPrices {
		if got := f.buy(false); got != want {
			t.Fatalf("pack tier %d asked %d, want %d", i+1, got, want)
		}
		purse -= want
		if got := f.purseNow(); got != purse {
			t.Fatalf("pack tier %d: the purse is %d, want %d", i+1, got, purse)
		}
		if s := f.bought(); s.Pack != 5*(i+1) || s.PackSteps != i+1 || s.Bank != 0 {
			t.Fatalf("pack tier %d: %+v", i+1, s)
		}
	}
	f.holds(75, 80)
	said, box, answers := f.talk()
	if box == 0 || len(answers) != 2 || strings.Contains(answers[0], "pack") ||
		!strings.Contains(strings.Join(said, "\n"), "pack is as large as I can make it") {
		t.Fatalf("a sixth pack tier offered: %q %q", said, answers)
	}
	f.pick(box, 1) // nothing today
	f.purse(945_000)
	for i, want := range slotTestPrices {
		if got := f.buy(true); got != want {
			t.Fatalf("bank tier %d asked %d, want %d", i+1, got, want)
		}
	}
	if s, got := f.bought(), f.purseNow(); s != (database.CharSlots{Pack: 25, Bank: 25, PackSteps: 5, BankSteps: 5}) || got != 0 {
		t.Fatalf("after all ten: %+v, purse %d", s, got)
	}
	f.holds(75, 105)
	said, box, _ = f.talk()
	if box != 0 || !strings.Contains(strings.Join(said, "\n"), "bank is as large") {
		t.Fatalf("something still offered: %q", said)
	}

	// another session of the character reads the same; another character has none
	again := &session.Session{}
	readBoughtSlots(f.db, again, f.sid)
	if p, b := again.BoughtSlots(); p != 25 || b != 25 {
		t.Fatalf("read again as %d and %d", p, b)
	}
	readBoughtSlots(f.db, again, f.sid+1)
	if p, b := again.BoughtSlots(); p != 0 || b != 0 {
		t.Fatalf("another character has %d and %d", p, b)
	}
}

// He says that an upgrade is one time per character before he offers any, in
// both boxes' words, each whole in its box at every tier; and offers nothing
// and says nothing of terms once all are bought.
func TestGardabrishSaysOneTimePerCharacter(t *testing.T) {
	f := newSlotFixture(t, 2_000_000)
	if n := len([]rune(SlotVendorName + ": " + slotTerms)); n > questBoxChars {
		t.Errorf("his terms are %d characters with his name, a box shows %d", n, questBoxChars)
	}
	for _, bank := range []bool{false, true} {
		for i, price := range slotTestPrices {
			said, box, answers := f.talk()
			if !strings.Contains(strings.Join(said, "\n"), slotTerms) {
				t.Fatalf("no terms before the offer: %q", said)
			}
			pick := 0
			if bank {
				pick = len(answers) - 2 // the pack's is gone once all are bought
			}
			if want := "slots (" + strconv.Itoa(i+1) + " of 5): " + tunarText(price); !strings.HasSuffix(answers[pick], want) {
				t.Errorf("the answer is %q, want it to end %q", answers[pick], want)
			}
			said, box, _ = f.pick(box, byte(pick))
			q := strings.TrimPrefix(said[len(said)-1], "ask:")
			if !strings.Contains(q, "one-time upgrade for this character") || !strings.HasSuffix(q, ".") || len([]rune(q)) > questAskChars {
				t.Errorf("tier %d asks %q (%d characters, a question shows %d)", i+1, q, len([]rune(q)), questAskChars)
			}
			f.pick(box, 0)
		}
	}
	said, box, _ := f.talk()
	if box != 0 || strings.Contains(strings.Join(said, "\n"), slotTerms) {
		t.Errorf("all bought, and he says %q", said)
	}
}

// One yes buys one tier: the same box answered again, an old box, a box of
// another list, a close: nothing more paid or bought.
func TestGardabrishSellsOnceABox(t *testing.T) {
	f := newSlotFixture(t, 100_000)
	_, box, _ := f.talk()
	_, yes, _ := f.pick(box, 0) // the pack
	f.pick(yes, 255)            // a close first, as a PS2 sends
	f.pick(yes, 0)
	f.pick(yes, 0) // again
	f.pick(box, 0) // the first box again
	if s, got := f.bought(), f.purseNow(); s.Pack != 5 || s.PackSteps != 1 || got != 80_000 {
		t.Fatalf("one yes: %+v, purse %d", s, got)
	}
	// a box about the bank answered after a pack bought since: its terms moved
	_, box, _ = f.talk()
	_, bankYes, _ := f.pick(box, 1)
	_, box, _ = f.talk()
	_, packYes, _ := f.pick(box, 0)
	f.pick(packYes, 0)
	f.pick(bankYes, 0) // not his question any more: only the last box is answered
	if s, got := f.bought(), f.purseNow(); s.Pack != 10 || s.Bank != 0 || got != 30_000 {
		t.Fatalf("an older box bought: %+v, purse %d", s, got)
	}
}

func TestGardabrishRefuses(t *testing.T) {
	f := newSlotFixture(t, 19_999)
	_, box, _ := f.talk()
	said, yes, _ := f.pick(box, 0)
	if yes != 0 || f.bought() != (database.CharSlots{}) || f.purseNow() != 19_999 {
		t.Fatalf("sold to one who could not pay: %q", said)
	}
	f.purse(20_000)

	// an old question
	_, box, _ = f.talk()
	_, yes, _ = f.pick(box, 0)
	at := time.Now().Add(2 * slotAskFor)
	slotShop().now = func() time.Time { return at }
	f.pick(yes, 0)
	slotShop().now = time.Now
	if f.bought().Pack != 0 || f.purseNow() != 20_000 {
		t.Fatal("bought on an old question")
	}

	// walked away from him
	_, box, _ = f.talk()
	_, yes, _ = f.pick(box, 0)
	f.tw.w.UpdatePosition(f.tw.p.ServerID, 23431+200, 54, 19601, 0)
	f.pick(yes, 0)
	f.tw.w.UpdatePosition(f.tw.p.ServerID, 23431, 54, 19601, 0)
	if f.bought().Pack != 0 || f.purseNow() != 20_000 {
		t.Fatal("bought from afar")
	}

	// the save fails: the tunar back, in the world and the row, nothing bought
	_, box, _ = f.talk()
	_, yes, _ = f.pick(box, 0)
	f.exec(`CREATE TRIGGER no_slots BEFORE INSERT ON charslots BEGIN SELECT RAISE(ABORT, 'test failure'); END`)
	f.pick(yes, 0)
	f.exec(`DROP TRIGGER no_slots`)
	if f.bought() != (database.CharSlots{}) || f.purseNow() != 20_000 {
		t.Fatalf("a failed save: %+v, purse %d", f.bought(), f.purseNow())
	}
	if p, b := f.tw.s.BoughtSlots(); p != 0 || b != 0 {
		t.Fatalf("a failed save gave the session %d and %d", p, b)
	}
	f.holds(50, 80)

	// a client that answered 100 can show four bank tiers (80 to 100), not the fifth
	f.purse(5_000_000)
	f.tw.s.SetItemLists(100, 100)
	for range 4 {
		f.buy(true)
	}
	said, box, answers := f.talk()
	if strings.Contains(strings.Join(answers, "|"), "bank") || !strings.Contains(strings.Join(said, "\n"), "cannot show a larger bank") {
		t.Fatalf("a bank past what the client shows offered: %q %q", said, answers)
	}
	f.pick(box, 9)

	// a client of CLIENT's 40 could never show them
	f.tw.s.SetItemLists(0, 0)
	said, box, _ = f.talk()
	if box != 0 || !strings.Contains(strings.Join(said, "\n"), "forty") {
		t.Fatalf("offered to a client that holds 40: %q", said)
	}
	f.holds(40, 40)
}

func TestSlotUpgradesOffUnlessPriced(t *testing.T) {
	if err := SetSlotUpgrades(nil, nil, 5, nil); err != nil || slotShop() != nil {
		t.Fatalf("sold with no prices: %v", err)
	}
	if err := SetSlotUpgrades(nil, nil, 5, []int{5, 0}); err == nil || slotShop() != nil {
		t.Fatal("a price of nothing was taken")
	}
	entity.SetItemSlotsGrandfathered(100, 0)
	defer entity.SetItemSlotsGrandfathered(0, 0)
	if err := SetSlotUpgrades(nil, nil, 5, []int{5}); err == nil || slotShop() != nil {
		t.Fatal("sold on a grandfathered pack")
	}
	if p, b := listCaps(nil); p != 40 || b != 40 {
		t.Fatalf("a client that never answered holds %d and %d", p, b)
	}
	// with none sold, an NPC of his name is any other NPC
	f := newRehabFixture(t)
	id := f.tw.add(2, &entity.NPC{ServerID: 2206, Name: SlotVendorName, SpawnX: 23433, SpawnY: 54, SpawnZ: 19603})
	f.tw.talk(id)
	for _, m := range questMsgs(f.tw.s) {
		if strings.Contains(m, "make room") {
			t.Fatalf("he sold with none priced: %q", m)
		}
	}
}

// An upgrade makes, moves and writes no item. A full pack and bank, the lists
// grown by every tier, then shrunk (the upgrades taken away), then grown
// again: at every MemoryDump the character's rows are the same rows, each as
// it was (stack, hit points, charges, worn place), none twice, none lost;
// what a list cannot show is kept beside it and comes back when it can.
func TestSlotUpgradesNeverMakeOrLoseAnItem(t *testing.T) {
	f := newListsWorld(t)
	entity.SetItemSlots(50, 80)
	t.Cleanup(func() {
		SetSlotUpgrades(nil, nil, 0, nil)
		entity.SetItemSlots(40, 40)
	})
	if err := SetSlotUpgrades(f.db, f.w, 5, slotTestPrices); err != nil {
		t.Fatal(err)
	}
	pack := f.own(f.sword, 75, database.LocPack)
	f.wear(pack[3], 14)
	f.wear(pack[60], 0)
	f.own(f.gem, 105, database.LocBank)
	all := func() map[int][4]int {
		out := map[int][4]int{}
		for _, rows := range f.rowsAt() {
			for id, r := range rows {
				if _, twice := out[id]; twice {
					t.Fatalf("item %d in two places", id)
				}
				r[3] = 0 // the worn place is checked apart: a kept row is unworn by rule
				out[id] = r
			}
		}
		return out
	}
	before := all()
	if len(before) != 180 {
		t.Fatalf("%d rows to start", len(before))
	}
	check := func(step string, packSent, bankSent, packKept, bankKept int, bought [2]int) {
		t.Helper()
		sess := f.session(255, 255)
		sess.SetBoughtSlots(bought[0], bought[1])
		dump, _ := f.dump(sess, true)
		dumpedLists(t, dump, packSent, bankSent)
		rows := f.rowsAt()
		if got := all(); !maps.Equal(got, before) {
			t.Fatalf("%s: the rows changed: %d now, %d before", step, len(got), len(before))
		}
		if len(rows[database.LocPack]) != packSent || len(rows[database.LocBank]) != bankSent ||
			len(rows[database.LocPackKept]) != packKept || len(rows[database.LocBankKept]) != bankKept {
			t.Fatalf("%s: pack %d bank %d kept %d and %d", step, len(rows[database.LocPack]), len(rows[database.LocBank]),
				len(rows[database.LocPackKept]), len(rows[database.LocBankKept]))
		}
		if rows[database.LocPack][pack[3]][3] != 14 || rows[database.LocPack][pack[60]][3] != 0 {
			t.Fatalf("%s: a worn item moved", step)
		}
	}
	check("no upgrade", 50, 80, 25, 25, [2]int{})
	check("two pack tiers", 60, 80, 15, 25, [2]int{10, 0})
	check("every tier", 75, 105, 0, 0, [2]int{25, 25})
	check("every tier again", 75, 105, 0, 0, [2]int{25, 25})
	check("taken away", 50, 80, 25, 25, [2]int{})
	check("back again", 75, 105, 0, 0, [2]int{25, 25})
}
