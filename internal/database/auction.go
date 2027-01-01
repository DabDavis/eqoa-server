package database

import (
	"database/sql"
	"errors"
	"fmt"
	"sort"
	"strings"
	"sync/atomic"
	"time"
)

// The auction house's records (handlers/auction.go runs it on the wire).
// As EQOA's: an item is put up out of the seller's bank at a banker, the
// listing fee (one percent of the starting bid, at least one tunar) comes out
// of the bank and is not given back, a bid's tunar comes out of the bidder's
// bank and is held, and at the end the item goes to the winner's bank and the
// tunar to the seller's, or the item back to the seller's bank with no bid
// (Prima's Frontiers guide, "Auctions"; CLIENT's sell form and search window,
// decomp viwndauction.cpp and viwndauctionsearch.cpp). A bid is a PROXY bid,
// as the search window calls it ("Set Proxy Bid", "Submit Proxy Bid", "Acquire
// now for %d Tunar"): the most a bidder will pay. The house holds that much in
// escrow ("In Escrow" beside "Your Bid") while it leads, and the lot's current
// bid is the least that beats every other proxy (one tunar over the next
// highest, never above the leader's own); an outbid leader's escrow goes back
// to its bank at once. A bid at the buyout buys the lot outright.
//
// Every move of an item or of tunar is ONE transaction that checks its source
// still holds what it moves: a listing deletes the bank row only as the
// session's list described it (its owner, the bank, unworn, that item, that
// stack) and takes the fee only from a bank that holds it; a bid takes its
// escrow only from a bank that holds it, and changes the lot only as it was
// read (its leader, proxy, price and count); a settlement closes the lot only
// while it is open, so it runs once, and releases the winner's escrow only
// while it is there; a delivery files the item only once. What the house
// holds, it holds in these tables alone: the item between listing and
// delivery, the tunar between bid and settlement.
//
//	auction_lots     one row a lot: the item (pattern, stack, condition,
//	                 charges), the seller, the starting bid and the buyout,
//	                 the fee paid, when it was put up and ends (Unix seconds,
//	                 the end a whole minute), its state (open, sold, unsold,
//	                 cancelled: a seller whose character is gone), the leader
//	                 and its proxy (held in escrow), the current bid and the
//	                 bids made; once closed, when, whose bank the item goes to
//	                 (holder: the winner, else the seller) and whether it got
//	                 there (an item waits in the house while that bank has no
//	                 room for it)
//	auction_bids     one row a bidder a lot (CLIENT's CHARACTER_BIDS key):
//	                 its proxy ("Your Bid") and what the house holds for it
//	                 now ("In Escrow": the proxy while it leads, else 0)
//	auction_notices  a line a character is to be told (a sale, a win, an
//	                 outbid), written with the event; said at once to a
//	                 player in the world, else at its next login
const auctionSchema = `
	CREATE TABLE IF NOT EXISTS auction_lots (
		lot         INTEGER PRIMARY KEY AUTOINCREMENT,
		seller      INTEGER NOT NULL,
		seller_name TEXT NOT NULL,
		patternid   INTEGER NOT NULL,
		stack       INTEGER NOT NULL,
		remainhp    INTEGER NOT NULL,
		charges     INTEGER NOT NULL,
		min_bid     INTEGER NOT NULL,
		buyout      INTEGER NOT NULL,
		fee         INTEGER NOT NULL,
		listed_at   INTEGER NOT NULL,
		ends_at     INTEGER NOT NULL,
		state       TEXT NOT NULL DEFAULT 'open',
		high_bidder INTEGER NOT NULL DEFAULT 0,
		high_name   TEXT NOT NULL DEFAULT '',
		high_max    INTEGER NOT NULL DEFAULT 0,
		price       INTEGER NOT NULL DEFAULT 0,
		bids        INTEGER NOT NULL DEFAULT 0,
		closed_at   INTEGER NOT NULL DEFAULT 0,
		holder      INTEGER NOT NULL DEFAULT 0,
		delivered   INTEGER NOT NULL DEFAULT 0,
		item_from   INTEGER NOT NULL DEFAULT 0,
		item_to     INTEGER NOT NULL DEFAULT 0,
		per_item    INTEGER NOT NULL DEFAULT 0,
		demand      INTEGER NOT NULL DEFAULT 0,
		perpetual   INTEGER NOT NULL DEFAULT 0
	);
	CREATE INDEX IF NOT EXISTS idx_auction_lots_state ON auction_lots(state, ends_at);
	CREATE INDEX IF NOT EXISTS idx_auction_lots_seller ON auction_lots(seller);
	CREATE INDEX IF NOT EXISTS idx_auction_lots_holder ON auction_lots(holder, delivered);
	CREATE TABLE IF NOT EXISTS auction_bids (
		lot         INTEGER NOT NULL,
		bidder      INTEGER NOT NULL,
		bidder_name TEXT NOT NULL,
		max_bid     INTEGER NOT NULL,
		escrow      INTEGER NOT NULL DEFAULT 0,
		placed_at   INTEGER NOT NULL,
		qty         INTEGER NOT NULL DEFAULT 1,
		seq         INTEGER NOT NULL DEFAULT 0,
		won         INTEGER NOT NULL DEFAULT 0,
		PRIMARY KEY (lot, bidder)
	);
	CREATE INDEX IF NOT EXISTS idx_auction_bids_bidder ON auction_bids(bidder);
	CREATE TABLE IF NOT EXISTS auction_notices (
		id       INTEGER PRIMARY KEY AUTOINCREMENT,
		serverid INTEGER NOT NULL,
		line     TEXT NOT NULL,
		made_at  INTEGER NOT NULL
	);
	CREATE INDEX IF NOT EXISTS idx_auction_notices_char ON auction_notices(serverid);
	CREATE TABLE IF NOT EXISTS auction_shares (
		id          INTEGER PRIMARY KEY AUTOINCREMENT,
		lot         INTEGER NOT NULL,
		holder      INTEGER NOT NULL,
		qty         INTEGER NOT NULL,
		price       INTEGER NOT NULL DEFAULT 0,
		delivered   INTEGER NOT NULL DEFAULT 0,
		item_to     INTEGER NOT NULL DEFAULT 0
	);
	CREATE INDEX IF NOT EXISTS idx_auction_shares_holder ON auction_shares(holder, delivered);
	CREATE INDEX IF NOT EXISTS idx_auction_shares_lot ON auction_shares(lot);`

// auctionColumns are the columns a house made before the stacks lacks
// (2026-10-29: lots sold by the item, the live client's form).
var auctionColumns = []struct{ table, col, decl string }{
	{"auction_lots", "per_item", `INTEGER NOT NULL DEFAULT 0`},
	{"auction_lots", "demand", `INTEGER NOT NULL DEFAULT 0`},
	{"auction_lots", "perpetual", `INTEGER NOT NULL DEFAULT 0`},
	{"auction_bids", "qty", `INTEGER NOT NULL DEFAULT 1`},
	{"auction_bids", "seq", `INTEGER NOT NULL DEFAULT 0`},
	{"auction_bids", "won", `INTEGER NOT NULL DEFAULT 0`},
}

// ensureAuction makes the auction's tables (initSchema), adding to an older
// house the columns it lacks: its lots stay whole (per_item 0) and its bids
// one unit each, as they were made.
func (db *SQLiteDB) ensureAuction() error {
	if _, err := db.Exec(auctionSchema); err != nil {
		return fmt.Errorf("auction: %w", err)
	}
	for _, c := range auctionColumns {
		has, err := hasColumn(db.DB, c.table, c.col)
		if err != nil {
			return fmt.Errorf("auction: %w", err)
		}
		if !has {
			if _, err := db.Exec(`ALTER TABLE ` + c.table + ` ADD COLUMN ` + c.col + ` ` + c.decl); err != nil {
				return fmt.Errorf("auction: %w", err)
			}
		}
	}
	return nil
}

// The house's bounds: CLIENT's sell form (VIWndAuction::DrawSell) unless said.
const (
	AuctionMaxPrice     = 999999999 // the starting bid and the buyout, at most
	AuctionMinMinutes   = 720       // 12 hours (word 1691, "(12-72 hrs)")
	AuctionMaxMinutes   = 4320      // 72 hours
	AuctionMinMinutesGM = 2         // a GM's form counts minutes (InMinutes: the GM channel)
	// AuctionBankSlots is the records a bank list holds (VIBankControl's
	// RecvAdded: AddItem(item, maxStack, 40)): an item is filed into a bank
	// only as that AddItem would keep it. A holder whose client holds more
	// (handlers/itemlists.go) is filed as its own list holds: BankSlotsOf.
	AuctionBankSlots = 40
	// AuctionMaxOpenLots is how many lots a character may have open (ours:
	// nothing records SOE's).
	AuctionMaxOpenLots = 20
	// AuctionHistory is how long a closed lot stays in its seller's My
	// Auctions, its bidders' My Bids and a search for closed lots (ours: the
	// windows show a closed lot's "Sold For" and "Time Since Close", and
	// nothing records how long SOE kept one).
	AuctionHistory = 72 * time.Hour
)

