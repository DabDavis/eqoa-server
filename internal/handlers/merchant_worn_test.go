package handlers

import (
	"testing"

	"github.com/eqoa/server/internal/entity"
)

// A merchant still refuses an item the player wears, and now says why: a
// smith's hammer worn in the tool slot was refused with no word. The item
// is kept and nothing paid; the control: taken off, it sells.
func TestAMerchantSaysTakeItOffFirst(t *testing.T) {
	f := newRehabFixture(t)
	f.item(4243, "Novice Hammer", 5, 19, 1)
	f.exec(`UPDATE itempattern SET itemcost = 12 WHERE patternid = 4243`)
	f.own(4243, 1, 19, 0) // worn in the tool slot
	merchant := &entity.NPC{ServerID: 3100, Name: "Merchant Yulia", NPCID: 3100, NPCType: 0x81, SpawnX: 23431.5, SpawnY: 54, SpawnZ: 19601.5}
	mid := f.tw.add(4, merchant)
	win := NewNPCWindowHandler(f.tw.mgr, f.inv)
	win.SetGameWorld(f.tw.w)
	f.tw.p.Tunar = 0
	f.tw.s.Queue().GetPending()

	if win.sell(f.tw.s, mid, 0, 1) {
		t.Fatal("a merchant bought a worn item")
	}
	if got := texts(heard(t, f.tw.s)); !hasLine(got, wornNotSold) {
		t.Errorf("the refusal not said: %q", got)
	}
	f.tw.s.Queue().GetPending()
	if f.held(4243) != 1 || f.tw.p.Tunar != 0 {
		t.Fatalf("refused, yet the hammer %d, the purse %d", f.held(4243), f.tw.p.Tunar)
	}

	f.exec(`UPDATE charinventory SET equiploc = -1 WHERE serverid = ? AND patternid = 4243`, f.sid)
	f.lists()
	f.tw.s.Queue().GetPending()
	if !win.sell(f.tw.s, mid, 0, 1) || f.tw.p.Tunar != 12 {
		t.Fatalf("the control: taken off, the hammer did not sell (purse %d)", f.tw.p.Tunar)
	}
	if got := texts(heard(t, f.tw.s)); hasLine(got, wornNotSold) {
		t.Errorf("the refusal said on a sale: %q", got)
	}
}
