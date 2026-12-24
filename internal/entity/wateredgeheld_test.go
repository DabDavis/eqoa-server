package entity

import (
	"testing"
	"time"
)

// The water's edge for pets and mercs, and a creature of the water held at its
// edge (water.go; Heirloom, 2026-12-03, the owner: "megaladon was just killed
// without being able to hit the player, he had his merc hit it from the land
// (which shouldnt happen), and then he walked barely in water with mega floating
// above it and killed it without risk").

// eastSea is water east of x 1005, below 20: the merc rig's owner (at x 1000,
// y 0) stands on dry land, a creature 10 east of him in the sea.
type eastSea struct{}

func (eastSea) Flags(_ uint8, x, y, _ float32) (uint32, bool) {
	if x > 1005 && y < 20 {
		return envWater, true
	}
	return 0, true
}

// shelf is a sea (surface at 50: seaWater) whose bed rises from 40 east of
// x 2010 to a shelf 0.3 under the surface (49.7) from x 2000 to x 1980, then a
// bank up to the dry shore (60) west of x 1975: the Isle of Dread's shallows,
// where Megaladon swam up to the shelf's lip and stood 20 off a player wading on
// it (the real ground: TestRealSwimmerHeldByAWaderGivesUp).
type shelf struct{}

func shelfFloor(x float32) float32 {
	switch {
	case x > 2010:
		return 40
	case x >= 2000:
		return 49.7 - (x-2000)*0.97
	case x >= 1980:
		return 49.7
	case x <= 1975:
		return 60
	}
	return 49.7 + (1980-x)*2.06
}

func (shelf) Floor(_ uint8, x, y, _ float32) (float32, bool) {
	f := shelfFloor(x)
	return f, f <= y+2
}

// heldRay is a manta ray swimming at 45 over the shelf's sea chasing its player
// wading on the shelf at x px for secs seconds, as
// TestARayOffTheBedStopsAtTheWatersEdgeAndGoesHome's: the ray, how long it took
// to give up (0 none), and whether it was held at its edge then.
func heldRay(t *testing.T, px float32, secs int) (w *World, ray *NPC, gaveUp time.Duration, held bool) {
	t.Helper()
	w = beachWorld(t, true)
	w.SetGround(shelf{})
	ray = addNPC(w, 100, "manta rays", 2030, 1000, creatureModel, 0)
	ray.Y, ray.SpawnY = 45, 45
	p := w.Players[1]
	p.X, p.Y = px, shelfFloor(px)
	w.mu.Lock()
	defer w.mu.Unlock()
	start := time.Unix(1_800_000_000, 0)
	now := start
	ray.chase.on, ray.chase.fromX, ray.chase.fromY, ray.chase.fromZ = true, ray.X, ray.Y, ray.Z
	ray.CurrentEnemy = p.ServerID
	for i := 0; i < secs*10; i++ {
		now = now.Add(100 * time.Millisecond)
		w.TickCount++ // the chase's searches' share is a tick's (chaseroute.go)
		ray.chase.last = now.Add(-100 * time.Millisecond)
		_, give := w.chaseLocked(ray, p.X, p.Y, p.Z, 0, 0, now)
		held = ray.chase.edgeHeld
		if give {
			return w, ray, now.Sub(start), held
		}
	}
	return w, ray, 0, held
}

