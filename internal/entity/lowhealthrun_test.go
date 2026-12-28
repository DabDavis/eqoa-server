package entity

import (
	"math"
	"testing"
	"time"

	"github.com/eqoa/server/internal/database"
)

const (
	gnollBody  uint32 = 0xCF415561
	goblinBody uint32 = 0x6C7C07ED
	giantBody  uint32 = 0x72A8FDBB
)

// runFix is a world with the run on and a player at (1000, 1000).
func runFix(t *testing.T) *aggroFix {
	f := newAggroFix(t, 40)
	f.w.SetLowHealthRun(true)
	return f
}

// fightAt has n fight the player with hp left of its 500.
func (f *aggroFix) fightAt(n *NPC, hp int) {
	f.w.mu.Lock()
	defer f.w.mu.Unlock()
	n.HP = hp
	f.w.addThreatLocked(n, f.p.ServerID, 10)
	f.w.wakeNPCLocked(n)
}

// ticks runs the fights and the ways home for d, a tenth of a second a tick.
func (f *aggroFix) ticks(d time.Duration) {
	for end := f.now.Add(d); f.now.Before(end); {
		f.now = f.now.Add(100 * time.Millisecond)
		f.w.mu.Lock()
		f.w.TickCount++
		f.w.aiSystem(f.now)
		f.w.homeSystem(f.now)
		f.w.npcRegenSystem(f.now)
		f.w.mu.Unlock()
	}
}

func TestAGnollNearDeathTurnsAndRuns(t *testing.T) {
	f := runFix(t)
	n := f.npc(100, "gnoll scout", 20, gnollBody, 1003, 1000)
	n.WeaponDamage, n.OffMod = NPCWeaponDamage(20), NPCOffMod(20)
	f.fightAt(n, 26) // over 5%
	f.ticks(time.Second)
	if n.lowRun.on() || n.X > 1003.5 {
		t.Fatalf("it ran at 26 of 500 (x %.2f)", n.X)
	}
	n.HP = 25
	hp := f.p.HP
	f.ticks(10 * time.Second)
	if want := 1003 + NPCChaseSpeed*lowRunPace*10; math.Abs(float64(n.X-want)) > 1 || !near(n.Z, 1000) {
		t.Errorf("at (%.2f, %.2f) after 10 s, want x about %.2f", n.X, n.Z, want)
	}
	if !near(n.Facing, math.Pi/2) || !near(n.VelX, NPCChaseSpeed*lowRunPace) {
		t.Errorf("facing %.2f, velocity %.2f: want its back to the player, a quarter of its run", n.Facing, n.VelX)
	}
	if f.p.HP != hp {
		t.Errorf("it hit the player for %d while it ran", hp-f.p.HP)
	}
	if n.HP != 25 || !f.attacks(n) {
		t.Errorf("HP %d, enemy %d: it neither heals nor forgets while it runs", n.HP, n.CurrentEnemy)
	}
}

func TestARunnerAttacksNoOneEvenCaught(t *testing.T) {
	f := runFix(t)
	n := f.npc(100, "gnoll scout", 20, gnollBody, 1003, 1000)
	n.WeaponDamage, n.OffMod = NPCWeaponDamage(20), NPCOffMod(20)
	f.fightAt(n, 20)
	for i := 0; i < 100; i++ {
		f.p.X, f.p.Z = n.X-2, n.Z // on its heels
		f.ticks(100 * time.Millisecond)
	}
	if f.p.HP != f.p.MaxHP {
		t.Errorf("the player lost %d to a runner", f.p.MaxHP-f.p.HP)
	}
}

func TestARunEndsAfterAMinuteAndItHealsByTheUsualRules(t *testing.T) {
	f := runFix(t)
	n := f.npc(100, "gnoll scout", 20, gnollBody, 1003, 1000)
	f.fightAt(n, 20)
	f.ticks(59 * time.Second)
	if !n.lowRun.on() || n.HP != 20 {
		t.Fatalf("at 59 s: running %v, HP %d", n.lowRun.on(), n.HP)
	}
	f.ticks(2 * time.Second)
	if n.lowRun.on() || n.CurrentEnemy != 0 || !n.chase.returning {
		t.Fatalf("past a minute: running %v, enemy %d, going home %v", n.lowRun.on(), n.CurrentEnemy, n.chase.returning)
	}
	f.ticks(7 * time.Second)
	if n.HP != 20 {
		t.Errorf("HP %d within npcCalmFirst of its run's end: not whole at once", n.HP)
	}
	f.ticks(5 * time.Second)
	if n.HP <= 20 || n.HP == n.MaxHP {
		t.Errorf("HP %d after its first heal out of the fight", n.HP)
	}
	f.ticks(60 * time.Second)
	if n.HP != n.MaxHP || !near(n.X, 1003) {
		t.Errorf("HP %d at x %.2f: want whole, back where it fought", n.HP, n.X)
	}
}

