package entity

import (
	"math"
	"os"
	"sync"
	"testing"
	"time"

	"github.com/eqoa/server/internal/ground"
	"github.com/eqoa/server/internal/session"
)

func icetombRaidRig(t *testing.T, count int) (*dungeonsRig, *dungeonInst, *NPC) {
	t.Helper()
	r := newDungeons(t, count)
	d := fullNamedKingRecipe(t)
	r.w.SetDungeons(true, 20, []DungeonDef{d}, DungeonSettings{})
	t.Cleanup(func() { SetInstancedWorld(20, false); dungeonWorlds[20].Store(false) })
	r.group(r.ps...)
	for i, s := range r.ss {
		s.SetServerWorlds([]uint8{20})
		if why, ok := r.w.DungeonEnterVia(s, d.Key, d.Via, r.now); !ok {
			t.Fatalf("party member %d could not enter: %s", i, why)
		}
	}
	r.land()
	in := r.w.dungeons.insts[r.ps[0].Instance]
	b := r.w.NPCs[in.icetomb.boss]
	r.w.icetombFindQueenLocked(in, b)
	return r, in, b
}

func TestIcetombRaidThresholdsWavesAndWipe(t *testing.T) {
	r, in, b := icetombRaidRig(t, 5)
	w, f := r.w, in.icetomb
	if b.HP != 2_000_000 || b.MaxHP != 2_000_000 {
		t.Fatalf("King spawned with %d/%d HP", b.HP, b.MaxHP)
	}
	if hit := w.npcTakesAsLocked(b, b.MaxHP, r.now, hitMelee); hit != b.MaxHP-1_400_000 {
		t.Fatalf("70%% gate hit %d", hit)
	} else {
		b.HP -= hit
	}
	if hit := w.npcTakesLocked(b, b.MaxHP, r.now); hit != 0 || f.raid.stage != icetombReturnWest {
		t.Fatalf("hit during return: %d, state %d", hit, f.raid.stage)
	}
	w.stepIcetombLocked(in, r.now.Add(time.Second))
	if f.raid.stage != icetombShieldWest || f.blockers[icetombWest] != 0 || f.blockers[icetombEast] == 0 || f.iceBlock == 0 {
		t.Fatal("first shield did not open west and leave east sealed")
	}
	w.icetombShieldBreakLocked(in, b, r.now)
	if hit := w.npcTakesLocked(b, b.MaxHP*2, r.now); hit != b.HP-600_000 {
		t.Fatalf("30%% gate hit %d", hit)
	} else {
		b.HP -= hit
	}
	if f.raid.stage != icetombReturnEast || f.raid.waves != 3 {
		t.Fatalf("wave state %d/%d", f.raid.stage, f.raid.waves)
	}
	var corners int
	for _, id := range f.raid.adds {
		n := w.NPCs[id]
		if n.Name != "Icetomb Corner Guard" {
			continue
		}
		_, _, _, hits := npcRound(n)
		if len(hits) != 4 || n.MaxHP != 20000 || n.tmpl.MeleePct != 1231 ||
			n.tmpl.SpecialFixed != 446 || n.tmpl.SpecialEvery != 20 ||
			n.CurrentEnemy == 0 || n.X != f.config.Raid.Corners[corners%4][0] || n.Instance != in.id {
			t.Fatalf("wrong corner guard %d: %v, hits %v", corners, n, hits)
		}
		corners++
	}
	if corners != 12 {
		t.Fatalf("only %d corner guards", corners)
	}
	w.stepIcetombLocked(in, r.now.Add(time.Second))
	if f.blockers[icetombEast] != 0 || f.raid.stage != icetombShieldEast {
		t.Fatal("second threshold did not open east")
	}
	for _, p := range r.ps {
		p.HP = 0
	}
	w.stepIcetombLocked(in, r.now.Add(2*time.Second))
	if b.HP != b.MaxHP || f.raid.stage != icetombOpening || len(f.raid.adds) != 0 ||
		f.raid.stacks != 0 || f.blockers[0] == 0 || f.blockers[1] == 0 || len(f.raid.ramp) == 0 || f.iceBlock != 0 {
		t.Fatal("wipe did not restore the encounter")
	}
}

