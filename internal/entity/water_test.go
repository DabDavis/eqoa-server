package entity

import (
	"testing"
	"time"

	"github.com/eqoa/server/internal/database"
	"github.com/eqoa/server/internal/session"
)

// beach is a shore along x: land at height 60 up to x 1990, a beach falling
// 1 a unit to the sea floor at 40 from x 2010; the water lies below 50
// everywhere (seaWater), so the beach goes under at x 2000.5.
type beach struct{}

func beachFloor(x float32) float32 {
	switch {
	case x < 1990:
		return 60
	case x > 2010:
		return 40
	}
	return 60 - (x - 1990)
}

func (beach) Floor(_ uint8, x, y, _ float32) (float32, bool) {
	f := beachFloor(x)
	return f, f <= y+2
}

type seaWater struct{}

func (seaWater) Flags(_ uint8, _, y, _ float32) (uint32, bool) {
	if y < 50 {
		return envWater, true
	}
	return 0, true
}

// beachWorld is a roam world on the beach, its water known (or not), its
// viewer standing on the shore.
func beachWorld(t *testing.T, water bool) *World {
	t.Helper()
	w := roamWorld(t)
	w.SetGround(beach{})
	if water {
		w.SetEnv(seaWater{})
	}
	p := w.Players[1]
	p.X, p.Y, p.Z = 1990, 60, 1000
	w.SpatialIndex.Update(p.ServerID, 1000, 1000, p.X, p.Z)
	return w
}

// legs is where a creature's next legs end, n of them, from where it stands.
func legs(w *World, npc *NPC, n int) [][2]float32 {
	w.mu.Lock()
	defer w.mu.Unlock()
	var out [][2]float32
	for i := 0; i < n; i++ {
		x, z := w.roamPointLocked(npc)
		if x != npc.X || z != npc.Z {
			out = append(out, [2]float32{x, z})
		}
	}
	return out
}

// A creature of the land wanders up to the water's edge but never into the
// water; told it goes in and out of the water (npcmove's "both"), it does.
// The control: with no water known, its legs go into the sea.
func TestALandCreatureNeverWandersIntoTheWater(t *testing.T) {
	into := func(w *World, npc *NPC) (in, total int) {
		for _, l := range legs(w, npc, 300) {
			total++
			if beachFloor(l[0])+bodyAbove < 50 {
				in++
			}
		}
		return in, total
	}
	w := beachWorld(t, true)
	orc := addNPC(w, 100, "orc pawn", 1985, 1000, creatureModel, 0)
	orc.Y, orc.SpawnY = 60, 60
	if in, total := into(w, orc); in != 0 || total < 100 {
		t.Errorf("a land creature: %d of %d legs into the water, want none of a hundred and more", in, total)
	}
	w.SetMoveRules(map[string]database.NPCMoveRule{"orc pawn": {Roam: true, Water: keepsToBoth}})
	if in, _ := into(w, orc); in == 0 {
		t.Error("told it goes in and out of the water, no leg went in")
	}
	w = beachWorld(t, false)
	orc = addNPC(w, 100, "orc pawn", 1985, 1000, creatureModel, 0)
	orc.Y, orc.SpawnY = 60, 60
	if in, _ := into(w, orc); in == 0 {
		t.Error("with no water known no leg went in: the test proves nothing")
	}
}

// A creature that spawned in the water keeps to it, wandering; told it
// keeps to the land too (npcmove's "both"), it comes out.
func TestACreatureOfTheWaterKeepsToIt(t *testing.T) {
	w := beachWorld(t, true)
	shark := addNPC(w, 100, "mako shark", 2030, 1000, creatureModel, 0)
	shark.Y, shark.SpawnY = 40, 40
	ls := legs(w, shark, 300)
	out := 0
	for _, l := range ls {
		if beachFloor(l[0])+bodyAbove >= 50 {
			out++
		}
	}
	if out != 0 || len(ls) < 100 {
		t.Errorf("a creature of the water: %d of %d legs out of it, want none of a hundred and more", out, len(ls))
	}
	w.SetMoveRules(map[string]database.NPCMoveRule{"mako shark": {Roam: true, Water: keepsToBoth}})
	out = 0
	for _, l := range legs(w, shark, 300) {
		if beachFloor(l[0])+bodyAbove >= 50 {
			out++
		}
	}
	if out == 0 {
		t.Error("told it goes in and out of the water, no leg came out")
	}
}

