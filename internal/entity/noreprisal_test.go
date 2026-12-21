package entity

import (
	"testing"
	"time"

	"github.com/eqoa/server/internal/database"
)

// Fights a creature cannot answer (noreprisal.go): each ends, whole again, whatever pets are sent at it.

// pillarWorld is a floor at 10 with a pillar from floor to sky, wall-blind to walkers.
type pillarWorld struct{ x0, x1, z0, z1 float32 }

func (pillarWorld) Floor(_ uint8, _, _, _ float32) (float32, bool) { return 10, true }

func (g pillarWorld) Sees(_ uint8, x0, _, z0, x1, _, z1 float32) bool {
	const n = 200
	for i := 0; i <= n; i++ {
		t := float32(i) / n
		x, z := x0+(x1-x0)*t, z0+(z1-z0)*t
		if x >= g.x0 && x <= g.x1 && z >= g.z0 && z <= g.z1 {
			return false
		}
	}
	return true
}

// ledgeWorld is a floor at 10 and, past x 110, a ledge at 30 over it that no way leads up to.
type ledgeWorld struct{}

func (ledgeWorld) Floor(_ uint8, x, y, _ float32) (float32, bool) {
	if x > 110 && y+2 >= 30 {
		return 30, true
	}
	return 10, true
}

// summonerFight is a creature at (102, 10, 100) fighting a player at (x, y, 100), who sends pets.
func summonerFight(t *testing.T, g Ground, holds bool, x, y float32) *caster {
	t.Helper()
	c := newCaster(t)
	c.w.SetGround(g)
	c.npc.Name, c.npc.Level, c.npc.HP, c.npc.MaxHP = "Zek sentry", 64, 150000, 250000
	c.npc.SpawnX, c.npc.SpawnY, c.npc.SpawnZ = 102, 10, 100
	c.npc.LeashRadius = DefaultLeash
	c.w.SetAggroRules(map[string]AggroRule{"Zek sentry": {Aggressive: true, Holds: holds}})
	c.p.X, c.p.Y, c.p.HP, c.p.MaxHP = x, y, 1000000, 1000000
	c.npc.CurrentEnemy = c.p.ServerID
	c.npc.Threats = map[EntityID]int64{c.p.ServerID: 10}
	return c
}

// sendPets runs the fight for total: a pet beside the creature for up, none for gap, and again (up 0: no
// pets); each is called every tick. It returns when the creature gave up, or -1.
func (c *caster) sendPets(up, gap, total time.Duration, each func(d time.Duration)) time.Duration {
	var pet *NPC
	id := EntityID(5000)
	for d := time.Duration(0); d < total; d += 100 * time.Millisecond {
		c.w.TickCount++
		if each != nil {
			each(d)
		}
		if up > 0 {
			if phase := d % (up + gap); phase < up && pet == nil {
				id++
				pet = &NPC{ServerID: id, Name: "Red Swarming Death", Owner: c.p.ServerID, Level: 60, HP: 1 << 30, MaxHP: 1 << 30,
					X: c.npc.X, Y: c.npc.Y, Z: c.npc.Z + 3}
				c.w.NPCs[id] = pet
				c.npc.Threats[id] = 1000
				c.npc.CurrentEnemy = id
			} else if phase >= up && pet != nil {
				c.w.mu.Lock()
				c.w.killNPC(pet)
				c.w.dropAggroLocked(pet.ServerID)
				c.w.mu.Unlock()
				delete(c.w.NPCs, id)
				pet = nil
			}
		}
		c.chaseTick(d)
		if c.npc.CurrentEnemy == 0 {
			return d
		}
	}
	return -1
}

// Tallon Zek's sentry (Live, 2026-12-21): its summoner 15.5 off behind a pillar, it holds its post and sees
// no one, while pet after pet is sent at it. It gives up and is whole, with pets or none, and with pets
// that never leave it.
func TestACreatureHoldingItsPostGivesUpOnASummonerBehindAPillar(t *testing.T) {
	g := pillarWorld{108, 111, 95, 105}
	for _, tc := range []struct {
		what    string
		up, gap time.Duration
	}{{"no pets", 0, 0}, {"pet after pet", 5 * time.Second, 2 * time.Second}, {"always a pet", time.Hour, 0}} {
		c := summonerFight(t, g, true, 117.5, 10)
		at := c.sendPets(tc.up, tc.gap, time.Minute, nil)
		if at < chaseHeld-time.Second || at > chaseHeld+time.Second {
			t.Errorf("%s: gave up at %v, want about %v", tc.what, at, chaseHeld)
		}
		if c.npc.HP != c.npc.MaxHP {
			t.Errorf("%s: %d of %d hit points after it gave up", tc.what, c.npc.HP, c.npc.MaxHP)
		}
		if c.npc.X != 102 {
			t.Errorf("%s: moved off its post to %.1f", tc.what, c.npc.X)
		}
	}
}