func TestIcetombRaidSacrificeAwardOnce(t *testing.T) {
	r, in, b := icetombRaidRig(t, 2)
	w, f := r.w, in.icetomb
	f.raid.stage = icetombReturnWest
	w.icetombArriveAtThroneLocked(in, b, r.now)
	m := &f.raid.marches[0]
	id := m.id
	add := w.NPCs[id]
	if want := f.config.Raid.SacrificeHP * 70 / 100; add.MaxHP != want || add.HP != want {
		t.Fatalf("sacrifice HP %d/%d, want 70%% of the recipe's %d = %d", add.HP, add.MaxHP, f.config.Raid.SacrificeHP, want)
	}
	p := r.ps[0]
	w.mercs = map[EntityID][]*mercState{p.ServerID: {{owner: p}}}
	w.updateAggro(add, p.ServerID, 400)
	if !w.mercCalledLocked(p, add) {
		t.Fatal("a damage call did not allow the merc to help against the sacrifice")
	}
	w.tauntHateLocked(add, p.ServerID, 400, 100, p.Level)
	if add.CurrentEnemy != 0 || len(add.Threats) != 0 {
		t.Fatal("a sacrifice listened to threat or taunt")
	}
	m.next = len(f.config.Raid.Walkers[0])
	add.X, add.Y, add.Z = b.SpawnX, b.SpawnY, b.SpawnZ
	w.icetombMarchLocked(in, b, r.now.Add(icetombMarchInterval))
	kill := w.NPCs[f.raid.marches[1].id]
	w.killNPC(kill)
	w.icetombMarchLocked(in, b, r.now.Add(icetombMarchDuration-time.Millisecond))
	if add.Dead || f.raid.stacks != 0 {
		t.Fatal("a sacrifice reached the altar before its march ended")
	}
	w.icetombMarchLocked(in, b, r.now.Add(icetombMarchDuration))
	w.icetombMarchLocked(in, b, r.now.Add(icetombMarchDuration))
	if !w.NPCs[id].Dead || f.raid.stacks != 1 {
		t.Fatalf("arrivals must pay exactly once, got %d stacks", f.raid.stacks)
	}
	w.icetombShieldBreakLocked(in, b, r.now)
	if f.raid.stacks != 1 || w.icetombStackedLocked(b, 1000) != 1050 ||
		w.npcTakesLocked(b, 1000, r.now) != 950 {
		t.Fatal("a march cleanup paid a stack or a stack did not affect damage")
	}
}

func TestIcetombRaidSacrificesRepeatUntilShatter(t *testing.T) {
	r, in, b := icetombRaidRig(t, 2)
	w, f := r.w, in.icetomb
	for _, phase := range []icetombRaidPhase{icetombReturnWest, icetombReturnEast} {
		start := r.now
		f.raid.stage = phase
		w.icetombArriveAtThroneLocked(in, b, start)
		for i := 1; i < 6; i++ {
			at := start.Add(time.Duration(i) * 5 * time.Second)
			w.icetombMarchLocked(in, b, at.Add(-time.Millisecond))
			if len(f.raid.marches) != i {
				t.Fatalf("phase %d spawned early before sacrifice %d", phase, i+1)
			}
			w.icetombMarchLocked(in, b, at)
			if len(f.raid.marches) != i+1 || f.raid.marches[i].route != i%4 {
				t.Fatalf("phase %d failed to spawn sacrifice %d on schedule and route", phase, i+1)
			}
		}
		shatter := start.Add(30 * time.Second)
		w.icetombShieldBreakLocked(in, b, shatter)
		w.icetombMarchLocked(in, b, shatter)
		w.icetombMarchLocked(in, b, shatter.Add(time.Minute))
		if len(f.raid.marches) != 0 || !f.raid.nextMarchAt.IsZero() {
			t.Fatalf("phase %d left a sacrifice spawn after the shield broke", phase)
		}
		r.now = shatter.Add(2 * time.Minute)
	}
}

