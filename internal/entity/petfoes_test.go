package entity

import (
	"fmt"
	"testing"
	"time"

	"github.com/eqoa/server/internal/database"
)

// checkPetChoice holds a pet's choice against the look round it took the place of: every
// creature near the pet's owner, asked of the spatial index and put to every check. Set for
// every test of the package (main_test.go).
func checkPetChoice(w *World, ps *petState, called func(*NPC) bool, best *NPC) {
	owner, pet := ps.owner, ps.npc
	var want *NPC
	var wantD float32
	for _, id := range w.SpatialIndex.QueryRadius(owner.X, owner.Z, petAssist) {
		npc := w.NPCs[id]
		if !petMayFight(pet, npc) || w.walledOffLocked(owner, pet, npc) || !called(npc) {
			continue
		}
		if d := distXZ(pet.X, pet.Z, npc.X, npc.Z); want == nil || d < wantD {
			want, wantD = npc, d
		}
	}
	switch {
	case want == best:
	case want == nil || best == nil:
		panic(fmt.Sprintf("a pet's choice: %s, where a look round every creature near says %s", petChoiceName(best), petChoiceName(want)))
	case distXZ(pet.X, pet.Z, best.X, best.Z) != wantD:
		panic(fmt.Sprintf("a pet's choice: %s at %.2f, where %s is nearer at %.2f", petChoiceName(best), distXZ(pet.X, pet.Z, best.X, best.Z), petChoiceName(want), wantD))
	}
}

func petChoiceName(npc *NPC) string {
	if npc == nil {
		return "none"
	}
	return fmt.Sprintf("%q (%d)", npc.Name, npc.ServerID)
}

// TestPetFoesList holds the list to the creatures a pet can be called to: one with an enemy,
// one with someone on its threat list, one that exchanged blows; none at rest and none that
// left the world, one the hate set still holds from a fight that is over among them. One drawn
// in while the pets' turn runs joins it.
func TestPetFoesList(t *testing.T) {
	r := newPetRig(t)
	r.w.TickCount = 10
	at := func(id EntityID, dx float32) *NPC {
		n := &NPC{ServerID: id, Name: fmt.Sprintf("foe %d", id), Level: 10, HP: 100, MaxHP: 100, X: r.p.X + dx, Y: r.p.Y, Z: r.p.Z, World: r.p.World}
		r.w.putNPCLocked(n)
		r.w.SpatialIndex.Insert(n.ServerID, n.X, n.Z)
		return n
	}
	rest, foe, hater, struck, gone := at(900001, 3), at(900002, 4), at(900003, 5), at(900004, 6), at(900005, 7)
	hit := at(900007, 8)
	r.w.eachHaterLocked(func(*NPC) {}) // newly in the world each is looked at once
	foe.CurrentEnemy = r.p.ServerID
	hater.Threats = map[EntityID]int64{r.p.ServerID: 5}
	gone.CurrentEnemy = r.p.ServerID
	for _, n := range []*NPC{foe, hater, gone} {
		r.w.wakeNPCLocked(n)
	}
	r.w.pets = map[EntityID]*petState{r.p.ServerID: {owner: r.p, npc: &NPC{ServerID: 900006}}}
	r.w.notePetDamageLocked(r.p, struck, 7)
	r.w.dropNPCLocked(gone)
	in := func() map[EntityID]int {
		m := map[EntityID]int{}
		for _, f := range r.w.petFoes.list {
			if f.x != f.npc.X || f.z != f.npc.Z {
				t.Errorf("%s listed at (%.1f, %.1f), stands at (%.1f, %.1f)", f.npc.Name, f.x, f.z, f.npc.X, f.npc.Z)
			}
			m[f.npc.ServerID]++
		}
		return m
	}
	r.w.listPetFoesLocked()
	if m := in(); m[foe.ServerID] != 1 || m[hater.ServerID] != 1 || m[struck.ServerID] != 1 || m[rest.ServerID] != 0 || m[gone.ServerID] != 0 {
		t.Fatalf("the list %v: want %d, %d and %d alone", m, foe.ServerID, hater.ServerID, struck.ServerID)
	}
	// outside the pets' turn nothing joins it
	rest.CurrentEnemy = r.p.ServerID
	r.w.wakeNPCLocked(rest)
	if m := in(); m[rest.ServerID] != 0 {
		t.Fatalf("the list %v grew outside the pets' turn", m)
	}
	rest.CurrentEnemy = 0 // its fight over, and the hate set not gone through since
	r.w.listPetFoesLocked()
	if m := in(); m[rest.ServerID] != 0 || m[foe.ServerID] != 1 {
		t.Fatalf("the list %v: want %d, at peace again, off it and %d on it", m, rest.ServerID, foe.ServerID)
	}
	// in it, whoever is drawn in does
	r.w.petFoes.on = true
	defer func() { r.w.petFoes.on = false }()
	rest.CurrentEnemy = r.p.ServerID
	r.w.wakeNPCLocked(rest)
	if m := in(); m[rest.ServerID] != 1 || m[foe.ServerID] != 1 {
		t.Fatalf("the list %v: want %d joined, %d as it was", m, rest.ServerID, foe.ServerID)
	}
	if m := in(); m[hit.ServerID] != 0 {
		t.Fatalf("the list %v holds %d, which nobody touched", m, hit.ServerID)
	}
	r.w.notePetDamageLocked(r.p, hit, 3) // struck without a grudge: a dummy, say
	if m := in(); m[hit.ServerID] == 0 {
		t.Fatalf("the list %v: want %d, struck in the pets' turn, joined", m, hit.ServerID)
	}
}

