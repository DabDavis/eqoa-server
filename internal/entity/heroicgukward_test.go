package entity

import (
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/eqoa/server/internal/database"
	"github.com/eqoa/server/internal/protocol"
	"github.com/eqoa/server/internal/worlds"
)

func gukWardRig(t *testing.T, shard string) *dungeonsRig {
	t.Helper()
	return gukWardRigWithPlayers(t, shard, 2)
}

func gukWardRigWithPlayers(t *testing.T, shard string, count int) *dungeonsRig {
	t.Helper()
	r := newDungeons(t, count)
	r.w.ConfigureGukWard(shard)
	names := map[EntityID]string{
		165988: "High Shaman Mugwerp", 166193: "Rubbip", 166042: "Summoner Buggup", 166029: "Vahk'Kiv",
		166244: "fungal hunter", 166245: "fungal priest", 166246: "froglok king", 166247: "froglok guk shaman", 166248: "elder spirit", 166249: "froglok guk warrior",
	}
	for id, name := range names {
		n := &NPC{ServerID: id, Name: name, World: 14, Level: 60, HP: 150, MaxHP: 150, X: 1000, Y: 50, Z: 1000, SpawnX: 1000, SpawnY: 50, SpawnZ: 1000}
		r.w.putNPCLocked(n)
		r.w.SpatialIndex.Insert(id, n.X, n.Z)
	}
	r.w.SetCreaturePets([]database.NPCPetRow{{Owner: "#166247", TemplateRow: 166248, Count: 1}})
	r.w.SetDungeons(true, 14, dungeonsTestDefs(), DungeonSettings{})
	return r
}

func enterGukWard(t *testing.T, r *dungeonsRig, i int) *dungeonInst {
	t.Helper()
	key, via := "guk", ""
	if r.w.gukWardEnabled {
		key, via = gukTestKey, GukTestBoardName
	}
	if why, ok := r.w.DungeonEnterVia(r.ss[i], key, via, r.now); !ok {
		t.Fatal(why)
	}
	r.land()
	return r.w.dungeons.insts[r.ps[i].Instance]
}