func TestIcetombRaidRelicProcsOnTheIceBlock(t *testing.T) {
	r, in, b := icetombRaidRig(t, 2)
	w, f := r.w, in.icetomb
	w.OnIcetombRelicReturn(func(*session.Session, uint32, int) bool { return true })
	f.raid.stage = icetombReturnWest
	w.icetombArriveAtThroneLocked(in, b, r.now)

	claim := func(i int, room icetombRoom, item int) {
		t.Helper()
		chest := w.NPCs[f.chests[room]]
		p := r.ps[i]
		p.X, p.Y, p.Z = chest.X, chest.Y, chest.Z
		got, line, handled := w.ClaimIcetombChest(r.ss[i], chest.ServerID)
		if !handled || !got.Raid || !w.FinishIcetombClaim(got, item) {
			t.Fatalf("claiming the relic for room %d: %s", room, line)
		}
		p.X, p.Y, p.Z = b.X, b.Y, b.Z+1
	}
	at := r.now
	engage := func(i int, target *NPC, swing Swing) bool {
		p, s := r.ps[i], r.ss[i]
		p.disengage()
		view := GetOrCreateVisibility(s)
		view.ChannelEntity[0], view.ChannelObjectID[0] = target.ServerID, 0x01313011
		p.AutoAttack = w.EngageAttack(s, view.ChannelObjectID[0], swing, at)
		return p.AutoAttack
	}
	single := Swing{Kind: 0, Delay: 3 * time.Second, Reach: 4.5}
	fire := func(i int, block *NPC, swing Swing, rounds int) {
		t.Helper()
		if !engage(i, block, swing) {
			t.Fatal("normal auto-attack could not engage the ice")
		}
		for range rounds {
			w.mu.Lock()
			w.attackSystem(at.Add(2400 * time.Millisecond))
			w.mu.Unlock()
			at = at.Add(swing.Delay)
		}
		r.ps[i].AutoAttack = false
		r.ps[i].disengage()
	}
	block := w.NPCs[f.iceBlock]
	if block == nil || block.NoSelect || block.NPCType&0x80 != 0 || !b.NoSelect {
		t.Fatal("the Ice Block should replace the King as the attack target")
	}
	if got := SerializeNPCUpdate(1, block)[147]; got != byte(ReachHuge>>8) {
		t.Fatalf("Ice Block reach in the client update = %#x, want %#x", got, ReachHuge>>8)
	}
	if engage(0, b, single) {
		t.Fatal("normal auto-attack accepted the encased King")
	}
	if got := w.npcTakesLocked(block, 100_000, at); got != 0 {
		t.Fatalf("ordinary damage could break the ice: %d", got)
	}
	claim(0, icetombWest, 101)
	p := r.ps[0]
	fire(0, block, single, 1) // in inventory
	p.Gear.WeaponItem = 101
	fire(0, block, single, 1) // equipped in one hand
	p.Gear.WeaponTwoHanded = true
	p.Z += 40
	fire(0, block, single, 1) // out of reach
	p.X, p.Y, p.Z = block.X, block.Y, block.Z+9
	fire(0, block, Swing{Kind: 8, Delay: 3500 * time.Millisecond, Reach: 30}, 1)
	if block.HP != 1925 {
		t.Fatalf("an invalid strike damaged the ice: %d HP left", block.HP)
	}
	double := Swing{Kind: 7, Delay: SwingDelay(7), Reach: meleeReach}
	fire(0, block, double, 7)
	if block.HP != 175 || f.raid.stage != icetombShieldWest {
		t.Fatalf("seven relic rounds left %d HP at stage %d", block.HP, f.raid.stage)
	}
	fire(0, block, double, 1)
	if f.raid.stage != icetombBetween || w.NPCs[block.ServerID] != nil || b.NoSelect {
		t.Fatal("first shatter left the ice or kept the King unselectable")
	}

	f.raid.stage = icetombReturnEast
	w.icetombArriveAtThroneLocked(in, b, at)
	block = w.NPCs[f.iceBlock]
	if block == nil || block.NoSelect || !b.NoSelect {
		t.Fatal("second shield failed to swap targets")
	}
	if duplicate, _, _ := f.claimRaidSword(in.id, icetombEast, p, r.ss[0]); duplicate.Raid {
		t.Fatal("a bearer claimed both swords")
	}
	claim(1, icetombEast, 102)
	r.ps[1].Gear.WeaponItem, r.ps[1].Gear.WeaponTwoHanded = 102, true
	single = Swing{Kind: 1, Delay: SwingDelay(1), Reach: meleeReach}
	if !engage(0, block, double) || !engage(1, block, single) {
		t.Fatal("the two bearers could not attack the second Ice Block")
	}
	for elapsed := 100 * time.Millisecond; elapsed < 75500*time.Millisecond; elapsed += 100 * time.Millisecond {
		w.mu.Lock()
		w.attackSystem(at.Add(elapsed))
		w.mu.Unlock()
	}
	if f.raid.stage != icetombShieldEast || block.HP != 25 {
		t.Fatalf("the ice should still be up before 75.5s: %d HP at stage %d", block.HP, f.raid.stage)
	}
	w.mu.Lock()
	w.attackSystem(at.Add(75500 * time.Millisecond))
	w.attackSystem(at.Add(75600 * time.Millisecond))
	w.mu.Unlock()
	if f.raid.stage != icetombWalkToSeal || w.NPCs[block.ServerID] != nil || b.NoSelect || r.ps[1].AttackTarget != 0 {
		t.Fatal("second shatter did not restore the King and end the attack on the ice")
	}
}

