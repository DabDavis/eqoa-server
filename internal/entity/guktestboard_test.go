package entity

import (
	"testing"

	"github.com/eqoa/server/internal/database"
)

func TestGukTestBoardIsolation(t *testing.T) {
	r := gukWardRig(t, "heirloom")
	w := r.w
	for id, name := range map[EntityID]string{166200: "Howling Death", shutakiRow: "Shutaki"} {
		n := &NPC{ServerID: id, Name: name, World: 14, X: 1000, Y: 50, Z: 1000, SpawnX: 1000, SpawnY: 50, SpawnZ: 1000, HP: 100, MaxHP: 100, Level: 60}
		w.putNPCLocked(n)
		w.SpatialIndex.Insert(id, n.X, n.Z)
	}
	w.SetCreaturePets([]database.NPCPetRow{{Owner: "#166193", TemplateRow: 166200, Count: 1}})
	testPet := &ClassTemplate{ClassTemplate: database.ClassTemplate{Name: gukTestPetTemplate}}
	w.templates.byName = map[string]*ClassTemplate{gukTestPetTemplate: testPet}
	w.SetDungeons(true, 14, w.DungeonDefs(), DungeonSettings{})
	b := w.NPCs[w.gukTestBoard]
	if b == nil || !w.IsGukTestBoard(b.ServerID) || b.Name != GukTestBoardName || b.World != 0 || !b.Temporary || b.X != 4796.5 || b.Y != 180.7 || b.Z != 4112.4 {
		t.Fatal("missing test board at the marked position")
	}
	if choices := w.DungeonViaChoices(r.ss[0], GukTestBoardName); len(choices) != 1 || choices[0].Key != gukTestKey {
		t.Fatalf("test board choices after reload: %+v", choices)
	}
	for _, d := range w.DungeonChoices(r.ss[0]) {
		if d.Key == gukTestKey {
			t.Fatal("public menu offers test raid")
		}
	}
	for _, via := range []string{"", DungeonRaidBoardName, "Heroic Raids"} {
		if _, ok := w.DungeonEnterVia(r.ss[0], gukTestKey, via, r.now); ok {
			t.Fatalf("entered from %q", via)
		}
	}
	if why, ok := w.DungeonEnter(r.ss[0], "guk", r.now); !ok {
		t.Fatal(why)
	}
	r.land()
	public := w.dungeons.insts[r.ps[0].Instance]
	test := enterGukWard(t, r, 0)
	if public == test || public.gukWard != nil || public.shutaki != nil || public.buggup != nil || test.gukWard == nil || test.shutaki == nil || test.buggup == nil {
		t.Fatal("wrong encounters in public or test dungeon")
	}
	w.sweepCreaturePets(r.now)
	for _, tc := range []struct {
		in        *dungeonInst
		pet, loot string
		tmpl      *ClassTemplate
	}{
		{public, "Howling Death", "", nil},
		{test, "Swarming Death", "heroic guk test shutaki", testPet},
	} {
		m := r.copies(tc.in.id)
		n := m[tc.pet]
		if n == nil || n.petOf != m["Rubbip"].ServerID || n.tmpl != tc.tmpl || (n.ModelID == 1851657770) != (tc.in == test) {
			t.Errorf("incorrect Rubbip pet in %s", w.dungeons.defs[tc.in.def].Key)
		}
		if m["Shutaki"].GukTestLootKey() != tc.loot {
			t.Error("wrong Shutaki rolls")
		}
	}
	char := r.ps[0].CharServerID
	if got := w.dungeonLoginInstLocked(char, 0, 14, 1000, 1000); got != test {
		t.Fatal("lost test instance on login")
	}
	if why, ok := w.DungeonEnter(r.ss[0], "guk", r.now); !ok {
		t.Fatal(why)
	}
	r.land()
	if got := w.dungeonLoginInstLocked(char, 0, 14, 1000, 1000); got != public {
		t.Fatal("public entry returned to test instance on login")
	}
	w.ConfigureGukWard("live")
	w.SetDungeons(true, 14, w.DungeonDefs(), DungeonSettings{})
	if w.IsGukTestBoard(b.ServerID) || w.NPCs[b.ServerID] != nil || len(w.DungeonViaChoices(r.ss[0], GukTestBoardName)) > 0 {
		t.Fatal("test board survived outside Heirloom")
	}
}
