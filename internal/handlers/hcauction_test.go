package handlers

import (
	"fmt"
	"testing"

	"github.com/eqoa/pkg/pkg/buffer"
	"github.com/eqoa/server/internal/database"
	"github.com/eqoa/server/internal/entity"
	"github.com/eqoa/server/internal/protocol"
)

// newHCHouse is the house with world.hardcore and the account bank on: Bran
// Hardcore, its bank its own; Liss not, her bank her account's. Each bank, and
// Bran's account's, holds 1000 tunar. An uncommon recipe takes the house's gem
// (kept on a failure) and makes its sword; a rare one takes the rare gem.
func newHCHouse(t *testing.T) (f *houseFixture, bran, liss *houseChar, rareGem int) {
	t.Helper()
	hcOn(t)
	database.SetAccountBank(true, 0)
	t.Cleanup(func() { database.SetAccountBank(false, 0) })
	f = newHouseFixture(t, "Bran", "Liss")
	old := acctBankWindows.Load()
	acctBankWindows.Store(f.win)
	t.Cleanup(func() { acctBankWindows.Store(old) })
	bran, liss = f.chars["Bran"], f.chars["Liss"]
	bran.player.Hardcore = true
	if _, err := f.db.Exec(`UPDATE characters SET hardcore = 1 WHERE serverid = ?`, bran.sid); err != nil {
		t.Fatal(err)
	}
	if _, err := f.db.Exec(`INSERT INTO accountbank (accountid, tunar) SELECT accountid, 1000 FROM characters`); err != nil {
		t.Fatal(err)
	}
	rareGem = f.pattern("Rare Gem", 10, 20)
	for i, r := range []struct{ rarity, gem int }{{1, f.gem}, {2, rareGem}} {
		if _, err := f.db.Exec(`INSERT INTO craftrecipes (id, skill, comp, level, rarity, name, product, ingredients, difficulty, xp)
			VALUES (?, 0, 0, 1, ?, 'Fine Sword', ?, ?, 10, 10)`,
			i+1, r.rarity, f.sword, fmt.Sprintf(`[{"item":%d,"count":1,"keep":true}]`, r.gem)); err != nil {
			t.Fatal(err)
		}
	}
	database.InvalidateCraftRecipes()
	t.Cleanup(database.InvalidateCraftRecipes)
	return f, bran, liss, rareGem
}

// list puts n of an item in c's bank and up for auction, at 50 to bid and 200
// to buy.
func (f *houseFixture) list(c *houseChar, pattern, n int) {
	f.t.Helper()
	id := f.give(c, pattern, n)
	for i, r := range f.bankRows(c) { // the list as the MemoryDump left it: each record keyed by its place
		if r.ItemID == id {
			f.sell(c, uint32(i), 50, 200, 720)
		}
	}
	for _, r := range f.bankRows(c) {
		if r.ItemID == id {
			f.t.Fatalf("%s's item %d was not listed", c.name, id)
		}
	}
}

// refusedWith reports c's last request refused: told words alone, its wait
// ended.
func (f *houseFixture) refusedWith(c *houseChar, what, words string) {
	f.t.Helper()
	msgs := f.drain(c)
	if ls := sentLines(msgs); len(ls) != 1 || ls[0] != words {
		f.t.Errorf("%s: told %q, want %q", what, ls, words)
	}
	if _, ok := findSent(msgs, protocol.OpcodeCancelPending, 0); !ok {
		f.t.Errorf("%s: its wait was not ended", what)
	}
}