// TestPetPassesOverWhomItMayNotFight: of the creatures at its owner the pet takes the nearest
// it may fight, past a dead one, one nobody can attack, another's pet and one of another world.
func TestPetPassesOverWhomItMayNotFight(t *testing.T) {
	r := newPetRig(t)
	pet := &NPC{ServerID: 900030, Name: "pet", Level: 10, HP: 100, MaxHP: 100, X: r.p.X, Y: r.p.Y, Z: r.p.Z, World: r.p.World, Owner: r.p.ServerID, Temporary: true}
	r.w.putNPCLocked(pet)
	r.w.SpatialIndex.Insert(pet.ServerID, pet.X, pet.Z)
	ps := &petState{owner: r.p, npc: pet, stance: petDefensive}
	r.w.pets = map[EntityID]*petState{r.p.ServerID: ps}
	at := func(id EntityID, dx float32, change func(*NPC)) *NPC {
		n := &NPC{ServerID: id, Name: fmt.Sprintf("foe %d", id), Level: 10, HP: 100, MaxHP: 100, X: r.p.X + dx, Y: r.p.Y, Z: r.p.Z, World: r.p.World}
		change(n)
		r.w.putNPCLocked(n)
		r.w.SpatialIndex.Insert(n.ServerID, n.X, n.Z)
		n.CurrentEnemy = r.p.ServerID
		r.w.wakeNPCLocked(n)
		return n
	}
	at(900031, 2, func(n *NPC) { n.Dead, n.HP = true, 0 })
	at(900032, 3, func(n *NPC) { n.NPCType = 0x80 })
	at(900033, 4, func(n *NPC) { n.Owner = 77 })
	at(900034, 5, func(n *NPC) { n.World++ })
	now := r.at(time.Minute)
	if r.w.petChooseTargetLocked(ps, now); ps.target != 0 {
		t.Fatalf("the pet took on %d, which it may not fight", ps.target)
	}
	foe := at(900035, 9, func(*NPC) {})
	if r.w.petChooseTargetLocked(ps, now); ps.target != foe.ServerID {
		t.Fatalf("the pet took on %d, want %d", ps.target, foe.ServerID)
	}
}

// TestPetTurnTakesTheNewcomer: a creature drawn into the fight by the turn of one pet is there
// for the pets that come after it in the same turn, and the choice is told by the lower id of
// two as near.
func TestPetTurnTakesTheNewcomer(t *testing.T) {
	r := newPetRig(t)
	pet := &NPC{ServerID: 900010, Name: "pet", Level: 10, HP: 100, MaxHP: 100, X: r.p.X, Y: r.p.Y, Z: r.p.Z, World: r.p.World, Owner: r.p.ServerID, Temporary: true}
	r.w.putNPCLocked(pet)
	r.w.SpatialIndex.Insert(pet.ServerID, pet.X, pet.Z)
	ps := &petState{owner: r.p, npc: pet, stance: petDefensive}
	r.w.pets = map[EntityID]*petState{r.p.ServerID: ps}
	foe := func(id EntityID, dx float32) *NPC {
		n := &NPC{ServerID: id, Name: fmt.Sprintf("foe %d", id), Level: 10, HP: 100, MaxHP: 100, X: r.p.X + dx, Y: r.p.Y, Z: r.p.Z, World: r.p.World}
		r.w.putNPCLocked(n)
		r.w.SpatialIndex.Insert(n.ServerID, n.X, n.Z)
		return n
	}
	b, a := foe(900012, 8), foe(900011, -8)
	r.w.eachHaterLocked(func(*NPC) {})
	r.w.listPetFoesLocked()
	r.w.petFoes.on = true
	defer func() { r.w.petFoes.on = false }()
	now := r.at(time.Minute)
	if r.w.petChooseTargetLocked(ps, now); ps.target != 0 {
		t.Fatalf("a pet with nobody to fight took on %d", ps.target)
	}
	for _, n := range []*NPC{b, a} {
		n.CurrentEnemy = r.p.ServerID
		r.w.wakeNPCLocked(n)
	}
	if r.w.petChooseTargetLocked(ps, now); ps.target != a.ServerID {
		t.Fatalf("the pet took on %d of two as near, want %d", ps.target, a.ServerID)
	}
}