// No damage crosses the water's edge: a harmful cast at a creature in the
// water from the shore is refused (and one from the water at the shore),
// and a creature's melee on a player across it does nothing; on the same
// side both land.
func TestNoDamageCrossesTheWatersEdge(t *testing.T) {
	w := beachWorld(t, true)
	w.SessionManager = session.NewManager() // npcAttackPlayer looks the player's session up
	p := w.Players[1]
	p.HP, p.MaxHP = 500, 500
	croc := addNPC(w, 100, "crocodile", 2030, 1000, creatureModel, 0)
	croc.Y, croc.SpawnY = 40, 40
	w.mu.Lock()
	defer w.mu.Unlock()
	if got := w.waterRefusalLocked(p, []EntityID{croc.ServerID}); got != castTargetInWater {
		t.Errorf("from the shore at a creature in the water: %q, want %q", got, castTargetInWater)
	}
	w.npcAttackPlayer(croc, p.ServerID, time.Now())
	if p.HP != 500 {
		t.Errorf("a creature in the water hit a player on the shore: %d of 500 left", p.HP)
	}
	p.X, p.Y = 2025, 40 // in the water with it
	if got := w.waterRefusalLocked(p, []EntityID{croc.ServerID}); got != "" {
		t.Errorf("both in the water: %q, want no refusal", got)
	}
	w.npcAttackPlayer(croc, p.ServerID, time.Now())
	if p.HP == 500 {
		t.Error("both in the water, the creature's hit did nothing: the test proves nothing")
	}
	croc.X, croc.Y = 1985, 60 // out on the land; the player still in the water
	if got := w.waterRefusalLocked(p, []EntityID{croc.ServerID}); got != castTargetOutWater {
		t.Errorf("from the water at a creature on the shore: %q, want %q", got, castTargetOutWater)
	}
}

// A creature of the water chasing a player onto the shore stops at the
// water's edge; one that goes in and out of the water follows.
func TestACreatureOfTheWaterStopsAtItsEdge(t *testing.T) {
	chase := func(rule *database.NPCMoveRule) *NPC {
		w := beachWorld(t, true)
		if rule != nil {
			w.SetMoveRules(map[string]database.NPCMoveRule{"mako shark": *rule})
		}
		shark := addNPC(w, 100, "mako shark", 2030, 1000, creatureModel, 0)
		shark.Y, shark.SpawnY = 40, 40
		p := w.Players[1]
		now := time.Now()
		w.mu.Lock()
		defer w.mu.Unlock()
		shark.chase.on, shark.chase.fromX, shark.chase.fromZ = true, shark.X, shark.Z
		for i := 0; i < 60; i++ {
			now = now.Add(100 * time.Millisecond)
			shark.chase.last = now.Add(-100 * time.Millisecond)
			w.chaseLocked(shark, p.X, p.Y, p.Z, 0, 0, now)
		}
		return shark
	}
	shark := chase(nil)
	if beachFloor(shark.X)+bodyAbove >= 50 || shark.X > 2010 {
		t.Errorf("the shark stood at x %.2f (floor %.2f): want it at the water's edge, in the water", shark.X, beachFloor(shark.X))
	}
	both := chase(&database.NPCMoveRule{Roam: true, Water: keepsToBoth})
	if both.X > 1995 {
		t.Errorf("told it goes in and out of the water it stopped at x %.2f, want it out on the shore", both.X)
	}
}

// A crocodile recorded 1.68 above the sand (F3 20261026-021425) stands on
// the ground as it moves; one 3 above it (a dock the ground leaves out)
// does not wander, keeps its height near its spawn and stands on the terrain
// beyond (platformReach). The control: the 1.5 the rule was put the first off
// the ground.
func TestACreatureRecordedALittleHighWalksOnTheGround(t *testing.T) {
	w := beachWorld(t, true)
	croc := addNPC(w, 100, "crocodile", 1900, 1000, creatureModel, 0)
	croc.Y, croc.SpawnY = 61.68, 61.68
	dock := addNPC(w, 101, "dock rat", 1900, 1020, creatureModel, 0)
	dock.Y, dock.SpawnY = 63, 63
	w.mu.Lock()
	if !w.wanders(croc) || w.wanders(dock) {
		t.Errorf("wanders: the crocodile %v, want true; the dock's %v, want false", w.wanders(croc), w.wanders(dock))
	}
	for i := 0; i < 20; i++ {
		w.stepNPCToward(croc, croc.SpawnX-30, croc.SpawnZ, NPCWalkSpeed, 0.1)
	}
	if croc.Y != 60 {
		t.Errorf("the crocodile walked at %.2f, want the floor's 60", croc.Y)
	}
	for i := 0; i < 16; i++ { // 8 off its spawn
		w.stepNPCToward(dock, dock.SpawnX-8, dock.SpawnZ, NPCWalkSpeed, 0.1)
	}
	if dock.Y != 63 {
		t.Errorf("8 off its spawn the dock's creature stood at %.2f, want its 63", dock.Y)
	}
	for i := 0; i < 16; i++ { // 16 off it
		w.stepNPCToward(dock, dock.SpawnX-16, dock.SpawnZ, NPCWalkSpeed, 0.1)
	}
	if dock.Y != 60 {
		t.Errorf("16 off its spawn the dock's creature stood at %.2f, want the terrain's 60", dock.Y)
	}
	w.mu.Unlock()
	if 61.68-beachFloor(1900) <= 1.5 {
		t.Error("the crocodile is no more than 1.5 above the ground: the test proves nothing")
	}
}

