package handlers

import (
	"fmt"
	"slices"
	"testing"
	"time"

	"github.com/eqoa/server/internal/database"
)

func (f *acctFixture) scroll(name string, trade, stack int) int {
	f.t.Helper()
	id := f.pattern(name, stack)
	if _, err := f.db.Exec("UPDATE itempattern SET itemicon=?, trade=? WHERE patternid=?", scrollIcon, trade, id); err != nil {
		f.t.Fatal(err)
	}
	return id
}

func (f *acctFixture) spell(name string) {
	f.t.Helper()
	if _, err := f.db.Exec(`INSERT INTO spellpattern (abilitylvl, unk2, unk3, range, casttime, power,
		iconColor, icon, scope, recast, eqprequire, spellname, spelldesc)
		VALUES (20, 0, 0, 16880, 2, 15, 1234, -5678, 1, 1, -1, ?, '')`, name); err != nil {
		f.t.Fatal(err)
	}
}

func (f *acctFixture) loadScrollQuest(id int) *QuestEngine {
	f.t.Helper()
	if _, err := f.db.Exec("INSERT INTO quests (questid,name,enabled) VALUES (42,'Choose a path',1)"); err != nil {
		f.t.Fatal(err)
	}
	choice := fmt.Sprintf(`{"ask":"Which?","options":[{"answer":"Power","items":"%d","path":"Power Dance"},{"answer":"Stay","stay":true}]}`, id)
	if _, err := f.db.Exec("INSERT INTO queststeps (questid,step,kind,target,choices) VALUES (42,1,'talk','Teacher',?)", choice); err != nil {
		f.t.Fatal(err)
	}
	q, err := NewQuestEngine(f.db, nil, nil, f.inv, database.NewSpellbookStore(f.db))
	if err != nil {
		f.t.Fatal(err)
	}
	return q
}

func TestAccountBankPersonalSpells(t *testing.T) {
	f := newAcctFixture(t, true, 0)
	path := f.scroll("Power Dance", 0, 1)
	bound := f.scroll("Ward Death (NEC)", 1, 1)
	legacy := f.scroll("Pillar of Deads", 1, 1)
	if _, err := f.db.Exec("UPDATE itempattern SET itemdesc='This allows you to scribe Pillar of Deads into your spell book.' WHERE patternid=?", legacy); err != nil {
		t.Fatal(err)
	}
	ordinary := f.scroll("Root", 0, 1)
	note := f.scroll("Star Charts", 1, 1) // a quest object with identical art
	for _, name := range []string{"Power Dance", "Ward Death", "Root"} {
		f.spell(name)
	}
	// An existing bank row, and a copy from a different source in the pack.
	old := f.own("Ash", bound, 1, 1, database.LocBank)[0]
	missing := f.own("Ash", legacy, 1, 1, database.LocBank)[0]
	reward := f.own("Ash", path, 1, 1, database.LocPack)[0]
	free := f.own("Ash", ordinary, 1, 1, database.LocBank)[0]
	prop := f.own("Ash", note, 1, 1, database.LocBank)[0]
	f.loadScrollQuest(path)
	f.login("Ash", 40)
	alt := f.login("Birch", 40)
	if ids := sessionBankList(alt).itemIDs(); !slices.Equal(ids, []int{free, prop}) {
		t.Errorf("alt's initial page %v, want only ordinary spell and note", ids)
	}
	f.bankItem("Ash", false, f.keyOf("Ash", false, reward), 1)
	f.sent("Ash")
	f.sent("Birch")
	if ids := sessionBankList(alt).itemIDs(); !slices.Equal(ids, []int{free, prop}) {
		t.Errorf("alt's synced page %v contains a personal spell", ids)
	}
	if n, err := f.inv.BankRowCount(f.sid["Birch"]); err != nil || n != 5 {
		t.Fatalf("bank holds %d rows, want 5 including private rows: %v", n, err)
	}
	for _, id := range []int{old, reward, missing} {
		if _, err := f.inv.GetCharItem(f.sid["Birch"], id); err == nil {
			t.Errorf("alt can access personal scroll %d by ID", id)
		}
		if err := f.inv.MoveCharItem(f.sid["Birch"], id, database.LocPack); err == nil {
			t.Fatalf("alt withdrew personal scroll %d", id)
		}
		f.bankItem("Ash", true, f.keyOf("Ash", true, id), 1)
		if sid, loc := f.rowAt(id); sid != f.sid["Ash"] || loc != database.LocPack {
			t.Fatalf("owner could not withdraw %d: character %d, location %d", id, sid, loc)
		}
	}
	f.bankItem("Birch", true, f.keyOf("Birch", true, free), 1)
	if sid, loc := f.rowAt(free); sid != f.sid["Birch"] || loc != database.LocPack {
		t.Fatal("ordinary spell was not shared")
	}
}

func TestAccountBankBoundSpellStacks(t *testing.T) {
	f := newAcctFixture(t, true, 0)
	id := f.scroll("Power Dance", 0, 20)
	f.spell("Power Dance")
	f.loadScrollQuest(id)
	f.own("Ash", f.sword, 40, 1, database.LocBank)
	other := f.own("Birch", id, 1, 5, database.LocBank)[0]
	pack := f.own("Ash", id, 1, 4, database.LocPack)[0]
	f.login("Ash", 40)
	f.bankItem("Ash", false, f.keyOf("Ash", false, pack), 2)
	if f.stackOf(other) != 5 || f.stackOf(pack) != 2 || f.bankRowsOf(id) != 2 {
		t.Fatal("off-page deposit combined different characters' spell scrolls")
	}
	if err := f.inv.SetItemStack(f.sid["Ash"], other, 6); err == nil {
		t.Fatal("alt changed another character's stack")
	}
	if err := f.inv.DeleteCharItem(f.sid["Ash"], other); err == nil {
		t.Fatal("alt removed another character's stack")
	}
}

func TestQuestScrollTradeFlag(t *testing.T) {
	for _, shared := range []bool{false, true} {
		t.Run(fmt.Sprintf("shared=%t", shared), func(t *testing.T) {
			f := newAcctFixture(t, shared, 0)
			id := f.scroll("Power Dance", 0, 1)
			f.spell("Power Dance")
			held := f.own("Ash", id, 1, 1, database.LocPack)[0]
			stored := f.own("Ash", id, 1, 1, database.LocBank)[0]
			q := f.loadScrollQuest(id)
			p, err := q.items.GetItemPattern(id)
			if err != nil || p.Trade != 1 {
				t.Fatalf("reward is not NO TRADE: %v, %v", p, err)
			}
			row, err := f.inv.GetCharItem(f.sid["Ash"], held)
			if err != nil || row.Pattern.Trade != 1 || (&MailHandler{}).unmailable(&row) == "" {
				t.Fatalf("existing copy can be traded or mailed: %v", err)
			}
			_, _, err = f.db.AuctionList(database.AuctionListing{
				Seller: f.sid["Ash"], ItemID: stored, PatternID: id, Stack: 1, Count: 1,
				MinBid: 100, Buyout: 200, Minutes: database.AuctionMinMinutes, Now: time.Now(),
			})
			if line, ok := database.IsAuctionRefusal(err); !ok || line != "No Trade items cannot be put up for auction." {
				t.Fatalf("auction listing did not enforce NO TRADE: %v", err)
			}
		})
	}
}
