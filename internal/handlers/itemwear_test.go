package handlers

import (
	"bytes"
	"testing"

	"github.com/eqoa/pkg/pkg/buffer"
	"github.com/eqoa/server/internal/database"
	"github.com/eqoa/server/internal/entity"
	"github.com/eqoa/server/internal/protocol"
)

// A worn item counts at its condition's worth (entity/durability.go): a chest
// at half its hit points gives 0.877 of what it lists, a row of 0 (never set)
// all of it, a ring worn out (1 hit point) nothing, and the weapon's condition
// is its own row's.
func TestWornGearCountsItsCondition(t *testing.T) {
	n := func(v int) *int { return &v }
	items := []database.CharInventoryEntry{
		{ItemID: 1, EquipLoc: 5, RemainHP: 50, Pattern: database.ItemPatternRecord{MaxHP: 100, Sta: n(20), AC: n(300)}},
		{ItemID: 2, EquipLoc: 12, RemainHP: 0, Pattern: database.ItemPatternRecord{MaxHP: 100, AC: n(50)}},
		{ItemID: 3, EquipLoc: 14, RemainHP: 10, Pattern: database.ItemPatternRecord{MaxHP: 100, WeaponDamage: 500}},
		{ItemID: 4, EquipLoc: 9, RemainHP: 1, Pattern: database.ItemPatternRecord{MaxHP: 100, AC: n(20)}},
	}
	g := wornGear(items)
	if g.AC != 263+50 || g.Sta != 18 {
		t.Errorf("AC %d, STA %d; want 313, 18", g.AC, g.Sta)
	}
	if g.WeaponItem != 3 || g.WeaponCond != 0.1 || len(g.Pieces) != 4 {
		t.Errorf("weapon %d at %v, %d pieces", g.WeaponItem, g.WeaponCond, len(g.Pieces))
	}
}

// The World's wear is written to the rows and told the client, 0x0060 by the
// record's key, as a repair tells it.
func TestItemWearIsWrittenAndTold(t *testing.T) {
	f := newShopFixture(t)
	f.own(f.bait, 1, 100, 0)
	id := f.own(f.sword, 1, 100, 0)
	if err := f.inv.SetEquipLoc(f.charSID, id, 14); err != nil {
		t.Fatal(err)
	}
	f.loadLists()
	h := &EquipHandler{inventoryStore: f.inv}
	h.itemWear(f.sess, f.charSID, []entity.ItemHP{{ItemID: id, HP: 37}})
	msgs := f.sent()
	mustOps(t, msgs, protocol.OpcodeAdjustItemHP)
	if want := []byte{0x60, 0x00, 0x01, 0x00, 0x00, 0x00, 0x4A}; !bytes.Equal(msgs[0], want) { // key 1, zz 37
		t.Errorf("0x0060 % X, want % X", msgs[0], want)
	}
	row, err := f.inv.GetCharItem(f.charSID, id)
	if err != nil || row.RemainHP != 37 {
		t.Errorf("the row: %d (%v), want 37", row.RemainHP, err)
	}
	// one that has left: the rows alone
	h.itemWear(nil, f.charSID, []entity.ItemHP{{ItemID: id, HP: 30}})
	if row, _ := f.inv.GetCharItem(f.charSID, id); row.RemainHP != 30 {
		t.Errorf("after leaving: %d, want 30", row.RemainHP)
	}
}

// A repair at the blacksmith makes the worn item whole in the World too, so
// its weapon hits whole at once (until 2026-12-07 a mended weapon hit at its
// old condition until the next change of gear).
func TestARepairMendsTheWornWeaponInTheWorld(t *testing.T) {
	f := newShopFixture(t)
	id := f.own(f.sword, 1, 40, 0)
	if err := f.inv.SetEquipLoc(f.charSID, id, 14); err != nil {
		t.Fatal(err)
	}
	f.loadLists()
	w := entity.NewWorld()
	w.Players[f.player.ServerID] = f.player
	rows, err := f.inv.GetCharacterItems(f.charSID)
	if err != nil {
		t.Fatal(err)
	}
	w.SetGear(f.player.ServerID, wornGear(rows), false)
	if f.player.Gear.WeaponCond != 0.4 {
		t.Fatalf("worn at %v, want 0.4", f.player.Gear.WeaponCond)
	}
	f.h.gameWorld = w
	f.player.Tunar = 562
	f.send(protocol.OpcodeRequestRepair, func(wr *buffer.Writer) {
		wr.WriteUint32(0) // the sword, the only record
		wr.WriteUint32(shopSmithID)
	})
	mustOps(t, f.sent(), protocol.OpcodeAdjustItemHP, protocol.OpcodePlayerTunar)
	if f.player.Tunar != 502 || f.player.Gear.WeaponCond != 1 || f.player.Gear.Pieces[0].HP != 100 {
		t.Errorf("mended: purse %d, weapon at %v, %d hit points", f.player.Tunar, f.player.Gear.WeaponCond, f.player.Gear.Pieces[0].HP)
	}
}

// Wear is told the client only when an item's condition passes a step of a
// twentieth (Live petition 6002: CLIENT plays sound 1 on every 0x0060, so a
// quad's wear played it four times); the rows take every wear.
func TestItemWearIsToldOnlyAtASteps(t *testing.T) {
	f := newShopFixture(t)
	id := f.own(f.sword, 1, 1000, 0)
	if err := f.inv.SetEquipLoc(f.charSID, id, 14); err != nil {
		t.Fatal(err)
	}
	f.loadLists()
	h := &EquipHandler{inventoryStore: f.inv}
	told := func(hp int) int {
		h.itemWear(f.sess, f.charSID, []entity.ItemHP{{ItemID: id, HP: hp, MaxHP: 1000}})
		n := 0
		for _, m := range f.sent() {
			if len(m) >= 2 && m[0] == 0x60 && m[1] == 0x00 {
				n++
			}
		}
		return n
	}
	if n := told(998); n != 1 {
		t.Errorf("whole to 998 (step 20 to 19): told %d, want 1", n)
	}
	for _, hp := range []int{990, 970, 951} {
		if n := told(hp); n != 0 {
			t.Errorf("%d, the same step: told %d, want 0", hp, n)
		}
	}
	if row, _ := f.inv.GetCharItem(f.charSID, id); row.RemainHP != 951 {
		t.Errorf("the row %d, want every wear written (951)", row.RemainHP)
	}
	if n := told(949); n != 1 {
		t.Errorf("949, a step down: told %d, want 1", n)
	}
	if n := told(249); n != 1 { // CLIENT's X
		t.Errorf("249, under a quarter: told %d, want 1", n)
	}
	// not known its most (taken off before its write): told
	if n := told(0); n != 1 {
		t.Errorf("a step to 0: told %d, want 1", n)
	}
	h.itemWear(f.sess, f.charSID, []entity.ItemHP{{ItemID: id, HP: 0}})
	if n := len(f.sent()); n != 1 {
		t.Errorf("its most not known: %d sent, want 1", n)
	}
}
