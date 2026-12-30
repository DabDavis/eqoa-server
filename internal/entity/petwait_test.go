package entity

import (
	"testing"
	"time"
)

// waitRig is a pet and its owner with a group mate who has a pet too, a stranger, and the
// crab 5 away, at peace.
type waitRig struct {
	*petRig
	ps             *petState
	mate, stranger *Player
	matePet        *petState
}

func newWaitRig(t *testing.T, stance petStance, on bool) *waitRig {
	t.Helper()
	r := &waitRig{petRig: newPetRig(t)}
	r.w.SetDefensivePetsWait(on)
	r.summon(t, fireElemental(), 0)
	r.ps = r.w.pets[r.p.ServerID]
	r.ps.stance = stance
	player := func(id EntityID, name string, group uint32) *Player {
		p := &Player{ServerID: id, Name: name, Level: 45, HP: 900, MaxHP: 900, X: r.p.X + 6, Y: r.p.Y, Z: r.p.Z, World: r.p.World, GroupID: group}
		r.w.Players[id] = p
		r.w.SpatialIndex.Insert(id, p.X, p.Z)
		return p
	}
	r.mate, r.stranger = player(1500, "Mate", 9), player(1501, "Stranger", 0)
	r.p.GroupID = 9
	r.w.groups = map[uint32]*Group{9: {ID: 9, Members: []EntityID{r.p.ServerID, r.mate.ServerID}}}
	other := &NPC{ServerID: 7001, Name: "Bone Servant", Level: 40, HP: 800, MaxHP: 800, X: r.p.X + 4, Y: r.p.Y, Z: r.p.Z, World: r.p.World, Owner: r.mate.ServerID}
	r.w.NPCs[other.ServerID] = other
	r.matePet = &petState{owner: r.mate, npc: other, stance: petPassive}
	r.w.pets[r.mate.ServerID] = r.matePet
	r.enemy.X = r.p.X + 5
	return r
}

// chosen is whether the pet, with no fight of its own, takes the crab on now.
func (r *waitRig) chosen() bool {
	r.ps.target = 0
	r.w.petChooseTargetLocked(r.ps, r.at(10*time.Second))
	return r.ps.target == r.enemy.ServerID
}

// On defensive a pet waits until the creature has hurt it, its owner, or a player or pet of
// their group; a pull, a swing, a taunt or a creature on its way calls it no more (SOE's note
// of March 3, 2004; Live petitions 8272, 8427). Aggressive and neutral are as they were, and
// so is defensive with the switch off.
func TestADefensivePetWaitsUntilSomeoneIsHurt(t *testing.T) {
	comes := func(id func(r *waitRig) EntityID) func(r *waitRig) {
		return func(r *waitRig) { r.w.addThreatLocked(r.enemy, id(r), 1) }
	}
	owner := func(r *waitRig) EntityID { return r.p.ServerID }
	mate := func(r *waitRig) EntityID { return r.mate.ServerID }
	pet := func(r *waitRig) EntityID { return r.ps.npc.ServerID }
	matePet := func(r *waitRig) EntityID { return r.matePet.npc.ServerID }
	hurtsPlayer := func(p func(r *waitRig) *Player) func(r *waitRig) {
		return func(r *waitRig) {
			r.w.addThreatLocked(r.enemy, p(r).ServerID, 1)
			r.w.damagePlayerFromNPCLocked(r.enemy, p(r), 7)
		}
	}
	for _, c := range []struct {
		name                       string
		do                         func(r *waitRig)
		waits, off, aggr, neutral_ bool // whether the pet goes: defensive with the switch on and off, aggressive, neutral
	}{
		{"nothing happens", func(r *waitRig) {}, false, false, false, false},
		{"the crab comes for its owner", comes(owner), false, true, true, false},
		{"the crab comes for a mate", comes(mate), false, true, true, false},
		{"the crab comes for the pet", comes(pet), false, true, true, true},
		{"the crab comes for a mate's pet", comes(matePet), false, true, true, false},
		{"a mate swings at the crab", func(r *waitRig) { r.mate.AttackTarget, r.mate.AutoAttack = r.enemy.ServerID, true }, false, true, true, false},
		{"a mate taunts the crab", func(r *waitRig) { r.w.tauntHateLocked(r.enemy, r.mate.ServerID, 50, 100, 45) }, false, true, true, false},
		{"a mate's pet is on the crab", func(r *waitRig) { r.matePet.target = r.enemy.ServerID }, false, true, true, false},
		{"the crab hurts its owner", hurtsPlayer(func(r *waitRig) *Player { return r.p }), true, true, true, false},
		{"the crab hurts a mate", hurtsPlayer(func(r *waitRig) *Player { return r.mate }), true, true, true, false},
		{"the crab hurts the pet", func(r *waitRig) {
			r.w.addThreatLocked(r.enemy, r.ps.npc.ServerID, 1)
			r.w.npcHurtsPetLocked(r.enemy, r.ps.npc, 7)
		}, true, true, true, true},
		{"the crab hurts a mate's pet", func(r *waitRig) {
			r.w.addThreatLocked(r.enemy, r.matePet.npc.ServerID, 1)
			r.w.npcHurtsPetLocked(r.enemy, r.matePet.npc, 7)
		}, true, true, true, false},
		{"the crab hurts a stranger", hurtsPlayer(func(r *waitRig) *Player { return r.stranger }), false, false, false, false},
		{"a hit takes nothing off its owner", func(r *waitRig) {
			r.w.addThreatLocked(r.enemy, r.p.ServerID, 1)
			r.w.damagePlayerFromNPCLocked(r.enemy, r.p, 0)
		}, false, true, true, false},
		{"it hurt its owner and fights a stranger now", func(r *waitRig) {
			r.w.addThreatLocked(r.enemy, r.p.ServerID, 1)
			r.w.damagePlayerFromNPCLocked(r.enemy, r.p, 7)
			r.w.addThreatLocked(r.enemy, r.stranger.ServerID, 9000)
		}, true, false, true, false},
	} {
		for _, s := range []struct {
			name   string
			stance petStance
			on     bool
			want   bool
		}{{"defensive, waiting", petDefensive, true, c.waits}, {"defensive", petDefensive, false, c.off},
			{"aggressive", petAggressive, true, c.aggr}, {"neutral", petNeutral, true, c.neutral_}, {"passive", petPassive, true, false}} {
			t.Run(c.name+"/"+s.name, func(t *testing.T) {
				r := newWaitRig(t, s.stance, s.on)
				r.w.mu.Lock()
				defer r.w.mu.Unlock()
				c.do(r)
				if got := r.chosen(); got != s.want {
					t.Errorf("the pet takes the crab on: %v, want %v", got, s.want)
				}
			})
		}
	}
}