// A wander leg never crosses a cliff the creature would fall off, nor goes
// where there is no floor; a gentle slope it walks.
func TestALegNeverCrossesACliff(t *testing.T) {
	w := roamWorld(t)
	w.SetGround(cliff{})
	beetle := addNPC(w, 100, "beetle", 1000, 1000, creatureModel, 0)
	ls := legs(w, beetle, 300)
	for _, l := range ls {
		if l[0] >= 1010 {
			t.Fatalf("a leg to x %.2f crossed the cliff at 1010", l[0])
		}
	}
	if len(ls) < 100 {
		t.Errorf("only %d legs found", len(ls))
	}
	w.SetGround(slopeGround{})
	beetle.Y, beetle.SpawnY = 100, 100
	beetle.groundKnown = false
	crossed := 0
	for _, l := range legs(w, beetle, 300) {
		if l[0] >= 1010 {
			crossed++
		}
	}
	if crossed == 0 {
		t.Error("no leg up the gentle slope past x 1010: the test proves nothing")
	}
}

// cliff is flat ground at 0 that falls to -10 at x 1010.
type cliff struct{}

func (cliff) Floor(_ uint8, x, y, _ float32) (float32, bool) {
	f := float32(0)
	if x >= 1010 {
		f = -10
	}
	return f, f <= y+2
}

// npcmove's roam 0 stands a creature on its spawn that its kind would walk
// (a Giant Rat), 1 walks one its kind would stand (a GM's Hexbones, not
// wildlife), -1 leaves it to its kind; its own radius is its wander's.
func TestNPCMoveStandsACreature(t *testing.T) {
	w := roamWorld(t)
	rat := addNPC(w, 100, "Giant Rat", 1005, 1000, creatureModel, 0)
	hex := addNPC(w, 102, "Hexbone", 1006, 1000, creatureModel, 0)
	w.mu.Lock()
	ratWanders, hexWanders := w.wanders(rat), w.wanders(hex)
	w.mu.Unlock()
	if !ratWanders || hexWanders {
		t.Fatalf("with no rows: the rat wanders %v (wildlife), the Hexbone %v: the test proves nothing", ratWanders, hexWanders)
	}
	w.SetMoveRules(map[string]database.NPCMoveRule{"giant rat": {Roam: false}, "hexbone": {Roam: true}, "beetle": {Roam: true, Radius: 5}})
	beetle := addNPC(w, 101, "beetle", 1005, 1010, creatureModel, 0)
	w.mu.Lock()
	if w.wanders(rat) {
		t.Error("a Giant Rat told roam 0 wanders")
	}
	if !w.wanders(hex) {
		t.Error("a Hexbone told roam 1 stands")
	}
	for i := 0; i < 50; i++ {
		x, z := w.roamPointLocked(beetle)
		if d := distXZ(x, z, beetle.SpawnX, beetle.SpawnZ); d > 5.001 {
			t.Fatalf("a leg %.2f off the spawn of a creature told radius 5", d)
		}
	}
	w.mu.Unlock()
	w.SetMoveRules(map[string]database.NPCMoveRule{"giant rat": {ByKind: true}, "hexbone": {ByKind: true, Water: keepsToLand}})
	w.mu.Lock()
	defer w.mu.Unlock()
	if !w.wanders(rat) || w.wanders(hex) {
		t.Errorf("rows of roam -1 (as its kind): the rat wanders %v, the Hexbone %v", w.wanders(rat), w.wanders(hex))
	}
}