// A ray swims up the sea's bed to the shelf's lip (x 2000.5, where its body
// would leave the water) and a player wading on the shelf 15 back (his feet in
// the water, his middle out) is out of its reach. It stood at its edge for ever,
// as with a player in the water with it, unhit and unhitting, and his hits all
// landed. Now it is held there as by a player on the land: it gives up at
// chaseHeld, and while held nothing passes between them (his melee, his harmful
// spells: "Your target is in the water."). The control: a wader at the shelf's
// lip, in its reach, is fought and never given up on.
func TestACreatureOfTheWaterHeldByAWaderOutOfItsReachGivesUp(t *testing.T) {
	w, ray, gaveUp, held := heldRay(t, 1985, 40)
	p := w.Players[1]
	w.mu.Lock()
	wet, in := w.wetAtLocked(p.World, p.X, p.Y, p.Z), w.playerInWaterLocked(p)
	d := distXZ(ray.X, ray.Z, p.X, p.Z)
	w.mu.Unlock()
	if !wet || in {
		t.Fatalf("the wader: wet %v, in the water %v; want his feet in it, his middle out", wet, in)
	}
	if d <= npcReach(ray) {
		t.Fatalf("the ray stood %.2f off the wader, in its reach %.2f: the fixture's wader must be out of it", d, npcReach(ray))
	}
	t.Logf("the ray stood at (%.2f, %.2f), %.2f off the wader (reach %.2f); gave up after %v", ray.X, ray.Y, d, npcReach(ray), gaveUp)
	if gaveUp < chaseHeld || gaveUp > chaseHeld+10*time.Second {
		t.Errorf("held at its edge by a wader out of its reach, the ray gave up after %v; want chaseHeld (%v) after its swim there", gaveUp, chaseHeld)
	}
	if !held {
		t.Error("the ray was not held at its edge when it gave up")
	}

	// held at its edge, in its fight: nothing passes either way
	w.mu.Lock()
	ray.chase.edgeHeld, ray.CurrentEnemy = true, p.ServerID
	apart := w.apartLocked(p, ray)
	refusal := w.waterRefusalLocked(p, []EntityID{ray.ServerID})
	// its fight over and home: the hold goes with it
	ray.CurrentEnemy, ray.chase.returning = 0, false
	apartAfter := w.apartLocked(p, ray)
	w.mu.Unlock()
	if !apart {
		t.Error("held at its edge, the ray and the wader out of its reach were not apart: his melee lands")
	}
	if refusal != castTargetInWater {
		t.Errorf("a harmful spell at the held ray from the wader: refusal %q, want %q", refusal, castTargetInWater)
	}
	if apartAfter {
		t.Error("the ray out of its fight, still apart from the wader: a new pull would be lost")
	}

	// the control: a wader at the shelf's lip, in its reach
	w, ray, gaveUp, held = heldRay(t, 1999, 30)
	p = w.Players[1]
	w.mu.Lock()
	apart = w.apartLocked(p, ray)
	w.mu.Unlock()
	if gaveUp != 0 || held || apart || distXZ(ray.X, ray.Z, p.X, p.Z) > npcReach(ray) {
		t.Errorf("a ray that reaches the wader: at x %.2f, gave up after %v, held %v, apart %v; want them fighting", ray.X, gaveUp, held, apart)
	}
}

// edgeHeldFrom counts only a creature in its fight or on its way home, and only
// what is out of its reach: across, or over or under it past routeLevel.
func TestEdgeHeldFromIsItsFightsAndOutOfItsReachAlone(t *testing.T) {
	npc := &NPC{X: 100, Z: 100, Size: 1, CurrentEnemy: 7}
	npc.chase.edgeHeld = true
	far, near := float32(100+npcReach(npc)+1), float32(100+npcReach(npc)-0.5)
	if !edgeHeldFrom(npc, far, 0, 100) {
		t.Error("held, in its fight: out of its reach not held from")
	}
	if edgeHeldFrom(npc, near, 0, 100) {
		t.Error("held: in its reach held from")
	}
	if !edgeHeldFrom(npc, near, routeLevel+0.5, 100) {
		t.Error("held: in its reach across but over it past routeLevel not held from")
	}
	npc.CurrentEnemy, npc.chase.returning = 0, true
	if !edgeHeldFrom(npc, far, 0, 100) {
		t.Error("held, on its way home: out of its reach not held from")
	}
	npc.chase.returning = false
	if edgeHeldFrom(npc, far, 0, 100) {
		t.Error("out of its fight and home: still held from")
	}
}