func TestARunnerHealedByAFriendFightsOn(t *testing.T) {
	f := runFix(t)
	n := f.npc(100, "gnoll scout", 20, gnollBody, 1003, 1000)
	f.fightAt(n, 20)
	f.ticks(3 * time.Second)
	n.HP = 200
	f.ticks(3 * time.Second)
	if n.lowRun.on() || n.X > 1005 || !f.attacks(n) {
		t.Errorf("healed: running %v at x %.2f, enemy %d", n.lowRun.on(), n.X, n.CurrentEnemy)
	}
}

func TestARootHoldsARunnerAndASnareSlowsIt(t *testing.T) {
	f := runFix(t)
	n := f.npc(100, "gnoll scout", 20, gnollBody, 1003, 1000)
	f.fightAt(n, 20)
	n.Effects = []*ActiveEffect{{Root: true, Until: f.now.Add(5 * time.Second)}}
	f.ticks(4 * time.Second)
	if !near(n.X, 1003) || n.moving() {
		t.Errorf("rooted, it moved to %.2f", n.X)
	}
	slow := &ActiveEffect{Until: f.now.Add(time.Hour)}
	slow.Rules.SpeedPct = -90
	n.Effects = []*ActiveEffect{slow}
	f.ticks(time.Second)
	if !near(n.VelX, NPCChaseSpeed*0.1) {
		t.Errorf("snared by 90%%, its pace is %.2f", n.VelX)
	}
}

// It runs in among its friends: none joins until the player hits it there.
func TestARunnersFriendsJoinOnlyAtAHit(t *testing.T) {
	f := runFix(t)
	f.w.factions.hits = keyedHits(map[string][]FactionHit{"gnoll scout": {{"Gnolls", -10}}, "gnoll guard": {{"Gnolls", -10}}})
	f.w.SetSocialRules(map[string]SocialRule{"gnoll guard": {Social: true, Faction: "Gnolls"}})
	n := f.npc(100, "gnoll scout", 20, gnollBody, 1003, 1000)
	friend := f.npc(101, "gnoll guard", 20, gnollBody, 1030, 1000)
	f.fightAt(n, 20)
	f.ticks(11 * time.Second)
	if d := distXZ(n.X, n.Z, friend.X, friend.Z); d > DefaultSocialRadius {
		t.Fatalf("it is still %.1f off its friend", d)
	}
	if friend.CurrentEnemy != 0 {
		t.Fatal("its friend joined with no one hitting it")
	}
	f.hit(n, 1)
	if !f.attacks(friend) {
		t.Error("a hit on it beside its friend called no one")
	}
}

func TestWhoRuns(t *testing.T) {
	f := runFix(t)
	f.w.SetUndeadTags(map[string]bool{"garble": true})
	f.w.sets.listedBosses = map[string]bool{"grand gnoll": true}
	id := EntityID(100)
	at := func(name string, body uint32, world uint8, x, z float32) *NPC {
		id++
		n := f.npc(id, name, 30, body, x, z)
		n.World = world
		f.w.applyRaidBossCombatLocked(n)
		return n
	}
	for _, c := range []struct {
		n    *NPC
		want bool
	}{
		{at("bandit", humanBody, 0, 1000, 1000), true},
		{at("Guard Alinon", humanBody, 0, 1000, 1000), true},
		{at("Razgut", gnollBody, 0, 1000, 1000), true},
		{at("brown bear", bearBody, 0, 1000, 1000), false},
		{at("snow griffon", 0x41DD6575, 0, 1000, 1000), false},
		{at("skeletal gnoll", gnollBody, 0, 1000, 1000), false},
		{at("garble", humanBody, 0, 1000, 1000), false}, // npcundead's word
		{at("Grand Gnoll", gnollBody, 0, 1000, 1000), false},
		{at("Lord Pickclaw", goblinBody, 0, 1000, 1000), false},
		{at("Solusek champion", goblinBody, 3, 4900, 4400), true},
		{at("clan kolbok guard", 0xCFC478EE, 3, 4900, 4400), true},
		{at("fire giant", giantBody, 3, 4900, 4400), false},
		{at("fire giant", giantBody, 3, 6500, 5000), true},
		{at("Ice goblin warrior", 0x27A4E554, 0, 4861, 4396), true},
		{at("Ice giant warder", 0x8117C627, 0, 4861, 4396), true},
		{at("hermit", humanBody, 0, 4861, 4396), false},
		{at("Training Dummy", humanBody, 0, 1000, 1000), true},
	} {
		if c.n.Name == "Training Dummy" {
			c.n.Dummy, c.want = DummyKind(1), false
		}
		if got := f.w.runsLowLocked(c.n); got != c.want {
			t.Errorf("%s in world %d at (%.0f, %.0f) runs: %v", c.n.Name, c.n.World, c.n.X, c.n.Z, got)
		}
	}
	n := at("gnoll seer", gnollBody, 0, 1000, 1000)
	n.tmpl = &ClassTemplate{enrage: &database.TemplateAbility{}}
	if f.w.runsLowLocked(n) {
		t.Error("one that enrages near death runs")
	}
}

