package entity

import (
	"strings"
	"testing"
	"time"

	"github.com/eqoa/server/internal/database"
)

// A boss's port between its two places (port.go): a sea serpent that jumps
// between the shore and the water every 45 s of a fight, whole each time and
// its fight forgotten, until a rune binds it.

// portList is the serpent's port: from its spawn (1005, 10, 1000) to (1030,
// 10, 1000), every 45 s of a fight, the first 45 s in.
func portList() []database.TemplateAbility {
	return []database.TemplateAbility{{Kind: database.AbilityPort, Every: 45, First: 45, To: []float64{0, 1030, 10, 1000}, Say: "The sea calls!"}}
}

// serpent is a port's creature beside the fixture's player, its hit points
// low, in a fight with the player.
func serpent(t *testing.T, f *aggroFix) *NPC {
	t.Helper()
	list := portList()
	if err := database.CheckTemplateAbilities(list); err != nil {
		t.Fatal(err)
	}
	g := f.npc(3300, "Sea Serpent", 63, bearBody, 1005, 1000)
	g.MaxHP, g.HP = 350000, 1000
	g.tmpl = &ClassTemplate{moments: list}
	g.CurrentEnemy = f.p.ServerID
	g.Threats = map[EntityID]int64{f.p.ServerID: 100}
	return g
}

// A port is checked as a moment: its "to" four numbers, its "say" its own;
// no radius, count, damage, foes or top.
func TestAPortIsAMomentWithItsOtherPlace(t *testing.T) {
	if err := database.CheckTemplateAbilities(portList()); err != nil {
		t.Fatalf("a port: %v", err)
	}
	if !database.BossMomentKind(database.AbilityPort) {
		t.Fatal("a port is no boss moment")
	}
	for _, bad := range []database.TemplateAbility{
		{Kind: database.AbilityPort, Every: 45},                                        // no place
		{Kind: database.AbilityPort, Every: 45, To: []float64{0, 1, 2}},                // three numbers
		{Kind: database.AbilityPort, Every: 1, To: []float64{0, 1, 2, 3}},              // a clock under 2 s
		{Kind: database.AbilityPort, Every: 45, To: []float64{0, 1, 2, 3}, Radius: 10}, // a radius
		{Kind: database.AbilityPort, Every: 45, To: []float64{0, 1, 2, 3}, Count: 2},   // a count
		{Kind: database.AbilityPort, Every: 45, To: []float64{0, 1, 2, 3}, Damage: 5},  // a damage
		{Kind: database.AbilityPort, Every: 45, To: []float64{0, 1, 2, 3}, Top: true},  // top
		{Kind: database.AbilityPort, Every: 45, To: []float64{0, 1, 2, 3}, Foes: []string{"x"}},
		{Kind: database.AbilityPort, Every: 45, To: []float64{0, 1, 2, 3}, Spell: "Fire"},
		{Kind: database.AbilitySetHP, Every: 45, SetHP: 10, Say: "no"}, // a say is a port's or a portnear's
	} {
		if err := database.CheckTemplateAbilities([]database.TemplateAbility{bad}); err == nil {
			t.Errorf("passed: %+v", bad)
		}
	}
}

