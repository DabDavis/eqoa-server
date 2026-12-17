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

// Clients without silent updates still hear only the X and repairs.
func TestLegacyItemWearIsToldOnlyAtTheX(t *testing.T) {
	f := newShopFixture(t)
	id := f.own(f.sword, 1, 1000, 0)
	if err := f.inv.SetEquipLoc(f.charSID, id, 14); err != nil {
		t.Fatal(err)
	}
	f.loadLists()
	h := &EquipHandler{inventoryStore: f.inv}
	told := func(hp, max int) int {
		h.itemWear(f.sess, f.charSID, []entity.ItemHP{{ItemID: id, HP: hp, MaxHP: max}})
		n := 0
		for _, m := range f.sent() {
			if len(m) >= 2 && m[0] == 0x60 && m[1] == 0x00 {
				n++
			}
		}
		return n
	}
	for _, hp := range []int{998, 949, 700, 251, 250} {
		if n := told(hp, 1000); n != 0 {
			t.Errorf("%d of 1000, above the X: told %d, want 0", hp, n)
		}
	}
	if row, _ := f.inv.GetCharItem(f.charSID, id); row.RemainHP != 250 {
		t.Errorf("the row %d, want every wear written (250)", row.RemainHP)
	}
	if n := told(249, 1000); n != 1 {
		t.Errorf("249, under the X: told %d, want 1", n)
	}
	for _, hp := range []int{200, 100, 1} {
		if n := told(hp, 1000); n != 0 {
			t.Errorf("%d, X'd already: told %d, want 0", hp, n)
		}
	}
	// a repair tells its own; the next wear says nothing until the X again
	f.inv.SetItemRemainHP(f.charSID, id, 1000)
	sessionInvList(f.sess).noteItemHP(id, 1000)
	if n := told(990, 1000); n != 0 {
		t.Errorf("990 after a repair: told %d, want 0", n)
	}
	if n := told(100, 1000); n != 1 {
		t.Errorf("100 after a repair, under the X: told %d, want 1", n)
	}
	// its most not known (taken off before its write): told
	if n := told(90, 0); n != 1 {
		t.Errorf("its most not known: told %d, want 1", n)
	}
}

func TestItemWearSilentBetweenWarnings(t *testing.T) {
	f := newShopFixture(t)
	f.own(f.bait, 1, 100, 0)
	id := f.own(f.sword, 1, 100, 0)
	f.loadLists()
	h := &EquipHandler{inventoryStore: f.inv}
	wear := func(hp int) [][]byte {
		t.Helper()
		h.itemWear(f.sess, f.charSID, []entity.ItemHP{{ItemID: id, HP: hp, MaxHP: 100}})
		row, err := f.inv.GetCharItem(f.charSID, id)
		if err != nil || row.RemainHP != hp {
			t.Fatalf("saving %d HP: row %v, err %v", hp, row, err)
		}
		return f.sent()
	}
	f.send(protocol.OpcodeRepairAll, func(w *buffer.Writer) { w.WriteByte(2) })
	mustOps(t, wear(99))
	f.send(protocol.OpcodeRepairAll, func(w *buffer.Writer) { w.WriteByte(1) })
	mustOps(t, f.sent())
	check := func(hp int, silent bool) {
		t.Helper()
		got := wear(hp)
		mustOps(t, got, protocol.OpcodeAdjustItemHP)
		want := adjustItemHPPayload(1, hp)
		if silent {
			want = append(want, 1)
		}
		if !bytes.Equal(got[0], want) {
			t.Fatalf("at %d HP got %x, want %x", hp, got[0], want)
		}
	}
	check(90, true)
	mustOps(t, wear(90)) // a repeated save
	check(25, true)
	check(24, false)
	sessionInvList(f.sess).sendWear(f.sess, id, 25, 100, true) // stale quote
	mustOps(t, f.sent())
	check(1, true)
	f.send(protocol.OpcodeRequestRepair, func(w *buffer.Writer) {
		w.WriteUint32(1)
		w.WriteUint32(shopSmithID)
	})
	msgs := f.sent()
	mustOps(t, msgs, protocol.OpcodeAdjustItemHP, protocol.OpcodePlayerTunar)
	if !bytes.Equal(msgs[0], adjustItemHPPayload(1, 100)) {
		t.Fatalf("normal repair should still sound: %x", msgs[0])
	}
	check(75, true)
	check(20, false)
}

func TestItemWearFirstRepairQuoteCatchesUp(t *testing.T) {
	f := newShopFixture(t)
	id := f.own(f.sword, 1, 100, 0)
	f.loadLists()
	h := &EquipHandler{inventoryStore: f.inv}
	h.itemWear(f.sess, f.charSID, []entity.ItemHP{{ItemID: id, HP: 50, MaxHP: 100}})
	mustOps(t, f.sent())
	quote := func() {
		f.send(protocol.OpcodeRepairAll, func(w *buffer.Writer) { w.WriteUint32(shopSmithID) })
	}
	quote()
	msgs := f.sent()
	mustOps(t, msgs, protocol.OpcodeAdjustItemHP, protocol.OpcodeRepairAll)
	if want := []byte{0x60, 0, 0, 0, 0, 0, 100, 1}; !bytes.Equal(msgs[0], want) {
		t.Fatalf("silent update to 50 HP: %x, want %x", msgs[0], want)
	}
	r := buffer.NewReader(msgs[1][10:])
	if cost, err := r.ReadUint64(); err != nil || cost != 50 {
		t.Fatalf("quote at 50 HP: %d, %v", cost, err)
	}
	quote()
	mustOps(t, f.sent(), protocol.OpcodeRepairAll)
	h.itemWear(f.sess, f.charSID, []entity.ItemHP{{ItemID: id, HP: 45, MaxHP: 100}})
	msgs = f.sent()
	mustOps(t, msgs, protocol.OpcodeAdjustItemHP)
	if !bytes.Equal(msgs[0], append(adjustItemHPPayload(0, 45), 1)) {
		t.Fatalf("expected quiet wear after a quote: %x", msgs[0])
	}
	before := f.player.Tunar
	f.send(protocol.OpcodeRequestRepair, func(w *buffer.Writer) {
		w.WriteUint32(0)
		w.WriteUint32(shopSmithID)
	})
	mustOps(t, f.sent(), protocol.OpcodeAdjustItemHP, protocol.OpcodePlayerTunar)
	if cost := before - f.player.Tunar; cost != 55 {
		t.Fatalf("charged %d for the repair at 45 HP, want 55", cost)
	}
}

func TestItemXdIsUnderAQuarter(t *testing.T) {
	for _, c := range []struct {
		hp, max int
		xd      bool
	}{{250, 1000, false}, {249, 1000, true}, {1, 1000, true}, {0, 1000, false}, {5, 0, false}, {1000, 1000, false}} {
		if got := entity.ItemXd(c.hp, c.max); got != c.xd {
			t.Errorf("ItemXd(%d, %d) = %v, want %v", c.hp, c.max, got, c.xd)
		}
	}
}