// A creature of the land taken into deep water (a chase, its way home, a
// path) swims at the surface (the user, 2026-11-01: "also pets should swim
// if in water, also npcs, not just players"), its feet swimDepth under it,
// swimming while it moves and treading water when it stops; at the edge,
// where it can wade, it walks the bed. The controls: with no water known it
// walks the sea floor; a creature of the water keeps its depth and its walk.
func TestACreatureOfTheLandSwimsInDeepWater(t *testing.T) {
	const surface = 50
	run := func(w *World, npc *NPC, water bool) (swimAt, wadeAt int, worst float32) {
		w.mu.Lock()
		defer w.mu.Unlock()
		for i := 0; i < 400; i++ {
			arrived := w.stepNPCToward(npc, 2030, 1000, 5, 0.1)
			floor := beachFloor(npc.X)
			switch {
			case !water:
			case surface-floor > swimDepth+0.1:
				swimAt++
				if d := npc.Y - (surface - swimDepth); d > worst || -d > worst {
					worst = max(d, -d)
				}
				if !arrived && npc.Loco != LocoSwim {
					t.Fatalf("at x %.1f, %.1f deep: animation %d, want the swim's %d", npc.X, surface-floor, npc.Loco, LocoSwim)
				}
			case surface-floor < swimDepth-0.1 && floor < surface:
				wadeAt++
				if npc.Y != floor || npc.Loco == LocoSwim {
					t.Fatalf("wading at x %.1f: y %.2f animation %d, want the bed %.2f walking", npc.X, npc.Y, npc.Loco, floor)
				}
			}
			if arrived {
				break
			}
		}
		return swimAt, wadeAt, worst
	}
	w := beachWorld(t, true)
	orc := addNPC(w, 100, "orc pawn", 1985, 1000, creatureModel, 0)
	orc.Y, orc.SpawnY = 60, 60
	swimAt, wadeAt, worst := run(w, orc, true)
	if swimAt < 50 || wadeAt == 0 || worst > 0.06 {
		t.Errorf("into the sea: %d steps swimming (%.2f off the surface at worst), %d wading", swimAt, worst, wadeAt)
	}
	if orc.Loco != LocoTread || !orc.swimming {
		t.Errorf("stopped in the sea: animation %d (swimming %v), want treading water %d", orc.Loco, orc.swimming, LocoTread)
	}
	w.mu.Lock()
	for i := 0; i < 200 && !w.stepNPCToward(orc, 1980, 1000, 5, 0.1); i++ { // back out onto the land
	}
	w.mu.Unlock()
	if orc.swimming || orc.Y != 60 || orc.Loco != LocoStand {
		t.Errorf("back on the land: y %.1f, swimming %v, animation %d", orc.Y, orc.swimming, orc.Loco)
	}

	w = beachWorld(t, false) // the control: no water known
	orc = addNPC(w, 100, "orc pawn", 1985, 1000, creatureModel, 0)
	orc.Y, orc.SpawnY = 60, 60
	if run(w, orc, false); orc.Y != 40 || orc.swimming {
		t.Errorf("no water known: it ended at y %.1f (swimming %v), want the sea floor, 40", orc.Y, orc.swimming)
	}

	w = beachWorld(t, true) // the control: a creature of the water
	shark := addNPC(w, 101, "mako shark", 2020, 1000, creatureModel, 0)
	shark.Y, shark.SpawnY = 40, 40
	w.mu.Lock()
	w.stepNPCToward(shark, 2030, 1000, 5, 0.5)
	w.mu.Unlock()
	if shark.Y != 40 || shark.swimming || shark.Loco != LocoWalk {
		t.Errorf("a creature of the water: y %.1f, swimming %v, animation %d; want its own depth, 40, walking", shark.Y, shark.swimming, shark.Loco)
	}
}

// A pet summoned on the shore swims after its owner into deep water.
func TestAPetSwimsAfterItsOwner(t *testing.T) {
	r := newPetRig(t)
	r.w.SetGround(beach{})
	r.w.SetEnv(seaWater{})
	r.p.X, r.p.Y, r.p.Z = 1985, 60, 1000
	pet, _ := r.summon(t, fireElemental(), 0)
	r.p.X, r.p.Y = 2030, 50-swimDepth // the owner swims out
	swam := false
	for ms := 100; ms <= 20_000; ms += 100 {
		r.w.mu.Lock()
		r.w.petSystem(r.at(time.Duration(ms) * time.Millisecond))
		r.w.mu.Unlock()
		if pet.X > 2005 && pet.Loco != LocoStand && pet.Loco != LocoTread {
			if d := pet.Y - (50 - swimDepth); d > 0.06 || d < -0.06 || pet.Loco != LocoSwim {
				t.Fatalf("at x %.1f: y %.2f, animation %d; want the surface's %.1f, swimming", pet.X, pet.Y, pet.Loco, 50-swimDepth)
			}
			swam = true
		}
	}
	if d := pet.Y - (50 - swimDepth); !swam || pet.X < 2020 || d > 0.06 || d < -0.06 || pet.Loco != LocoTread {
		t.Errorf("the pet ended at x %.1f y %.2f, animation %d (swam %v); want beside its owner, treading water", pet.X, pet.Y, pet.Loco, swam)
	}
}

// A pet carried by a teleport takes the water where it lands, not where it was: one carried out of the sea treaded water
// in the air until it next stepped (petition 8642: "the pet continues to emote swimming graphic in mid air after you
// portal to your destination").
func TestAPetCarriedByATeleportTakesItsNewWater(t *testing.T) {
	r := newPetRig(t)
	r.w.SetGround(beach{})
	r.w.SetEnv(seaWater{})
	r.p.X, r.p.Y, r.p.Z = 1985, 60, 1000
	pet, _ := r.summon(t, fireElemental(), 0)
	step := func(ms int) {
		r.w.mu.Lock()
		defer r.w.mu.Unlock()
		r.w.petSystem(r.at(time.Duration(ms) * time.Millisecond))
	}
	r.p.X, r.p.Y = 2030, 50-swimDepth // out into the sea
	for ms := 100; ms <= 20_000; ms += 100 {
		step(ms)
	}
	if !pet.swimming || pet.Loco != LocoTread {
		t.Fatalf("before the trip: swimming %v, animation %d; want treading water", pet.swimming, pet.Loco)
	}
	r.p.X, r.p.Y = 1700, 60 // home, on dry land
	step(20_100)
	if pet.X > 1800 || pet.swimming || pet.Loco != LocoStand {
		t.Errorf("carried home: x %.1f, swimming %v, animation %d; want there, standing", pet.X, pet.swimming, pet.Loco)
	}
	r.p.X, r.p.Y = 2100, 50-swimDepth // and carried back into the sea
	step(20_200)
	if d := pet.Y - (50 - swimDepth); pet.X < 2000 || !pet.swimming || pet.Loco != LocoTread || d > 0.06 || d < -0.06 {
		t.Errorf("carried into the sea: x %.1f y %.2f, swimming %v, animation %d; want there, treading water", pet.X, pet.Y, pet.swimming, pet.Loco)
	}
}