func TestGukWardKillAndLinkedPull(t *testing.T) {
	r := gukWardRig(t, "heirloom")
	in := enterGukWard(t, r, 0)
	other := enterGukWard(t, r, 1)
	ward := in.gukWard
	if ward == nil || !slices.Contains(gukCasters[:], ward.row) || len(in.gukCourt) != 5 {
		t.Fatalf("missing ward or guards: %+v", in)
	}
	w, p := r.w, r.ps[0]
	for _, id := range ward.seals {
		if n := w.NPCs[id]; n == nil || n.ModelID != worlds.GukThroneBarrier {
			t.Fatal("missing throne barrier panel")
		}
	}
	if clue := w.GukWardClue(p, ward.seals[0]); !strings.Contains(clue, ward.name) || w.GukWardClue(r.ps[1], ward.seals[0]) != "" {
		t.Fatal("clue visible in wrong instance or wrong caster", clue)
	}
	w.sweepCreaturePets(r.now)
	var courtPet *NPC
	for _, n := range w.NPCs {
		if n.Instance == in.id && n.CopyOf == 166248 {
			courtPet = n
		}
	}
	if courtPet == nil || !courtPet.gukProtected {
		t.Fatal("shaman's pet lost its protection")
	}
	for _, id := range in.gukCourt {
		n := w.NPCs[id]
		w.updateAggro(n, p.ServerID, 1)
		if !dungeonKillable(n) || n.NPCType&0x80 == 0 || w.threatensLocked(n, p) || len(n.Threats) > 0 || w.npcTakesLocked(n, 100, r.now) != 0 {
			t.Fatalf("%s vulnerable behind ward, or counted as dead", n.Name)
		}
	}
	for _, id := range in.npcs {
		n := w.NPCs[id]
		if n != nil && n.CopyOf != ward.row && slices.Contains(gukCasters[:], n.CopyOf) {
			w.killNPC(n)
		}
	}
	if in.gukWard != ward {
		t.Fatal("another caster opened the ward")
	}
	w.putAtLocked(p, 14, gukX-2, gukFloor, 28958)
	old := MoveCheck()
	SetMoveCheck(MoveCheckOff)
	t.Cleanup(func() { SetMoveCheck(old) })
	step := ClientUpdate{X: gukX + 2, Y: gukFloor, Z: 28958, At: r.now}
	w.ApplyClientUpdate(p.ServerID, step)
	if p.X >= gukX {
		t.Fatal("crossed closed ward")
	}
	selected := w.NPCs[ward.caster]
	if selected.CopyOf == buggupRow {
		// This ward test lands the killing blow after Buggup's fourth wave.
		// TestBuggupFullTrial exercises that transition through the encounter.
		in.buggup.phase = buggupFighting
		selected.setGukProtection(false)
	}
	merc := &NPC{ServerID: w.allocFreeIDLocked(), Name: "Test mercenary", Level: 60, World: 14, Instance: in.id, Owner: p.ServerID, HP: 100, MaxHP: 100}
	w.putNPCLocked(merc)
	ms := &mercState{owner: p, npc: merc}
	if !w.petLandHitLocked(&petState{owner: p, npc: merc, merc: ms}, selected, 100000, r.now, false, numberMelee) {
		t.Fatal("mercenary failed to kill caster")
	}
	if in.gukWard != nil || other.gukWard == nil || courtPet.gukProtected {
		t.Fatal("wrong ward or pet state after mercenary kill")
	}
	for _, id := range ward.seals {
		if w.NPCs[id] != nil {
			t.Fatal("ward visual remains")
		}
	}
	w.ApplyClientUpdate(p.ServerID, step)
	if p.X != step.X {
		t.Fatal("open ward still blocks movement")
	}
	for _, id := range in.gukCourt {
		for _, reset := range in.gukCourt {
			n := w.NPCs[reset]
			n.CurrentEnemy = 0
			n.Threats = nil
		}
		w.addThreatLocked(w.NPCs[id], p.ServerID, 1)
		for _, ally := range in.gukCourt {
			n := w.NPCs[ally]
			if n.NPCType&0x80 != 0 || n.CurrentEnemy != p.ServerID {
				t.Fatalf("pull on %s missed %s", w.NPCs[id].Name, n.Name)
			}
		}
	}
	for _, id := range other.gukCourt {
		if w.NPCs[id].CurrentEnemy != 0 {
			t.Fatal("pulled another instance")
		}
	}
}

func TestGukWardKeepAndScope(t *testing.T) {
	r := gukWardRig(t, "heirloom")
	in := enterGukWard(t, r, 0)
	k := r.w.KeepDungeons(r.now)
	row := in.gukWard.row
	check := func(shard string, wantClosed bool) {
		t.Helper()
		fresh := gukWardRig(t, shard)
		fresh.w.RestoreDungeons(k)
		got := fresh.w.dungeons.insts[in.id]
		if shard == "live" {
			if got != nil {
				t.Fatal("Heirloom test instance restored on Live")
			}
			return
		}
		if got == nil || (got.gukWard != nil) != wantClosed {
			t.Fatalf("restore on %s, wanted closed %v", shard, wantClosed)
		}
		if wantClosed && (got.gukWard.row != row || !fresh.w.NPCs[got.gukCourt[0]].gukProtected) {
			t.Fatal("restore changed selected caster or guard protection")
		}
		if shard == "heirloom" && !wantClosed && len(got.gukCourt) != len(in.gukCourt) {
			t.Fatal("open ward lost its linked court on restore")
		}
	}
	check("heirloom", true)
	check("live", false)
	r.w.killNPC(r.w.NPCs[in.gukWard.caster])
	k = r.w.KeepDungeons(r.now)
	check("heirloom", false)
	// A save from the previous build resumes the original fight.
	k.Insts[0].GukCourt = false
	legacy := gukWardRig(t, "heirloom")
	legacy.w.RestoreDungeons(k)
	if saved := legacy.w.dungeons.insts[in.id]; saved.gukWard != nil || len(saved.gukCourt) > 0 {
		t.Fatal("old run changed on upgrade")
	}
	if in := enterGukWard(t, gukWardRig(t, "live"), 0); in.gukWard != nil || len(in.gukCourt) > 0 {
		t.Fatal("new Live instance acquired a ward")
	}
}

