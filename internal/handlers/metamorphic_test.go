package handlers

import (
	"fmt"
	"testing"

	"github.com/eqoa/server/internal/database"
	"github.com/eqoa/server/internal/entity"
	"github.com/eqoa/server/internal/session"
)

// addRobe puts a robe record (worn on the robe slot, Lore, a stack of 1) in a test database.
func addRobe(t *testing.T, db *database.SQLiteDB, name string) int {
	t.Helper()
	res, err := db.Exec(`INSERT INTO itempattern (itemcost, unk1, itemicon, unk2, equipslot, unk3, trade, rent, unk4, attacktype,
		weapondamage, unk5, levelreq, maxstack, maxhp, duration, classuse, raceuse, procanim, lore, unk6, craft, itemname, itemdesc, model, color)
		VALUES (0, 0, -1184067867, 0, 2, 0, 1, 1, 0, 0, 0, 0, 49, 1, 4900, 50, 16384, 1023, 0, 1, 0, 0, ?, '', 0, 0)`, name)
	if err != nil {
		t.Fatal(err)
	}
	id, _ := res.LastInsertId()
	return int(id)
}

// The box's Use reshapes the robes in the pack into the next ward, poison, fire,
// lightning, cold and round, an Ascended robe staying Ascended; the box stays.
// A worn robe, or none, is refused and told so.
func TestTheMetamorphicBoxReshapesTheRobes(t *testing.T) {
	for _, name := range []string{MetamorphicBoxName, odansWardrobe} {
		t.Run(name, func(t *testing.T) { testTheBoxReshapesTheRobes(t, name) })
	}
}

func testTheBoxReshapesTheRobes(t *testing.T, boxName string) {
	f := newScribeFixture(t)
	w := entity.NewWorld()
	w.SessionManager = session.NewManager()
	w.Players[f.player.ServerID] = f.player
	f.sess.SetECSEntity(f.player)
	f.h.gameWorld = w
	ids := map[string]int{}
	for _, asc := range []bool{false, true} {
		for i := range metamorphicWards {
			n := metamorphicName(i, asc)
			ids[n] = addRobe(t, f.db, n)
		}
	}
	box, err := f.db.Exec(`INSERT INTO itempattern (itemcost, unk1, itemicon, unk2, equipslot, unk3, trade, rent, unk4, attacktype,
		weapondamage, unk5, levelreq, maxstack, maxhp, duration, classuse, raceuse, procanim, lore, unk6, craft, itemname, itemdesc, model, color)
		VALUES (0, 0, 2006580784, 0, -1, 0, 1, 1, 0, 0, 0, 0, 1, 1, 0, 0, 32767, 1023, 7, 1, 0, 0, ?, '', 0, 0)`, boxName)
	if err != nil {
		t.Fatal(err)
	}
	boxID, _ := box.LastInsertId()
	held := func() []string {
		rows, err := f.inv.GetCharacterItems(f.sid)
		if err != nil {
			t.Fatal(err)
		}
		var out []string
		for _, r := range rows {
			out = append(out, r.Pattern.ItemName)
		}
		return out
	}
	has := func(name string) bool {
		for _, n := range held() {
			if n == name {
				return true
			}
		}
		return false
	}

	// none: told, nothing changes
	f.own(int(boxID), 1)
	f.loadList()
	f.sess.Queue().GetPending()
	if out := f.use(0); !says(out, metamorphicNoRobe) {
		t.Error("no robe: not told")
	}

	f.own(ids["Metamorphic Robes"], 1)
	f.loadList()
	box0 := uint32(0)
	for _, ward := range []string{"fire", "lightning", "cold", "poison"} {
		out := f.use(box0)
		if !says(out, fmt.Sprintf(metamorphicDone, ward)) {
			t.Fatalf("to %s: not told", ward)
		}
		f.loadList()
	}
	if !has("Metamorphic Robes") || !has(boxName) || len(held()) != 2 {
		t.Fatalf("after four uses: %v", held())
	}

	// an Ascended robe stays Ascended
	if _, err := f.db.Exec(`DELETE FROM charinventory WHERE serverid = ? AND patternid = ?`, f.sid, ids["Metamorphic Robes"]); err != nil {
		t.Fatal(err)
	}
	f.own(ids["Ascended Metamorphic Robes (Lightning)"], 1)
	f.loadList()
	if out := f.use(box0); !says(out, fmt.Sprintf(metamorphicDone, "cold")) || !has("Ascended Metamorphic Robes (Cold)") {
		t.Fatalf("Ascended: %v", held())
	}

	// worn: refused
	if _, err := f.db.Exec(`UPDATE charinventory SET equiploc = 2 WHERE serverid = ? AND patternid = ?`, f.sid, ids["Ascended Metamorphic Robes (Cold)"]); err != nil {
		t.Fatal(err)
	}
	f.loadList()
	if out := f.use(box0); !says(out, metamorphicWorn) || !has("Ascended Metamorphic Robes (Cold)") {
		t.Fatalf("worn: %v", held())
	}

	if _, a, ok := metamorphicForm(" ascended metamorphic robes (fire) "); !ok || !a {
		t.Error("metamorphicForm")
	}
	if _, _, ok := metamorphicForm("Metamorphic Box"); ok {
		t.Error("the box is no robe")
	}
}