// slimeLake is a world whose lake below 50 is slime, as the Plane of Disease's.
type slimeLake struct{}

func (slimeLake) Flags(_ uint8, _, y, _ float32) (uint32, bool) {
	if y < 50 {
		return envSlime, true
	}
	return 0, true
}

// Slime is swum in as water is (2026-11-13: the Plane of Disease's lake is
// all slime, and its piranhas, keeping to the water, stood on their spawns as
// "off the ground"): a creature spawned in it is of the water, and a point in
// it is in the water.
func TestSlimeIsWaterToSwimIn(t *testing.T) {
	w := NewWorld()
	w.SetEnv(slimeLake{})
	fish := &NPC{ServerID: 1, Name: "plague piranha", World: 5, X: 10, Y: 40, Z: 10, SpawnX: 10, SpawnY: 40, SpawnZ: 10}
	w.mu.Lock()
	defer w.mu.Unlock()
	if !w.spawnInWaterLocked(fish) || !w.npcInWaterLocked(fish) {
		t.Fatal("a fish in the slime lake is not in the water")
	}
	if w.keepsToLocked(fish) != keepsToWater {
		t.Fatalf("a fish spawned in slime keeps to %q, want the water", w.keepsToLocked(fish))
	}
	fish.SpawnY, fish.Y = 60, 60
	if w.spawnInWaterLocked(fish) {
		t.Fatal("the control: above the slime is in the water")
	}
}

// slimePit is the Plane of Disease's slime as the disc has it: the pool's
// surface a flat floor at 50 from x 2010, a bank rising off it half a unit a
// unit to the shore at 70 (x 1970), and the zone leaf flagged slime reaching
// over the surface to 65, over the bank's foot too (to x 1981); slimeWater
// is the same leaf flagged water, the control.
type slimePit struct{}

func pitFloor(x float32) float32 {
	switch {
	case x >= 2010:
		return 50
	case x <= 1970:
		return 70
	}
	return 50 + (2010-x)/2
}

func (slimePit) Floor(_ uint8, x, y, _ float32) (float32, bool) {
	f := pitFloor(x)
	return f, f <= y+2
}

type slimeLeaf struct{ flag uint32 }

func (s slimeLeaf) Flags(_ uint8, _, y, _ float32) (uint32, bool) {
	if y < 65 {
		return s.flag, true
	}
	return 0, true
}

func pitWorld(t *testing.T, flag uint32) *World {
	t.Helper()
	w := roamWorld(t)
	w.SetGround(slimePit{})
	w.SetEnv(slimeLeaf{flag})
	p := w.Players[1]
	p.X, p.Y, p.Z = 1990, pitFloor(1990), 1000
	w.SpatialIndex.Update(p.ServerID, 1000, 1000, p.X, p.Z)
	return w
}

// A creature of the water in the slime keeps to the slime's surface it
// spawned on: no wander leg up the bank, though the slime's leaf reaches
// over the bank's foot (the owner, 2026-11-14: "the Fish seem to get out of
// the water very easy here"). The control: the same leaf as water, where the
// fish swims its depths and goes up the bank as far as the water is.
func TestAFishInTheSlimeKeepsToItsSurface(t *testing.T) {
	up := func(flag uint32) (bank, total int) {
		w := pitWorld(t, flag)
		fish := addNPC(w, 100, "plague piranha", 2015, 1000, creatureModel, 0)
		fish.Y, fish.SpawnY = 50, 50
		for _, l := range legs(w, fish, 300) {
			total++
			if pitFloor(l[0]) > 50+slimeLevel {
				bank++
			}
		}
		return bank, total
	}
	if bank, total := up(envSlime); bank != 0 || total < 100 {
		t.Errorf("in the slime: %d of %d legs up the bank, want none of a hundred and more", bank, total)
	}
	if bank, _ := up(envWater); bank == 0 {
		t.Error("in the water no leg went up the bank: the test proves nothing")
	}
}

