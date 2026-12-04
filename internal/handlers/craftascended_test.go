package handlers

import (
	"fmt"
	"testing"

	"github.com/eqoa/server/internal/database"
	"github.com/eqoa/server/internal/entity"
)

func TestAscendedCraftingEndToEnd(t *testing.T) {
	f := newCraftFixture(t)
	hammer := f.item("Bronze Hammer", 22, 1, 1, 500, 0, 1, "")
	mold := f.item("Sword Mold", -1, 1, 99, 0, 1, 1, "")
	const desc = "A bronze weapon. Procs 10-20 fire damage, a 10% chance each hit."
	weapon := f.item("Fiery Bronze Sword", 12, 13, 1, 2800, 0, 3, desc)
	if _, err := f.db.Exec(`UPDATE itempattern SET attacktype = 1, weapondamage = 159, str = 4, FR = 1 WHERE patternid = ?`, weapon); err != nil {
		t.Fatal(err)
	}
	if _, err := f.db.Exec(`INSERT INTO lootpool (category, patternid) VALUES ('modifiers', ?)`, f.gem); err != nil {
		t.Fatal(err)
	}
	const baseRecipe = 501
	f.recipe(baseRecipe, 0, 0, 1, "Fiery Bronze Sword", weapon, 1, 10, 40, true, 0,
		fmt.Sprintf(`[{"item":%d,"count":1},{"item":%d,"count":1},{"item":%d,"count":1,"keep":true}]`, f.ore, mold, f.gem))
	if n, err := f.db.EnableAscendedCrafting(f.clock); err != nil || n != 2 {
		t.Fatalf("enabled %d recipes: %v", n, err)
	}
	catalog, err := f.db.CraftRecipes()
	if err != nil {
		t.Fatal(err)
	}
	variants := catalog.Combine(map[int]int{f.ore: 1, mold: 1, f.gem: 2})
	if len(variants) != 1 || variants[0].Name != "Ascended Fiery Bronze Sword" || variants[0].ID == baseRecipe {
		t.Fatalf("the Ascended recipe: %+v", variants)
	}
	r := variants[0]
	// Use the same proc catalog as a starting server without leaking it to
	// other tests in this package.
	old := entity.AscendedItems()
	t.Cleanup(func() {
		if _, err := f.db.Exec(`DELETE FROM itemascended WHERE source = ?`, database.AscendedCraftSource); err != nil {
			t.Error(err)
		}
		if _, err := entity.LoadAscendedItems(f.db.DB); err != nil {
			t.Error(err)
		}
		entity.SetAscendedItems(old)
	})
	if _, err := entity.LoadAscendedItems(f.db.DB); err != nil {
		t.Fatal(err)
	}
	f.give(hammer, 1, 500, equipHeld)
	f.give(f.ore, 4, 0, -1)
	f.give(mold, 4, 0, -1)
	f.give(f.gem, 5, 0, -1)
	f.loadList()

	f.dice = []float64{0.1}
	if got := f.combine(f.ore, mold, f.gem); got[0][3] != craftExpDiscovered || f.stack(weapon) != 1 || f.stack(f.gem) != 4 {
		t.Fatal("one gem should discover the regular sword and consume one gem")
	}
	f.clock = f.clock.Add(craftCooldown)
	f.dice = []float64{0.99}
	if got := f.combine(f.ore, mold, f.gem, f.gem); got[0][3] != craftExpFailed || f.stack(f.gem) != 4 || f.stack(r.Product) != 0 {
		t.Fatal("a failed Ascended attempt should keep both gems")
	}
	f.clock = f.clock.Add(craftCooldown)
	f.dice = []float64{0.1}
	if got := f.combine(f.ore, mold, f.gem, f.gem); got[0][3] != craftExpDiscovered || f.stack(f.gem) != 2 || f.stack(r.Product) != 1 {
		t.Fatal("two gems should discover the Ascended sword and consume two gems")
	}
	mustBytes(t, "Ascended scribe", onlyOne(t, f.u32req(craftReqScribe, uint32(r.ID))), reply(craftRepScribed).u32(0).b)
	f.clock = f.clock.Add(craftCooldown)
	f.dice = []float64{0.1}
	if got := f.create(uint32(r.ID)); got[0][2] != craftRepMade || f.stack(f.gem) != 0 {
		t.Fatal("creating from the recipe book should also consume two gems")
	}
	var swords int
	if err := f.db.QueryRow(`SELECT count(*) FROM charinventory WHERE serverid = ? AND patternid = ?`, f.sid, r.Product).Scan(&swords); err != nil || swords != 2 {
		t.Fatalf("pack has %d Ascended swords after two successful crafts (%v)", swords, err)
	}

	item, err := database.NewItemPatternStore(f.db).GetItemPattern(r.Product)
	if err != nil {
		t.Fatal(err)
	}
	if item.WeaponDamage != 183 || item.Str == nil || *item.Str != 5 || item.FR == nil || *item.FR != 2 || item.MaxHP != 2800 || item.ItemCost != 10 {
		t.Fatalf("Ascended sword's figures: %+v", item)
	}
	wp, ok := entity.WeaponProcOf(item.PatternID, item.ItemName, item.ItemDesc)
	if !ok || wp.Damage != 12 || wp.DamageTo != 23 || wp.Resist != entity.StatFR || wp.Chance != 10 {
		t.Fatalf("Ascended sword's proc: %+v (%v)", wp, ok)
	}
	if got := entity.CraftedProcDescription(item.PatternID, item.ItemDesc); got != "A bronze weapon. Procs 12-23 fire damage, a 10% chance each hit." {
		t.Fatalf("Ascended sword's tooltip: %q", got)
	}
}