// Due in a fight, the creature is put on its other place, the same NPC: whole,
// its hate, enemy, round, chase and casts under way forgotten, everything on
// it but its own taken off, its template's fight ended; the player who fought
// it is told, and its line is said. Nothing before its first; a dead one never
// jumps. The next fight's clock begins with that fight, and it jumps back to
// its spawn.
func TestAPortJumpsWholeAndForgetsItsFight(t *testing.T) {
	f := newAggroFix(t, 60)
	g := serpent(t, f)
	g.chase = chaseState{on: true, fromX: g.X, fromY: g.Y, fromZ: g.Z}
	g.Effects = []*ActiveEffect{
		{SpellID: 1, Name: "Its Own Ward", Caster: g.ServerID, Until: f.now.Add(time.Hour)},
		{SpellID: 2, Name: "Poison", Caster: f.p.ServerID, Until: f.now.Add(time.Hour), HPTick: -50, Rules: EffectRules{Harm: true}},
		{SpellID: 3, Name: "Root", Caster: f.p.ServerID, Until: f.now.Add(time.Hour), Root: true},
	}
	f.w.npcCasts = append(f.w.npcCasts, &npcCast{npc: g, tmpl: g.tmpl, lands: f.now.Add(2 * time.Second)})
	fight := g.fight()
	if f.w.bossMomentsLocked(g, fight, f.now) || g.X != 1005 {
		t.Fatal("a port before its first")
	}
	// dead before it is due: no jump
	g.Dead = true
	if f.w.bossMomentsLocked(g, fight, f.now.Add(45*time.Second)) || g.X != 1005 {
		t.Fatal("a dead serpent jumped")
	}
	g.Dead = false
	fight.momentNext = nil
	f.w.bossMomentsLocked(g, fight, f.now) // its clock again from now
	if !f.w.bossMomentsLocked(g, fight, f.now.Add(45*time.Second)) {
		t.Fatal("no port at 45 s")
	}
	switch {
	case g.X != 1030 || g.Y != 10 || g.Z != 1000:
		t.Errorf("at (%.1f, %.1f, %.1f), want its place (1030, 10, 1000)", g.X, g.Y, g.Z)
	case g.HP != g.MaxHP:
		t.Errorf("hit points %d of %d, want whole", g.HP, g.MaxHP)
	case len(g.Threats) != 0 || g.CurrentEnemy != 0:
		t.Errorf("hate %v, enemy %d: want its fight forgotten", g.Threats, g.CurrentEnemy)
	case g.tfight != nil || g.chase.on || g.chase.returning:
		t.Errorf("its template's fight %v, chase %+v: want both ended", g.tfight, g.chase)
	case len(f.w.npcCasts) != 0:
		t.Errorf("%d casts under way, want none", len(f.w.npcCasts))
	case len(g.Effects) != 1 || g.Effects[0].SpellID != 1:
		t.Errorf("effects %v, want its own alone", g.Effects)
	case g.rooted(f.now):
		t.Error("still rooted by the player's root")
	case g.Facing == 0:
		t.Error("not turned toward where it came from")
	}
	got := strings.Join(lines(f.sess), " | ")
	if !strings.Contains(got, "Sea Serpent vanishes, and rises again elsewhere.") {
		t.Errorf("the player was told %q", got)
	}

	// its next fight: the clock begins with it, and the next jump is home
	f.w.addThreatLocked(g, f.p.ServerID, 1)
	g.HP = 5000
	f.w.bossMomentsLocked(g, g.fight(), f.now.Add(50*time.Second))
	if g.X != 1030 {
		t.Fatal("a port at its next fight's start")
	}
	if !f.w.bossMomentsLocked(g, g.fight(), f.now.Add(95*time.Second)) || g.X != 1005 || g.HP != g.MaxHP {
		t.Fatalf("at 45 s into its next fight: at x %.1f, hit points %d; want home and whole", g.X, g.HP)
	}
}

// Out of a fight nothing jumps: the world's own turns over a minute with
// nobody on its hate list leave it where it stands; in reach of its enemy it
// jumps at 45 s.
func TestAPortComesOnlyInAFight(t *testing.T) {
	f := newAggroFix(t, 60)
	g := serpent(t, f)
	g.CurrentEnemy, g.Threats = 0, nil
	f.p.HP, f.p.MaxHP = 100000000, 100000000
	tick := func(from time.Time, d time.Duration) {
		for now := from; now.Before(from.Add(d)); now = now.Add(100 * time.Millisecond) {
			f.w.mu.Lock()
			f.w.aiSystem(now)
			f.w.mu.Unlock()
		}
	}
	tick(f.now, 60*time.Second)
	if g.X != 1005 || g.HP != 1000 {
		t.Fatalf("out of a fight: at x %.1f, hit points %d", g.X, g.HP)
	}
	f.w.mu.Lock()
	f.w.addThreatLocked(g, f.p.ServerID, 1)
	f.w.mu.Unlock()
	tick(f.now.Add(60*time.Second), 44*time.Second)
	if g.X > 1010 || g.HP == g.MaxHP {
		t.Fatalf("jumped before 45 s of its fight: at x %.1f (its chase takes it a step to its enemy), hit points %d", g.X, g.HP)
	}
	tick(f.now.Add(104*time.Second), 2*time.Second)
	if g.X != 1030 || g.HP != g.MaxHP || g.CurrentEnemy != 0 {
		t.Fatalf("at 45 s of its fight: at x %.1f, hit points %d, enemy %d; want its place, whole, no enemy", g.X, g.HP, g.CurrentEnemy)
	}
}