// A creature of the water in the slime chasing a player on the bank stops at
// the bank's foot, on the slime's surface; in the water (the control) it
// goes up the bank in the water after him.
func TestAFishInTheSlimeStopsAtTheBank(t *testing.T) {
	chase := func(flag uint32) *NPC {
		w := pitWorld(t, flag)
		fish := addNPC(w, 100, "plague piranha", 2030, 1000, creatureModel, 0)
		fish.Y, fish.SpawnY = 50, 50
		p := w.Players[1]
		p.X, p.Y = 1995, pitFloor(1995) // 57.5: on the bank, in the leaf
		now := time.Now()
		w.mu.Lock()
		defer w.mu.Unlock()
		fish.chase.on, fish.chase.fromX, fish.chase.fromZ = true, fish.X, fish.Z
		for i := 0; i < 80; i++ {
			now = now.Add(100 * time.Millisecond)
			fish.chase.last = now.Add(-100 * time.Millisecond)
			w.chaseLocked(fish, p.X, p.Y, p.Z, 0, 0, now)
		}
		return fish
	}
	if f := chase(envSlime); f.Y > 50+slimeLevel || f.X < 2008 || f.X > 2020 {
		t.Errorf("in the slime the fish stood at x %.2f y %.2f: want it at the bank's foot on the surface (50)", f.X, f.Y)
	}
	if f := chase(envWater); f.Y <= 50+slimeLevel {
		t.Errorf("in the water the fish stood at x %.2f y %.2f: want it up the bank, the test proves nothing", f.X, f.Y)
	}
}

// A creature of the water placed in the slime's leaf over its surface (a
// GM's place, CLIENT floating his body at the leaf's top) is set on the
// surface, and wanders it; in the water (the control) it keeps its depth.
func TestAFishPlacedOverTheSlimeIsSetOnIt(t *testing.T) {
	w := pitWorld(t, envSlime)
	fish := addNPC(w, 100, "plague piranha", 2030, 1000, creatureModel, 0)
	fish.Y, fish.SpawnY = 63.8, 63.8
	w.mu.Lock()
	on := w.spawnOnGroundLocked(fish)
	w.mu.Unlock()
	if !on || fish.SpawnY != 50 || fish.Y != 50 {
		t.Errorf("placed over the slime: on the ground %v, spawn at %.2f, at %.2f; want on its surface at 50", on, fish.SpawnY, fish.Y)
	}
	if ls := legs(w, fish, 100); len(ls) < 30 {
		t.Errorf("set on the slime it found %d legs, want it to wander", len(ls))
	}
	w = pitWorld(t, envWater)
	fish = addNPC(w, 100, "plague piranha", 2030, 1000, creatureModel, 0)
	fish.Y, fish.SpawnY = 63.8, 63.8
	w.mu.Lock()
	on = w.spawnOnGroundLocked(fish)
	w.mu.Unlock()
	if on || fish.SpawnY != 63.8 {
		t.Errorf("placed in the water: on the ground %v, spawn at %.2f; want it at its depth", on, fish.SpawnY)
	}
}

// One left up the bank in the slime's leaf (spawned on the surface, taken
// there before this rule) comes down to the surface: its legs go down the
// bank, never up it nor out of the leaf.
func TestAFishUpTheBankComesDown(t *testing.T) {
	w := pitWorld(t, envSlime)
	fish := addNPC(w, 100, "plague piranha", 2030, 1000, creatureModel, 0)
	fish.Y, fish.SpawnY = 50, 50
	w.mu.Lock()
	w.spawnOnGroundLocked(fish)
	fish.X, fish.Y = 1990, pitFloor(1990) // 60, up the bank
	w.mu.Unlock()
	ls := legs(w, fish, 300)
	down := 0
	for _, l := range ls {
		if pitFloor(l[0]) > 60 {
			t.Fatalf("a leg to x %.2f went up the bank (floor %.2f)", l[0], pitFloor(l[0]))
		}
		if pitFloor(l[0]) <= 50+slimeLevel {
			down++
		}
	}
	if down == 0 {
		t.Errorf("of %d legs none came down to the surface", len(ls))
	}
}

// A player wading in shallow water (water at its feet, not half a unit up)
// is on neither side of the edge: its attack on a creature in deeper water
// is not refused (Heirloom petition 2145, Guk: "'your target is in
// the water' even if im in the water or the water is very low"). The
// control: a player just out of it, dry at its feet, still is refused.
func TestAWadingPlayerIsNotAcrossTheWatersEdge(t *testing.T) {
	w := beachWorld(t, true)
	p := w.Players[1]
	croc := addNPC(w, 100, "crocodile", 2030, 1000, creatureModel, 0)
	croc.Y, croc.SpawnY = 40, 40
	w.mu.Lock()
	defer w.mu.Unlock()
	p.X, p.Y = 2000.3, 49.7 // the water to its ankles
	if got := w.waterRefusalLocked(p, []EntityID{croc.ServerID}); got != "" {
		t.Errorf("wading at a creature in the water: %q, want no refusal", got)
	}
	if w.apartLocked(p, croc) {
		t.Error("wading: apart from a creature in the water")
	}
	p.Y = 50.0 // dry at its feet
	if got := w.waterRefusalLocked(p, []EntityID{croc.ServerID}); got != castTargetInWater {
		t.Errorf("dry at the edge at a creature in the water: %q, want %q", got, castTargetInWater)
	}
}

