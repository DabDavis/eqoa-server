package entity

import (
	"testing"
	"time"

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
	if b == nil || !w.IsGukTestBoard(b.ServerID) || b.Name != GukTestBoardName || b.World != 0 || !b.Temporary || b.X != 21136.5 || b.Y != 56 || b.Z != 5576.4 {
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

func TestGukTestBoardUsesPlacedRow(t *testing.T) {
	r := newDungeons(t, 1)
	w := r.w
	placed := &NPC{ServerID: gukTestBoardRow, Name: GukTestBoardName, X: 21136.5, Y: 56, Z: 5576.4, World: 0, NPCType: 0x80, HP: 1, MaxHP: 1}
	w.putNPCLocked(placed)
	w.SpatialIndex.Insert(placed.ServerID, placed.X, placed.Z)
	w.ConfigureGukWard("heirloom")
	for _, on := range []bool{true, true, false, true} {
		w.SetDungeons(on, 14, dungeonsTestDefs(), DungeonSettings{})
		if w.NPCs[gukTestBoardRow] != placed || w.IsGukTestBoard(gukTestBoardRow) != on {
			t.Fatalf("placed board registration with dungeons enabled=%v", on)
		}
		for id, n := range w.NPCs {
			if n.Name == GukTestBoardName && id != gukTestBoardRow {
				t.Fatal("a second test board appeared")
			}
		}
	}
}

func TestGukCriticalNamesOnlyOnScriptedBosses(t *testing.T) {
	set := map[string]bool{}
	for _, row := range []EntityID{166246, hoptorRow, gukAssassinRow, buggupRow, shutakiRow, chareekRow, 166193} {
		n := &NPC{CopyOf: row}
		if n.gukCriticalName() != "" {
			t.Fatal("public dungeon received a test attack", row)
		}
		n.gukTest = true
		name := n.gukCriticalName()
		if name == "" || set[name] {
			t.Fatal("missing or repeated attack", row, name)
		}
		set[name] = true
		if row == gukAssassinRow && (&NPC{shadowOf: n}).gukCriticalName() != name {
			t.Fatal("the attack identified the real assassin")
		}
	}
	if (&NPC{gukTest: true, CopyOf: gukAgraRow}).gukCriticalName() != "" {
		t.Fatal("unscripted add received a boss attack")
	}
}

func TestHeroicGukMobsSeeInvis(t *testing.T) {
	r := gukWardRig(t, "heirloom")
	w := r.w
	in := enterGukWard(t, r, 0)
	if why, ok := w.DungeonEnter(r.ss[1], "guk", r.now); !ok {
		t.Fatal(why)
	}
	r.land()
	for i, p := range r.ps {
		knight := r.copies(p.Instance)["froglok vis knight"]
		w.putAtLocked(p, 14, knight.X+2, knight.Y, knight.Z)
		p.Effects = []*ActiveEffect{{Invis: true}}
		w.drawNearLocked(p, r.now, true)
		if (knight.CurrentEnemy == p.ServerID) != (i == 0) || !p.Invisible() {
			t.Fatalf("wrong on-sight aggro in instance %d: knight targets %d", p.Instance, knight.CurrentEnemy)
		}
	}
	mobs := r.copies(in.id)
	for _, name := range []string{"froglok tal wizard", "froglok king", "Summoner Buggup", "elder spirit"} {
		if n := mobs[name]; n == nil || !w.SeesInvisible(n) {
			t.Fatalf("%s did not see invisibility", name)
		}
	}
	buggup := mobs["Summoner Buggup"]
	if !buggup.gukProtected || w.threatensLocked(buggup, r.ps[0]) {
		t.Fatal("seeing the player bypassed Buggup's talk start")
	}
	engageBuggupTest(t, r, in)
	pet := w.NPCs[in.buggup.pet]
	if !w.SeesInvisible(pet) {
		t.Fatal("summoned elemental missed an invisible player")
	}
	r.ps[0].GMHidden = true
	if w.seesInvisLocked(pet, r.ps[0]) {
		t.Fatal("summoned elemental saw a GM using Toggle Invis")
	}
}

func TestGukTestGMFreshRun(t *testing.T) {
	r := gukWardRig(t, "heirloom")
	w, p := r.w, r.ps[0]
	board := w.NPCs[w.gukTestBoard]
	// The other player stays behind in the original test run.
	r.group(p, r.ps[1])
	old := enterGukWard(t, r, 0)
	enterGukWard(t, r, 1)
	var victim *NPC
	for _, n := range r.copies(old.id) {
		if n.CopyOf == 920001 {
			victim = n
			break
		}
	}
	if victim == nil {
		t.Fatal("missing test creature")
	}
	w.killNPC(victim)
	if _, ok := w.DungeonLeave(r.ss[0]); !ok {
		t.Fatal("failed to leave initial instance")
	}
	r.land()
	p.X, p.Y, p.Z = board.X, board.Y, board.Z
	key := dungeonLock{p.CharServerID, gukTestKey}
	public := dungeonLock{p.CharServerID, "guk"}
	w.dungeons.set.Lockout = time.Hour
	w.dungeons.lockouts[key], w.dungeons.lockouts[public] = r.now, r.now
	fresh := func() string { return w.StartGukTestRun(r.ss[0], board.ServerID, r.ss[1:], r.now) }
	if fresh() == "" {
		t.Fatal("ordinary player opened a new run")
	}
	w.SetPlayerGM(r.ss[0], true)
	if why := w.StartGukTestRun(r.ss[0], board.ServerID+1, nil, r.now); why == "" {
		t.Fatal("wrong board accepted")
	}
	limit := w.dungeons.set.MaxInstances
	w.dungeons.set.MaxInstances = len(w.dungeons.insts)
	if why := fresh(); why != dungeonLineFull || w.dungeons.lockouts[key] != r.now {
		t.Fatal("full server changed the GM's lockout or admitted a new instance")
	}
	w.dungeons.set.MaxInstances = limit
	if why := fresh(); why != "" {
		t.Fatal(why)
	}
	if fresh() == "" {
		t.Fatal("duplicate entry queued")
	}
	r.land()
	curr := w.dungeons.insts[p.Instance]
	if curr == nil || curr == old || curr.gukWard == nil || !victim.Dead || r.ps[1].Instance != old.id {
		t.Fatal("old or new instance lost its encounter progress")
	}
	if copy := r.copies(curr.id)[victim.Name]; copy == nil || copy.Dead {
		t.Fatal("old or new instance lost its encounter progress")
	}
	if _, ok := w.dungeons.lockouts[key]; ok || w.dungeons.lockouts[public] != r.now {
		t.Fatal("wrong lockout cleared")
	}
	if _, ok := w.DungeonLeave(r.ss[0]); !ok {
		t.Fatal("could not leave GM run")
	}
	r.land()
	if _, ok := w.DungeonEnterVia(r.ss[0], gukTestKey, GukTestBoardName, r.now); !ok || p.Instance != curr.id {
		t.Fatal("ordinary board choice did not resume latest run")
	}
}