func TestIcetombRaidArenaRoutes(t *testing.T) {
	dir := os.Getenv("EQOA_ICETOMB_GROUND")
	if dir == "" {
		t.Skip("EQOA_ICETOMB_GROUND names collision baked from world 20")
	}
	g, err := ground.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer g.Close()
	env, err := ground.OpenEnv(dir)
	if err != nil {
		t.Fatal(err)
	}
	r, in, b := icetombRaidRig(t, 2)
	w, f := r.w, in.icetomb
	w.SetGround(g)
	w.SetEnv(env)
	config := f.config.Raid
	art := w.NPCs[f.raid.rampArt]
	if art == nil {
		t.Fatal("ramp seal has no art")
	}
	if floor, ok := g.Floor(20, art.X, art.Y, 4044.875); !ok || absf(art.Y-floor) > .125 {
		t.Fatalf("ramp cover height %.3f does not match the upper deck %.3f (found: %t)", art.Y, floor, ok)
	}
	if floor, ok := g.Floor(20, art.X, art.Y, art.Z); !ok || art.Y-floor < 3 {
		t.Fatalf("ramp cover does not bridge the opening: cover %.3f, floor %.3f (found: %t)", art.Y, floor, ok)
	}
	f.raid.stage = icetombReturnWest
	w.icetombArriveAtThroneLocked(in, b, r.now)
	block := w.NPCs[f.iceBlock]
	p := r.ps[0]
	p.X, p.Z = block.X-4, block.Z
	p.Y, _ = g.Floor(20, p.X, block.Y, p.Z)
	p.Swing.Reach = meleeReach
	if !inReach(p, block) || !w.seesCreatureLocked(p, block) {
		t.Fatalf("the relic bearer can't reach the ice from the west at (%.2f, %.2f, %.2f)", p.X, p.Y, p.Z)
	}
	// Bound the solo run generously: start in chest interaction range, skip
	// the equip time, and run straight at Spirit of Wolf speed to melee reach.
	chest := w.NPCs[f.chests[icetombWest]]
	const sowSpeed = 11.483333
	reach := meleeReach + npcReachExtra(block)
	run := time.Duration(float64(distXZ(chest.X, chest.Z, block.X, block.Z)-InteractRange-reach) / sowSpeed * float64(time.Second))
	const fastestTwoHandedSwing = 1
	damage := 2 * icetombRelicMindDamage(fastestTwoHandedSwing, 2) // a one-hit round lands twice
	rounds := (block.MaxHP + damage - 1) / damage
	breakAt := run + time.Duration(rounds-1)*SwingDelay(fastestTwoHandedSwing) + swingHits(fastestTwoHandedSwing)[0]
	if breakAt <= 31*time.Second {
		t.Fatalf("a solo bearer with SoW can break the west block at %v before two sacrifices arrive", breakAt)
	}
	t.Logf("earliest solo west shatter with SoW: %v before adding chest and equip interaction time", breakAt)
	var walkers [6]*NPC
	var positions [6][3]float32
	wantHP := config.SacrificeHP * 70 / 100 // same Dec 12 tuning as the phase test
	for elapsed := time.Duration(0); elapsed <= 51*time.Second; elapsed += 100 * time.Millisecond {
		w.icetombMarchLocked(in, b, r.now.Add(elapsed))
		for i, n := range walkers {
			spawn := time.Duration(i) * 5 * time.Second
			if elapsed == spawn {
				march := f.raid.marches[len(f.raid.marches)-1]
				n = w.NPCs[march.id]
				if march.route != i%len(config.Walkers) || n == nil || n.HP != wantHP || n.MaxHP != wantHP || n.ModelID != 1430376407 || n.Size >= 1 || !w.npcInWaterLocked(n) {
					t.Fatalf("route %d did not spawn a mini Snowgrin with %d HP in the water at %v", i, wantHP, elapsed)
				}
				walkers[i], positions[i] = n, [3]float32{n.X, n.Y, n.Z}
			}
			if n != nil {
				from := positions[i]
				// Test the horizontal crossing above a stair's riser, after
				// verifying that the floor change fits one walking step.
				height := max(from[1], n.Y) + 1
				if absf(n.Y-from[1]) > 1.51 || g.Wall(20, from[0], height, from[2], n.X, height, n.Z) {
					t.Fatalf("route %d blocked at %v: from %v to (%.2f, %.2f, %.2f)", i, elapsed, from, n.X, n.Y, n.Z)
				}
				if n.Dead != (elapsed >= spawn+26*time.Second) {
					t.Fatalf("route %d completed at the wrong time at %v: dead=%t, position=(%.2f,%.2f,%.2f)", i, elapsed, n.Dead, n.X, n.Y, n.Z)
				}
				positions[i] = [3]float32{n.X, n.Y, n.Z}
			}
		}
	}
	if f.raid.stacks != len(walkers) {
		t.Fatalf("the first %d sacrifices paid %d stacks", len(walkers), f.raid.stacks)
	}
	t.Log("six sacrifices followed the four baked routes and reached the altar at 26, 31, 36, 41, 46 and 51 seconds")

	// Follow the actual script across the baked ramp, including the seal strike.
	f.raid.stage = icetombShieldEast
	start := r.now.Add(52 * time.Second)
	w.icetombShieldBreakLocked(in, b, start)
	var strike, opened time.Time
	for tick := 1; tick <= 500; tick++ {
		now := start.Add(time.Duration(tick) * 100 * time.Millisecond)
		w.stepIcetombQueenLocked(in, b, now)
		if f.raid.stage == icetombBreakSeal && strike.IsZero() {
			strike = now
		}
		if f.raid.stage == icetombWalkToQueen && opened.IsZero() {
			opened = now
		}
		if f.raid.stage == icetombHealGrace {
			if strike.IsZero() || !opened.After(strike) || f.raid.rampArt != 0 || f.raid.at.Sub(now) != 3*time.Second {
				t.Fatal("the King skipped the seal strike or cut short the healing window")
			}
			t.Logf("King reached the lower chamber in %v including %v at the seal, y=%.2f", now.Sub(start), opened.Sub(strike), b.Y)
			break
		}
	}
	q := w.NPCs[f.raid.queen]
	if f.raid.stage != icetombHealGrace || dist3(b.X, b.Y, b.Z, q.X, q.Y, q.Z) > npcReach(b) {
		t.Errorf("Queen route ended short: waypoint=%d at (%.2f,%.2f,%.2f), Queen %.2f units away", f.raid.routeNext, b.X, b.Y, b.Z, dist3(b.X, b.Y, b.Z, q.X, q.Y, q.Z))
	}
}