// Whom a creature hurt is its fight's: once it is home, a new pull (a taunt's, a pet's taunt, a
// hit) finds the pet waiting again.
func TestAHurtIsForgottenWithTheFight(t *testing.T) {
	for _, c := range []struct {
		name string
		pull func(r *waitRig)
	}{
		{"a hit", func(r *waitRig) { r.w.addThreatLocked(r.enemy, r.mate.ServerID, 5) }},
		{"a taunt", func(r *waitRig) { r.w.tauntHateLocked(r.enemy, r.mate.ServerID, 50, 100, 45) }},
		{"a pet's taunt", func(r *waitRig) { r.w.petTopHateLocked(r.matePet.npc, r.enemy) }},
	} {
		t.Run(c.name, func(t *testing.T) {
			r := newWaitRig(t, petDefensive, true)
			r.w.mu.Lock()
			defer r.w.mu.Unlock()
			r.w.addThreatLocked(r.enemy, r.mate.ServerID, 1)
			r.w.damagePlayerFromNPCLocked(r.enemy, r.mate, 7)
			if !r.chosen() {
				t.Fatal("the pet leaves alone what hurt its owner's mate")
			}
			r.enemy.Threats, r.enemy.CurrentEnemy = nil, 0 // home again
			if r.chosen() {
				t.Error("the pet goes for a creature that is out of its fight")
			}
			c.pull(r)
			if r.enemy.CurrentEnemy == 0 {
				t.Fatal("the crab was not pulled")
			}
			if r.chosen() {
				t.Error("the pet goes for the new pull at once: the old fight's hurt was kept")
			}
		})
	}
}

// The creature's own swings mark whom they hurt: a round on the owner and one on the pet.
func TestACreaturesSwingsCallTheWaitingPet(t *testing.T) {
	for _, onPet := range []bool{false, true} {
		r := newWaitRig(t, petDefensive, true)
		r.enemy.Level = 45
		r.w.mu.Lock()
		id := r.p.ServerID
		if onPet {
			id = r.ps.npc.ServerID
		}
		r.w.addThreatLocked(r.enemy, id, 1)
		hp := func() int {
			if onPet {
				return r.ps.npc.HP
			}
			return r.p.HP
		}
		was, went := hp(), false
		for i := 0; i < 60 && hp() == was; i++ { // until one lands
			if went = r.chosen(); went {
				break
			}
			if onPet {
				r.w.npcMeleeOnPetLocked(r.enemy, r.ps.npc, 100, false, r.at(11*time.Second))
			} else {
				r.w.npcAttackPlayer(r.enemy, id, r.at(11*time.Second))
			}
		}
		if went {
			t.Errorf("on the pet %v: it went in before a swing landed", onPet)
		}
		if hp() == was {
			t.Fatalf("on the pet %v: none of 60 swings landed", onPet)
		}
		if !r.chosen() {
			t.Errorf("on the pet %v: %d hit points lost and it still waits", onPet, was-hp())
		}
		r.w.mu.Unlock()
	}
}

// A waiting pet's fight, once begun, goes on as ever, one it is told to begins at once, and
// the stance says what it does.
func TestAWaitingPetIsTold(t *testing.T) {
	r := newWaitRig(t, petPassive, true)
	r.sent()
	r.w.PetCommand(r.sess, byte(petDefensive), 0, r.at(10*time.Second))
	if msgs := r.sent(); len(msgs) != 1 || chatText(msgs[0]) != "Your pet is defensive: it fights what has hurt you, it or your group." {
		t.Errorf("the stance says %q", msgs)
	}
	r.w.SetDefensivePetsWait(false)
	r.w.PetCommand(r.sess, byte(petDefensive), 0, r.at(10*time.Second))
	if msgs := r.sent(); len(msgs) != 1 || chatText(msgs[0]) != petStanceWords[petDefensive] {
		t.Errorf("with the switch off it says %q", msgs)
	}
	r.w.SetDefensivePetsWait(true)
	r.w.mu.Lock()
	defer r.w.mu.Unlock()
	r.ps.target = r.enemy.ServerID // told to
	r.w.petChooseTargetLocked(r.ps, r.at(11*time.Second))
	if r.ps.target != r.enemy.ServerID {
		t.Error("it let go of the creature it was sent at, which has hurt no one")
	}
}