// Bound (a quest's rune): no jump, rooted, and no hit frees it; a bind asked on
// the other side puts it there first; never while it fights, never twice.
func TestABoundPorterStaysRootedAndNeverJumps(t *testing.T) {
	f := newAggroFix(t, 60)
	g := serpent(t, f)
	if got := f.w.BindNPC(g.ServerID, true, "test"); got != BindFighting {
		t.Fatalf("a bind in its fight: %v, want BindFighting", got)
	}
	g.CurrentEnemy, g.Threats = 0, nil
	if got := f.w.BindNPC(g.ServerID, true, "test"); got != BindDone {
		t.Fatalf("a bind out of a fight: %v, want BindDone", got)
	}
	if g.X != 1030 || !g.PortBound() || !g.rooted(f.now) {
		t.Fatalf("bound at its place: at x %.1f, bound %v, rooted %v", g.X, g.PortBound(), g.rooted(f.now))
	}
	if got := f.w.BindNPC(g.ServerID, false, "test"); got != BindAlready || g.X != 1030 {
		t.Fatalf("a second bind: %v, at x %.1f; want BindAlready, where it was", got, g.X)
	}
	if got := f.w.BindNPC(9999, false, "test"); got != BindGone {
		t.Fatalf("a bind of no NPC: %v", got)
	}

	// its fight: no jump, and it stands where it is bound
	g.HP = 1000
	g.CurrentEnemy = f.p.ServerID
	g.Threats = map[EntityID]int64{f.p.ServerID: 100}
	fight := g.fight()
	f.w.bossMomentsLocked(g, fight, f.now)
	if f.w.bossMomentsLocked(g, fight, f.now.Add(45*time.Second)) || g.X != 1030 || g.HP != 1000 {
		t.Fatalf("bound, it jumped: at x %.1f, hit points %d", g.X, g.HP)
	}
	g.chase.last = f.now
	f.w.chaseLocked(g, 1000, 10, 1000, 0, 0, f.now.Add(100*time.Millisecond))
	if g.X != 1030 || g.moving() {
		t.Fatalf("bound, it chased: at x %.1f", g.X)
	}
	// a hit that breaks a root breaks no bind
	defer func(r func(int) int) { rootIntn = r }(rootIntn)
	rootIntn = func(int) int { return 0 }
	g.Effects = []*ActiveEffect{{SpellID: 3, Name: "Root", Caster: f.p.ServerID, Until: f.now.Add(time.Hour), Root: true}}
	f.w.rootBreakLocked(g, 1)
	if !g.rooted(f.now) {
		t.Fatal("a hit freed the bound serpent")
	}
	// a new life is free of it
	g.Dead = true
	f.w.respawnNPCLocked(g)
	if g.PortBound() || g.X != 1005 {
		t.Fatalf("respawned: bound %v at x %.1f", g.PortBound(), g.X)
	}

	// a bind at its spawn while it stands on its place: put home first
	g.X = 1030
	if got := f.w.BindNPC(g.ServerID, false, "test"); got != BindDone || g.X != 1005 {
		t.Fatalf("a bind at its spawn from its place: %v at x %.1f", got, g.X)
	}
}

// What a restart that keeps the sessions carries (PortState) is put back on a
// fresh copy (RestorePort): on its port's place and bound.
func TestAPortsStateComesBackOnAFreshCopy(t *testing.T) {
	f := newAggroFix(t, 60)
	g := serpent(t, f)
	g.CurrentEnemy, g.Threats = 0, nil
	if away, bound, ok := f.w.PortState(g.ServerID); !ok || away || bound {
		t.Fatalf("a fresh one: away %v, bound %v, ok %v", away, bound, ok)
	}
	f.w.BindNPC(g.ServerID, true, "test")
	away, bound, ok := f.w.PortState(g.ServerID)
	if !ok || !away || !bound {
		t.Fatalf("bound at its place: away %v, bound %v", away, bound)
	}
	c := f.npc(3301, "Sea Serpent", 63, bearBody, 1005, 1000)
	c.tmpl = g.tmpl
	f.w.RestorePort(c.ServerID, away, bound)
	if c.X != 1030 || !c.PortBound() {
		t.Fatalf("the copy: at x %.1f, bound %v", c.X, c.PortBound())
	}
}