func TestIcetombRaidChestReachAndSeals(t *testing.T) {
	r, in, b := icetombRaidRig(t, 2)
	w, f := r.w, in.icetomb
	p := r.ps[0]
	art := w.NPCs[f.raid.rampArt]
	if len(f.raid.ramp) != 2 {
		t.Fatalf("ramp seal has %d cubes, want 2", len(f.raid.ramp))
	}
	for _, id := range f.raid.ramp {
		if n := w.NPCs[id]; n == nil || !n.NoSelect || uint32(n.ModelID) != BlockerBody || n.Size != 2.5 {
			t.Fatalf("ramp collision is not fitted to the rails: %+v", n)
		}
	}
	ramp := w.NPCs[f.raid.ramp[0]]
	if art == nil || uint32(art.ModelID) != 0xE7FA3601 || art.Size != 1 || !art.NoSelect {
		t.Fatalf("ramp does not use the low floor seal art: %+v", art)
	}
	w.OnIcetombRelicReturn(func(*session.Session, uint32, int) bool { return true })
	for room, end := range [2][3]float32{{8818.5, 62.906, 4030.5}, {9014.5, 62.906, 4030.5}} {
		if !w.NPCs[f.blockers[room]].NoSelect || !w.NPCs[f.seals[room]].NoSelect {
			t.Fatalf("room %d seal can be selected", room)
		}
		proxy := w.NPCs[f.chests[room]]
		if proxy == nil || proxy.NoSelect || uint32(proxy.ModelID) != 0xA6C3FBF0 || dist3(proxy.X, proxy.Y, proxy.Z, end[0], end[1], end[2]) > InteractRange {
			t.Fatalf("room %d original base is out of reach", room)
		}
		startX := float32(8845)
		if room == 1 {
			startX = 8989
		}
		if _, hit := w.blockerBetweenLocked(p, b.World, startX, 65, end[2], end[0], 64, end[2], r.now); !hit {
			t.Fatalf("room %d seal did not stop a move", room)
		}
		p.X, p.Y, p.Z = end[0], end[1], end[2]
		if claim, _, handled := w.ClaimIcetombChest(r.ss[0], proxy.ServerID); !handled || claim.Raid {
			t.Fatalf("room %d gave a relic before it opened", room)
		}
	}
	for _, x := range []float32{8911, 8916, 8921.5} {
		if _, hit := w.blockerBetweenLocked(p, b.World, x, 56, 4037, x, 52, 4056, r.now); !hit {
			t.Fatalf("ramp move at %.1f was not stopped", x)
		}
	}
	w.icetombBreakRampLocked(in)
	if w.NPCs[ramp.ServerID] != nil || w.NPCs[art.ServerID] != nil || len(f.raid.ramp) != 0 {
		t.Fatal("breaking the ramp seal left collision or art in the passage")
	}
	if _, hit := w.blockerBetweenLocked(p, b.World, 8916, 56, 4037, 8916, 52, 4056, r.now); hit {
		t.Fatal("ramp is still blocked after its seal breaks")
	}
	f.raid.stage = icetombReturnWest
	w.icetombArriveAtThroneLocked(in, b, r.now)
	p.X, p.Y, p.Z = 8818.5, 62.906, 4030.5
	if claim, line, handled := w.ClaimIcetombChest(r.ss[0], f.chests[icetombWest]); !handled || !claim.Raid || claim.Item.Name != "Icetomb Relic Sword" {
		t.Fatalf("cannot claim from the original west chest: %s", line)
	}
}

func TestIcetombKingScriptedReturns(t *testing.T) {
	for _, tc := range []struct {
		name                     string
		start, returning, shield icetombRaidPhase
		speed                    float32
		ticks                    int
	}{
		{"west", icetombOpening, icetombReturnWest, icetombShieldWest, 12, 17},
		{"east", icetombBetween, icetombReturnEast, icetombShieldEast, 12, 17},
		{"template", icetombBetween, icetombReturnEast, icetombShieldEast, RunSpeed * speedBuff, 18},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r, in, b := icetombRaidRig(t, 1)
			w, f := r.w, in.icetomb
			f.raid.stage = tc.start
			if tc.start == icetombBetween {
				f.raid.waves = 3
				b.HP = icetombHP(b, 31)
			}
			if tc.name == "template" {
				b.tmpl = &ClassTemplate{}
				b.tmpl.RunSpeed = 10 // the SoW minimum governs both travel and deadline
			}
			b.Z += 20
			w.SpatialIndex.Update(b.ServerID, b.X, b.SpawnZ, b.X, b.Z)
			b.HP -= w.icetombTakesLocked(b, b.HP, r.now)
			want := r.now.Add(time.Duration(float64(20/tc.speed)*float64(time.Second)) + mythicRunSpare)
			if !f.homeBy.Equal(want) {
				t.Errorf("throne deadline %v after the gate, want %v", f.homeBy.Sub(r.now), want.Sub(r.now))
			}
			for tick := 1; tick <= tc.ticks; tick++ {
				now := r.now.Add(time.Duration(tick) * 100 * time.Millisecond)
				w.stepIcetombRaidLocked(in, now)
				if tick < tc.ticks {
					if f.raid.stage != tc.returning || f.iceBlock != 0 || len(f.raid.marches) != 0 {
						t.Fatalf("shield or sacrifices started early at %v", now.Sub(r.now))
					}
				} else if f.raid.stage != tc.shield || f.iceBlock == 0 || len(f.raid.marches) != 1 || !f.raid.nextMarchAt.Equal(now.Add(5*time.Second)) {
					t.Fatal("expected shield and first sacrifice on arrival, then another in five seconds")
				}
			}
		})
	}
}

