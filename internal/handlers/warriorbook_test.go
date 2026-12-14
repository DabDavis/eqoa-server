package handlers

import (
	"fmt"
	"strings"
	"testing"

	"github.com/eqoa/server/internal/database"
	"github.com/eqoa/server/internal/protocol"
)

func TestWarriorScrollNeedsItsOwnRank(t *testing.T) {
	for _, tc := range []struct {
		name                             string
		spell, parent, other, rank, cost int
	}{
		{"Hero's Blow", 700787, 3211, 3203, 3213, 75},
		{"Immortal Guard", 700790, 3201, 3213, 3203, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newScribeFixture(t)
			f.player.Class, f.player.Race, f.player.Level = 0, 0, 60
			f.spell(tc.spell, tc.name, 60)
			f.own(f.item(tc.name, true, 1, 60, 2), 2)
			f.loadList()
			own := func(id uint32, rank, cost int) {
				t.Helper()
				if _, err := f.db.Exec("INSERT INTO charcms (serverid,cmid,cost,bought) VALUES (?,?,?,1)", id, rank, cost); err != nil {
					t.Fatal(err)
				}
			}
			refuse := func() {
				t.Helper()
				mustOps(t, f.use(0), protocol.OpcodeColoredChat)
				if b := f.book(); len(b) != 0 {
					t.Fatalf("learned without the rank: %+v", b)
				}
				if r := f.rowsOf(); len(r) != 1 || r[0].StackLeft != 2 {
					t.Fatalf("scrolls changed on refusal: %+v", r)
				}
			}
			refuse()
			own(f.sid, tc.parent, 10)
			own(f.sid, tc.other, 10)
			own(f.sid+1, tc.rank, tc.cost)
			refuse()
			own(f.sid, tc.rank, tc.cost)
			mustOps(t, f.use(0), protocol.OpcodeRemoveInvItem, protocol.OpcodeAbilityAdd)
			mustOps(t, f.use(0), protocol.OpcodeColoredChat)
			if b := f.book(); len(b) != 1 || b[0].SpellID != tc.spell {
				t.Fatalf("book after second use: %+v", b)
			}
			if r := f.rowsOf(); len(r) != 1 || r[0].StackLeft != 1 {
				t.Fatalf("want exactly one scroll left: %+v", r)
			}
		})
	}
}

// A stale merchant list must not turn the two rank rewards into basic spells.
// Buying the actual rank still gives its spell.
func TestWarriorArchivistLeavesRankRewards(t *testing.T) {
	f := newArchivistFixture(t, nil)
	f.p.Class, f.p.Level = 0, 60
	f.shop(SpellArchivistName, 0x81, archivistShop)
	f.shop("Scroll Merchant", 0x81, 41, f.scroll("Hero's Blow", 1, 60), f.scroll("Immortal Guard", 1, 60), f.scroll("Common Strike", 1, 60))
	for id, name := range map[int]string{700787: "Hero's Blow", 700790: "Immortal Guard", 8811: "Common Strike"} {
		f.spell(id, name, 60, "")
		f.classSpell(0, id, "dump")
	}
	if _, err := f.db.Exec(`INSERT INTO cmcatalog (id,category,classes,races,mastery,rank,name,cost,level,adds,add_spells,enabled,source)
        VALUES (3203,3,1,2047,'Immortal Guard',1,'Immortal Guard',0,60,'Immortal Guard@60','700790',1,'test')`); err != nil {
		t.Fatal(err)
	}
	f.wantMsgs("basic spells", f.grant(), "add:8811@0 flag 0", "box:Spell Archivist: "+fmt.Sprintf(archivistGranted, spellCount(1), 60))
	rows, err := f.db.CMCatalog()
	if err != nil {
		t.Fatal(err)
	}
	f.w.SetCMCatalog(rows)
	h := NewClassMasteryHandler(f.mgr)
	h.SetGameWorld(f.w)
	h.SetStore(database.NewSQLiteCharacterStore(f.db))
	h.SetSpellbook(f.spells)
	if red := f.buyRank(h, 3203); len(red) != 0 {
		t.Fatalf("buying the rank: %q", red)
	}
	if b := f.book(); len(b) != 2 || !strings.HasPrefix(b[1], "700790@") {
		t.Fatalf("book after purchase: %v", b)
	}
}
