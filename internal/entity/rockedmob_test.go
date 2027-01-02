package entity

import (
	"os"
	"testing"
	"time"

	"github.com/eqoa/server/internal/ground"
)

// stripGround is a flat floor at 10 with a strip across it (x 5 to 5.3, the whole
// way: nothing goes round it) narrower than a route's samples: under a slab's
// edge, or, rock, in rock that stands to 50.
type stripGround struct{ rock bool }

func (g stripGround) on(x float32) bool { return x > 5 && x < 5.3 }

func (g stripGround) Floor(_ uint8, x, y, _ float32) (float32, bool) {
	s := float32(10)
	if g.rock && g.on(x) {
		s = 50
	}
	if s > y+2 {
		return y, false
	}
	return s, true
}

func (g stripGround) Stand(world uint8, x, y, z float32) (float32, bool, bool, bool) {
	f, ok := g.Floor(world, x, y, z)
	return f, false, ok && !g.rock && g.on(x), ok
}

// stripStarts runs see from each of twenty places a twentieth of a unit apart:
// where a step lands on the strip and where the samples do depends on it.
func stripStarts(t *testing.T, g stripGround, see func(w *World, npc *NPC)) {
	t.Helper()
	for i := 0; i < 20; i++ {
		w := roamWorld(t)
		w.SetGround(g)
		npc := addNPC(w, 100, "Overlord Xrag", float32(i)/20, 0, creatureModel, 66)
		npc.Y, npc.SpawnY = 10, 10
		see(w, npc)
	}
}

// A way round under a slab's edge narrower than its samples is run, past the
// edge, to its enemy (Overlord Xrag on his temple's stairs stood for ever, each
// tick's search finding the way its first step was refused).
func TestAChasePassesUnderANarrowEdge(t *testing.T) {
	stripStarts(t, stripGround{}, func(w *World, npc *NPC) {
		from := npc.X
		if ok, _ := chaseOver(w, npc, 20, 10, 0, 300); !ok {
			t.Errorf("from %.2f: stands at %.2f, never at its enemy", from, npc.X)
		}
	})
}

// One whose way's steps the ground refuses gives up as any chase the ground holds,
// and never stands there for ever.
func TestAChaseWhoseWayIsRefusedGivesUp(t *testing.T) {
	stripStarts(t, stripGround{rock: true}, func(w *World, npc *NPC) {
		from := npc.X
		ok, at := chaseOver(w, npc, 20, 10, 0, 300)
		if n := len(at) - 1; !ok && n >= 300 {
			t.Errorf("from %.2f: stood at %.2f for %d ticks, neither there nor giving up", from, npc.X, n)
		} else if !ok && time.Duration(n)*100*time.Millisecond < chaseHeld {
			t.Errorf("from %.2f: gave up after %d ticks, before chaseHeld", from, n)
		}
	})
}

// Nor on its way home.
func TestAWayHomeThatIsRefusedEndsAtHome(t *testing.T) {
	stripStarts(t, stripGround{rock: true}, func(w *World, npc *NPC) {
		from := npc.X
		npc.chase = chaseState{on: true, fromX: 20, fromY: 10, fromZ: 0}
		w.goHomeLocked(npc)
		now := time.Unix(1_800_000_000, 0)
		for i := 0; i < 400 && npc.chase.returning; i++ {
			now = now.Add(100 * time.Millisecond)
			w.TickCount++
			w.homeSystem(now)
		}
		if npc.chase.returning || distXZ(npc.X, npc.Z, 20, 0) > 0.5 {
			t.Errorf("from %.2f: at %.2f after 40 s, not home at 20", from, npc.X)
		}
	})
}