// seaMud is seaWater's sea as mud (Geomancer's Citadel's pits).
type seaMud struct{}

func (seaMud) Flags(_ uint8, _, y, _ float32) (uint32, bool) {
	if y < 50 {
		return envMud, true
	}
	return 0, true
}

// Heirloom petition 2512 (2026-11-20): swimming in Geomancer's Citadel's mud, a player's harmful cast at a
// creature on the bank is refused as across the water's edge; the control: both in the mud, nothing is refused.
func TestMudIsOnTheFarSideOfTheEdge(t *testing.T) {
	w := beachWorld(t, false)
	w.SetEnv(seaMud{})
	p := w.Players[1]
	p.X, p.Y = 2025, 40 // in the mud
	croc := addNPC(w, 100, "mud crawler", 1985, 1000, creatureModel, 0)
	croc.Y, croc.SpawnY = 60, 60 // on the bank
	w.mu.Lock()
	defer w.mu.Unlock()
	if got := w.waterRefusalLocked(p, []EntityID{croc.ServerID}); got != castTargetOutWater {
		t.Errorf("from the mud at a creature on the bank: %q, want %q", got, castTargetOutWater)
	}
	croc.X, croc.Y = 2030, 40 // in the mud with it
	if got := w.waterRefusalLocked(p, []EntityID{croc.ServerID}); got != "" {
		t.Errorf("both in the mud: %q, want no refusal", got)
	}
}

// A creature that goes both ways (npcmove water "both": caimans, crocodiles)
// swims at the surface in deep water as one of the land does, never walking
// the sea floor (petition 5446). The control: one of the water keeps its depth.
func TestACreatureOfBothSwimsInDeepWater(t *testing.T) {
	const surface = 50
	for _, c := range []struct {
		water string
		swims bool
	}{{keepsToBoth, true}, {keepsToWater, false}} {
		w := beachWorld(t, true)
		w.SetMoveRules(map[string]database.NPCMoveRule{"young caiman": {Roam: true, Water: c.water}})
		cai := addNPC(w, 100, "young caiman", 1985, 1000, creatureModel, 0)
		cai.Y, cai.SpawnY = 60, 60
		deep := false
		w.mu.Lock()
		for i := 0; i < 400; i++ {
			arrived := w.stepNPCToward(cai, 2030, 1000, 5, 0.1)
			if surface-beachFloor(cai.X) > swimDepth+0.1 {
				deep = true
				if c.swims && (!cai.swimming || cai.Y < surface-swimDepth-0.06) {
					w.mu.Unlock()
					t.Fatalf("water %q at x %.1f: y %.2f swimming %v, want the surface", c.water, cai.X, cai.Y, cai.swimming)
				}
			}
			if arrived {
				break
			}
		}
		w.mu.Unlock()
		if !deep {
			t.Fatalf("water %q: never reached deep water (x %.1f)", c.water, cai.X)
		}
		if c.swims != cai.swimming {
			t.Errorf("water %q: swimming %v at the end, want %v (y %.2f)", c.water, cai.swimming, c.swims, cai.Y)
		}
	}
}

// steepShore is a sea floor at 26 east of x 2005 and the island's sand at 54 west of it, a face between (as Croc
// Island's south shore by Blackwater: the bed at 26-42, the sand at 52.8-54.1): seaWater's leaf (below 50) runs on
// under the sand.
type steepShore struct{}

func steepShoreFloor(x float32) float32 {
	if x > 2005 {
		return 26
	}
	return 54
}

func (steepShore) Floor(_ uint8, x, y, _ float32) (float32, bool) {
	f := steepShoreFloor(x)
	return f, f <= y+2
}

// Live petition 5582 (2026-11-24): "mako sharks on land at croc island by bbw". The island's sharks swim at the
// sea's surface (spawned at 50.1 over a bed at 26-42), and the sea's water leaf runs on under the island's beach:
// a point at a swimmer's height under the sand is in the water. A wander leg was judged there by its floor alone,
// and under the sand none is found below it (the sand is over it), so the leg went in, and the ground lifted the
// shark out onto the sand (groundnpc.go's liftOutLocked), stranded: seven of the island's in view stood on the sand
// at 52.8-54.1, the heights the lift gives, not fighting. Here a shark swimming at 45 over the bed at 26 by a
// steep shore wanders: no leg ends under the sand, and a chase's step there is no water ahead. The control: the
// point under the sand is in the water by the env alone.
func TestASwimmerNeverWandersUnderTheBeach(t *testing.T) {
	w := roamWorld(t)
	w.SetGround(steepShore{})
	w.SetEnv(seaWater{})
	shark := addNPC(w, 100, "mako shark", 2015, 1000, creatureModel, 0)
	shark.Y, shark.SpawnY = 45, 45 // under seaWater's surface (50)
	w.mu.Lock()
	if w.spawnOnGroundLocked(shark) || w.keepsToLocked(shark) != keepsToWater {
		t.Fatalf("the shark: on the ground %v, keeps to %q; want a swimmer of the water", w.spawnOnGroundLocked(shark), w.keepsToLocked(shark))
	}
	if !w.waterAtLocked(0, 1995, shark.Y+bodyAbove, 1000) || !w.inGroundLocked(0, 1995, shark.Y, 1000) {
		t.Fatal("the fixture: the water should run on under the sand")
	}
	if w.legLocked(shark, 1995, 1000, nil, legWhole) {
		t.Error("a wander leg under the sand is taken")
	}
	if w.waterAheadLocked(shark, 2004, 1000) {
		t.Error("a chase's step under the sand is taken as the water ahead")
	}
	if !w.legLocked(shark, 2030, 1000, nil, legWhole) || !w.waterAheadLocked(shark, 2010, 1000) {
		t.Error("the control: a leg and a step out to sea are refused")
	}
	w.mu.Unlock()
	ls := legs(w, shark, 300)
	under := 0
	for _, l := range ls {
		if l[0] <= 2005 {
			under++
		}
	}
	if under != 0 || len(ls) < 100 {
		t.Errorf("a swimmer: %d of %d legs under the sand, want none of a hundred and more", under, len(ls))
	}
}