func TestIcetombKingRunsToSealAndQueen(t *testing.T) {
	r, in, b := icetombRaidRig(t, 1)
	f := in.icetomb
	for i, stage := range []icetombRaidPhase{icetombWalkToSeal, icetombWalkToQueen} {
		f.raid.stage, f.raid.routeNext = stage, i
		target := f.config.Raid.QueenRoute[i]
		b.X, b.Z = target[0], target[2]-10
		start := b.Z
		b.chaseStepDT(r.now)
		r.now = r.now.Add(500 * time.Millisecond)
		r.w.stepIcetombQueenLocked(in, b, r.now)
		if got, want := b.Z-start, float32(6); absf(got-want) > .001 {
			t.Errorf("phase %d moved %.3f toward waypoint %d, want %.3f", stage, got, i, want)
		}
	}
}

func TestIcetombKingCombatPursuit(t *testing.T) {
	r, in, b := icetombRaidRig(t, 1)
	w, raid := r.w, in.icetomb.raid
	// Both players and the Queen use chaseLocked. Check actual movement over
	// half-second steps, including the return to player combat after the Queen.
	w.chaseLocked(b, b.X, b.Y, b.Z+25, 0, 0, r.now)
	for _, stage := range []icetombRaidPhase{icetombOpening, icetombBetween, icetombQueenFight, icetombFinal} {
		raid.stage, b.CurrentEnemy = stage, r.ps[0].ServerID
		want := float32(6) // half a second at 12 units/s
		if stage == icetombQueenFight {
			b.CurrentEnemy = raid.queen
		}
		z := b.Z
		r.now = r.now.Add(500 * time.Millisecond)
		w.chaseLocked(b, b.X, b.Y, z+25, 0, 0, r.now)
		if got := b.Z - z; absf(got-want) > .001 {
			t.Fatalf("phase %d moved %.3f, want %.3f", stage, got, want)
		}
	}
}

func TestIcetombKingRunAndControl(t *testing.T) {
	r, in, b := icetombRaidRig(t, 1)
	w, p := r.w, r.ps[0]
	w.balance = rootBalance(0, 0)
	guard := w.icetombCornerSpawnLocked(in, in.icetomb.config.Raid.Corners[0])
	if b.chaseSpeed() != 12 || b.runSpeed() != 12 ||
		guard.chaseSpeed() != NPCChaseSpeed || guard.runSpeed() != NPCRunSpeed {
		t.Fatalf("king runs %.3f/%.3f, guard %.3f/%.3f", b.chaseSpeed(), b.runSpeed(), guard.chaseSpeed(), guard.runSpeed())
	}
	shared := &ClassTemplate{}
	shared.RunSpeed = 10
	b.tmpl = shared
	other := &NPC{Name: b.Name, tmpl: shared}
	if b.chaseSpeed() != RunSpeed*speedBuff || b.runSpeed() != RunSpeed*speedBuff || other.chaseSpeed() != 10 || other.runSpeed() != 10 {
		t.Fatal("only the raid boss should have a SoW minimum on the shared template")
	}

	hp := b.HP
	w.landOnNPCLocked(&castState{spell: thornyRoot(), caster: p.ServerID, targets: []EntityID{b.ServerID}}, p, r.ss[0], b, r.now)
	if b.HP != hp-22 || b.rooted(r.now) {
		t.Fatalf("damaging root took %d HP, rooted %t", hp-b.HP, b.rooted(r.now))
	}
	slow := &WeaponProc{Kind: ProcSnare, SnarePct: 75}
	w.weaponHoldLocked(r.ss[0], p, slow, b, r.now)
	w.weaponHoldLocked(r.ss[0], p, &WeaponProc{Kind: ProcRoot}, b, r.now)
	ms := &mercState{npc: guard, owner: p, body: p}
	root := rootSpell()
	w.mercHarmLocked(ms, &root, b, r.now)
	w.mercHarmLocked(ms, &weaponSnareCast(p, slow, b.ServerID).spell, b, r.now)
	if b.rooted(r.now) || b.snared(r.now) || b.snareFactor(r.now) != 1 || len(b.Effects) != 0 {
		t.Fatalf("king kept a movement effect: %+v", b.Effects)
	}
	mixed := &ActiveEffect{Snare: true, HPTick: -42}
	mixed.Rules.SpeedPct = -80
	if !w.rootResistLocked(p, nil, b, mixed, r.now) || mixed.HPTick != -42 || mixed.Snare || mixed.Rules.SpeedPct != 0 {
		t.Fatal("a resisted snare should leave the damage over time")
	}
	w.weaponHoldLocked(r.ss[0], p, slow, guard, r.now)
	if !guard.snared(r.now) || guard.snareFactor(r.now) != 0.25 {
		t.Fatal("guard inherited the King's snare immunity")
	}
	w.weaponHoldLocked(r.ss[0], p, &WeaponProc{Kind: ProcRoot}, guard, r.now)
	if !guard.rooted(r.now) {
		t.Fatal("guard inherited the King's root immunity")
	}
}