func TestGukThronePanelsStayVisibleInACrowd(t *testing.T) {
	r := gukWardRig(t, "heirloom")
	in := enterGukWard(t, r, 0)
	w, p := r.w, r.ps[0]
	w.putAtLocked(p, 14, gukX-10, gukFloor, (gukZ1+gukZ2)/2)
	for range 30 {
		n := &NPC{ServerID: w.allocFreeIDLocked(), World: p.World, Instance: in.id, X: p.X, Y: p.Y, Z: p.Z, HP: 1, MaxHP: 1}
		w.putNPCLocked(n)
		w.SpatialIndex.Insert(n.ServerID, n.X, n.Z)
	}
	w.visibilitySystem()
	visible := GetOrCreateVisibility(r.ss[0]).ChannelEntity
	for _, id := range in.gukWard.seals {
		if !slices.Contains(visible, id) {
			t.Fatalf("throne panel %d missing from the player's view", id)
		}
	}
}

func TestGukWardSpansRoom(t *testing.T) {
	for _, tt := range []struct {
		z, y   float32
		closed bool
	}{
		{28950, -33, true}, {28966, -33, true}, {28958, -20.1, true}, {28958, -19, false}, {28967, -33, false}, {28949, -33, false},
	} {
		for _, dx := range []float32{-10, 10} {
			if got := crossesGukWard([3]float32{gukX - dx, tt.y, tt.z}, gukX+dx, tt.y, tt.z); got != tt.closed {
				t.Errorf("z=%v y=%v, blocked %v", tt.z, tt.y, got)
			}
		}
	}
}

func TestGukWardAnnouncedOnArrival(t *testing.T) {
	r := gukWardRigWithPlayers(t, "heirloom", 4)
	r.group(r.ps[0], r.ps[1], r.ps[2])
	in := enterGukWard(t, r, 0)
	if why, ok := r.w.DungeonEnter(r.ss[3], "guk", r.now); !ok {
		t.Fatal(why)
	}
	r.land()
	want := in.gukWard.name + " sustains the ward protecting the Froglok King. Defeat the caster to open the throne room."
	check := func(player, count int) {
		t.Helper()
		var lines []string
		for _, m := range r.ss[player].Queue().GetPending() {
			if opOfMsg(m.Data()) == protocol.OpcodeColoredChat {
				if line := chatText(m.Data()); strings.Contains(line, "sustains the ward") {
					lines = append(lines, line)
				}
			}
		}
		if len(lines) != count || count == 1 && lines[0] != want {
			t.Fatalf("player %d received %v, expected %d copies of %q", player, lines, count, want)
		}
	}
	r.ss[0].HoldStateChannels(time.Minute)
	r.tick(time.Second)
	check(0, 0)
	r.ss[0].ConsumeWorldLoadPending()
	r.tick(time.Second)
	check(0, 1)
	check(3, 0)
	if enterGukWard(t, r, 1) != in {
		t.Fatal("group member entered a different copy")
	}
	r.tick(time.Second)
	check(0, 0)
	check(1, 1)
	r.w.killNPC(r.w.NPCs[in.gukWard.caster])
	if enterGukWard(t, r, 2) != in {
		t.Fatal("late arrival entered a different copy")
	}
	r.tick(time.Second)
	check(2, 0)
}

