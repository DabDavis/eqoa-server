package handlers

import (
	"encoding/binary"
	"testing"
	"time"

	"github.com/eqoa/server/internal/database"
	"github.com/eqoa/server/internal/protocol"
)

// A self-only heal mastery bought and deleted carries the shared recast over
// (the owner's request, 2026-12-12: "if they use a heal with a 2 minute cool
// down, delete the 0 cost cm, it should restore the original version for them
// and carry that cool down over"). The rank costs nothing and trades Divine
// Favor (700274) for Zarakiel's Favor (901077), the two in one recast group
// (spellrecastgroup), so a cast of the self-only heal leaves Divine Favor
// locked out though the book lacks it (entity/recastgroup.go). Deleted, the
// rank gives Divine Favor back and its button is told what is left (0x00CD on
// its display index now); bought again, Zarakiel's Favor's is told the same.
// Before, the returned spell's lockout kept the old index and no 0x00CD went:
// the server refused the cast while the client showed it ready.
func TestASelfHealMasteryCarriesItsRecastOver(t *testing.T) {
	rows := append(testCatalog(),
		database.CMRankRow{ID: 31, Category: 3, Classes: 1 << 0, Races: 2047, Mastery: "Zarakiel's Belief", Rank: 1,
			Name: "Zarakiel's Belief", Cost: 0, Level: 1, Adds: "Zarakiel's Favor@55", AddSpells: "901077",
			Removes: "Divine Favor@25", RemoveSpells: "700274", Enabled: true})
	c := newCMTest(t, 0, 0, 60)
	c.w.gw.SetCMCatalog(rows)
	c.kept.book = c.book
	c.book.spells[700274] = "Divine Favor"

	cooldownAt := func() map[int]bool {
		out := map[int]bool{}
		for _, m := range c.sess.Queue().PeekPending() {
			d := m.Data()
			if protocol.GameOpcode(binary.LittleEndian.Uint16(d)) == protocol.OpcodeCooldownTimer {
				out[int(d[2])] = true
			}
		}
		return out
	}
	indexOf := func(id int) int {
		book, _ := c.book.GetCharacterSpells(0)
		for _, e := range book {
			if e.Pattern.SpellID == id {
				return e.AddedOrder
			}
		}
		t.Fatalf("spell %d not in the book", id)
		return -1
	}

	if rs, red := c.send(cmBuy, 31); len(red) != 0 || rs[0][0] != cmRespBought {
		t.Fatalf("buying Zarakiel's Belief: % x %v", rs, red)
	}
	if _, ok := c.book.spells[700274]; ok {
		t.Fatal("bought: Divine Favor still in the book")
	}
	// Zarakiel's Favor cast: its group mate, out of the book, locked 30 s
	now := time.Now()
	c.w.gw.RestoreLockouts(c.sess, []database.LockoutRow{
		{SpellID: 901077, Until: now.Add(30 * time.Second)},
		{SpellID: 700274, Until: now.Add(30 * time.Second)},
	}, map[int]int{901077: indexOf(901077)}, now)

	if rs, red := c.send(cmRemove, 31); len(red) != 0 || rs[0][0] != cmRespRemoved {
		t.Fatalf("removing Zarakiel's Belief: % x %v", rs, red)
	}
	if _, ok := c.book.spells[700274]; !ok {
		t.Fatal("removed: Divine Favor not given back")
	}
	if got, at := cooldownAt(), indexOf(700274); !got[at] {
		t.Errorf("removed: no 0x00CD on Divine Favor's button %d (%v)", at, got)
	}

	// bought again: Zarakiel's Favor comes back still locked, told so
	c.book.added = nil
	if rs, red := c.send(cmBuy, 31); len(red) != 0 || rs[0][0] != cmRespBought {
		t.Fatalf("buying again: % x %v", rs, red)
	}
	// the fake book numbers its spells in id order: Zarakiel's Favor was 2
	// when it came, Taunt and Divine Favor before it (Divine Favor then went)
	if got, at := cooldownAt(), 2; !got[at] || len(got) != 1 {
		t.Errorf("bought again: no 0x00CD on Zarakiel's Favor's button %d (%v)", at, got)
	}
}