// A living Hardcore character looks at the house, and bids on and buys a
// common crafting material (jibrish, 2026-11-29), a standing lot's too, out of
// and into its own bank: its account's never moves.
func TestHardcoreBuysCommonMaterials(t *testing.T) {
	f, bran, liss, _ := newHCHouse(t)
	f.list(liss, f.gem, 5)
	f.drain(bran)
	f.request(bran, 7, func(w *buffer.Writer) {
		w.Write7BitEncodedInt64(3)
		w.Write7BitEncodedInt64(-1)
		w.WriteByte(1)
		w.WriteByte(0)
		writeString8(w, "", 24)
		writeWideString(w, "", 128)
		w.WriteUint32(0xFFFFFFFF)
		w.WriteUint32(0xFFFFFFFF)
		for _, v := range []int64{1, 60, 0, 999999999, -2, -1} {
			w.Write7BitEncodedInt64(v)
		}
		w.WriteByte(1)
	})
	if d, ok := findSent(f.drain(bran), protocol.OpcodeAuctionStuff, 129); !ok {
		t.Error("Bran's search was not answered")
	} else if p := readPage(t, d); len(p.lots) != 1 {
		t.Errorf("Bran's search found %d lots, want 1", len(p.lots))
	}

	f.bid(bran, 1, 60)
	if got := f.dbBank(bran); got != 940 || bran.player.BankTunar != got {
		t.Errorf("Bran bid 60: bank %d (its player's %d), want 940", got, bran.player.BankTunar)
	}
	f.drain(bran)
	f.bid(bran, 1, 200)
	if rows := f.bankRows(bran); len(rows) != 1 || rows[0].Pattern.PatternID != f.gem || rows[0].StackLeft != 5 {
		t.Errorf("Bran bought 5 gems: its bank %+v", rows)
	}
	if got := f.dbBank(bran); got != 800 || bran.player.BankTunar != got {
		t.Errorf("Bran bought for 200: bank %d (its player's %d), want 800", got, bran.player.BankTunar)
	}
	if _, ok := findSent(f.drain(bran), protocol.OpcodeAddBankItem, 0); !ok {
		t.Error("Bran's client was not sent its gems")
	}
	if n := len(sessionBankList(bran.sess).itemIDs()); n != 1 {
		t.Errorf("Bran's bank list holds %d, want 1", n)
	}

	SetPerpetualAuctions(true)
	t.Cleanup(func() { SetPerpetualAuctions(false) })
	res, err := f.db.Exec(`INSERT INTO auction_lots (seller, seller_name, patternid, stack, remainhp, charges,
		min_bid, buyout, fee, listed_at, ends_at, per_item, perpetual)
		VALUES (0, 'ilovetesters', ?, 1, 100, 0, 100, 100, 0, ?, ?, 1, 1)`, f.gem, f.now.Unix(), database.AuctionPerpetualEnds)
	if err != nil {
		t.Fatal(err)
	}
	lot, _ := res.LastInsertId()
	f.bid(bran, int(lot), 100)
	if rows := f.bankRows(bran); len(rows) != 1 || rows[0].StackLeft != 6 || f.dbBank(bran) != 700 {
		t.Errorf("Bran bought from a standing lot: its bank %+v and %d tunar, want 6 gems and 700", rows, f.dbBank(bran))
	}
	var account int
	if err := f.db.QueryRow(`SELECT tunar FROM accountbank WHERE accountid = (SELECT accountid FROM characters WHERE serverid = ?)`,
		bran.sid).Scan(&account); err != nil || account != 1000 {
		t.Errorf("Bran's account's bank holds %d (%v), want its 1000", account, err)
	}
}

// A living Hardcore character lists nothing, and neither bids on nor buys gear
// or a rare material, whoever sells it, or a lot that is not there: told, and
// nothing moves. The control: world.hardcore off, the same buys are taken.
func TestHardcoreBuysNothingElse(t *testing.T) {
	f, bran, liss, rareGem := newHCHouse(t)
	f.list(liss, f.sword, 1)
	f.list(liss, rareGem, 5)
	f.give(bran, f.gem, 1)
	f.drain(bran)
	f.sell(bran, 0, 50, 200, 720)
	f.refusedWith(bran, "a listing", hcNoSellWords)

	SetPerpetualAuctions(true)
	t.Cleanup(func() { SetPerpetualAuctions(false) })
	for _, p := range []int{f.sword, rareGem} { // lots 3 and 4
		if _, err := f.db.Exec(`INSERT INTO auction_lots (seller, seller_name, patternid, stack, remainhp, charges,
			min_bid, buyout, fee, listed_at, ends_at, per_item, perpetual)
			VALUES (0, 'ilovetesters', ?, 1, 100, 0, 100, 100, 0, ?, ?, 1, 1)`, p, f.now.Unix(), database.AuctionPerpetualEnds); err != nil {
			t.Fatal(err)
		}
	}
	for lot := 1; lot <= 5; lot++ { // 5 is no lot
		for _, amount := range []int{60, 200} {
			f.bid(bran, lot, amount)
			f.refusedWith(bran, fmt.Sprintf("%d on lot %d", amount, lot), hcMaterialsWords)
		}
	}
	if n := len(f.bankRows(bran)); n != 1 || f.dbBank(bran) != 1000 {
		t.Errorf("the refused Bran: %d records and %d tunar, want 1 and 1000", n, f.dbBank(bran))
	}

	entity.SetHardcoreOn(false) // the control: Bran's bank is now its account's
	for lot := 1; lot <= 4; lot++ {
		f.bid(bran, lot, 200)
	}
	if n := f.dbBank(bran); n != 1000-200-200-100-100 {
		t.Errorf("world.hardcore off: Bran's account holds %d after four buys, want 400", n)
	}
}

// A fallen Hardcore character, still connected for a moment, has no part of
// the house, common materials or not: every request is refused and told, and
// nothing moves.
func TestAFallenHardcoreUsesNoAuctionHouse(t *testing.T) {
	f, bran, liss, _ := newHCHouse(t)
	f.list(liss, f.gem, 5)
	f.give(bran, f.sword, 1)
	bran.player.Fallen = true
	f.drain(bran)
	for sub := byte(5); sub <= 9; sub++ {
		switch sub {
		case 5:
			f.sell(bran, 0, 50, 200, 720)
		case 6:
			f.bid(bran, 1, 200)
		default:
			f.request(bran, sub, nil)
		}
		f.refusedWith(bran, fmt.Sprintf("sub-op %d", sub), hcFallenAuctionWords)
	}
	if n := len(f.bankRows(bran)); n != 1 || f.dbBank(bran) != 1000 {
		t.Errorf("the fallen Bran: %d records and %d tunar, want 1 and 1000", n, f.dbBank(bran))
	}
	if lots, err := f.db.AuctionLotsByID([]int{1}); err != nil || len(lots) != 1 || lots[0].State != database.AuctionOpen {
		t.Errorf("Liss's lot: %+v %v, want it open", lots, err)
	}
}