// At the water's edge (the beach: dry land at 60 to x 1990, the sea's surface
// at 50, under at x 2000.5): a serpent with a port in the water whose enemy
// stands on the shore waits at the edge, never out of the water, never giving
// up, its hit points as they were; on the shore, its enemy in the water, it
// waits on the dry land. The control: the same serpent with no port, a
// creature of the water, gives up at chaseHeld as the rays do.
func TestAPorterWaitsAtTheWatersEdgeAndNeverGivesUp(t *testing.T) {
	type result struct {
		g      *NPC
		wrong  int // ticks on the wrong side
		gaveUp time.Duration
	}
	chase := func(port bool, gx, px, py float32, secs int) result {
		w := beachWorld(t, true)
		w.SetMoveRules(map[string]database.NPCMoveRule{"sea serpent": {Water: keepsToBoth}})
		g := addNPC(w, 100, "Sea Serpent", gx, 1000, creatureModel, 0)
		g.Y, g.SpawnY = beachFloor(gx), beachFloor(gx)
		if !port {
			w.SetMoveRules(nil) // keeps to the water it spawned in
		} else {
			g.tmpl = &ClassTemplate{moments: []database.TemplateAbility{{Kind: database.AbilityPort, Every: 45,
				To: []float64{0, 1985, 60, 1000}}}}
		}
		g.MaxHP, g.HP = 1000, 300
		p := w.Players[1]
		p.X, p.Y = px, py
		w.mu.Lock()
		defer w.mu.Unlock()
		wet := w.edgeInLocked(g.World, g.X, g.Y, g.Z)
		start := time.Unix(1_800_000_000, 0)
		now := start
		g.chase.on, g.chase.fromX, g.chase.fromY, g.chase.fromZ = true, g.X, g.Y, g.Z
		r := result{g: g}
		for i := 0; i < secs*10; i++ {
			now = now.Add(100 * time.Millisecond)
			g.chase.last = now.Add(-100 * time.Millisecond)
			_, give := w.chaseLocked(g, p.X, p.Y, p.Z, 0, 0, now)
			if wet && !w.edgeInLocked(g.World, g.X, g.Y, g.Z) || !wet && w.edgeWetLocked(g.World, g.X, g.Y, g.Z) {
				r.wrong++
			}
			if give {
				r.gaveUp = now.Sub(start)
				return r
			}
		}
		return r
	}

	// in the water, its enemy dry on the shore
	r := chase(true, 2030, 1985, 60, 30)
	t.Logf("in the sea, its enemy ashore: at x %.2f, %d ticks out of the water, gave up after %v", r.g.X, r.wrong, r.gaveUp)
	if r.gaveUp != 0 || r.wrong > 0 || r.g.HP != 300 {
		t.Errorf("in the sea: gave up after %v, %d ticks out of the water, hit points %d; want it waiting at the edge, 300", r.gaveUp, r.wrong, r.g.HP)
	}
	if r.g.X > 2005 {
		t.Errorf("it stood at x %.2f: short of the edge (it is reached at about 2001)", r.g.X)
	}

	// ashore, its enemy swimming in the sea
	r = chase(true, 1980, 2030, 45, 30)
	t.Logf("ashore, its enemy at sea: at x %.2f, %d ticks wet, gave up after %v", r.g.X, r.wrong, r.gaveUp)
	if r.gaveUp != 0 || r.wrong > 0 {
		t.Errorf("ashore: gave up after %v, %d ticks with its feet wet; want it waiting on the dry land", r.gaveUp, r.wrong)
	}
	if r.g.X < 1985 {
		t.Errorf("it stood at x %.2f: it never came down to the edge", r.g.X)
	}

	// the control: no port, a creature of the water: it gives up as the rays do
	r = chase(false, 2030, 1985, 60, 30)
	if r.gaveUp < chaseHeld || r.gaveUp > chaseHeld+6*time.Second {
		t.Errorf("with no port, it gave up after %v; want chaseHeld (%v) after its swim to the edge", r.gaveUp, chaseHeld)
	}

	// and its enemy on its side it reaches and fights
	r = chase(true, 2030, 2020, 45, 15)
	if r.gaveUp != 0 || distXZ(r.g.X, r.g.Z, 2020, 1000) > npcReach(r.g)+0.5 {
		t.Errorf("its enemy in the sea with it: at x %.2f, gave up after %v; want it at its enemy", r.g.X, r.gaveUp)
	}
}

// A creature with a port takes up on sight no one across the water's edge from
// it, as a creature of the water takes up no one on the land; the same player
// on its side it attacks. edgeSea: the sea east of x 1005, the fixture's player
// at x 1000 on the dry land.
func TestAPorterTakesUpNoOneAcrossTheEdge(t *testing.T) {
	f := newAggroFix(t, 50)
	f.w.SetEnv(edgeSea{})
	f.w.SetMoveRules(map[string]database.NPCMoveRule{"sea serpent": {Water: keepsToBoth}})
	g := f.npc(2001, "Sea Serpent", 53, bearBody, 1015, 1000)
	g.tmpl = &ClassTemplate{moments: portList()}
	f.look()
	if f.attacks(g) {
		t.Error("the serpent in the sea took up the player on the shore")
	}
	f.p.X = 1010 // into the sea
	f.look()
	if !f.attacks(g) {
		t.Error("the serpent did not take up the player in the sea with it")
	}
	// the control: with no port and both ways (npcmove), it takes up the player ashore
	h := f.npc(2002, "Sea Serpent", 53, bearBody, 1015, 1002)
	f.p.X = 1000
	f.look()
	if !f.attacks(h) {
		t.Error("with no port the serpent did not take up the player ashore (the control)")
	}
}
