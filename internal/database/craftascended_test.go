package database

import (
	"testing"
	"time"
)

func TestAscendedCraftingKeepsIDsAndRespectsTheShardSwitch(t *testing.T) {
	db := craftTestDB(t)
	exec := func(query string, args ...any) {
		t.Helper()
		if _, err := db.Exec(query, args...); err != nil {
			t.Fatal(err)
		}
	}
	exec(`INSERT INTO itempattern (patternid,itemcost,unk1,itemicon,unk2,equipslot,unk3,trade,rent,unk4,attacktype,
		weapondamage,unk5,levelreq,maxstack,maxhp,duration,classuse,raceuse,procanim,lore,unk6,craft,itemname,itemdesc,model,color,AC)
		VALUES (900,10,0,1,0,5,0,0,1,0,0,0,0,1,1,350,0,32767,1023,0,0,0,0,'Test Plate','',1,0,11)`)
	exec(`INSERT INTO lootpool (category, patternid) VALUES ('top modifiers 60+', 12)`)
	addRecipe(t, db, 1, 1, 0, 1, "Test Plate", `[{"item":11,"count":1},{"item":12,"count":1,"keep":true}]`, 1, 0)
	addRecipe(t, db, 2, 1, 0, 1, "Plain Plate", `[{"item":11,"count":1}]`, 1, 0)

	read := func() *CraftRecipes {
		t.Helper()
		book, err := db.CraftRecipes()
		if err != nil {
			t.Fatal(err)
		}
		return book
	}
	key := map[int]int{11: 1, 12: 2}
	if got := read().Combine(key); len(got) != 0 {
		t.Fatal("Ascended recipes are available before the feature is enabled")
	}
	enable := func(want int) {
		t.Helper()
		if n, err := db.EnableAscendedCrafting(time.Unix(1_800_000_000, 0)); err != nil || n != want {
			t.Fatalf("enabled %d recipes (%v), want %d", n, err, want)
		}
	}
	enable(1)
	copies := read().Combine(key)
	if len(copies) != 1 || len(read().All()) != 3 {
		t.Fatal("expected the gemmed variant and both regular recipes")
	}
	variant := copies[0]
	if id, made, err := ascendedCopy(t, db.DB, 900); err != nil || made || id != 900 {
		t.Fatalf("a raid reward re-used the crafting item: %d, %v, %v", id, made, err)
	}

	// An ordinary server filters even previously generated craft rows.
	db.ascendedCrafting.Store(false)
	InvalidateCraftRecipes()
	if _, ok := read().Recipe(variant.ID); ok {
		t.Fatal("an Ascended recipe was usable with the feature off")
	}
	enable(1)
	exec(`UPDATE lootpool SET category = 'trash' WHERE patternid = 12`)
	enable(0)
	if _, ok := read().Recipe(variant.ID); ok {
		t.Fatal("the recipe was still available after its gem left the modifier pool")
	}
	exec(`UPDATE lootpool SET category = 'modifiers' WHERE patternid = 12`)
	exec(`UPDATE itempattern SET AC = 18 WHERE patternid = 900`)
	enable(1)
	if r, ok := read().Recipe(variant.ID); !ok || r.Product != variant.Product {
		t.Fatalf("re-enabling lost the learned recipe or changed its product: %v", r)
	}
	if _, err := SyncAscendedCopies(db.DB, time.Now()); err != nil {
		t.Fatal(err)
	}
	var ac int
	if err := db.QueryRow(`SELECT AC FROM itempattern WHERE patternid = ?`, variant.Product).Scan(&ac); err != nil || ac != 21 {
		t.Fatalf("copy sync left AC %d (%v), want ceil(18 * 1.15) = 21", ac, err)
	}
}
