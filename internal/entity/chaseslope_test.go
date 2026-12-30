package entity

import (
	"testing"
	"time"
)

// steepBank is a bank that rises rise a unit to the east of x0, y0 west of it.
type steepBank struct{ x0, y0, rise float32 }

func (g steepBank) Floor(_ uint8, x, y, _ float32) (float32, bool) {
	s := g.y0 + max(x-g.x0, 0)*g.rise
	if s > y+2 {
		return y, false
	}
	return s, true
}

// Live petition 8336: a creature that comes up or down a steep bank to its
// enemy stands within that player's own reach, height and all, and fights
// from there. It stood 4 off across the ground whatever the bank, 4.9 off on
// this one, past a player's 4.5. The controls: on the level it stands where
// it did, and one that can come no nearer still fights (a wall of its own
// height would hold it: the bank's too steep for it to climb).
func TestACreatureOnABankStandsInItsEnemysReach(t *testing.T) {
	for _, c := range []struct {
		name        string
		rise        float32
		up          bool // its enemy over it on the bank, else under
		least, most float32
	}{
		{"its enemy up a steep bank", 0.7, true, 3.0, 3.7},
		{"its enemy down a steep bank", 0.7, false, 3.0, 3.7},
		{"the control: on the level", 0, true, 3.9, 4.1},
	} {
		t.Run(c.name, func(t *testing.T) {
			r := newCaster(t)
			r.npc.Name, r.npc.Level, r.npc.HP, r.npc.MaxHP = "ancient gharial", 45, 9000, 9000
			r.npc.OffMod, r.npc.WeaponDamage = NPCOffMod(45), NPCWeaponDamage(45)
			r.npc.LeashRadius = DefaultLeash
			g := steepBank{x0: r.npc.X - 40, y0: r.npc.Y - 40*c.rise, rise: c.rise}
			r.w.SetGround(g)
			off := float32(10)
			if !c.up {
				off = -10
			}
			r.p.X, r.p.Z = r.npc.X+off, r.npc.Z
			r.p.Y = g.y0 + (r.p.X-g.x0)*g.rise
			r.p.HP, r.p.MaxHP = 5000, 5000
			r.p.Swing.Reach = meleeReach
			r.npc.CurrentEnemy = r.p.ServerID
			r.npc.Threats = map[EntityID]int64{r.p.ServerID: 10}
			for d := time.Duration(0); d <= 8*time.Second; d += 100 * time.Millisecond {
				r.chaseTick(d)
			}
			across, whole := distXZ(r.npc.X, r.npc.Z, r.p.X, r.p.Z), dist3(r.npc.X, r.npc.Y, r.npc.Z, r.p.X, r.p.Y, r.p.Z)
			if across < c.least || across > c.most {
				t.Errorf("stands %.2f off across the ground (%.2f whole), want %.1f to %.1f", across, whole, c.least, c.most)
			}
			if !inReach(r.p, r.npc) {
				t.Errorf("stands %.2f off its enemy, past its reach of %.2f", whole, r.p.Swing.Reach+npcReachExtra(r.npc))
			}
			if r.p.HP == 5000 {
				t.Error("never hit its enemy")
			}
		})
	}
}
