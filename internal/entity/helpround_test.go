package entity

import (
	"os"
	"testing"

	"github.com/eqoa/server/internal/ground"
)

// trunkGround is a round trunk (or rock) from floor to sky.
type trunkGround struct{ x, z, r float32 }

func (trunkGround) Floor(_ uint8, _, y, _ float32) (float32, bool) { return y, false }

func (g trunkGround) Sees(_ uint8, x0, _, z0, x1, _, z1 float32) bool {
	dx, dz := x1-x0, z1-z0
	k := float32(0)
	if l := dx*dx + dz*dz; l > 0 {
		k = min(1, max(0, ((g.x-x0)*dx+(g.z-z0)*dz)/l))
	}
	return distXZ(x0+k*dx, z0+k*dz, g.x, g.z) > g.r
}

// A fight just round a trunk is noticed (seesRoundLocked), Live petition 7680's:
// three creatures round a tree, 4.4 off each other, its trunk between them. A
// pet's first hit on one brings both others at the pet. What hid a fight before
// hides it still: a big rock, a wall longer than the way round, a floor, a closed
// room, and the same trunk with the two further apart than help comes from.
func TestAHelperNoticesAFightJustRoundATrunk(t *testing.T) {
	const (
		x, y, z = 1200, 10, 1000 // the one struck: far from the player
		lo, hi  = -90000, 90000
	)
	for _, c := range []struct {
		what       string
		ground     Ground
		hx, hy, hz float32 // the helper
		radius     float32
		comes      bool
	}{
		{"nothing between", nil, x - 5, y, z, 0, true},
		{"a trunk 4 across between", trunkGround{x - 2.5, z, 2}, x - 5, y, z, 0, true},
		{"the same, both right up against it", trunkGround{x - 2.35, z, 2}, x - 4.7, y, z, 0, true},
		{"a trunk between, seen from its side", trunkGround{x - 2.5, z, 2}, x - 4, y, z - 3, 0, true},
		{"a rock 9 across between", trunkGround{x - 4.8, z, 4.5}, x - 9.6, y, z, 0, false},
		{"a wall with its end 3 off the middle, one side", sightGround{{x - 3, lo, z - 3, x - 2, hi, hi}}, x - 5, y, z, 0, true},
		{"the same, the other side", sightGround{{x - 3, lo, lo, x - 2, hi, z + 3}}, x - 5, y, z, 0, true},
		{"a wall 10 long between", sightGround{{x - 3, lo, z - 5, x - 2, hi, z + 5}}, x - 5, y, z, 0, false},
		{"a floor between", sightGround{{lo, y + 4, lo, hi, y + 5, hi}}, x - 5, y + 6, z, 0, false},
		{"right over it, a floor between", sightGround{{lo, y + 4, lo, hi, y + 5, hi}}, x, y + 6, z, 0, false},
		{"a closed room round the one struck", sightGround{{x - 3, lo, z - 3, x - 2, hi, z + 3}, {x + 2, lo, z - 3, x + 3, hi, z + 3},
			{x - 3, lo, z - 3, x + 3, hi, z - 2}, {x - 3, lo, z + 2, x + 3, hi, z + 3}}, x - 5, y, z, 0, false},
		{"a trunk between, 9.5 off", trunkGround{x - 4.75, z, 2}, x - 9.5, y, z, 20, true},
		{"a trunk between, 10.5 off", trunkGround{x - 5.25, z, 2}, x - 10.5, y, z, 20, false},
		{"a trunk between, 8 off and 8 up", trunkGround{x - 4, z, 2}, x - 8, y + 8, z, 20, false},
		{"nothing between, 10.5 off", nil, x - 10.5, y, z, 20, true},
	} {
		t.Run(c.what, func(t *testing.T) {
			f := newSocialFix(t)
			f.w.SetSocialRules(map[string]SocialRule{"pickclaw soldier": {Social: true, Faction: "Pickclaw Goblins", Radius: c.radius}})
			if c.ground != nil {
				f.w.SetGround(c.ground)
			}
			victim := f.npc(100, "pickclaw soldier", 48, bearBody, x, z)
			helper := f.npc(101, "pickclaw soldier", 48, bearBody, c.hx, c.hz)
			helper.Y = c.hy
			pet := f.npc(300, "Fire Elemental", 44, bearBody, x+3, z)
			pet.Owner = f.p.ServerID
			f.w.mu.Lock()
			defer f.w.mu.Unlock()
			f.w.updateAggro(victim, pet.ServerID, 20)
			if victim.CurrentEnemy != pet.ServerID {
				t.Fatalf("the one struck fights %d, want the pet", victim.CurrentEnemy)
			}
			if c.comes && (helper.CurrentEnemy != pet.ServerID || helper.Threats[f.p.ServerID] != 0) {
				t.Errorf("the helper fights %d (hate for the owner %d), want the pet %d", helper.CurrentEnemy, helper.Threats[f.p.ServerID], pet.ServerID)
			}
			if !c.comes && helper.CurrentEnemy != 0 {
				t.Errorf("the helper came at %d", helper.CurrentEnemy)
			}
		})
	}
}

// The tree itself, on Tunaria's own ground: the three pickclaws of Live petition
// 7680 where they stand (npcs rows of 2026-12-28), and the pets' places east of
// the one they struck. No two of the three see each other; each notices a fight
// of either other.
func TestRealPickclawsRoundTheirTree(t *testing.T) {
	dir := os.Getenv("EQOA_GROUND_DIR")
	if dir == "" {
		t.Skip("EQOA_GROUND_DIR is not set")
	}
	g, err := ground.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer g.Close()
	places := [][3]float32{{16665.6, 94.7, 14190.6}, {16665.8, 94.7, 14195.2}, {16669.4, 94.7, 14192.7}}
	for struck := range places {
		f := newSocialFix(t)
		f.w.SetSocialRules(map[string]SocialRule{"pickclaw soldier": {Social: true, Faction: "Pickclaw Goblins"}})
		f.w.SetGround(g)
		var ns []*NPC
		for i, p := range places {
			n := f.npc(EntityID(100+i), "pickclaw soldier", 48, bearBody, p[0], p[2])
			n.Y, n.SpawnY = p[1], p[1]
			ns = append(ns, n)
		}
		// as far from the tree's middle as the one struck, the other way out
		pet := f.npc(300, "Fire Elemental", 44, bearBody, 2*places[struck][0]-16667, 2*places[struck][2]-14193)
		pet.Y, pet.Owner = 94.7, f.p.ServerID
		f.w.mu.Lock()
		f.w.updateAggro(ns[struck], pet.ServerID, 20)
		for i, n := range ns {
			if i != struck && f.w.inSightLocked(0, n.X, n.Y, n.Z, ns[struck].X, ns[struck].Y, ns[struck].Z) {
				t.Errorf("%d sees %d past the trunk: the tree has moved", i, struck)
			}
			if n.CurrentEnemy != pet.ServerID {
				t.Errorf("%d struck: %d fights %d, want the pet", struck, i, n.CurrentEnemy)
			}
		}
		f.w.mu.Unlock()
	}
}
