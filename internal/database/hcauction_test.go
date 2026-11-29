package database

import (
	"testing"
	"time"
)

// newHCAuctionRig is the auction rig with the account bank on (5000 tunar each
// to accounts 1, 3 and 4: Seller's and Selleralt's, Rival's, Buyer's) and
// Selleralt Hardcore: its bank is its own, 5000 tunar.
func newHCAuctionRig(t *testing.T) *auctionRig {
	t.Helper()
	r := newAuctionRig(t)
	SetAccountBank(true, 0)
	t.Cleanup(func() { SetAccountBank(false, 0) })
	SetHardcoreBankCheck(func() bool { return true })
	t.Cleanup(func() { SetHardcoreBankCheck(nil) })
	if _, err := r.db.Exec(`INSERT INTO accountbank (accountid, tunar) VALUES (1, 5000), (3, 5000), (4, 5000)`); err != nil {
		t.Fatal(err)
	}
	if _, err := r.db.Exec(`UPDATE characters SET hardcore = 1 WHERE serverid = ?`, r.alt); err != nil {
		t.Fatal(err)
	}
	return r
}

// A Hardcore character's bank holds what its client does, never the account
// bank's 2000: an item it wins with a full bank waits at the house, and is
// filed once there is room. The control is Buyer, whose bank is its account's:
// its 41st is filed at once.
func TestHardcoreAuctionWaitsForItsOwnBank(t *testing.T) {
	r := newHCAuctionRig(t)
	if hc, acct := BankSlotsOf(r.db, r.alt), BankSlotsOf(r.db, r.seller); hc != AuctionBankSlots || acct != 2000 {
		t.Errorf("slots: Hardcore %d, its account %d; want 40 and 2000", hc, acct)
	}
	for _, tc := range []struct {
		name  string
		who   uint32
		filed bool
	}{{"Selleralt", r.alt, false}, {"Buyer", r.c, true}} {
		var full []int
		for i := 0; i < AuctionBankSlots; i++ {
			full = append(full, r.item(tc.who, r.sword, 1, LocBank))
		}
		lot, err := r.list(r.b, r.item(r.b, r.sword, 1, LocBank), 100, 900, 720)
		if err != nil {
			t.Fatal(err)
		}
		res, err := r.bid(tc.who, tc.name, lot.ID, 900, r.t0.Add(time.Minute))
		if err != nil || res.Settled == nil {
			t.Fatalf("%s: the buyout gave %+v %v", tc.name, res, err)
		}
		if got := res.Settled.Delivery != nil; got != tc.filed {
			t.Errorf("%s, 40 in its bank: filed %v, want %v", tc.name, got, tc.filed)
		}
		if r.bank(tc.who) != 4100 || r.bank(r.seller) != 5000 {
			t.Errorf("%s paid 900: its bank %d, account 1 %d; want 4100 and 5000", tc.name, r.bank(tc.who), r.bank(r.seller))
		}
		if tc.filed {
			continue
		}
		if err := NewInventoryStore(r.db).DeleteCharItem(tc.who, full[0]); err != nil {
			t.Fatal(err)
		}
		got, left, err := r.db.AuctionDeliverPending(tc.who, r.t0.Add(2*time.Minute))
		if err != nil || len(got) != 1 || left != 0 {
			t.Errorf("%s, with room: %+v %d %v", tc.name, got, left, err)
		}
		if n, _ := BankRowCount(r.db, tc.who); n != AuctionBankSlots {
			t.Errorf("%s: its bank holds %d, want 40", tc.name, n)
		}
	}
}

// A buy from a standing lot with a full Hardcore bank is refused and takes
// nothing. The control: Buyer's account bank takes a 41st record.
func TestHardcoreStandingLotNeedsRoom(t *testing.T) {
	r := newHCAuctionRig(t)
	lot := r.standing(r.gem, 100)
	for i := 0; i < AuctionBankSlots; i++ {
		r.item(r.alt, r.sword, 1, LocBank)
		r.item(r.c, r.sword, 1, LocBank)
	}
	_, err := r.buy(r.alt, lot, 100, 1, true)
	wantRefusal(t, err, "no room")
	if n, _ := BankRowCount(r.db, r.alt); n != AuctionBankSlots || r.bank(r.alt) != 5000 {
		t.Errorf("a refused buy left %d records and %d tunar, want 40 and 5000", n, r.bank(r.alt))
	}
	if _, err := r.buy(r.c, lot, 100, 1, true); err != nil || r.bank(r.c) != 4900 {
		t.Errorf("the control: %v, bank %d", err, r.bank(r.c))
	}
}

// A Hardcore character and its account's others never buy from each other.
func TestHardcoreAuctionNotWithItsOwnAccount(t *testing.T) {
	r := newHCAuctionRig(t)
	for _, tc := range []struct{ seller, buyer uint32 }{{r.seller, r.alt}, {r.alt, r.seller}} {
		lot, err := r.list(tc.seller, r.item(tc.seller, r.sword, 1, LocBank), 100, 900, 720)
		if err != nil {
			t.Fatal(err)
		}
		_, err = r.bid(tc.buyer, "Other", lot.ID, 900, r.t0.Add(time.Minute))
		wantRefusal(t, err, "your own auctions")
	}
}

// What a Hardcore character may buy: a material some recipe takes and none
// makes. One kept on a failure is rare by any rare recipe that keeps it, one
// lost on a failure only when every recipe that takes it is rare.
func TestCommonMaterial(t *testing.T) {
	const (
		gem, uncommonGem, mixedGem, rareGem, ultraGem = 1, 2, 3, 4, 5
		ore, pattern, part, product                   = 6, 7, 8, 9
	)
	recipe := func(id, rarity, product, kept int, lost ...int) CraftRecipe {
		r := CraftRecipe{ID: id, Level: 1, Rarity: rarity, Product: product, Yield: 1,
			Ingredients: []CraftIngredient{{Item: kept, Count: 1, Keep: true}}}
		for _, item := range lost {
			r.Ingredients = append(r.Ingredients, CraftIngredient{Item: item, Count: 1})
		}
		return r
	}
	c := NewCraftRecipes([]CraftRecipe{
		recipe(1, 0, product, gem, ore),
		recipe(2, 1, product, uncommonGem, ore),
		recipe(3, 1, product, mixedGem, ore),
		recipe(4, 2, product, mixedGem, ore, pattern),
		recipe(5, 2, product, rareGem, ore, pattern),
		recipe(6, 3, product, ultraGem, ore),
		recipe(7, 0, part, gem, ore),
		recipe(8, 0, product, gem, part),
	})
	for item, want := range map[int]bool{gem: true, uncommonGem: true, mixedGem: false, rareGem: false, ultraGem: false,
		ore: true, pattern: false, part: false, product: false, 10: false, 0: false} {
		if got := c.CommonMaterial(item); got != want {
			t.Errorf("item %d: common material %v, want %v", item, got, want)
		}
	}
	if (*CraftRecipes)(nil).CommonMaterial(gem) {
		t.Error("no recipes: a common material")
	}
}