// The states of a lot.
const (
	AuctionOpen      = "open"
	AuctionSold      = "sold"
	AuctionUnsold    = "unsold"
	AuctionCancelled = "cancelled" // its seller's character is gone
)

// AuctionFee is the listing fee: one percent of the starting bid, at least
// one tunar (DrawSell's "Listing fee", VIMAX(1, m_price / 100); Prima: "It
// will only cost you one percent of the item's minimum listing price").
func AuctionFee(minBid int) int {
	return max(1, minBid/100)
}

// AuctionLot is one row of auction_lots, the item with its pattern.
type AuctionLot struct {
	ID         int
	Seller     uint32
	SellerName string
	// Item is the pattern, and the stack, condition and charges as put up
	// (ItemID: the charinventory row it was).
	Item      CharInventoryEntry
	MinBid    int // the starting bid (m_p2F4, "Min. Price")
	Buyout    int // m_p2F8, "Max. Price": "Acquire now for %d Tunar"
	Fee       int
	ListedAt  int64
	EndsAt    int64 // Unix seconds, a whole minute
	State     string
	High      uint32 // the leading bidder, 0 none
	HighName  string
	HighMax   int // its proxy, held in escrow
	Price     int // the current bid (with a leader)
	Bids      int
	ClosedAt  int64
	Holder    uint32 // once closed: whose bank the item goes to
	Delivered bool
	ItemTo    int // the charinventory row it became
	// PerItem: put up by the item (the live client's form, a quantity and
	// prices per item): with two or more it is a stack sold in units
	// (Multi). Not: put up whole (the disc's form), one unit whatever its
	// stack, its prices the whole lot's (a stack so is a Bundle).
	PerItem bool
	// Demand is how many items the bids that hold escrow ask for (Multi):
	// with fewer than the stack a unit is still free at the starting bid.
	Demand int
	// Perpetual: a standing lot of the house's own (auction_perpetual.go),
	// never ending and never running out: a buy at its buyout files the
	// items into the buyer's bank and leaves it up.
	Perpetual bool
}

// Multi reports a lot sold by the item in more than one unit: the highest
// bids per item take units until the stack runs out, at one price per item
// (bidUnitsTx, settleUnitsTx).
func (l *AuctionLot) Multi() bool { return l.PerItem && l.Item.StackLeft >= 2 }

// Bundle reports a stack put up whole: one unit, priced as a whole.
func (l *AuctionLot) Bundle() bool { return !l.PerItem && l.Item.StackLeft >= 2 }

// Running reports a lot still taking bids: open and its time not up.
func (l *AuctionLot) Running(now time.Time) bool {
	return l.State == AuctionOpen && (l.Perpetual || now.Unix() < l.EndsAt)
}

// CurrentBid is the lot's current bid, -1 with none (the page's second
// column: DrawSummary's "no bids").
func (l *AuctionLot) CurrentBid() int {
	if l.High == 0 {
		return -1
	}
	return l.Price
}

// MinNext is the least a new bid may be (the page's third column, word 1710
// "Min. Bid"): the starting bid, or one over the current bid. A stack sold by
// the item takes the starting bid while a unit is free (the bids ask for
// fewer than the stack), else one over the price every winner pays now: the
// live client's C, "the floor that currently wins a unit".
func (l *AuctionLot) MinNext() int {
	if l.High == 0 || (l.Multi() && l.Demand < l.Item.StackLeft) {
		return l.MinBid
	}
	return l.Price + 1
}

// AuctionBid is one row of auction_bids.
type AuctionBid struct {
	Lot      int
	Bidder   uint32
	Name     string
	Max      int // its proxy ("Your Bid"), per item on a lot sold by the item
	Escrow   int // held for it now ("In Escrow")
	PlacedAt int64
	Qty      int // the items it asks for (1: a lot put up whole is one unit)
	Seq      int // the lot's bid count when placed: at one price, the earlier wins
	Won      int // once a stack sold by the item closed: the items it won
}

// AuctionNotice is a line a character is to be told.
type AuctionNotice struct {
	ID   int
	Line string
}

// AuctionRefusal is a request the house turns down, with what the player is
// told.
type AuctionRefusal struct{ Line string }

func (r *AuctionRefusal) Error() string { return r.Line }

func refuseAuction(format string, args ...any) error {
	return &AuctionRefusal{Line: fmt.Sprintf(format, args...)}
}

// errAuctionChanged is a conditional write that found its row changed under
// it: the transaction is rolled back and nothing moves.
var errAuctionChanged = errors.New("auction: a row changed under the transaction")

// IsAuctionRefusal reports a refusal and its line.
func IsAuctionRefusal(err error) (string, bool) {
	var r *AuctionRefusal
	if errors.As(err, &r) {
		return r.Line, true
	}
	return "", false
}

// sqlRunner is what both the database and a transaction run.
type sqlRunner interface {
	Exec(query string, args ...any) (sql.Result, error)
	Query(query string, args ...any) (*sql.Rows, error)
	QueryRow(query string, args ...any) *sql.Row
}

// auctionTx runs fn in one transaction, rolled back on any error.
func (db *SQLiteDB) auctionTx(fn func(tx *sql.Tx) error) error {
	tx, err := db.Begin()
	if err != nil {
		return err
	}
	if err := fn(tx); err != nil {
		tx.Rollback()
		return err
	}
	return tx.Commit()
}

// execOneTx runs a write that must change exactly one row.
func execOneTx(tx sqlRunner, query string, args ...any) error {
	res, err := tx.Exec(query, args...)
	if err != nil {
		return err
	}
	n, err := res.RowsAffected()
	if err != nil {
		return err
	}
	if n != 1 {
		return fmt.Errorf("%w (%d rows, want 1): %s", errAuctionChanged, n, strings.Join(strings.Fields(query), " "))
	}
	return nil
}

const auctionLotColumns = `l.lot, l.seller, l.seller_name, l.stack, l.remainhp, l.charges, l.item_from,
	l.min_bid, l.buyout, l.fee, l.listed_at, l.ends_at, l.state, l.high_bidder, l.high_name,
	l.high_max, l.price, l.bids, l.closed_at, l.holder, l.delivered, l.item_to, l.per_item, l.demand, l.perpetual, ` + itemPatternColumns

func scanAuctionLot(scan func(...any) error) (AuctionLot, error) {
	var l AuctionLot
	var delivered, perItem, perpetual int
	err := scan(append([]any{
		&l.ID, &l.Seller, &l.SellerName, &l.Item.StackLeft, &l.Item.RemainHP, &l.Item.Charges, &l.Item.ItemID,
		&l.MinBid, &l.Buyout, &l.Fee, &l.ListedAt, &l.EndsAt, &l.State, &l.High, &l.HighName,
		&l.HighMax, &l.Price, &l.Bids, &l.ClosedAt, &l.Holder, &delivered, &l.ItemTo, &perItem, &l.Demand, &perpetual,
	}, patternDest(&l.Item.Pattern)...)...)
	l.Delivered = delivered != 0
	l.PerItem = perItem != 0
	l.Perpetual = perpetual != 0
	l.Item.EquipLoc, l.Item.Location = -1, -1
	return l, err
}