// A merc on the land and a creature in the sea: none of the merc's damage lands
// (melee, shots, spells and their ticks all come through mercDamageLocked), and
// it begins nothing harmful at it. The control: the creature on the land beside
// it is hit, and its nuke begun.
func TestAMercOnTheLandCannotHitACreatureInTheWater(t *testing.T) {
	r := newMercRig(t)
	r.w.SetEnv(eastSea{})
	blaze := bookSpell(700768, "Blaze", 1, 0, 0, 50, "Target, Decrease Hitpoints by 50")
	if _, why, _ := r.w.HireMercAt(r.sess, 1, r.kit(13, 0, 0, blaze), MercAssist, r.at(0)); why != "" {
		t.Fatal(why)
	}
	r.w.mu.Lock()
	ms := r.w.mercsOfLocked(r.p)[0]
	ms.npc.X, ms.npc.Y, ms.npc.Z = 1000, 0, 1000
	r.w.mu.Unlock()
	crab := r.creature("Crab", 28, 10) // x 1010: in the sea
	crab.HP, crab.MaxHP = 900000, 900000
	r.w.mu.Lock()
	defer r.w.mu.Unlock()
	now := r.at(time.Minute)
	if !r.w.npcsApartLocked(ms.npc, crab) {
		t.Fatal("the fixture: the merc and the crab in the sea are not apart")
	}
	r.w.mercDamageLocked(ms, crab, 500, numberMelee, now)
	r.w.mercDamageLocked(ms, crab, 500, numberSpell, now)
	r.w.mercDamageLocked(ms, crab, 500, numberDoT, now)
	if crab.HP != crab.MaxHP {
		t.Errorf("the crab in the sea took %d of the merc's on the land", crab.MaxHP-crab.HP)
	}
	ms.target, ms.ready, ms.reactTo = crab.ServerID, map[int]time.Time{}, 0
	if r.w.mercCastTurnLocked(ms, crab, now) {
		t.Error("the merc on the land began a cast at the crab in the sea")
	}

	// the control: the crab on the shore beside it
	crab.X = 1003
	ms.ready, ms.reactTo = map[int]time.Time{}, 0
	r.w.mercDamageLocked(ms, crab, 500, numberMelee, now)
	if crab.HP == crab.MaxHP {
		t.Error("the crab on the land beside the merc took nothing (the control)")
	}
	if !r.w.mercCastTurnLocked(ms, crab, now.Add(time.Minute)) {
		t.Error("the merc began no cast at the crab beside it on the land (the control)")
	}
}

// A pet on the land and a creature in the sea: the pet's hits are lost, and the
// creature's on the pet. (A creature of the land's hit does land: TestACreatureOnTheBankHitsWhatIsInTheWater.) The control: on the same side, both land.
func TestAPetAndACreatureAcrossTheWatersEdgeCannotHitEachOther(t *testing.T) {
	r := newTagRig(t)
	r.w.SetEnv(eastSea{})
	r.w.mu.Lock()
	defer r.w.mu.Unlock()
	r.pet.X, r.pet.Y, r.pet.Z = 1000, 0, 1000
	r.npc.X, r.npc.Y, r.npc.Z, r.npc.World = 1010, 0, 1000, r.pet.World
	r.npc.SpawnX, r.npc.SpawnY, r.npc.SpawnZ = 1010, 0, 1000 // a creature of the water
	r.npc.HP, r.npc.MaxHP = 900000, 900000
	r.pet.HP, r.pet.MaxHP = 5000, 5000
	if !r.w.npcsApartLocked(r.pet, r.npc) {
		t.Fatal("the fixture: the pet and the creature in the sea are not apart")
	}
	r.w.petDamageLocked(r.ps, r.npc, 300, r.t0, numberMelee)
	r.w.petDamageLocked(r.ps, r.npc, 300, r.t0, numberDoT)
	r.w.npcMeleeOnPetLocked(r.npc, r.pet, 100, false, r.t0)
	if r.npc.HP != r.npc.MaxHP || r.pet.HP != r.pet.MaxHP {
		t.Errorf("across the edge: the creature took %d of the pet's, the pet %d of the creature's", r.npc.MaxHP-r.npc.HP, r.pet.MaxHP-r.pet.HP)
	}

	r.npc.X = 1003 // the control: on the shore beside the pet
	r.w.petDamageLocked(r.ps, r.npc, 300, r.t0, numberMelee)
	r.w.npcMeleeOnPetLocked(r.npc, r.pet, 100, false, r.t0)
	if r.npc.HP == r.npc.MaxHP || r.pet.HP == r.pet.MaxHP {
		t.Errorf("on one side: the creature took %d of the pet's, the pet %d of the creature's; want both hit", r.npc.MaxHP-r.npc.HP, r.pet.MaxHP-r.pet.HP)
	}
}