func TestNoOneRunsWithTheSwitchOff(t *testing.T) {
	f := newAggroFix(t, 40)
	n := f.npc(100, "gnoll scout", 20, gnollBody, 1003, 1000)
	f.fightAt(n, 5)
	f.ticks(5 * time.Second)
	if n.lowRun.on() || n.X > 1003.5 {
		t.Errorf("it ran to %.2f", n.X)
	}
}

// Its cast and its special under way are dropped as it turns, others' kept.
func TestARunnerDropsItsCast(t *testing.T) {
	f := runFix(t)
	n := f.npc(100, "gnoll seer", 20, gnollBody, 1003, 1000)
	o := f.npc(101, "gnoll seer", 20, gnollBody, 1090, 1000)
	f.fightAt(n, 20)
	n.tfight = &templateFight{busy: f.now.Add(time.Minute)}
	late := f.now.Add(time.Hour)
	f.w.npcCasts = []*npcCast{{npc: n, lands: late}, {npc: o, lands: late}}
	n.tfight.swings = []queuedSwing{{at: late, crit: 7}}
	f.w.critStrikes = []critStrike{{npc: n, fight: n.tfight, id: 7, lands: late}, {npc: o, lands: late}}
	f.ticks(time.Second)
	if len(f.w.npcCasts) != 1 || f.w.npcCasts[0].npc != o || len(f.w.critStrikes) != 1 || f.w.critStrikes[0].npc != o {
		t.Errorf("%d casts and %d specials left, want the other's one of each", len(f.w.npcCasts), len(f.w.critStrikes))
	}
	if len(n.tfight.swings) != 0 {
		t.Error("its dropped special still has a red swing to show")
	}
	if !n.moving() {
		t.Error("its dropped cast still holds it")
	}
}

// At a cliff's edge it turns along it, never over, and stays on its terrace.
func TestARunnerKeepsOffACliff(t *testing.T) {
	f := runFix(t)
	f.w.SetGround(ledgeGround{rampZ0: 9000, rampZ1: 9010}) // a drop of ten at x 0
	n := f.npc(100, "gnoll scout", 20, gnollBody, -8, 0)
	f.p.X, f.p.Z = -12, 0
	f.w.SpatialIndex.Update(f.p.ServerID, 1000, 1000, -12, 0)
	f.fightAt(n, 20)
	for i := 0; i < 300; i++ {
		f.ticks(100 * time.Millisecond)
		if n.X >= 0 || n.Y < 9.9 {
			t.Fatalf("over the edge at (%.1f, %.1f, %.1f)", n.X, n.Y, n.Z)
		}
	}
	if d := distXZ(n.X, n.Z, -8, 0); d < 20 {
		t.Errorf("it got %.1f off in 30 s: stuck at the edge", d)
	}
}

// Whatever way it is chased, its heading is one its channel can carry.
func TestARunnersHeadingIsWithinATurn(t *testing.T) {
	f := runFix(t)
	n := f.npc(100, "gnoll scout", 20, gnollBody, 1000, 1000)
	n.lowRun.heading = 6
	for _, by := range [][2]float32{{0, 0}, {3, 0}, {-3, 0}, {0, 3}, {0, -3}, {1, -3}, {-1, -3}} {
		for _, turn := range lowRunTurns {
			old := lowRunTurns
			lowRunTurns = []float32{turn}
			f.w.aimLowRunLocked(n, 1000+by[0], 1000+by[1])
			lowRunTurns = old
			if h := n.lowRun.heading; h < 0 || h >= 2*math.Pi {
				t.Errorf("chased from (%.0f, %.0f), turned %.2f: heading %.2f", by[0], by[1], turn, h)
			}
		}
	}
}

// blindGround knows no floor, and a wall at x 1010 that nothing sees through.
type blindGround struct{}

func (blindGround) Floor(_ uint8, _, y, _ float32) (float32, bool) { return y, false }
func (blindGround) Sees(_ uint8, x0, _, _, x1, _, _ float32) bool  { return (x0 < 1010) == (x1 < 1010) }

func TestARunnerOffTheGroundPassesNoWall(t *testing.T) {
	f := runFix(t)
	f.w.SetGround(blindGround{})
	n := f.npc(100, "gnoll scout", 20, gnollBody, 1003, 1000)
	f.fightAt(n, 20)
	f.ticks(30 * time.Second)
	if n.X >= 1010 {
		t.Errorf("it ran through the wall to %.1f", n.X)
	}
	if distXZ(n.X, n.Z, 1003, 1000) < 10 {
		t.Errorf("it stands at (%.1f, %.1f): stuck at the wall", n.X, n.Z)
	}
}

// A run left over from another fight does not end this one: it runs anew.
func TestAnOldRunIsNotThisFights(t *testing.T) {
	f := runFix(t)
	n := f.npc(100, "gnoll scout", 20, gnollBody, 1003, 1000)
	n.lowRun = lowRun{until: f.now.Add(-time.Hour)}
	f.fightAt(n, 20)
	f.ticks(time.Second)
	if !f.attacks(n) || !n.lowRun.on() || !n.moving() {
		t.Errorf("enemy %d, running %v", n.CurrentEnemy, n.lowRun.on())
	}
}