// A player on a ledge no way leads to, who shoots again as it goes home, does not
// wear it down a give-up at a time: it is whole at each.
func TestAShotOnItsWayHomeKeepsNoHurt(t *testing.T) {
	c := summonerFight(t, ledgeWorld{}, false, 114, 30)
	gave := 0
	for d := time.Duration(0); d < time.Minute; d += 100 * time.Millisecond {
		c.w.TickCount++
		if d%(3*time.Second) == 0 {
			c.w.mu.Lock()
			c.npc.HP -= 100
			c.w.updateAggro(c.npc, c.p.ServerID, 100)
			c.w.mu.Unlock()
		}
		had := c.npc.CurrentEnemy != 0
		c.chaseTick(d)
		if had && c.npc.CurrentEnemy == 0 {
			gave++
			if c.npc.HP != c.npc.MaxHP {
				t.Fatalf("give-up %d: %d of %d hit points", gave, c.npc.HP, c.npc.MaxHP)
			}
		}
		c.w.mu.Lock()
		c.w.homeSystem(c.at(d))
		c.w.mu.Unlock()
	}
	if gave < 2 {
		t.Errorf("gave up %d times in a minute, want it again and again", gave)
	}
}

// Its enemy alone out of its reach and the group at it: its hurt is kept at the
// give-up, for the group's next hit. The controls: the same player past its reach,
// or dead, and it is whole.
func TestAGroupAtItKeepsItsHurtWhenItGivesUp(t *testing.T) {
	for _, tc := range []struct {
		what string
		x    float32
		hp   int
		kept bool
	}{{"in its reach", 3, 100, true}, {"out of its reach", 30, 100, false}, {"dead", 3, 0, false}} {
		w := roamWorld(t)
		npc := addNPC(w, 100, "Overlord Xrag", 0, 0, creatureModel, 66)
		npc.HP, npc.MaxHP = 40, 100
		npc.chase = chaseState{on: true, fromX: 50}
		p := &Player{ServerID: 1002, Level: 60, HP: tc.hp, MaxHP: 100, X: tc.x}
		w.Players[p.ServerID] = p
		npc.Threats = map[EntityID]int64{p.ServerID: 5}
		npc.CurrentEnemy = p.ServerID
		w.giveUpLocked(npc)
		if kept := npc.HP == 40; kept != tc.kept {
			t.Errorf("a player %s: %d of 100 hit points at the give-up", tc.what, npc.HP)
		}
		if tc.kept && !npc.chase.evaded {
			t.Errorf("a player %s: not to be whole once home", tc.what)
		}
	}
}

// The Elephant Graveyard's temple on the real ground (EQOA_GROUND_DIR): from the
// places round it where Overlord Xrag and a child of his stood frozen, they come
// to their enemy.
func TestRealXragsAreNotRockedAtTheirTemple(t *testing.T) {
	dir := os.Getenv("EQOA_GROUND_DIR")
	if dir == "" {
		t.Skip("EQOA_GROUND_DIR not set")
	}
	g, err := ground.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer g.Close()
	// his body's edge: how high his knee is says which ways are clear to him
	const body = 139200047
	was := modelRadii.Load()
	defer modelRadii.Store(was)
	SetModelRadii(map[uint32]float32{body: 2.878})
	lord, child := [3]float32{14981.3, 33.9062, 27408.3}, [3]float32{15022.5, 15.28, 27402.8}
	for _, c := range []struct{ from, to [3]float32 }{
		{lord, [3]float32{14995.3, 15.31, 27394.3}},
		{lord, [3]float32{14999.3, 15.31, 27408.3}},
		{lord, [3]float32{15003.3, 15.31, 27404.3}},
		{lord, [3]float32{15007.3, 15.31, 27396.3}},
		{child, [3]float32{15004.5, 15.31, 27386.8}},
		{child, [3]float32{15008.5, 15.31, 27390.8}},
	} {
		w := roamWorld(t)
		w.SetGround(g)
		npc := addNPC(w, 100, "Overlord Xrag", c.from[0], c.from[2], body, 66)
		npc.Size, npc.Y, npc.SpawnY = 1, c.from[1], c.from[1]
		if ok, _ := chaseOver(w, npc, c.to[0], c.to[1], c.to[2], 600); !ok {
			t.Errorf("from %v to %v: stands at (%.1f, %.1f, %.1f)", c.from, c.to, npc.X, npc.Y, npc.Z)
		}
	}
}
