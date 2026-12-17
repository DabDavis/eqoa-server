package entity

import (
	"testing"
	"time"
)

// martyrRig is the breastplate's wearer, hurt, with a group: one near, one past
// its range, one near and dead, and a stranger beside it.
func martyrRig(t *testing.T) (r *areaRig, crab *NPC, near, far, dead, stranger *Player) {
	t.Helper()
	r = newAreaRig(t)
	s, ok := WornShieldOf(1051, "Martyr's Breastplate")
	if !ok || s.SelfCost != 100 || s.GroupHeal != 50 || s.GroupPower != 50 {
		t.Fatalf("Martyr's Breastplate: %+v %v", s, ok)
	}
	r.p.Gear.Shields = []WornShield{s}
	near = r.player(1002, "Near", r.p.X+15, r.p.Z)
	far = r.player(1003, "Far", r.p.X+25, r.p.Z)
	dead = r.player(1004, "Dead", r.p.X+5, r.p.Z)
	stranger = r.player(1005, "Stranger", r.p.X+5, r.p.Z)
	r.w.groups = map[uint32]*Group{7: {ID: 7, Members: []EntityID{r.p.ServerID, 1002, 1003, 1004}}}
	for _, q := range []*Player{r.p, near, far, dead} {
		q.GroupID = 7
	}
	for _, q := range []*Player{r.p, near, far, dead, stranger} {
		q.MaxPower, q.Power = 1000, 100
		q.HP = 500
	}
	dead.HP = 0
	return r, r.creature(2001, "Desert Crab", r.p.X+2, r.p.Z), near, far, dead, stranger
}

func (r *areaRig) shieldsAnswer(npc *NPC) {
	r.w.mu.Lock()
	defer r.w.mu.Unlock()
	r.w.playerShieldsLocked(r.sess, r.p, npc, r.t0.Add(time.Second))
}

// A creature's hit costs the wearer 100 and gives it and its living group within 20 of it
// 50 hit points and 50 power.
func TestMartyrsBreastplateCostsItsWearerAndGivesItsGroup(t *testing.T) {
	r, crab, near, far, dead, stranger := martyrRig(t)
	hp := crab.HP
	r.shieldsAnswer(crab)
	for _, k := range []struct {
		p         *Player
		hp, power int
	}{{r.p, 450, 150}, {near, 550, 150}, {far, 500, 100}, {dead, 0, 100}, {stranger, 500, 100}} {
		if k.p.HP != k.hp || k.p.Power != k.power {
			t.Errorf("%s: %d HP %d power, want %d and %d", k.p.Name, k.p.HP, k.p.Power, k.hp, k.power)
		}
	}
	if crab.HP != hp {
		t.Errorf("the crab was hurt: %d of %d", crab.HP, hp)
	}
	// near its most: no further than it
	near.HP, near.Power = near.MaxHPNow()-10, near.MaxPowerNow()-10
	r.shieldsAnswer(crab)
	if near.HP != near.MaxHPNow() || near.Power != near.MaxPowerNow() {
		t.Errorf("past its most: %d/%d HP, %d/%d power", near.HP, near.MaxHPNow(), near.Power, near.MaxPowerNow())
	}
}

// Its price can kill its wearer, whose group then gains nothing; a dummy's hit leaves it 1.
func TestMartyrsBreastplateCanKillItsWearer(t *testing.T) {
	r, crab, near, _, _, _ := martyrRig(t)
	r.p.HP = 100
	r.shieldsAnswer(crab)
	if !r.p.IsDead() || !r.p.respawnPending() {
		t.Errorf("the wearer at 100: %d HP, its death told %v", r.p.HP, r.p.respawnPending())
	}
	if near.HP != 500 || near.Power != 100 {
		t.Errorf("the group gained by a dead wearer: %d HP, %d power", near.HP, near.Power)
	}

	r, dummy, _, _, _, _ := martyrRig(t)
	dummy.Dummy = SparringDummy
	r.p.HP = 60
	r.shieldsAnswer(dummy)
	if r.p.HP != 51 || r.p.respawnPending() {
		t.Errorf("a dummy's hit at 60: %d HP, want 1 and the 50 back", r.p.HP)
	}
}