// And one already up on the sand (lifted there before the fix, and kept there by a restart: keepnpc.go) is set back
// on its spawn at its next leg, rather than standing on the sand until it dies: no leg of the water's takes it back
// from there, and a walk home sloping down to its height runs into this steep shore. The control (the roam.go change
// undone): it stood at (1995, 54) for the 90 s.
func TestASwimmerOnTheSandGoesBackToItsSpawn(t *testing.T) {
	w := roamWorld(t)
	w.SetGround(steepShore{})
	w.SetEnv(seaWater{})
	shark := addNPC(w, 100, "mako shark", 2015, 1000, creatureModel, 0)
	shark.Y, shark.SpawnY = 45, 45
	shark.X, shark.Y = 1995, 54 // on the sand
	p := w.Players[1]
	p.X, p.Y = 1985, 54 // a viewer on the sand, so it wanders
	w.SpatialIndex.Update(p.ServerID, 1000, 1000, p.X, p.Z)
	start := time.Unix(1_800_000_000, 0)
	back := false
	run(w, start, 90*time.Second, func(now time.Time) {
		w.pathSystem(now)
		if distXZ(shark.X, shark.Z, shark.SpawnX, shark.SpawnZ) <= 0.5 && shark.Y == shark.SpawnY {
			back = true
		}
	})
	w.mu.Lock()
	defer w.mu.Unlock()
	if !back || !w.npcInWaterLocked(shark) {
		t.Errorf("the shark on the sand: never back on its spawn (now at %.1f, %.1f, %.1f), in the water %v",
			shark.X, shark.Y, shark.Z, w.npcInWaterLocked(shark))
	}
}

// Heirloom petition 4600 (2026-12-14, the Plane of Disease): "flying goo". A toxic pollutive slime that spawned
// swimming in its pool stood 18 over the floor, 60 from its spawn: a creature that spawned swimming kept its
// height and only ever rose with the floor, so one a fight had taken up a bank kept the bank's height over the
// lower ground past it, until its next wander leg set it back on its spawn. Here a shark swimming at 45 is taken
// up the beach onto the land at 60 and back down to the sand at 53, over the water's 50: it stands on the sand.
// The control (the groundnpc.go change undone): it hangs at 60, 7 over the sand.
func TestASwimmerOutOfItsWaterStandsOnTheFloor(t *testing.T) {
	w := roamWorld(t)
	w.SetGround(beach{})
	w.SetEnv(seaWater{})
	shark := addNPC(w, 100, "mako shark", 2015, 1000, creatureModel, 0)
	shark.Y, shark.SpawnY = 45, 45 // under seaWater's surface (50), over the bed at 40
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.spawnOnGroundLocked(shark) || !w.spawnInWaterLocked(shark) {
		t.Fatalf("the shark: on the ground %v, spawned in the water %v; want a swimmer", w.spawnOnGroundLocked(shark), w.spawnInWaterLocked(shark))
	}
	w.groundNPCLocked(shark)
	if shark.Y != 45 {
		t.Fatalf("the control: in its water the shark is at %.1f, want its own height 45", shark.Y)
	}
	for x := float32(2014); x >= 1985; x-- { // up the beach, a unit a step
		shark.X = x
		w.groundNPCLocked(shark)
	}
	if shark.Y != 60 {
		t.Fatalf("up on the land the shark is at %.1f, want the land's 60", shark.Y)
	}
	for x := float32(1986); x <= 1997; x++ { // and back down to the sand over the water
		shark.X = x
		w.groundNPCLocked(shark)
	}
	if shark.Y != beachFloor(1997) {
		t.Errorf("on the sand at x 1997 the shark is at %.1f, want the sand's %.1f", shark.Y, beachFloor(1997))
	}
}
