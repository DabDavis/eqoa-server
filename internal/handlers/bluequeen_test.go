package handlers

import (
	"strings"
	"testing"

	"github.com/eqoa/server/internal/database"
	"github.com/eqoa/server/internal/entity"
)

func TestBlueQueenConfirmationAndReplay(t *testing.T) {
	// Only the in-memory dialogue fixture stands in for the future NPC.
	r, npc, _ := mythicPortalRig(t)
	rig := newRaidLootRig(t, 2)
	source := rig.item("Rusty Rimeward", 1, 13, 1, 0, 31744, 60)
	next := rig.item("Uncharged Rimeward", 1, 13, 1, 0, 31744, 60)
	final := rig.item("Ascended Rimeward", 1, 13, 1, 0, 31744, 60)
	orb := rig.item(database.IcetombOrbName, 999, -1, 1, 0, 0, 0)
	inv := rig.f.inv
	exec := func(q string, args ...any) {
		t.Helper()
		if _, err := rig.f.db.Exec(q, args...); err != nil {
			t.Fatal(err)
		}
	}
	exec("CREATE TABLE icetomb_infusion(input INTEGER PRIMARY KEY,output INTEGER,orb INTEGER,cost INTEGER)")
	exec("INSERT INTO icetomb_infusion VALUES (?,?,?,2),(?,?,?,6)", source, next, orb, next, final, orb)
	char := r.pa.CharServerID
	exec(`INSERT INTO charinventory(serverid,patternid,stackleft,remainHP,remaincharge,equiploc,location,listnumber)
        VALUES(?,?,1,90,0,-1,0,0),(?,?,8,0,0,-1,0,1)`, char, source, char, orb)
	r.ih.heroicMarkInventory = inv
	items, err := inv.GetCharacterItems(char)
	if err != nil {
		t.Fatal(err)
	}
	list := newInvList(items)
	r.anna.SetInventoryList(list)
	npc.Name = "The Red Queen"
	if r.ih.blueQueenTalk(r.anna, r.pa, npc) {
		t.Fatal("the red queen offered an infusion")
	}
	npc.Name = entity.BlueQueenName
	npc.ModelID = int64(entity.BlueQueenModel)
	box := func() uint32 {
		t.Helper()
		heroicRaids.mu.Lock()
		defer heroicRaids.mu.Unlock()
		q := heroicRaids.asked[char]
		if q.infusion == nil {
			t.Fatal("missing infusion question")
		}
		return q.box
	}
	choose := func(cost string) uint32 {
		t.Helper()
		r.drain()
		r.talk(r.anna, npc)
		if got := askOf(t, r.msgs(r.anna)); !strings.Contains(got, cost+" orbs") {
			t.Fatal(got)
		}
		r.ih.answerHeroicRaids(r.anna, r.pa, box(), 0)
		if got := askOf(t, r.msgs(r.anna)); !strings.Contains(got, "Spend "+cost+" Icetomb Orbs") {
			t.Fatal(got)
		}
		return box()
	}
	check := func(piece, count int) {
		t.Helper()
		if list.held(piece) != 1 || list.held(orb) != count {
			t.Fatalf("client piece=%d count=%d", list.held(piece), list.held(orb))
		}
		rows, err := inv.GetCharacterItems(char)
		if err != nil {
			t.Fatal(err)
		}
		fresh := newInvList(rows)
		if fresh.held(piece) != 1 || fresh.held(orb) != count {
			t.Fatalf("database piece=%d count=%d", fresh.held(piece), fresh.held(orb))
		}
	}
	cancel := choose("2")
	r.ih.answerHeroicRaids(r.anna, r.pa, cancel, 2)
	check(source, 8)
	far := choose("2")
	npc.X += 500
	r.ih.answerHeroicRaids(r.anna, r.pa, far, 0)
	npc.X -= 500
	check(source, 8)
	first := choose("2")
	r.ih.answerHeroicRaids(r.anna, r.pa, first, 0)
	r.ih.answerHeroicRaids(r.anna, r.pa, first, 0)
	check(next, 6)
	last := choose("6")
	r.ih.answerHeroicRaids(r.anna, r.pa, last, 0)
	check(final, 0)
}

func TestIcetombOrbsRollSingly(t *testing.T) {
	token := database.ItemPatternRecord{ItemName: database.IcetombOrbName, MaxStack: 999, Trade: 1}
	var loot []database.CharInventoryEntry
	for range 4 {
		loot = append(loot, database.CharInventoryEntry{Pattern: token, StackLeft: 1})
	}
	items, shares := splitShares(loot, nil)
	if len(items) != 4 || len(shares) != 0 || !raidCovers(&token, false) {
		t.Fatal("orbs must be four separate raid awards")
	}
	token.ItemName = "ordinary stack"
	if raidCovers(&token, true) {
		t.Fatal("ordinary stacks should not enter raid rolls")
	}
}