func TestIcetombRaidCornerMeleeCalibration(t *testing.T) {
	r, in, _ := icetombRaidRig(t, 2)
	w := r.w
	add := w.icetombCornerSpawnLocked(in, in.icetomb.config.Raid.Corners[0])
	tank := r.ps[0]
	tank.AC, tank.Agi, tank.Class = 4000, 400, 0
	n := 0
	for i := range 160 {
		raw := npcMeleeOn(add, tank, func(k int) int { return i * k / 160 })
		n += w.npcHitPlayerLocked(add, tank, raw)
	}
	mean := float64(n) / 160
	t.Logf("default scaling: corner guard averages %.1f per hit at 4000 AC / 400 AGI", mean)
	// Without shard balance tables the previous mean was 210.6 per swing.
	if mean < 194 || mean > 206 {
		t.Errorf("corner damage %.1f misses the 200 target", mean)
	}
}

func TestIcetombRaidOversizedConcurrentHitsAndCleanWin(t *testing.T) {
	r := newDungeons(t, 2)
	w := r.w
	d := fullNamedKingRecipe(t)
	w.SetDungeons(true, 20, []DungeonDef{d}, DungeonSettings{})
	t.Cleanup(func() { SetInstancedWorld(20, false); dungeonWorlds[20].Store(false) })
	for _, sess := range r.ss {
		sess.SetServerWorlds([]uint8{20})
		if why, ok := w.DungeonEnterVia(sess, d.Key, d.Via, r.now); !ok {
			t.Fatal(why)
		}
	}
	r.land()
	a, other := w.dungeons.insts[r.ps[0].Instance], w.dungeons.insts[r.ps[1].Instance]
	b, otherBoss := w.NPCs[a.icetomb.boss], w.NPCs[other.icetomb.boss]
	if a == other || b == otherBoss {
		t.Fatal("separate parties shared a copy")
	}

	var hits sync.WaitGroup
	for i := range 8 {
		hits.Add(1)
		go func() {
			defer hits.Done()
			w.mu.Lock()
			defer w.mu.Unlock()
			b.HP -= w.npcTakesAsLocked(b, math.MaxInt, r.now, hitClass(i%2))
		}()
	}
	hits.Wait()
	if b.HP != icetombHP(b, 70) || otherBoss.HP != otherBoss.MaxHP || other.icetomb.raid.stage != icetombOpening {
		t.Fatal("oversized hits escaped a gate or leaked into the other copy")
	}
	w.stepIcetombLocked(a, r.now)
	f := a.icetomb
	w.icetombClearMarchLocked(a)
	f.raid.stage, f.kit.nextBreath = icetombFinal, r.now
	w.icetombClearBreathLocked(a)
	w.icetombFinalBreathLocked(a, b, r.now)
	target := f.raid.breathTarget
	if target == 0 {
		t.Fatal("final wind-up didn't stage an FX target")
	}
	b.HP = 0
	w.killNPC(b)
	w.stepIcetombLocked(a, r.now)
	if !a.encounterDone() || w.NPCs[target] != nil || f.iceBlock != 0 || len(f.raid.adds) != 0 ||
		other.encounterDone() || w.NPCs[other.icetomb.raid.ramp[0]] == nil {
		t.Fatal("winning did not clear the pull, or removed actors in another copy")
	}
}

