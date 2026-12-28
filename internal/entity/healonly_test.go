package entity

import (
	"testing"
	"time"
)

// A heal is no attack: a pet of the healer's group, or the healer's own, leaves
// alone the creature another group's player fights when a member of its group only
// healed that player (Live petition 7810: a ranger's Forest's Gift on another
// group's tank sent the mage's pet of the ranger's own group into the fight).
// The controls: the healer's hate is on the creature's list as before; one who
// also struck it, before the heal or after it, brings the pet; and a creature
// that turns on the healer is fought.
func TestAHealOfAStrangerCallsNoPets(t *testing.T) {
	const (
		healed      = iota // the mate heals the stranger the crab fights
		ownerHealed        // the pet's own master does
		healedHit          // the mate heals, then hits the crab
		hitHealed          // the mate hits the crab, then heals
		turned             // the mate heals, and the crab turns on the mate
	)
	for _, c := range []struct {
		name    string
		stance  petStance
		trigger int
		want    bool
	}{
		{"a mate's heal, defensive", petDefensive, healed, false},
		{"a mate's heal, aggressive", petAggressive, healed, false},
		{"its master's heal, aggressive", petAggressive, ownerHealed, false},
		{"its master's heal, defensive", petDefensive, ownerHealed, false},
		{"a mate heals and hits, defensive", petDefensive, healedHit, true},
		{"a mate hits and heals, defensive", petDefensive, hitHealed, true},
		{"a mate heals and hits, aggressive", petAggressive, healedHit, true},
		{"the crab turns on the healer", petDefensive, turned, true},
	} {
		t.Run(c.name, func(t *testing.T) {
			r := newPetRig(t)
			r.summon(t, fireElemental(), 0)
			ps := r.w.pets[r.p.ServerID]
			ps.stance = c.stance
			player := func(id EntityID, name string, group uint32) *Player {
				p := &Player{ServerID: id, Name: name, Level: 45, HP: 900, MaxHP: 900, X: r.p.X + 6, Y: r.p.Y, Z: r.p.Z, World: r.p.World, GroupID: group}
				r.w.Players[p.ServerID] = p
				r.w.SpatialIndex.Insert(p.ServerID, p.X, p.Z)
				return p
			}
			mate, tank := player(1500, "Mate", 9), player(1501, "Tank", 0)
			r.p.GroupID = 9
			r.w.groups = map[uint32]*Group{9: {ID: 9, Members: []EntityID{r.p.ServerID, mate.ServerID}}}
			r.enemy.X = r.p.X + 5
			healer := mate
			if c.trigger == ownerHealed {
				healer = r.p
			}
			r.w.mu.Lock()
			defer r.w.mu.Unlock()
			r.w.addThreatLocked(r.enemy, tank.ServerID, 5000) // the stranger's fight
			if c.trigger == hitHealed {
				r.w.addThreatLocked(r.enemy, healer.ServerID, 10)
			}
			r.w.healHateLocked(healer.ServerID, tank.ServerID, 85)
			r.w.healHateLocked(healer.ServerID, tank.ServerID, 85) // the next tick's
			if c.trigger == healedHit {
				r.w.addThreatLocked(r.enemy, healer.ServerID, 10)
				r.w.healHateLocked(healer.ServerID, tank.ServerID, 85)
			}
			if c.trigger == turned {
				r.w.healHateLocked(healer.ServerID, tank.ServerID, 9000)
			}
			if got := r.enemy.Threats[healer.ServerID]; got < 170 {
				t.Fatalf("the healer's hate is %d, want the heals'", got)
			}
			if turnedOn := r.enemy.CurrentEnemy == healer.ServerID; turnedOn != (c.trigger == turned) {
				t.Fatalf("the crab fights %d", r.enemy.CurrentEnemy)
			}
			r.w.petChooseTargetLocked(ps, r.at(10*time.Second))
			if got := ps.target == r.enemy.ServerID; got != c.want {
				t.Errorf("the pet fights the crab: %v, want %v", got, c.want)
			}
		})
	}
}

// The mark of a heal alone goes with the hate list it was of: the healer who
// comes back to a creature that went home, and hits it, struck it.
func TestAHealsMarkEndsWithItsHateList(t *testing.T) {
	r := newPetRig(t)
	tank := &Player{ServerID: 1501, Name: "Tank", Level: 45, HP: 900, MaxHP: 900, World: r.p.World}
	r.w.Players[tank.ServerID] = tank
	r.w.mu.Lock()
	defer r.w.mu.Unlock()
	r.w.addThreatLocked(r.enemy, tank.ServerID, 50)
	r.w.healHateLocked(r.p.ServerID, tank.ServerID, 85)
	if r.enemy.struckBy(r.p.ServerID) || !r.enemy.struckBy(tank.ServerID) {
		t.Fatal("the healer struck it, or the fighter did not")
	}
	r.enemy.Threats = nil // home again
	if r.enemy.struckBy(tank.ServerID) {
		t.Error("struck by one no longer on its list")
	}
	r.w.addThreatLocked(r.enemy, tank.ServerID, 50)
	if len(r.enemy.healOnly) != 0 {
		t.Errorf("a new list keeps %d of the old one's marks", len(r.enemy.healOnly))
	}
	r.w.addThreatLocked(r.enemy, r.p.ServerID, 1)
	if !r.enemy.struckBy(r.p.ServerID) {
		t.Error("a hit after the list's end does not count")
	}
}
