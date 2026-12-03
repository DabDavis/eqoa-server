package handlers

import (
	"net"
	"slices"
	"testing"

	"github.com/eqoa/server/internal/database"
	"github.com/eqoa/server/internal/entity"
	"github.com/eqoa/server/internal/protocol"
	"github.com/eqoa/server/internal/session"
)

// The Returning Stone's summons (the owner, 2026-12-03): a LORE item of charges already in the pack
// is refilled to its full count, the client told as Lizzlen tells it, in place of a second copy; one
// full already is left; one not carried, one that is not LORE (the tradeable flask) and one that
// stacks are the summon's to give as ever.
func TestSummonRefillsAHeldLoreItem(t *testing.T) {
	mgr := session.NewManager()
	sess := mgr.CreateSession(&net.UDPAddr{IP: net.IPv4(10, 0, 0, 11), Port: 7000}, 1, 1, 1, 2, true)
	p := &entity.Player{CharServerID: 78, Name: "Brewer"}
	potion := database.ItemPatternRecord{PatternID: 966024, ItemName: "Alchemist's Returning Potion", MaxStack: 1, Lore: 1}
	flask := database.ItemPatternRecord{PatternID: 966025, ItemName: "Returning Flask", MaxStack: 1}
	stack := database.ItemPatternRecord{PatternID: 50027, ItemName: "Stout Draught", MaxStack: 50, Lore: 1}
	held := func(id int, pat database.ItemPatternRecord, charges int) database.CharInventoryEntry {
		return database.CharInventoryEntry{ItemID: id, StackLeft: 1, Charges: charges, EquipLoc: -1, Location: database.LocPack,
			Pattern: pat}
	}
	full := map[int]int{966024: 3, 966025: 2, 50027: 1}

	// carried with one charge left: refilled to 3, the client told
	rows := []database.CharInventoryEntry{held(20, potion, 1), held(21, flask, 1)}
	f := &rechargeFake{rows: rows, full: full, set: map[int]int{}}
	sess.SetInventoryList(newInvList(rows))
	if ok, err := refillHeld(sess, p, f, potion); err != nil || !ok {
		t.Fatalf("refill: %v, %v", ok, err)
	}
	if len(f.set) != 1 || f.set[20] != 3 {
		t.Fatalf("written %v", f.set)
	}
	if ops := queuedOps(sess); !slices.Contains(ops, protocol.OpcodeRemoveInvItem) || !slices.Contains(ops, protocol.OpcodeAddInvItem) {
		t.Fatalf("the client told %v", ops)
	}

	// the tradeable flask is no LORE item: never refilled, the summon gives one more
	if ok, err := refillHeld(sess, p, f, flask); err != nil || ok || len(f.set) != 1 {
		t.Fatalf("the flask: %v, %v, written %v", ok, err, f.set)
	}
	// a stack is the summon's
	if ok, _ := refillHeld(sess, p, f, stack); ok {
		t.Fatal("a stacking item was taken as refilled")
	}

	// carried full: left, nothing written, nothing given
	f = &rechargeFake{rows: []database.CharInventoryEntry{held(22, potion, 3)}, full: full, set: map[int]int{}}
	sess.SetInventoryList(newInvList(f.rows))
	if ok, err := refillHeld(sess, p, f, potion); err != nil || !ok || len(f.set) != 0 {
		t.Fatalf("a full one: %v, %v, written %v", ok, err, f.set)
	}

	// not carried (or worn): the summon gives a new one
	worn := held(23, potion, 1)
	worn.EquipLoc = 2
	f = &rechargeFake{rows: []database.CharInventoryEntry{worn}, full: full, set: map[int]int{}}
	sess.SetInventoryList(newInvList(f.rows))
	if ok, err := refillHeld(sess, p, f, potion); err != nil || ok || len(f.set) != 0 {
		t.Fatalf("none carried: %v, %v, written %v", ok, err, f.set)
	}
}