// Stepping out for a moment every few seconds does not keep the fight.
func TestAPeekDoesNotKeepAHeldCreaturesFight(t *testing.T) {
	c := summonerFight(t, pillarWorld{108, 111, 95, 105}, true, 117.5, 10)
	at := c.sendPets(5*time.Second, 2*time.Second, time.Minute, func(d time.Duration) {
		c.p.Z = 100
		if d%(5*time.Second) < time.Second {
			c.p.Z = 130 // past the pillar's side, in plain sight
		}
	})
	if at < 0 {
		t.Error("a summoner who peeks out a second in five fought it for a minute")
	}
}

// The controls: the fight goes on while it can answer someone. A player in its reach, one in its sight, and
// one of two hidden while the other fights it.
func TestAHeldCreatureKeepsAFightItCanAnswer(t *testing.T) {
	g := pillarWorld{108, 111, 95, 105}
	c := summonerFight(t, g, true, 105, 10)
	if at := c.sendPets(5*time.Second, 2*time.Second, 30*time.Second, nil); at >= 0 {
		t.Errorf("a player in its reach: gave up at %v", at)
	}
	c = summonerFight(t, pillarWorld{}, true, 117.5, 10)
	if at := c.sendPets(5*time.Second, 2*time.Second, 30*time.Second, nil); at >= 0 {
		t.Errorf("a player in its sight: gave up at %v", at)
	}
	c = summonerFight(t, g, true, 117.5, 10)
	tank := &Player{ServerID: 1002, Name: "Tank", Level: 60, HP: 1000000, MaxHP: 1000000, X: 99, Y: 10, Z: 100}
	c.w.Players[tank.ServerID] = tank
	c.npc.Threats[tank.ServerID] = 5
	if at := c.sendPets(5*time.Second, 2*time.Second, 30*time.Second, nil); at >= 0 {
		t.Errorf("a tank at it, its healer behind the pillar: gave up at %v", at)
	}
	c = summonerFight(t, g, true, 117.5, 10) // the healer has its hate throughout
	c.w.Players[tank.ServerID] = tank
	c.npc.Threats[tank.ServerID] = 5
	if at := c.sendPets(0, 0, 30*time.Second, nil); at >= 0 {
		t.Errorf("a tank at it, its hate on the healer behind the pillar: gave up at %v", at)
	}
}

// In its sight past everything it casts is out of its answer too.
func TestAHeldCastersSightCountsAsFarAsItCasts(t *testing.T) {
	for _, tc := range []struct {
		x     float32
		keeps bool
	}{{140, true}, {190, false}} {
		c := summonerFight(t, pillarWorld{}, true, tc.x, 10)
		c.npc.tmpl = &ClassTemplate{farCasts: true, abilities: []templateAbility{
			{TemplateAbility: database.TemplateAbility{Kind: database.AbilityAoE, OutOfReach: true, Range: 80, From: 99}}}}
		if at := c.sendPets(0, 0, 30*time.Second, nil); (at < 0) != tc.keeps {
			t.Errorf("a player %.0f off: gave up at %v, want kept %v", tc.x-102, at, tc.keeps)
		}
	}
}

// A creature free to run, its enemy on a ledge no way leads to: pets sent between do not start its wait
// again, nor does pacing about up there.
func TestPetsAndPacingDoNotKeepAFightFromALedge(t *testing.T) {
	c := summonerFight(t, ledgeWorld{}, false, 114, 30)
	if at := c.sendPets(3*time.Second, 4*time.Second, 2*time.Minute, nil); at < 0 {
		t.Error("pet after pet from the ledge: it never gave up")
	} else if c.w.homeSystem(c.at(at)); c.npc.X == 102 && c.npc.HP != c.npc.MaxHP {
		t.Errorf("home with %d of %d hit points", c.npc.HP, c.npc.MaxHP)
	}
	c = summonerFight(t, ledgeWorld{}, false, 130, 30)
	at := c.sendPets(0, 0, 2*time.Minute, func(d time.Duration) {
		// up and down the ledge at a run, 40 each way
		const leg = 5 * time.Second
		s := float32(d%(2*leg)) / float32(leg)
		if s > 1 {
			s = 2 - s
		}
		c.p.X = 130 + 40*s
	})
	if at < 0 {
		t.Error("a player pacing the ledge: it never gave up")
	}
}

// The control: a kiter on the creature's own floor, out of its reach all along, is chased, never given up on.
func TestAKiterOnItsFloorIsNotGivenUpOn(t *testing.T) {
	c := summonerFight(t, pillarWorld{}, false, 114, 10)
	at := c.sendPets(0, 0, 25*time.Second, func(d time.Duration) { c.p.X = 114 + 9.5*float32(d.Seconds()) })
	if at >= 0 {
		t.Errorf("gave up on a kiter at %v", at)
	}
}