// auctionLots runs a query of whole lots (where: after FROM ... JOIN).
func auctionLots(q sqlRunner, where string, args ...any) ([]AuctionLot, error) {
	rows, err := q.Query(`SELECT `+auctionLotColumns+`
		FROM auction_lots l JOIN itempattern p ON p.patternid = l.patternid `+where, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []AuctionLot
	for rows.Next() {
		l, err := scanAuctionLot(rows.Scan)
		if err != nil {
			return nil, err
		}
		out = append(out, l)
	}
	return out, rows.Err()
}

func auctionLotTx(q sqlRunner, lot int) (AuctionLot, bool, error) {
	lots, err := auctionLots(q, `WHERE l.lot = ?`, lot)
	if err != nil || len(lots) == 0 {
		return AuctionLot{}, false, err
	}
	return lots[0], true, nil
}

func auctionBidTx(q sqlRunner, lot int, bidder uint32) (AuctionBid, bool, error) {
	b := AuctionBid{Lot: lot, Bidder: bidder}
	err := q.QueryRow(`SELECT bidder_name, max_bid, escrow, placed_at, qty, seq, won FROM auction_bids WHERE lot = ? AND bidder = ?`,
		lot, bidder).Scan(&b.Name, &b.Max, &b.Escrow, &b.PlacedAt, &b.Qty, &b.Seq, &b.Won)
	if err == sql.ErrNoRows {
		return b, false, nil
	}
	return b, err == nil, err
}

// bankTunarTx is a character's bank tunar, and whether the character is
// there at all.
func bankTunarTx(q sqlRunner, serverID uint32) (int, bool, error) {
	if !personalBank(q, serverID) {
		// the account's (accountbank.go)
		acct, there, err := accountOfChar(q, serverID)
		if err != nil || !there {
			return 0, false, err
		}
		bank, err := accountTunarTx(q, acct)
		return bank, err == nil, err
	}
	var bank int
	err := q.QueryRow(`SELECT bankTunar FROM characters WHERE serverid = ?`, serverID).Scan(&bank)
	if err == sql.ErrNoRows {
		return 0, false, nil
	}
	return bank, err == nil, err
}

// BankTunar is a character's bank tunar as kept, and whether it is there.
func (db *SQLiteDB) BankTunar(serverID uint32) (int, bool, error) {
	return bankTunarTx(db, serverID)
}

// auctionNoBidsBanked is the live game's line for a lot that ended unsold and
// went back to its seller's bank (filmed on a 2009 tape, a map chest key; board
// 1749). The waiting-for-room line and the sold lines were not filmed: ours.
const auctionNoBidsBanked = "Auction Update: '%s' received no bids and was returned to your bank inventory."

func noticeTx(tx sqlRunner, serverID uint32, now time.Time, format string, args ...any) error {
	if serverID == 0 {
		return nil
	}
	_, err := tx.Exec(`INSERT INTO auction_notices (serverid, line, made_at) VALUES (?, ?, ?)`,
		serverID, fmt.Sprintf(format, args...), now.Unix())
	return err
}

// creditBankTx puts tunar in a character's bank; a character that is gone
// takes nothing (false).
func creditBankTx(tx sqlRunner, serverID uint32, n int) (bool, error) {
	if n == 0 {
		return true, nil
	}
	return addBankTunarTx(tx, serverID, n, false) // the account's, with the account bank (accountbank.go)
}

// takeBankTunarTx takes n tunar out of a character's bank while it holds
// that much; an error (errAuctionChanged) when it does not.
func takeBankTunarTx(tx sqlRunner, serverID uint32, n int) error {
	ok, err := addBankTunarTx(tx, serverID, -n, true)
	if err == nil && !ok {
		err = fmt.Errorf("%w: character %d's bank holds less than %d", errAuctionChanged, serverID, n)
	}
	return err
}

// AuctionListing is a bank record put up.
type AuctionListing struct {
	Seller     uint32
	SellerName string
	// ItemID, PatternID and Stack are the bank record as the session's list
	// holds it: the row must still be exactly that.
	ItemID    int
	PatternID int
	Stack     int
	MinBid    int
	Buyout    int
	Minutes   int
	GM        bool // a GM's form counts minutes: 2 at least
	Now       time.Time
	// PerItem puts Count items of the record up by the item (the live
	// client's form): MinBid and Buyout are each item's, the fee each
	// item's times the count, and what is left of the stack stays in the
	// bank. Not: the whole record goes as one lot at those prices (the
	// disc's form, whose count is the constant 1).
	PerItem bool
	Count   int
	// LoreOK: the seller's client sells a Lore item (vanilla's live form,
	// handlers' 0x7E0B; auctionlore.go). Not: CLIENT's CanSell, which
	// refuses one (word 1727).
	LoreOK bool
}

// AuctionList puts a bank record up for auction: the listing fee out of the
// seller's bank and the row (or, by the item, that many of its stack) out of
// it into the house, in one transaction. It returns the lot and the seller's
// bank tunar after.
func (db *SQLiteDB) AuctionList(req AuctionListing) (AuctionLot, int, error) {
	least := AuctionMinMinutes
	if req.GM {
		least = AuctionMinMinutesGM
	}
	switch {
	case req.MinBid < 1:
		return AuctionLot{}, 0, refuseAuction("The starting bid must be at least 1 tunar.")
	case req.MinBid > AuctionMaxPrice || req.Buyout > AuctionMaxPrice:
		return AuctionLot{}, 0, refuseAuction("No price may be more than %d tunar.", AuctionMaxPrice)
	case req.Buyout < req.MinBid:
		return AuctionLot{}, 0, refuseAuction("The buyout must be at least the starting bid.")
	case req.Minutes < least || req.Minutes > AuctionMaxMinutes:
		if req.GM {
			return AuctionLot{}, 0, refuseAuction("An auction lasts %d to %d minutes.", least, AuctionMaxMinutes)
		}
		return AuctionLot{}, 0, refuseAuction("An auction lasts 12 to 72 hours.")
	}
	var lot AuctionLot
	var bank int
	held, heldArgs := db.accessibleItems("c.", req.Seller)
	inBank, bankArgs := bankCond("", req.Seller)
	err := db.auctionTx(func(tx *sql.Tx) error {
		row := tx.QueryRow(`SELECT c.itemid, c.stackleft, c.remainHP, c.remaincharge, c.equiploc, c.location, c.listnumber,
			`+itemPatternColumns+`
			FROM charinventory c JOIN itempattern p ON p.patternid = c.patternid
			WHERE c.itemid = ? AND `+held, append([]any{req.ItemID}, heldArgs...)...)
		e, err := scanItemRow(row.Scan)
		if err == sql.ErrNoRows {
			return refuseAuction("That item is not in your bank.")
		}
		if err != nil {
			return err
		}
		p := &e.Pattern
		db.bindSpell(p)
		switch {
		case e.Location != 1 || e.EquipLoc != -1:
			return refuseAuction("That item is not in your bank.")
		case p.PatternID != req.PatternID || e.StackLeft != req.Stack:
			// the session's list and the row disagree: nothing moves
			return fmt.Errorf("%w: item %d is %d of pattern %d, the list says %d of %d",
				errAuctionChanged, e.ItemID, e.StackLeft, p.PatternID, req.Stack, req.PatternID)
		case e.StackLeft < 1 || e.StackLeft > max(1, p.MaxStack):
			return fmt.Errorf("%w: item %d holds %d, its pattern stacks to %d", errAuctionChanged, e.ItemID, e.StackLeft, p.MaxStack)
		case p.Trade != 0:
			return refuseAuction("No Trade items cannot be put up for auction.")
		case (p.Lore != 0 && !req.LoreOK) || p.Rent == 0:
			// CLIENT's CanSell, word 1727 (a Lore item from a client that
			// sells one: auctionlore.go)
			return refuseAuction("Item is not auctionable")
		case p.Lore != 0 && ((req.PerItem && req.Count != 1) || (!req.PerItem && e.StackLeft != 1)):
			// a Lore lot is one item (auctionlore.go)
			return refuseAuction("%s is Lore: put it up one at a time.", p.ItemName)
		case req.MinBid < p.ItemCost:
			// DrawSell clamps the starting bid up to the item's value (each
			// item's, by the item)
			return refuseAuction("The starting bid for %s must be at least its value, %d tunar.", p.ItemName, p.ItemCost)
		case req.PerItem && (req.Count < 1 || req.Count > e.StackLeft):
			// the live form clamps its quantity to [1, the stack]
			return refuseAuction("That stack of %s holds %d.", p.ItemName, e.StackLeft)
		}
		n := e.StackLeft // the items going up: the whole record, or Count of it
		if req.PerItem {
			n = req.Count
		}
		var open int
		if err := tx.QueryRow(`SELECT COUNT(*) FROM auction_lots WHERE seller = ? AND state = ?`,
			req.Seller, AuctionOpen).Scan(&open); err != nil {
			return err
		}
		if open >= AuctionMaxOpenLots {
			return refuseAuction("You have %d auctions open, the most you may.", open)
		}
		fee := AuctionFee(req.MinBid)
		if req.PerItem {
			fee *= n // DrawSell's "Listing fee", max(1, m_price / 100) x m_qty
		}
		paid, err := addBankTunarTx(tx, req.Seller, -fee, true)
		if err != nil {
			return err
		}
		if !paid {
			have, _, _ := bankTunarTx(tx, req.Seller)
			return refuseAuction("The listing fee is %d tunar, and your bank holds %d.", fee, have)
		}
		if n == e.StackLeft {
			if err := execOneTx(tx, `DELETE FROM charinventory WHERE itemid = ? AND `+inBank+`
				AND equiploc = -1 AND stackleft = ? AND patternid = ?`,
				append(append([]any{e.ItemID}, bankArgs...), e.StackLeft, p.PatternID)...); err != nil {
				return err
			}
			if _, err := tx.Exec(`DELETE FROM quickslots WHERE serverid = ? AND itemid = ?`, req.Seller, e.ItemID); err != nil {
				return err
			}
		} else if err := execOneTx(tx, `UPDATE charinventory SET stackleft = stackleft - ? WHERE itemid = ? AND `+inBank+`
			AND equiploc = -1 AND stackleft = ? AND patternid = ?`,
			append(append([]any{n, e.ItemID}, bankArgs...), e.StackLeft, p.PatternID)...); err != nil {
			return err
		}
		perItem := 0
		if req.PerItem {
			perItem = 1
		}
		now := req.Now.Unix()
		ends := (now + int64(req.Minutes)*60 + 59) / 60 * 60
		r, err := tx.Exec(`INSERT INTO auction_lots (seller, seller_name, patternid, stack, remainhp, charges,
			min_bid, buyout, fee, listed_at, ends_at, item_from, per_item) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
			req.Seller, req.SellerName, p.PatternID, n, e.RemainHP, e.Charges,
			req.MinBid, req.Buyout, fee, now, ends, e.ItemID, perItem)
		if err != nil {
			return err
		}
		id, err := r.LastInsertId()
		if err != nil {
			return err
		}
		l, ok, err := auctionLotTx(tx, int(id))
		if err != nil || !ok {
			return fmt.Errorf("auction: lot %d not read back: %v", id, err)
		}
		lot = l
		bank, _, err = bankTunarTx(tx, req.Seller)
		return err
	})
	return lot, bank, err
}

// AuctionBidRequest is a bid (Send06): a proxy, the most the bidder will pay
// (each item's, on a lot sold by the item), for Qty items (0 counts as 1: the
// disc's count is the constant 1).
type AuctionBidRequest struct {
	Bidder uint32
	Name   string
	Lot    int
	Amount int
	Qty    int
	Now    time.Time
	// LiveForm: the bidder's client prices by the item (handlers' 0x7E0B).
	// A stack a disc client put up whole is shown to it at each item's share
	// of the prices, and it bids for the whole stack: Amount x Qty.
	LiveForm bool
	// Perpetual lets a bid buy from the house's standing lots
	// (world.perpetual_auctions); without it they are closed to bids.
	Perpetual bool
}

// AuctionBidKind is what a bid did.
type AuctionBidKind int

const (
	BidFirst     AuctionBidKind = iota // the lot's first: it leads at the starting bid
	BidRaised                          // the leader raised its own proxy
	BidTookLead                        // over the leader's proxy: it leads, the old leader's escrow went back
	BidOutbid                          // at or under the leader's proxy: outbid at once, nothing held
	BidBoughtOut                       // at the buyout: the lot is the bidder's, settled at once
	BidPerpetual                       // bought from a standing lot: the items in the bank, the lot still up
)

// AuctionRefund is an outbid leader's escrow returned to its bank.
type AuctionRefund struct {
	Bidder uint32
	Amount int
	Bank   int  // its bank tunar after
	Gone   bool // its character is gone: nothing was returned
	Bid    AuctionBid
}

// AuctionBidResult is what a bid moved.
type AuctionBidResult struct {
	Kind       AuctionBidKind
	Lot        AuctionLot // after
	Bid        AuctionBid // the bidder's record after
	HadBid     bool       // the bidder had a record on the lot before
	Taken      int        // the tunar taken from the bidder's bank
	Returned   int        // a stack sold by the item: tunar its own changed bid gave back
	BidderBank int
	Refund     *AuctionRefund     // BidTookLead, BidBoughtOut: the old leader's escrow
	Settled    *AuctionSettlement // BidBoughtOut
	// A stack sold by the item: the bids this one pushed out of every unit
	// (their escrow back), and the units this one wins now.
	Refunds []AuctionRefund
	Units   int
	// Bought: a buy from a standing lot of the house's (BidPerpetual).
	Bought *AuctionPurchase
}

// AuctionBid places a bid, in one transaction: the escrow out of the
// bidder's bank, the old leader's back to its own, the lot changed only as it
// was read, and the lot settled at once by a bid at its buyout.
func (db *SQLiteDB) AuctionBid(req AuctionBidRequest) (AuctionBidResult, error) {
	var res AuctionBidResult
	if req.Amount < 1 {
		return res, refuseAuction("A bid must be at least 1 tunar.")
	}
	err := db.auctionTx(func(tx *sql.Tx) error {
		l, ok, err := auctionLotTx(tx, req.Lot)
		if err != nil {
			return err
		}
		if !ok || !l.Running(req.Now) || (l.Perpetual && !req.Perpetual) {
			return refuseAuction("You cannot bid on a closed auction.") // word 1776
		}
		// An offer can predate a quest catalog reload.
		db.bindSpell(&l.Item.Pattern)
		if l.Item.Pattern.Trade != 0 {
			return refuseAuction("You cannot bid on a No Trade item.")
		}
		if err := loreBidTx(tx, req.Bidder, &l, max(1, req.Qty)); err != nil {
			return err // no second of a Lore item (auctionlore.go)
		}
		if l.Perpetual {
			return buyPerpetualTx(tx, req, l, &res)
		}
		if l.Seller == req.Bidder {
			return refuseAuction("You cannot bid on your own auctions.") // word 1775
		}
		var sellerAcct, bidderAcct int
		if err := tx.QueryRow(`SELECT accountid FROM characters WHERE serverid = ?`, l.Seller).Scan(&sellerAcct); err == sql.ErrNoRows {
			return refuseAuction("You cannot bid on a closed auction.")
		} else if err != nil {
			return err
		}
		if err := tx.QueryRow(`SELECT accountid FROM characters WHERE serverid = ?`, req.Bidder).Scan(&bidderAcct); err != nil {
			return err
		}
		if sellerAcct == bidderAcct {
			// an account's characters are one seller: no bidding up one's
			// own lot with another of them
			return refuseAuction("You cannot bid on your own auctions.")
		}
		qty, amount := max(1, req.Qty), req.Amount
		switch {
		case l.Multi():
			return bidUnitsTx(tx, req, l, qty, &res)
		case l.Bundle() && req.LiveForm:
			// a stack a disc client put up whole, to a client that bids by
			// the item: only all of it, at its price per item times the stack
			if qty != l.Item.StackLeft {
				return refuseAuction("%s is sold only as the whole stack of %d: bid on all %d.",
					l.Item.Pattern.ItemName, l.Item.StackLeft, l.Item.StackLeft)
			}
			amount = req.Amount * qty
		case qty != 1:
			return refuseAuction("That lot is sold as one: bid for one.")
		}
		prior, had, err := auctionBidTx(tx, l.ID, req.Bidder)
		if err != nil {
			return err
		}
		held := 0 // what the house holds for this bidder on this lot
		if l.High == req.Bidder {
			held = l.HighMax
		}
		if prior.Escrow != held {
			return fmt.Errorf("%w: lot %d holds %d for character %d, its leader's proxy says %d",
				errAuctionChanged, l.ID, prior.Escrow, req.Bidder, held)
		}
		kind := BidFirst
		var need int
		switch {
		case amount >= l.Buyout:
			amount, kind = l.Buyout, BidBoughtOut
			need = amount - held
		case l.High == req.Bidder:
			if amount <= l.HighMax {
				return refuseAuction("Your proxy bid on %s is already %d tunar.", l.Item.Pattern.ItemName, l.HighMax)
			}
			kind, need = BidRaised, amount-l.HighMax
		case amount < l.MinNext():
			return refuseAuction("The least you may bid on %s is %d tunar.", l.Item.Pattern.ItemName, l.MinNext())
		case l.High == 0:
			kind, need = BidFirst, amount
		case amount > l.HighMax:
			kind, need = BidTookLead, amount
		default:
			kind = BidOutbid
		}
		bank, _, err := bankTunarTx(tx, req.Bidder)
		if err != nil {
			return err
		}
		// a bid must be in the bank (Prima: "You must have the tunar in the
		// bank for either of these options"), even one outbid at once
		if hold := max(need, amount-held); bank < hold {
			return refuseAuction("Your bank holds %d tunar; that bid needs %d.", bank, hold)
		}
		if need > 0 {
			if err := takeBankTunarTx(tx, req.Bidder, need); err != nil {
				return err
			}
		}
		now := req.Now.Unix()
		if l.High != 0 && l.High != req.Bidder && (kind == BidTookLead || kind == BidBoughtOut) {
			rf, err := refundLeaderTx(tx, &l, req.Now)
			if err != nil {
				return err
			}
			if kind == BidBoughtOut {
				err = noticeTx(tx, l.High, req.Now, "%s was bought outright; your %d tunar is back in your bank.",
					l.Item.Pattern.ItemName, l.HighMax)
			} else {
				err = noticeTx(tx, l.High, req.Now, "You have been outbid on %s; your %d tunar is back in your bank.",
					l.Item.Pattern.ItemName, l.HighMax)
			}
			if err != nil {
				return err
			}
			res.Refund = rf
		}
		high, highName, highMax, price := l.High, l.HighName, l.HighMax, l.Price
		switch kind {
		case BidFirst:
			high, highName, highMax, price = req.Bidder, req.Name, amount, l.MinBid
		case BidRaised:
			highMax = amount
		case BidTookLead:
			high, highName, highMax, price = req.Bidder, req.Name, amount, min(amount, l.HighMax+1)
		case BidOutbid:
			price = min(l.HighMax, amount+1)
		case BidBoughtOut:
			high, highName, highMax, price = req.Bidder, req.Name, amount, amount
		}
		if err := execOneTx(tx, `UPDATE auction_lots SET high_bidder = ?, high_name = ?, high_max = ?, price = ?, bids = bids + 1
			WHERE lot = ? AND state = ? AND high_bidder = ? AND high_max = ? AND price = ? AND bids = ?`,
			high, highName, highMax, price, l.ID, AuctionOpen, l.High, l.HighMax, l.Price, l.Bids); err != nil {
			return err
		}
		escrow := 0
		if high == req.Bidder {
			escrow = highMax
		}
		if _, err := tx.Exec(`INSERT INTO auction_bids (lot, bidder, bidder_name, max_bid, escrow, placed_at)
			VALUES (?, ?, ?, ?, ?, ?)
			ON CONFLICT(lot, bidder) DO UPDATE SET bidder_name = excluded.bidder_name, max_bid = excluded.max_bid,
				escrow = excluded.escrow, placed_at = excluded.placed_at`,
			l.ID, req.Bidder, req.Name, amount, escrow, now); err != nil {
			return err
		}
		after, _, err := auctionLotTx(tx, l.ID)
		if err != nil {
			return err
		}
		if kind == BidBoughtOut {
			st, err := settleTx(tx, after, req.Now)
			if err != nil {
				return err
			}
			res.Settled = &st
			after = st.Lot
		}
		res.Kind, res.Lot, res.HadBid, res.Taken = kind, after, had, need
		if res.Bid, _, err = auctionBidTx(tx, l.ID, req.Bidder); err != nil {
			return err
		}
		res.BidderBank, _, err = bankTunarTx(tx, req.Bidder)
		return err
	})
	return res, err
}

// refundLeaderTx gives a lot's leader its escrow back, exactly once: only
// while the house holds it.
func refundLeaderTx(tx sqlRunner, l *AuctionLot, now time.Time) (*AuctionRefund, error) {
	if err := execOneTx(tx, `UPDATE auction_bids SET escrow = 0 WHERE lot = ? AND bidder = ? AND escrow = ?`,
		l.ID, l.High, l.HighMax); err != nil {
		return nil, err
	}
	ok, err := creditBankTx(tx, l.High, l.HighMax)
	if err != nil {
		return nil, err
	}
	rf := &AuctionRefund{Bidder: l.High, Amount: l.HighMax, Gone: !ok}
	if rf.Bank, _, err = bankTunarTx(tx, l.High); err != nil {
		return nil, err
	}
	if rf.Bid, _, err = auctionBidTx(tx, l.ID, l.High); err != nil {
		return nil, err
	}
	return rf, nil
}

// AuctionSettlement is what closing a lot moved.
type AuctionSettlement struct {
	Lot        AuctionLot // after
	Winner     uint32     // 0: unsold (and a stack sold by the item: Winners)
	WinnerBank int
	Refund     int // the winner's escrow over the price, back to its bank
	WinnerBid  AuctionBid
	SellerBank int
	SellerGone bool
	Delivery   *AuctionDelivery // the item reached its holder's bank
	// A stack sold by the item (settleUnitsTx): each winner's take, every
	// share filed now (the winners' units, the seller's unsold rest), and
	// how many sold.
	Multi      bool
	Winners    []AuctionWinner
	Deliveries []AuctionDelivery
	Sold       int
}

// AuctionSettle closes one lot whose time is up (or any open lot, now
// ending it), in one transaction; a lot already closed is not settled again
// (ok false).
func (db *SQLiteDB) AuctionSettle(lot int, now time.Time) (AuctionSettlement, bool, error) {
	var st AuctionSettlement
	settled := false
	err := db.auctionTx(func(tx *sql.Tx) error {
		l, ok, err := auctionLotTx(tx, lot)
		if err != nil || !ok || l.State != AuctionOpen || l.Perpetual {
			return err
		}
		if st, err = settleTx(tx, l, now); err != nil {
			return err
		}
		settled = true
		return nil
	})
	return st, settled, err
}

// settleTx closes an open lot: the winner's escrow pays the seller the price
// and the rest goes back to the winner's bank, the item to the winner's bank
// (or, unsold, back to the seller's) when there is room, and the lines for
// both. The state's change is conditional on the lot still being open, so a
// lot settles once.
func settleTx(tx sqlRunner, l AuctionLot, now time.Time) (AuctionSettlement, error) {
	if l.Multi() {
		return settleUnitsTx(tx, l, now)
	}
	st := AuctionSettlement{}
	winner := l.High
	if winner != 0 {
		if _, there, err := bankTunarTx(tx, winner); err != nil {
			return st, err
		} else if !there {
			// the winner's character is gone, and its escrow with it
			if _, err := tx.Exec(`UPDATE auction_bids SET escrow = 0 WHERE lot = ? AND bidder = ?`, l.ID, winner); err != nil {
				return st, err
			}
			winner = 0
		}
	}
	state, holder := AuctionUnsold, l.Seller
	if winner != 0 {
		state, holder = AuctionSold, winner
	}
	ends := l.EndsAt
	if t := now.Unix() / 60 * 60; t < ends {
		ends = t // bought out: the time since close counts from now
	}
	if err := execOneTx(tx, `UPDATE auction_lots SET state = ?, closed_at = ?, holder = ?, ends_at = ?
		WHERE lot = ? AND state = ?`, state, now.Unix(), holder, ends, l.ID, AuctionOpen); err != nil {
		return st, err
	}
	name := l.Item.Pattern.ItemName
	if winner != 0 {
		if err := execOneTx(tx, `UPDATE auction_bids SET escrow = 0 WHERE lot = ? AND bidder = ? AND escrow = ?`,
			l.ID, winner, l.HighMax); err != nil {
			return st, err
		}
		st.Winner, st.Refund = winner, l.HighMax-l.Price
		if _, err := creditBankTx(tx, winner, st.Refund); err != nil {
			return st, err
		}
		ok, err := creditBankTx(tx, l.Seller, l.Price)
		if err != nil {
			return st, err
		}
		st.SellerGone = !ok
		if err := noticeTx(tx, l.Seller, now, "Your auction of %s sold to %s for %d tunar; the tunar is in your bank.",
			name, l.HighName, l.Price); err != nil {
			return st, err
		}
	} else if _, there, err := bankTunarTx(tx, l.Seller); err != nil {
		return st, err
	} else {
		st.SellerGone = !there
	}
	// nothing else of the lot's may still be held
	var stray sql.NullInt64
	if err := tx.QueryRow(`SELECT SUM(escrow) FROM auction_bids WHERE lot = ?`, l.ID).Scan(&stray); err != nil {
		return st, err
	}
	if stray.Int64 != 0 {
		return st, fmt.Errorf("%w: lot %d still holds %d tunar of other bidders", errAuctionChanged, l.ID, stray.Int64)
	}
	after, _, err := auctionLotTx(tx, l.ID)
	if err != nil {
		return st, err
	}
	d, err := deliverTx(tx, &after, now)
	if err != nil {
		return st, err
	}
	st.Delivery = d
	where := "It is in your bank."
	if d == nil && !after.Delivered {
		where = "It waits at the auction house for room in your bank."
		if held, err := loreHoldsTx(tx, after.Holder, &after); err != nil {
			return st, err
		} else if held {
			where = loreWaitLine(name)
		}
	}
	if winner != 0 {
		if err := noticeTx(tx, winner, now, "You won the auction of %s for %d tunar. %s", name, l.Price, where); err != nil {
			return st, err
		}
	} else if !st.SellerGone {
		line := fmt.Sprintf(auctionNoBidsBanked, name) // in the bank: the live game's words (filmed)
		if d == nil && !after.Delivered {
			line = fmt.Sprintf("Your auction of %s ended with no bids. %s", name, where) // waiting for room (or Lore held): ours
		}
		if err := noticeTx(tx, l.Seller, now, "%s", line); err != nil {
			return st, err
		}
	}
	if st.Lot, _, err = auctionLotTx(tx, l.ID); err != nil {
		return st, err
	}
	if winner != 0 {
		if st.WinnerBank, _, err = bankTunarTx(tx, winner); err != nil {
			return st, err
		}
		if st.WinnerBid, _, err = auctionBidTx(tx, l.ID, winner); err != nil {
			return st, err
		}
	}
	if !st.SellerGone {
		st.SellerBank, _, err = bankTunarTx(tx, l.Seller)
	}
	return st, err
}

// AuctionDelivery is a lot's item filed into its holder's bank.
type AuctionDelivery struct {
	Lot    int
	Holder uint32
	// Item is the record as it arrives (its pattern, condition and
	// charges; StackLeft how many came, ItemID the row they are in).
	Item   CharInventoryEntry
	Merged bool // onto a stack of the same item already there
}

// bankSlotsOf is the handlers' word on how many records a holder's bank holds
// (its client's, handlers/itemlists.go), set once at the start.
var bankSlotsOf atomic.Pointer[func(holder uint32) int]

// SetBankSlotsOf says how many records a holder's bank holds: f answers for a
// holder in the world (what its client holds), 0 for one it does not know.
func SetBankSlotsOf(f func(holder uint32) int) {
	bankSlotsOf.Store(&f)
}

// BankSlotsOf is how many records holder's bank holds as its client keeps it:
// AuctionBankSlots (CLIENT's 40) unless SetBankSlotsOf's answer says more. A
// holder out of the world is filed as CLIENT's, and what waits is filed at its
// login (handlers/auction.go's BeforeDump), as its client's list then holds.
// The account's bank holds its own size, but a Hardcore character's is never
// the account's (personalBank): it holds what its client does. q is the open
// transaction when there is one.
func BankSlotsOf(q sqlRunner, holder uint32) int {
	if !personalBank(q, holder) {
		// the account's bank, of which a client is shown a page (accountbank.go)
		return AccountBankSlots()
	}
	if f := bankSlotsOf.Load(); f != nil {
		if n := (*f)(holder); n > 0 {
			return n
		}
	}
	return AuctionBankSlots
}

// deliverTx files a closed lot's item into its holder's bank, as CLIENT's
// AddItem(item, maxStack, 40) would keep it: a stackable item onto the first
// record of the same item when the whole stack fits there, else a new record
// while the bank holds fewer than its client's list (BankSlotsOf: CLIENT's 40
// or more). It returns nil when the item must wait
// (no room), and marks a lot whose holder is gone delivered with nothing to
// deliver to. The lot is marked delivered only while it is not, so an item
// is filed once.
func deliverTx(tx sqlRunner, l *AuctionLot, now time.Time) (*AuctionDelivery, error) {
	if l.State == AuctionOpen || l.Delivered {
		return nil, nil
	}
	if l.Holder != 0 {
		if _, there, err := bankTunarTx(tx, l.Holder); err != nil {
			return nil, err
		} else if !there {
			l.Holder = 0
		}
	}
	if l.Holder == 0 {
		// nobody to take it: the item goes with the character that is gone
		if err := execOneTx(tx, `UPDATE auction_lots SET delivered = 1 WHERE lot = ? AND delivered = 0`, l.ID); err != nil {
			return nil, err
		}
		l.Delivered = true
		return nil, nil
	}
	if held, err := loreHoldsTx(tx, l.Holder, l); err != nil || held {
		return nil, err // a Lore item its holder has already waits (auctionlore.go)
	}
	n := l.Item.StackLeft
	itemID, merged, ok, err := fileItemTx(tx, l.Holder, &l.Item, n)
	if err != nil || !ok {
		return nil, err
	}
	if !merged && !l.Perpetual && !l.PerItem {
		// the lot's copy, the row it was listed from (item_from), keeps its
		// own aura on the row it arrives as (instanceaura.go)
		if carried, err := carryInstanceAuraTx(tx, l.Item.ItemID, itemID); err != nil {
			return nil, err
		} else if carried {
			moveInstanceCache(l.Item.ItemID, itemID) // a failed commit after: the next reload sets it right
		}
	}
	d := &AuctionDelivery{Lot: l.ID, Holder: l.Holder, Item: l.Item, Merged: merged}
	d.Item.StackLeft, d.Item.EquipLoc, d.Item.Location, d.Item.ItemID = n, -1, -1, itemID
	if err := execOneTx(tx, `UPDATE auction_lots SET delivered = 1, item_to = ? WHERE lot = ? AND delivered = 0`,
		d.Item.ItemID, l.ID); err != nil {
		return nil, err
	}
	l.Delivered, l.ItemTo = true, d.Item.ItemID
	return d, nil
}

// fileItemTx files n of an item (its pattern, condition and charges) into a
// character's bank as CLIENT's AddItem(item, maxStack, 40) would keep them: a
// stackable item onto the first record of the same item when all n fit there,
// else a new record while the bank holds fewer than its client's list
// (BankSlotsOf: CLIENT's 40 or more). ok false: no room, and nothing was
// written.
func fileItemTx(tx sqlRunner, holder uint32, item *CharInventoryEntry, n int) (itemID int, merged, ok bool, err error) {
	cond, cargs := bankCond("", holder) // the account's, with the account bank (accountbank.go)
	rows, err := tx.Query(`SELECT itemid, patternid, stackleft FROM charinventory
		WHERE `+cond+` ORDER BY listnumber, itemid`, cargs...)
	if err != nil {
		return 0, false, false, err
	}
	type bankRow struct{ itemID, pattern, stack int }
	var bank []bankRow
	for rows.Next() {
		var r bankRow
		if err := rows.Scan(&r.itemID, &r.pattern, &r.stack); err != nil {
			rows.Close()
			return 0, false, false, err
		}
		bank = append(bank, r)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return 0, false, false, err
	}
	p := &item.Pattern
	onto := -1
	if p.MaxStack >= 2 {
		for i := range bank {
			if bank[i].pattern == p.PatternID {
				onto = i
				break
			}
		}
	}
	switch {
	case onto >= 0:
		if bank[onto].stack+n > p.MaxStack {
			return 0, false, false, nil
		}
		if err := execOneTx(tx, `UPDATE charinventory SET stackleft = stackleft + ?
			WHERE itemid = ? AND stackleft = ? AND `+cond,
			append([]any{n, bank[onto].itemID, bank[onto].stack}, cargs...)...); err != nil {
			return 0, false, false, err
		}
		return bank[onto].itemID, true, true, nil
	case len(bank) >= BankSlotsOf(tx, holder):
		return 0, false, false, nil
	}
	next, nargs := nextListSQL(holder, LocBank)
	r, err := tx.Exec(`INSERT INTO charinventory (serverid, stackleft, remainHP, remaincharge, patternid, equiploc, location, listnumber)
		VALUES (?, ?, ?, ?, ?, -1, 1, `+next+`)`,
		append([]any{holder, n, item.RemainHP, item.Charges, p.PatternID}, nargs...)...)
	if err != nil {
		return 0, false, false, err
	}
	id, err := r.LastInsertId()
	if err != nil {
		return 0, false, false, err
	}
	return int(id), false, true, nil
}

// AuctionDeliverPending files every closed lot's item that waits for its
// holder's bank, each in its own transaction, and returns what arrived and
// how many still wait.
func (db *SQLiteDB) AuctionDeliverPending(holder uint32, now time.Time) ([]AuctionDelivery, int, error) {
	waiting, err := auctionLots(db, `WHERE l.holder = ? AND l.delivered = 0 AND l.state != ? ORDER BY l.lot`, holder, AuctionOpen)
	if err != nil {
		return nil, 0, err
	}
	var out []AuctionDelivery
	left := 0
	for _, w := range waiting {
		var d *AuctionDelivery
		err := db.auctionTx(func(tx *sql.Tx) error {
			l, ok, err := auctionLotTx(tx, w.ID)
			if err != nil || !ok || l.Delivered || l.Holder != holder {
				return err
			}
			d, err = deliverTx(tx, &l, now)
			if err == nil && d != nil {
				err = noticeTx(tx, holder, now, "%s from the auction house is in your bank.", l.Item.Pattern.ItemName)
			}
			return err
		})
		if err != nil {
			return out, left, err
		}
		if d != nil {
			out = append(out, *d)
		} else {
			left++
		}
	}
	// and the shares of stacks sold by the item (a winner's units, a
	// seller's unsold rest)
	type waitingShare struct{ id, lot, qty int }
	var shares []waitingShare
	rows, err := db.Query(`SELECT id, lot, qty FROM auction_shares WHERE holder = ? AND delivered = 0 ORDER BY id`, holder)
	if err != nil {
		return out, left, err
	}
	for rows.Next() {
		var w waitingShare
		if err := rows.Scan(&w.id, &w.lot, &w.qty); err != nil {
			rows.Close()
			return out, left, err
		}
		shares = append(shares, w)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return out, left, err
	}
	for _, w := range shares {
		var d *AuctionDelivery
		err := db.auctionTx(func(tx *sql.Tx) error {
			var delivered int
			if err := tx.QueryRow(`SELECT delivered FROM auction_shares WHERE id = ? AND holder = ?`, w.id, holder).Scan(&delivered); err != nil || delivered != 0 {
				if err == sql.ErrNoRows {
					return nil
				}
				return err
			}
			l, ok, err := auctionLotTx(tx, w.lot)
			if err != nil || !ok {
				return err
			}
			d, err = deliverShareTx(tx, w.id, holder, w.qty, &l)
			if err == nil && d != nil {
				err = noticeTx(tx, holder, now, "%s (%d) from the auction house is in your bank.", l.Item.Pattern.ItemName, w.qty)
			}
			return err
		})
		if err != nil {
			return out, left, err
		}
		if d != nil {
			out = append(out, *d)
		} else {
			left++
		}
	}
	return out, left, nil
}

// AuctionWaiting is how many closed lots' items (and stacks' shares) wait
// for room in a character's bank.
func (db *SQLiteDB) AuctionWaiting(holder uint32) (int, error) {
	var n int
	err := db.QueryRow(`SELECT
		(SELECT COUNT(*) FROM auction_lots WHERE holder = ? AND delivered = 0 AND state != ?) +
		(SELECT COUNT(*) FROM auction_shares WHERE holder = ? AND delivered = 0)`,
		holder, AuctionOpen, holder).Scan(&n)
	return n, err
}

// AuctionSweep is what one pass of the house moved.
type AuctionSweep struct {
	Settled   []AuctionSettlement
	Refunds   []AuctionRefund // escrow returned from lots cancelled
	Cancelled []AuctionLot
}

// AuctionSettleDue closes every lot whose time is up (a restart settles what
// ended while the server was down), each in its own transaction, after the
// orphans: an open lot whose seller's character is gone is cancelled (its
// leader's escrow back, the item gone with the seller's other things), a lead
// whose bidder's character is gone is dropped (its escrow gone with it), and
// a closed lot's item whose holder is gone is marked delivered.
func (db *SQLiteDB) AuctionSettleDue(now time.Time) (AuctionSweep, error) {
	var sw AuctionSweep
	orphans, err := auctionLots(db, `WHERE l.state = ? AND l.perpetual = 0 AND NOT EXISTS
		(SELECT 1 FROM characters c WHERE c.serverid = l.seller) ORDER BY l.lot`, AuctionOpen)
	if err != nil {
		return sw, err
	}
	for _, o := range orphans {
		var rf *AuctionRefund
		var rfs []AuctionRefund
		var after AuctionLot
		err := db.auctionTx(func(tx *sql.Tx) error {
			l, ok, err := auctionLotTx(tx, o.ID)
			if err != nil || !ok || l.State != AuctionOpen {
				return err
			}
			if l.Multi() {
				// a stack sold by the item: every bid holding escrow has it back
				bids, err := auctionBids(tx, `WHERE b.lot = ? AND b.escrow > 0`, l.ID)
				if err != nil {
					return err
				}
				for _, b := range bids {
					r, err := refundUnitBidTx(tx, &l, b, now, "The auction of %s was withdrawn; your %d tunar is back in your bank.")
					if err != nil {
						return err
					}
					rfs = append(rfs, r)
				}
			} else if l.High != 0 {
				if rf, err = refundLeaderTx(tx, &l, now); err != nil {
					return err
				}
				if err := noticeTx(tx, l.High, now, "The auction of %s was withdrawn; your %d tunar is back in your bank.",
					l.Item.Pattern.ItemName, l.HighMax); err != nil {
					return err
				}
			}
			if err := execOneTx(tx, `UPDATE auction_lots SET state = ?, closed_at = ?, holder = 0, delivered = 1
				WHERE lot = ? AND state = ?`, AuctionCancelled, now.Unix(), l.ID, AuctionOpen); err != nil {
				return err
			}
			after, _, err = auctionLotTx(tx, l.ID)
			return err
		})
		if err != nil {
			return sw, err
		}
		if after.ID != 0 {
			sw.Cancelled = append(sw.Cancelled, after)
		}
		if rf != nil {
			sw.Refunds = append(sw.Refunds, *rf)
		}
		sw.Refunds = append(sw.Refunds, rfs...)
	}
	// a lead whose character is gone: the lot goes on as if it had no bids,
	// and what was held for it went with the character (looked for first: a
	// sweep that finds nothing writes nothing)
	var gone int
	if err := db.QueryRow(`SELECT
		(SELECT COUNT(*) FROM auction_lots l WHERE l.state = ? AND l.high_bidder != 0 AND NOT EXISTS
			(SELECT 1 FROM characters c WHERE c.serverid = l.high_bidder)) +
		(SELECT COUNT(*) FROM auction_bids b WHERE b.escrow != 0 AND NOT EXISTS
			(SELECT 1 FROM characters c WHERE c.serverid = b.bidder)) +
		(SELECT COUNT(*) FROM auction_lots l WHERE l.state != ? AND l.delivered = 0 AND NOT EXISTS
			(SELECT 1 FROM characters c WHERE c.serverid = l.holder)) +
		(SELECT COUNT(*) FROM auction_shares s WHERE s.delivered = 0 AND NOT EXISTS
			(SELECT 1 FROM characters c WHERE c.serverid = s.holder))`, AuctionOpen, AuctionOpen).Scan(&gone); err != nil {
		return sw, err
	}
	if gone > 0 {
		var rfs []AuctionRefund
		if err := db.auctionTx(func(tx *sql.Tx) error {
			// a lot put up whole goes on as if it had no bids; a stack sold
			// by the item is priced again without them, below
			if _, err := tx.Exec(`UPDATE auction_lots SET high_bidder = 0, high_name = '', high_max = 0, price = 0
				WHERE state = ? AND high_bidder != 0 AND NOT (per_item = 1 AND stack >= 2) AND NOT EXISTS
				(SELECT 1 FROM characters c WHERE c.serverid = auction_lots.high_bidder)`, AuctionOpen); err != nil {
				return err
			}
			if _, err := tx.Exec(`UPDATE auction_bids SET escrow = 0 WHERE escrow != 0 AND NOT EXISTS
				(SELECT 1 FROM characters c WHERE c.serverid = auction_bids.bidder)`); err != nil {
				return err
			}
			if _, err := tx.Exec(`UPDATE auction_lots SET delivered = 1 WHERE state != ? AND delivered = 0 AND NOT EXISTS
				(SELECT 1 FROM characters c WHERE c.serverid = auction_lots.holder)`, AuctionOpen); err != nil {
				return err
			}
			if _, err := tx.Exec(`UPDATE auction_shares SET delivered = 1 WHERE delivered = 0 AND NOT EXISTS
				(SELECT 1 FROM characters c WHERE c.serverid = auction_shares.holder)`); err != nil {
				return err
			}
			stacks, err := auctionLots(tx, `WHERE l.state = ? AND l.per_item = 1 AND l.stack >= 2 AND l.high_max !=
				(SELECT COALESCE(SUM(b.escrow), 0) FROM auction_bids b WHERE b.lot = l.lot) ORDER BY l.lot`, AuctionOpen)
			if err != nil {
				return err
			}
			for _, l := range stacks {
				r, err := restandUnitsTx(tx, l, now)
				if err != nil {
					return err
				}
				rfs = append(rfs, r...)
			}
			return nil
		}); err != nil {
			return sw, err
		}
		sw.Refunds = append(sw.Refunds, rfs...)
	}
	due, err := auctionLots(db, `WHERE l.state = ? AND l.perpetual = 0 AND l.ends_at <= ? ORDER BY l.ends_at, l.lot`,
		AuctionOpen, now.Unix())
	if err != nil {
		return sw, err
	}
	for _, l := range due {
		st, ok, err := db.AuctionSettle(l.ID, now)
		if err != nil {
			return sw, err
		}
		if ok {
			sw.Settled = append(sw.Settled, st)
		}
	}
	return sw, nil
}

// AuctionOpenLots is every lot taking bids, newest first (the house's
// standing lots among them, whatever their end).
func (db *SQLiteDB) AuctionOpenLots(now time.Time) ([]AuctionLot, error) {
	return auctionLots(db, `WHERE l.state = ? AND (l.ends_at > ? OR l.perpetual = 1) ORDER BY l.lot DESC`, AuctionOpen, now.Unix())
}

// AuctionClosedLots is every lot sold or unsold since then (or whose time is
// up), newest first: a search's "Status: Closed".
func (db *SQLiteDB) AuctionClosedLots(now time.Time, since time.Time) ([]AuctionLot, error) {
	return auctionLots(db, `WHERE (l.state = ? AND l.perpetual = 0 AND l.ends_at <= ?) OR (l.state IN (?, ?) AND l.closed_at >= ?)
		ORDER BY l.lot DESC`, AuctionOpen, now.Unix(), AuctionSold, AuctionUnsold, since.Unix())
}

// TradeskillGems is what the auction search's CRAFTING row lists, by pattern:
// the gems the jewelers work (the "craft gems" drop table's, not the pools'
// "gems" category, which also drops cooking's things), and of every craft's
// recipes each piece that is not what the thing is made of or shaped by (the
// armorers', tailors' and weaponsmiths' stones, studs, threads and the like).
func (db *SQLiteDB) TradeskillGems() (map[int]bool, error) {
	gems := map[int]bool{}
	if err := db.scanPatterns(func(id int, _ string) { gems[id] = true },
		`SELECT DISTINCT patternid, '' FROM loottables WHERE tablename = 'craft gems' AND weight > 0`); err != nil {
		return nil, err
	}
	// After the first query's rows are closed: the recipes may query.
	recipes, err := db.CraftRecipes()
	if err != nil || len(recipes.used) == 0 {
		return gems, err
	}
	ids := make([]any, 0, len(recipes.used))
	for id := range recipes.used {
		ids = append(ids, id)
	}
	marks := strings.TrimSuffix(strings.Repeat("?,", len(ids)), ",")
	err = db.scanPatterns(func(id int, name string) {
		if !craftMaterial(name) {
			gems[id] = true
		}
	}, `SELECT patternid, itemname FROM itempattern WHERE patternid IN (`+marks+`)`, ids...)
	return gems, err
}

// scanPatterns gives each row of a query of (patternid, text) to row.
func (db *SQLiteDB) scanPatterns(row func(id int, text string), query string, args ...any) error {
	rows, err := db.Query(query, args...)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var id int
		var text string
		if err := rows.Scan(&id, &text); err != nil {
			return err
		}
		row(id, text)
	}
	return rows.Err()
}

// craftMaterial says an item a recipe takes is what the thing is made of (ore,
// bar, swatch, hide) or shaped by (mold, pattern), by its name.
func craftMaterial(name string) bool {
	n := strings.ToLower(name)
	for _, end := range []string{" ore", " bar", " mold", " pattern", " swatch", " hide", " leather", " block"} {
		if strings.HasSuffix(n, end) {
			return true
		}
	}
	for _, start := range []string{"sheet of ", "scrap of ", "piece of "} {
		if strings.HasPrefix(n, start) {
			return true
		}
	}
	return false
}

// AuctionLotsByID is the lots of those ids, in no order.
func (db *SQLiteDB) AuctionLotsByID(ids []int) ([]AuctionLot, error) {
	if len(ids) == 0 {
		return nil, nil
	}
	marks := strings.TrimSuffix(strings.Repeat("?,", len(ids)), ",")
	args := make([]any, len(ids))
	for i, id := range ids {
		args[i] = id
	}
	return auctionLots(db, `WHERE l.lot IN (`+marks+`)`, args...)
}

// AuctionLotsOf is a seller's lots open or closed since then, at most limit,
// newest first. The open ones come before the closed in taking the places:
// the limit is CLIENT's list (20, as many as may be open), and sold lots of
// the last AuctionHistory pushed older open ones out of My Auctions, which
// then read as sold lots that still held a place (petition 8891).
func (db *SQLiteDB) AuctionLotsOf(seller uint32, since time.Time, limit int) ([]AuctionLot, error) {
	out, err := auctionLots(db, `WHERE l.seller = ? AND (l.state = ? OR l.closed_at >= ?) ORDER BY l.state != ?, l.lot DESC LIMIT ?`,
		seller, AuctionOpen, since.Unix(), AuctionOpen, limit)
	sort.SliceStable(out, func(i, j int) bool { return out[i].ID > out[j].ID })
	return out, err
}

// AuctionBidsOf is a bidder's records on lots open or closed since then, at
// most limit, newest first; those on open lots take the places first (as
// AuctionLotsOf).
func (db *SQLiteDB) AuctionBidsOf(bidder uint32, since time.Time, limit int) ([]AuctionBid, error) {
	out, err := auctionBids(db, `JOIN auction_lots l ON l.lot = b.lot
		WHERE b.bidder = ? AND (l.state = ? OR l.closed_at >= ?) ORDER BY l.state != ?, b.lot DESC LIMIT ?`,
		bidder, AuctionOpen, since.Unix(), AuctionOpen, limit)
	sort.SliceStable(out, func(i, j int) bool { return out[i].Lot > out[j].Lot })
	return out, err
}

// AuctionBidders is every bidder's record on a lot, the highest proxy first.
func (db *SQLiteDB) AuctionBidders(lot int) ([]AuctionBid, error) {
	return auctionBids(db, `WHERE b.lot = ? ORDER BY b.max_bid DESC, b.placed_at`, lot)
}

func auctionBids(q sqlRunner, where string, args ...any) ([]AuctionBid, error) {
	rows, err := q.Query(`SELECT b.lot, b.bidder, b.bidder_name, b.max_bid, b.escrow, b.placed_at, b.qty, b.seq, b.won
		FROM auction_bids b `+where, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []AuctionBid
	for rows.Next() {
		var b AuctionBid
		if err := rows.Scan(&b.Lot, &b.Bidder, &b.Name, &b.Max, &b.Escrow, &b.PlacedAt, &b.Qty, &b.Seq, &b.Won); err != nil {
			return nil, err
		}
		out = append(out, b)
	}
	return out, rows.Err()
}

// AuctionNotices is what a character is yet to be told, oldest first.
func (db *SQLiteDB) AuctionNotices(serverID uint32) ([]AuctionNotice, error) {
	rows, err := db.Query(`SELECT id, line FROM auction_notices WHERE serverid = ? ORDER BY id`, serverID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []AuctionNotice
	for rows.Next() {
		var n AuctionNotice
		if err := rows.Scan(&n.ID, &n.Line); err != nil {
			return nil, err
		}
		out = append(out, n)
	}
	return out, rows.Err()
}

// AuctionNoticesDone forgets notices told.
func (db *SQLiteDB) AuctionNoticesDone(ids []int) error {
	for _, id := range ids {
		if _, err := db.Exec(`DELETE FROM auction_notices WHERE id = ?`, id); err != nil {
			return err
		}
	}
	return nil
}

// AuctionAudit checks what the house holds against what its rows say: an
// open lot holds exactly its leader's proxy, in the leader's record alone,
// its price within the proxy and not under the starting bid; an open stack
// sold by the item holds each winning bid's quantity times its price and the
// sum its row says, the items they ask its demand, its price within the
// starting bid and the lowest winner's; a closed lot holds nothing. It
// returns every problem found (none: nil).
func (db *SQLiteDB) AuctionAudit() ([]string, error) {
	var problems []string
	rows, err := db.Query(`SELECT l.lot, l.state, l.high_bidder, l.high_max, l.price, l.min_bid, l.per_item, l.stack, l.demand,
		COALESCE(SUM(b.escrow), 0), COALESCE(SUM(CASE WHEN b.bidder = l.high_bidder THEN b.escrow ELSE 0 END), 0),
		COALESCE(SUM(CASE WHEN b.escrow < 0 THEN 1 ELSE 0 END), 0),
		COALESCE(SUM(CASE WHEN b.escrow > 0 AND b.escrow != b.qty * b.max_bid THEN 1 ELSE 0 END), 0),
		COALESCE(SUM(CASE WHEN b.escrow > 0 THEN b.qty ELSE 0 END), 0),
		COALESCE(MIN(CASE WHEN b.escrow > 0 THEN b.max_bid END), 0)
		FROM auction_lots l LEFT JOIN auction_bids b ON b.lot = l.lot GROUP BY l.lot ORDER BY l.lot`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var lot, high, highMax, price, minBid, perItem, stack, demand, held, leaderHeld, negative, offQty, asked, lowest int
		var state string
		if err := rows.Scan(&lot, &state, &high, &highMax, &price, &minBid, &perItem, &stack, &demand,
			&held, &leaderHeld, &negative, &offQty, &asked, &lowest); err != nil {
			return nil, err
		}
		multi := perItem != 0 && stack >= 2
		switch {
		case negative > 0:
			problems = append(problems, fmt.Sprintf("lot %d: a negative escrow", lot))
		case state != AuctionOpen && held != 0:
			problems = append(problems, fmt.Sprintf("lot %d is %s and still holds %d", lot, state, held))
		case state == AuctionOpen && high == 0 && held != 0:
			problems = append(problems, fmt.Sprintf("lot %d has no leader and holds %d", lot, held))
		case state == AuctionOpen && multi && held != highMax:
			problems = append(problems, fmt.Sprintf("stack lot %d holds %d, its row says %d", lot, held, highMax))
		case state == AuctionOpen && multi && offQty > 0:
			problems = append(problems, fmt.Sprintf("stack lot %d: %d bids hold other than their quantity times their price", lot, offQty))
		case state == AuctionOpen && multi && asked != demand:
			problems = append(problems, fmt.Sprintf("stack lot %d's bids ask %d, its row says %d", lot, asked, demand))
		case state == AuctionOpen && multi && high != 0 && (price < minBid || price > lowest):
			problems = append(problems, fmt.Sprintf("stack lot %d's price %d is outside %d..%d", lot, price, minBid, lowest))
		case multi:
		case state == AuctionOpen && high != 0 && (held != highMax || leaderHeld != highMax):
			problems = append(problems, fmt.Sprintf("lot %d holds %d (%d its leader's), its leader's proxy is %d", lot, held, leaderHeld, highMax))
		case state == AuctionOpen && high != 0 && (price > highMax || price < minBid):
			problems = append(problems, fmt.Sprintf("lot %d's price %d is outside %d..%d", lot, price, minBid, highMax))
		}
	}
	if err := rows.Err(); err != nil {
		return problems, err
	}
	// every share of a closed stack, and the units it carries, as sold
	var off int
	if err := db.QueryRow(`SELECT COUNT(*) FROM auction_lots l WHERE l.per_item = 1 AND l.stack >= 2 AND l.state IN (?, ?)
		AND l.stack != COALESCE((SELECT SUM(s.qty) FROM auction_shares s WHERE s.lot = l.lot), 0)
		AND EXISTS (SELECT 1 FROM characters c WHERE c.serverid = l.seller)`, AuctionSold, AuctionUnsold).Scan(&off); err != nil {
		return problems, err
	}
	if off > 0 {
		problems = append(problems, fmt.Sprintf("%d closed stack lots whose shares do not add up to their stack", off))
	}
	return problems, nil
}
