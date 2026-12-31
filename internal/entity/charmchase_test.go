package entity

import (
	"testing"
	"time"
)

// charmSlab is level ground at 50 with a floor low over it for x in [x0, x1]
// (Stand's roofed).
type charmSlab struct{ x0, x1 float32 }

func (g charmSlab) Floor(_ uint8, _, y, _ float32) (float32, bool) { return 50, y >= 48 }
func (g charmSlab) Stand(_ uint8, x, y, _ float32) (float32, bool, bool, bool) {
	return 50, false, x >= g.x0 && x <= g.x1, y >= 48
}

// charmChaseRig is a creature charmed 30 off its master with what is left of a
// fight on it: none ("idle"), its chase ("chasing"), or its way home, 60 off
// the other way ("returning"). The crab stands by its master.
func charmChaseRig(t *testing.T, g Ground, state string) (*petRig, *NPC) {
	t.Helper()
	r, n, _ := charmRig(t)
	w := r.w
	w.SetGround(g)
	put := func(n *NPC, x float32) {
		w.SpatialIndex.Update(n.ServerID, n.X, n.Z, x, 5425)
		n.X, n.Y, n.Z = x, 50, 5425
		n.HP, n.MaxHP = 1_000_000, 1_000_000
	}
	put(n, 8635)
	n.SpawnX, n.SpawnY, n.SpawnZ = 8575, 50, 5425
	r.p.X, r.p.Y, r.p.Z = 8665, 50, 5425
	put(r.enemy, 8665)
	w.mu.Lock()
	defer w.mu.Unlock()
	if state != "idle" {
		n.chase = chaseState{on: true, fromX: 8575, fromY: 50, fromZ: 5425}
	}
	if state == "returning" {
		w.goHomeLocked(n)
		if !n.chase.returning {
			t.Fatal("it is not on its way home")
		}
	}
	s := captivation()
	w.charmLocked(r.p, r.sess, n, &s, r.at(10*time.Second))
	return r, n
}

// charmTurns runs ticks from to to of the fights', the way home's and the
// pets' systems, in the world's order.
func charmTurns(r *petRig, from, to int) {
	r.w.mu.Lock()
	defer r.w.mu.Unlock()
	for i := from; i <= to; i++ {
		r.w.TickCount++
		now := r.at(10*time.Second + time.Duration(i)*100*time.Millisecond)
		r.w.aiSystem(now)
		r.w.homeSystem(now)
		r.w.petSystem(now)
	}
}

// Slagbreath petition 6839 (2026-12-24): "Charmed mobs not pathing when sent
// to attack. Charmed mobs often stuck in 1 spot before they follow if at all".
// A creature charmed on its way home from a fight was walked there still
// (homeSystem) while its master's orders moved it (petSystem): sent at a
// target 30 off it was 40 off ten seconds later. One charmed in its fight kept
// its chase, whose steps never go under a floor (movedUnderLocked), and stood
// before a low one until it was put beside its master. The control: one
// charmed idle.
func TestACharmedCreatureLeavesItsLastFight(t *testing.T) {
	for _, g := range []struct {
		name   string
		ground charmSlab
	}{{"on open ground", charmSlab{1, 0}}, {"under a low floor", charmSlab{8645, 8650}}} {
		for _, state := range []string{"idle", "chasing", "returning"} {
			t.Run("follows, "+state+", "+g.name, func(t *testing.T) {
				r, n := charmChaseRig(t, g.ground, state)
				charmTurns(r, 1, 40)
				if d := distXZ(n.X, n.Z, r.p.X, r.p.Z); d > 8 {
					t.Errorf("after 4 s it stands %.1f off its master, from 30", d)
				}
			})
		}
	}
	for _, state := range []string{"idle", "chasing", "returning"} {
		t.Run("attacks, "+state, func(t *testing.T) {
			r, n := charmChaseRig(t, charmSlab{1, 0}, state)
			r.w.mu.Lock()
			r.w.pets[r.p.ServerID].target = r.enemy.ServerID
			r.w.mu.Unlock()
			charmTurns(r, 1, 40)
			if d := distXZ(n.X, n.Z, r.enemy.X, r.enemy.Z); d > petReach {
				t.Errorf("after 4 s it stands %.1f off its target, from 30", d)
			}
		})
	}
}

// One charmed on its way home still goes there once it is let go.
func TestACreatureCharmedOnItsWayHomeGoesHomeFreed(t *testing.T) {
	r, n := charmChaseRig(t, charmSlab{1, 0}, "returning")
	charmTurns(r, 1, 40)
	r.w.mu.Lock()
	r.w.releaseCharmLocked(r.w.pets[r.p.ServerID], r.sess, "", false)
	r.w.mu.Unlock()
	charmTurns(r, 41, 300)
	if d := distXZ(n.X, n.Z, 8575, 5425); d > 1 || n.chase.on || n.chase.returning {
		t.Errorf("freed, it stands %.1f off its home (chase on %v, returning %v)", d, n.chase.on, n.chase.returning)
	}
}

// Slagbreath petition 8731 (2026-12-31): "The mob just runs away when it
// expires now. It used to aggro on me". One charmed in its fight kept that
// fight's place, and freed with its master far from there (a charm is carried
// far) gave up at once. It turns on its master where it goes free, and goes to
// its spawn once that fight is over.
func TestACreatureFreedFarFromItsFightTurnsOnItsMaster(t *testing.T) {
	r, n := charmChaseRig(t, charmSlab{1, 0}, "chasing")
	w := r.w
	w.mu.Lock()
	ox := n.X
	n.X, r.p.X = 9170, 9200
	w.SpatialIndex.Update(n.ServerID, ox, n.Z, n.X, n.Z)
	w.SpatialIndex.Update(r.p.ServerID, 8665, r.p.Z, r.p.X, r.p.Z)
	w.releaseCharmLocked(w.pets[r.p.ServerID], r.sess, charmWornOff, true)
	w.mu.Unlock()
	charmTurns(r, 1, 40)
	if d := distXZ(n.X, n.Z, r.p.X, r.p.Z); d > 8 || n.CurrentEnemy != r.p.ServerID || n.chase.returning {
		t.Fatalf("freed by its master it stands %.1f off them (enemy %d, returning %v), want on them", d, n.CurrentEnemy, n.chase.returning)
	}
	w.mu.Lock()
	r.p.X = 9900
	w.SpatialIndex.Update(r.p.ServerID, 9200, r.p.Z, r.p.X, r.p.Z)
	w.mu.Unlock()
	charmTurns(r, 41, 1400)
	if d := distXZ(n.X, n.Z, n.SpawnX, n.SpawnZ); d > 1 || n.chase.on || n.chase.returning {
		t.Errorf("its fight over it stands %.1f off its spawn (chase on %v, returning %v)", d, n.chase.on, n.chase.returning)
	}
}