// TestPetFoesOnlyInThePetsTurn: a tick lists them for its pets' turn, and what is drawn into a
// fight by the rest of the tick, or by a message between two, does not join the list any more.
func TestPetFoesOnlyInThePetsTurn(t *testing.T) {
	r := newPetRig(t)
	pet := &NPC{ServerID: 900020, Name: "pet", Level: 10, HP: 100, MaxHP: 100, X: r.p.X, Y: r.p.Y, Z: r.p.Z, World: r.p.World, Owner: r.p.ServerID, Temporary: true}
	r.w.putNPCLocked(pet)
	r.w.SpatialIndex.Insert(pet.ServerID, pet.X, pet.Z)
	r.w.pets = map[EntityID]*petState{r.p.ServerID: {owner: r.p, npc: pet, stance: petPassive}}
	r.w.eachHaterLocked(func(*NPC) {}) // newly in the world each is looked at once
	gone := &NPC{ServerID: 900021}
	r.w.petFoes.list = []petFoe{{npc: gone}} // the turn before's
	r.w.Tick(r.at(time.Second))
	if len(r.w.pets) != 1 {
		t.Fatal("the pet is gone")
	}
	if r.w.petFoes.on {
		t.Fatal("the pets' turn is over and creatures still join its list")
	}
	for _, f := range r.w.petFoes.list {
		if f.npc == gone {
			t.Fatal("the list is the turn before's")
		}
	}
}

// TestPetLookRoundKeepsTheWallsMemory: a pet's look round asks the walls its owner is at, so
// that one remembers he is on its far side as he turns to come out (wallPassedLocked), and the
// wall of an item he does not hold lets his pet's fight through from there.
func TestPetLookRoundKeepsTheWallsMemory(t *testing.T) {
	seen := petChoiceSeen
	petChoiceSeen = nil // its look round every creature asks the walls itself
	defer func() { petChoiceSeen = seen }()
	r := newPetRig(t)
	pet := &NPC{ServerID: 900040, Name: "pet", Level: 10, HP: 100, MaxHP: 100, X: r.p.X, Y: r.p.Y, Z: r.p.Z, World: r.p.World, Owner: r.p.ServerID, Temporary: true}
	r.w.putNPCLocked(pet)
	r.w.SpatialIndex.Insert(pet.ServerID, pet.X, pet.Z)
	ps := &petState{owner: r.p, npc: pet, stance: petDefensive}
	r.w.pets = map[EntityID]*petState{r.p.ServerID: ps}
	wall := func(id EntityID, dx float32) wallKey {
		n := putWall(r.w, id, r.p.World, r.p.X+dx, r.p.Y, r.p.Z)
		box := database.WallBox{X0: n.X - 20, Y0: n.Y - 20, Z0: n.Z - 20, X1: n.X + 20, Y1: n.Y + 20, Z1: n.Z + 20}
		r.w.SetQuestWalls([]database.QuestWall{{NPCID: int(id), QuestID: 1, Item: 1012, Inner: []database.WallBox{box}}})
		return wallKey{r.p.CharServerID, id}
	}
	at := wall(900041, 4)
	r.w.petChooseTargetLocked(ps, r.at(time.Minute))
	if _, ok := r.w.qwalls.leaving.Load(at); !ok {
		t.Fatal("the wall he stands inside of does not remember him")
	}
	// one of another world by the same numbers is not his
	r.w.NPCs[900041].World++
	r.w.qwalls.leaving.Delete(at)
	r.w.petChooseTargetLocked(ps, r.at(time.Minute))
	if _, ok := r.w.qwalls.leaving.Load(at); ok {
		t.Fatal("another world's wall remembers him")
	}
}