func TestIcetombRaidExitReturnsOnlyTheLeavingPlayersSword(t *testing.T) {
	r, in, b := icetombRaidRig(t, 3)
	w, f := r.w, in.icetomb
	f.raid.stage = icetombShieldEast
	w.showIcetombIceBlockLocked(in, b)
	block := w.NPCs[f.iceBlock]
	block.HP = 125
	got := make(chan [2]int, 1)
	w.OnIcetombRelicReturn(func(_ *session.Session, char uint32, item int) bool {
		got <- [2]int{int(char), item}
		return true
	})
	for i := 0; i < 2; i++ {
		claim, _, _ := f.claimRaidSword(in.id, icetombRoom(i), r.ps[i], r.ss[i])
		if !w.FinishIcetombClaim(claim, 101+i) {
			t.Fatal("could not arm the fixture")
		}
	}
	if line, ok := w.DungeonLeave(r.ss[0]); !ok {
		t.Fatalf("could not leave the instance: %s", line)
	}
	travel := w.gates.due[0]
	w.gates.due = nil
	if placed, _, ok := w.PlaceFacing(travel.P.ServerID, travel.To.X, travel.To.Y, travel.To.Z,
		travel.To.World, travel.Facing); !ok || placed.Instance != 0 {
		t.Fatal("the bearer did not leave the instance")
	}
	select {
	case returned := <-got:
		if returned != [2]int{int(r.ps[0].CharServerID), 101} {
			t.Fatalf("retired the wrong inventory row: %v", returned)
		}
	case <-time.After(time.Second):
		t.Fatal("exiting the instance did not retire the sword")
	}
	deadline := time.Now().Add(time.Second)
	var released bool
	for time.Now().Before(deadline) {
		w.mu.Lock()
		released = f.raid.swords[icetombWest].item == 0
		w.mu.Unlock()
		if released {
			break
		}
		time.Sleep(time.Millisecond)
	}
	if !released {
		t.Fatal("the departed player's sword was not released")
	}
	if duplicate, _, _ := f.claimRaidSword(in.id, icetombWest, r.ps[2], r.ss[2]); duplicate.Raid {
		t.Fatal("a second player could claim the same test's relic")
	}
	d := w.dungeons.defs[in.def]
	if line, ok := w.DungeonEnterVia(r.ss[0], d.Key, d.Via, r.now); !ok {
		t.Fatalf("the original bearer could not return: %s", line)
	}
	r.land()
	claim, _, _ := f.claimRaidSword(in.id, icetombWest, r.ps[0], r.ss[0])
	if !w.FinishIcetombClaim(claim, 103) || block.HP != 125 ||
		f.raid.swords[1].item != 102 {
		t.Fatal("replacement changed the ice's remaining HP or affected the other sword")
	}
}

// The stairwell seal stops at the start of the path down, and closes the far
// end, so neither the deck before the ramp holds an invisible wall nor a jump
// over the end rail drops into the stairwell before the seal breaks.
func TestIcetombRaidRampSealFitsTheStairwell(t *testing.T) {
	r, in, b := icetombRaidRig(t, 2)
	w, f, p := r.w, in.icetomb, r.ps[0]
	deck := float32(55.906)
	blocked := func(x0, y0, z0, x1, y1, z1 float32) bool {
		_, hit := w.blockerBetweenLocked(p, b.World, x0, y0, z0, x1, y1, z1, r.now)
		return hit || w.icetombSealBetweenLocked(f, [3]float32{x0, y0, z0}, x1, y1, z1) != 0
	}
	// The deck: up to the lip, beside the side rails and behind the end rail.
	for _, m := range [][6]float32{
		{8916, deck, 4030, 8916, deck, 4044.5},   // walking up to the lip
		{8900, deck, 4040, 8932, deck, 4040},     // across the deck in front of the lip
		{8905, deck, 4040, 8905, deck, 4070},     // along the west rail, outside it
		{8927.5, deck, 4040, 8927.5, deck, 4070}, // along the east rail, outside it
		{8900, deck, 4066, 8932, deck, 4066},     // along the end rail, behind it
	} {
		if blocked(m[0], m[1], m[2], m[3], m[4], m[5]) {
			t.Fatalf("an invisible wall stops %v on the open deck", m)
		}
	}
	// Into the stairwell: down the path, and a jump over the end rail landing
	// short of it, at it, and along it.
	jump := deck + JumpTop
	for _, m := range [][6]float32{
		{8916, deck, 4040, 8916, 52.2, 4050},
		{8916, jump, 4066, 8916, 50, 4062},
		{8911, jump, 4066, 8911, 47, 4063},
		{8921.5, jump, 4066, 8921.5, 47, 4063},
		{8916, jump, 4066, 8916, 44, 4060},
		{8916, deck + FroglokJumpTop, 4066, 8916, 44, 4060},
	} {
		if !blocked(m[0], m[1], m[2], m[3], m[4], m[5]) {
			t.Fatalf("%v reaches the stairwell through the seal", m)
		}
	}
	for _, id := range f.raid.ramp {
		n := w.NPCs[id]
		h := n.Size * blockerHalf
		if top := n.Y + h; top < deck+FroglokJumpTop+mcMiddle+1 {
			t.Fatalf("seal cube top %.2f can be jumped over", top)
		}
		if n.X-h < icetombRampOpening[0] || n.X+h > icetombRampOpening[2] || n.Z-h < icetombRampOpening[1] || n.Z+h > icetombRampOpening[3] {
			t.Fatalf("seal cube at (%.2f, %.2f) half %.2f reaches past the rails", n.X, n.Z, h)
		}
	}
	w.icetombBreakRampLocked(in)
	if blocked(8916, jump, 4066, 8916, 44, 4060) || blocked(8916, deck, 4040, 8916, 52.2, 4050) {
		t.Fatal("the stairwell stays closed after its seal breaks")
	}
}