func TestGukKingPoisonCadence(t *testing.T) {
	r := gukWardRig(t, "heirloom")
	in := enterGukWard(t, r, 0)
	r.w.removeGukWardLocked(in)
	king := r.copies(in.id)["froglok king"]
	venom := &CastSpell{SpellID: 905023, Name: "Pestilent Breath", Area: SpellArea{Centre: AreaOnTarget}}
	king.tmpl = &ClassTemplate{abilities: []templateAbility{{
		TemplateAbility: database.TemplateAbility{Kind: database.AbilityAoE, SpellID: venom.SpellID},
		pinned:          venom, first: 15 * time.Second, every: 30 * time.Second,
	}}}
	// Drive a real turn through each possible roll, including the first one.
	prev := templateIntn
	t.Cleanup(func() { templateIntn = prev })
	roll := 0
	templateIntn = func(n int) int {
		if n != 3 {
			return 0
		}
		v := roll
		roll = (roll + 1) % 3
		return v
	}
	now := r.now
	target := r.ps[0].ServerID
	r.w.templateTurnLocked(king, target, now)
	for i := 0; i < 6; i++ {
		next := now.Add(time.Duration(5+i%3) * time.Second)
		r.w.templateTurnLocked(king, target, next.Add(-time.Millisecond))
		if len(r.w.npcCasts) != i {
			t.Fatal("early venom cast", i)
		}
		r.w.templateTurnLocked(king, target, next)
		if len(r.w.npcCasts) != i+1 || r.w.npcCasts[i].spell.Name != "Venom of the Drowned Crown" {
			t.Fatal("missing venom cast", i)
		}
		now = next
	}
	public := &NPC{CopyOf: king.CopyOf, tmpl: king.tmpl}
	f := public.fight()
	f.begin(public, now)
	a := &public.tmpl.abilities[0]
	if !f.next[0].Equal(now.Add(15*time.Second)) || public.castInterval(a, a.every) != 30*time.Second {
		t.Fatal("public king inherited test timing")
	}
}

func TestGukKingVenomDamageSplit(t *testing.T) {
	r := gukWardRig(t, "heirloom")
	r.group(r.ps...)
	in := enterGukWard(t, r, 0)
	if enterGukWard(t, r, 1) != in {
		t.Fatal("group did not enter together")
	}
	r.w.removeGukWardLocked(in)
	king := r.copies(in.id)["froglok king"]
	p, q := r.ps[0], r.ps[1]
	for _, target := range r.ps {
		r.w.putAtLocked(target, king.World, king.X+1, king.Y, king.Z)
	}
	q.PoisonR = 175
	pet := &NPC{ServerID: r.w.allocFreeIDLocked(), Owner: p.ServerID, World: king.World, Instance: in.id,
		X: king.X + 2, Y: king.Y, Z: king.Z, HP: 5000, MaxHP: 5000}
	pet.merc = &mercState{npc: pet, owner: p, body: &Player{PoisonR: 175}}
	pet.merc.body.Mods.Slash = 50
	r.w.putNPCLocked(pet)
	r.w.SpatialIndex.Insert(pet.ServerID, pet.X, pet.Z)

	for _, tc := range []struct {
		test                                 bool
		id, slashResist, first, second, merc int
	}{
		{true, 905023, 0, 1000, 650, 500},
		{true, 905023, 50, 850, 650, 500},
		{true, 905024, 0, 500, 500, 500},
		{false, 905023, 0, 500, 500, 500},
	} {
		king.gukTest = tc.test
		p.Mods.Slash = tc.slashResist
		spell := &CastSpell{SpellID: tc.id, Name: "Test breath", Area: SpellArea{Centre: AreaOnTarget, Radius: 10},
			Def: SpellDef{Effects: []SpellEffect{{Kind: EffectHP, Amount: -500, AmountMax: -500}}}, unresistable: true}
		king.tmpl = &ClassTemplate{abilities: []templateAbility{{TemplateAbility: database.TemplateAbility{Kind: database.AbilityAoE, SpellID: tc.id}, pinned: spell}}}
		beforeP, beforeQ, beforePet := p.HP, q.HP, pet.HP
		if !r.w.templateCastLocked(king, 0, p.ServerID, r.now) {
			t.Fatal("King failed to cast")
		}
		c := r.w.npcCasts[len(r.w.npcCasts)-1]
		r.w.templateLandLocked(c, c.lands)
		if a, b, d := beforeP-p.HP, beforeQ-q.HP, beforePet-pet.HP; a != tc.first || b != tc.second || d != tc.merc {
			t.Fatalf("test king %v spell %d: primary %d, secondary %d, merc %d; want %d, %d, %d", tc.test, tc.id, a, b, d, tc.first, tc.second, tc.merc)
		}
		r.now = r.now.Add(time.Minute)
	}
}
