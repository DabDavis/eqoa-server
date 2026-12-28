package entity

// petfoes.go: the creatures a pet can be called to, in one list for all the pets' turn.
//
// A pet with no fight looks round its owner for one every tick (petChooseTargetLocked): the
// nearest creature within petAssist that fights it, its owner or their group, or that one of
// them fights. It asked the spatial index for every creature there and put each to every
// check, the quest walls' too, and most of them stand or wander about their spawns and are
// in no fight at all. Only these can be the one:
//
//   - a creature with an enemy or anyone on its threat list: the hate set (npcsets.go);
//   - one that exchanged blows with a player in the last turn (World.petDamage);
//   - one an attacking player of the owner's group, or another pet of it, is at, which may
//     not have answered yet: a few, asked of the group itself.
//
// The first two are listed once, as the pets' turn begins, with the places they stand at, and
// each pet goes through that list instead: a few hundred numbers side by side. What it comes
// to is then judged as ever, on what is so at that moment: the list only says whom to judge.
// One drawn into a fight while the turn runs joins it (wakeNPCLocked, notePetDamageLocked),
// more than once if it is there already, which costs a few comparisons.

// petFoe is a creature of the list and where it stood when it joined.
type petFoe struct {
	x, z float32
	npc  *NPC
}

// petFoes is the list; on while the pets' turn (petSystem, sidePetSystem) runs. Asked for
// outside it (a test's one choice) it is made for that choice alone.
type petFoes struct {
	on   bool
	list []petFoe
}

func (f *petFoes) add(npc *NPC) { f.list = append(f.list, petFoe{npc.X, npc.Z, npc}) }

// petFoeSlack is how much farther than petAssist from the owner the list's own places are
// taken at: a creature moved since it was listed is measured where it is.
const petFoeSlack = 10

// petWallReach is how far from a quest wall its owner makes a pet's look round ask it
// whether it lets him pass (askNearWallsLocked): well past its box, whatever its size.
const petWallReach = 100

// listPetFoesLocked makes the list for a pets' turn. Must be called with the lock held.
func (w *World) listPetFoesLocked() {
	f := &w.petFoes
	clear(f.list) // no creature gone kept from the collector by a list grown shorter
	f.list = f.list[:0]
	if len(w.NPCs) != w.sets.n { // the map changed by hand: the sets do not know it yet (npcsets.go)
		for _, npc := range w.NPCs {
			if !hateQuiet(npc) {
				f.add(npc)
			}
		}
	} else {
		for id, npc := range w.sets.hate.m {
			if !w.inWorldLocked(npc) {
				if npc = w.NPCs[id]; npc == nil {
					continue // left the world; the set's next visit lets it go
				}
			}
			if !hateQuiet(npc) { // the set lets one at peace again go once a second, and holds everyone at first
				f.add(npc)
			}
		}
	}
	for pair := range w.petDamage {
		f.add(pair.mob)
	}
}

// petNearestFoeLocked is the creature nearest to the pet within petAssist of its owner that
// called says the pet is called to, that it may fight and that no quest wall keeps from
// them; nil for none. Of two as near, the one of the lower id. Must be called with the lock
// held.
func (w *World) petNearestFoeLocked(ps *petState, called func(*NPC) bool) *NPC {
	owner, pet := ps.owner, ps.npc
	if !w.petFoes.on {
		w.listPetFoesLocked()
	}
	w.askNearWallsLocked(owner, pet.World)
	var best *NPC
	var bestD float32
	look := func(npc *NPC) {
		if npc == nil || npc == best || !w.inWorldLocked(npc) {
			return
		}
		if dx, dz := npc.X-owner.X, npc.Z-owner.Z; dx*dx+dz*dz > petAssist*petAssist {
			return
		}
		if !called(npc) || !petMayFight(pet, npc) || w.walledOffLocked(owner, pet, npc) {
			return
		}
		if d := distXZ(pet.X, pet.Z, npc.X, npc.Z); best == nil || d < bestD || d == bestD && npc.ServerID < best.ServerID {
			best, bestD = npc, d
		}
	}
	const reach = petAssist + petFoeSlack
	for i := range w.petFoes.list {
		f := &w.petFoes.list[i]
		if dx, dz := f.x-owner.X, f.z-owner.Z; dx*dx+dz*dz <= reach*reach {
			look(f.npc)
		}
	}
	if owner.GroupID != 0 {
		if g := w.groups[owner.GroupID]; g != nil {
			for _, id := range g.Members {
				if m := w.Players[id]; m != nil && m.Attacking() {
					look(w.NPCs[m.AttackTarget])
				}
				for _, mate := range [...]*petState{w.pets[id], w.sidePets[id]} { // and the animals beside them (stackcharm.go)
					if mate != nil && mate.target != 0 {
						look(w.NPCs[mate.target])
					}
				}
			}
		}
	}
	if petChoiceSeen != nil {
		petChoiceSeen(w, ps, called, best)
	}
	return best
}

// petChoiceSeen, set by this package's tests (main_test.go), is told each choice, and holds it
// against the look round every creature near that it took the place of; nil on a server.
var petChoiceSeen func(w *World, ps *petState, called func(*NPC) bool, best *NPC)

// askNearWallsLocked is askWallsLocked of the walls its owner is near alone (questwallfight.go):
// what a wall remembers of him is that he came through it, for as long as he stands in its
// box, and his pet's look round kept it up to date where there was a creature to judge. Must
// be called with the lock held.
func (w *World) askNearWallsLocked(owner *Player, world uint8) {
	for id, wl := range w.qwalls.walls {
		if !wl.GroupOpens && wl.Item <= 0 {
			continue // it remembers nothing
		}
		n := w.NPCs[id]
		if n == nil || n.World != world || n.Dead {
			continue
		}
		if dx, dz := n.X-owner.X, n.Z-owner.Z; dx*dx+dz*dz <= petWallReach*petWallReach {
			w.wallPassedLocked(n, owner)
		}
	}
}
