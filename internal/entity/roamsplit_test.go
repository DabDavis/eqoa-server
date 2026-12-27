package entity

import (
	"math"
	"math/rand"
	"slices"
	"testing"
	"time"

	"github.com/eqoa/server/internal/database"
)

// The wander's turns split over the tick's workers, its creatures' movement
// rules kept on them and a leg's stride made apart from the rest of a step
// (roam.go, movement.go, npcmove.go; 2026-12-22): three worlds seeded alike,
// one walked by the code before, one by the one-thread pass and one split over
// four workers, stay the same tick for tick through what a wander meets.

func (w *World) movementBefore(npc *NPC) bool {
	switch {
	case npc.SpawnOnly, npc.contentHeld, npc.offHours, npc.Dead, npc.Owner != 0, npc.Dummy != NotDummy, npc.siege != nil,
		w.pathedLocked(npc.ServerID), w.campSpawnLocked(npc.ServerID),
		w.companionOf[npc.ServerID] != 0 && companionFighter(npc),
		npc.ModelID == 0, npc.NPCType&0x80 != 0, npc.RoamRadius <= 0:
		return false
	}
	if r, own := w.rowWander[npc.ServerID]; own && r < 0 {
		return false
	} else if !own {
		if r, ok := w.moveRuleLocked(npc); ok && !r.ByKind {
			if !r.Roam {
				return false
			}
		} else if w.playerModels[uint32(npc.ModelID)] {
			return false
		} else if _, wild := w.wildlifeLocked(npc); !wild {
			return false
		}
	}
	return w.ground == nil || (w.spawnOnGroundLocked(npc) || w.spawnInWaterLocked(npc)) && !npc.spawnDeck
}

// stepBefore is stepNPCLocked as it was.
func (w *World) stepBefore(npc *NPC, x, z, speed, dt float32, leg *roamState) (arrived bool) {
	dx, dz := x-npc.X, z-npc.Z
	dist := float32(math.Sqrt(float64(dx*dx + dz*dz)))
	oldX, oldZ := npc.X, npc.Z
	if speed <= 0 || dt <= 0 {
		npc.stopMoving()
		return dist == 0
	}
	oldY, oldSwim := npc.Y, npc.swimming
	if step := speed * dt; dist <= step {
		npc.X, npc.Z = x, z
		if w.intoGroundLocked(npc, w.groundNPCLocked(npc)) || w.movedUnderLocked(npc) {
			npc.X, npc.Y, npc.Z, npc.swimming, npc.under = oldX, oldY, oldZ, oldSwim, npc.wasUnder
			npc.stopMoving()
			return false
		}
		if dist > 0 {
			npc.Facing = headingTo(dx, dz)
		}
		npc.stopMoving()
		w.SpatialIndex.Update(npc.ServerID, oldX, oldZ, npc.X, npc.Z)
		return true
	}
	ux, uz := dx/dist, dz/dist
	step := speed * dt
	npc.X += ux * step
	npc.Z += uz * step
	if y, ok := leg.legY(npc); ok {
		npc.Y = y
	} else if w.intoGroundLocked(npc, w.groundNPCLocked(npc)) || w.movedUnderLocked(npc) {
		npc.X, npc.Y, npc.Z, npc.swimming, npc.under = oldX, oldY, oldZ, oldSwim, npc.wasUnder
		npc.stopMoving()
		return false
	}
	npc.VelX, npc.VelY, npc.VelZ = ux*speed, 0, uz*speed
	npc.Facing = headingTo(dx, dz)
	npc.Loco = LocoWalk
	if speed >= NPCRunFrom {
		npc.Loco = LocoRun
	}
	if npc.swimming {
		npc.Loco = LocoSwim
	}
	w.SpatialIndex.Update(npc.ServerID, oldX, oldZ, npc.X, npc.Z)
	return false
}

// restBefore is a creature's rest, its pace asked of the tables: longer by as
// much as it walks slower than NPCWalkSpeed (bodywalk.go).
func (w *World) restBefore(npc *NPC) time.Duration {
	rest := w.diceLocked(npc).duration(roamRestMin, roamRestMax)
	if pace := w.walkSpeedLocked(npc); pace < NPCWalkSpeed {
		rest = time.Duration(float64(rest) * float64(NPCWalkSpeed/pace))
	}
	return rest
}

// roamStepBefore is roamStepInWorldLocked as it was.
func (w *World) roamStepBefore(npc *NPC, now time.Time) {
	dt := float32(now.Sub(npc.roam.last).Seconds())
	npc.roam.last = now
	if dt > 0.5 {
		dt = 0.5
	}
	if !npc.roam.walking && now.Before(npc.roam.restUntil) && !npc.moving() {
		return
	}
	if npc.CurrentEnemy != 0 || npc.chase.returning || npc.wereHunting() {
		if !npc.chase.on && !npc.chase.returning && !npc.wereHunting() && (npc.roam.walking || npc.moving()) {
			npc.stopMoving()
		}
		npc.roam.walking = false
		if npc.roam.restUntil.Before(now) {
			npc.roam.restUntil = now.Add(w.restBefore(npc))
		}
		return
	}
	if !w.movementBefore(npc) || npc.DummyTarget != 0 || npc.rooted(now) {
		if npc.roam.walking || npc.moving() {
			npc.stopMoving()
			npc.roam.walking = false
		}
		if npc.roam.restUntil.Before(now) {
			npc.roam.restUntil = now.Add(w.restBefore(npc))
		}
		return
	}
	if !npc.roam.walking {
		if now.Before(npc.roam.restUntil) {
			return
		}
		if w.swimmerAshoreLocked(npc) {
			w.backInTheWaterLocked(npc)
			npc.roam.restUntil = now.Add(w.restBefore(npc))
			return
		}
		npc.roam.toX, npc.roam.toZ = w.roamPointLocked(npc)
		npc.roam.walking = true
	}
	speed := w.walkSpeedLocked(npc)
	speed *= npc.snareFactor(now)
	if w.stepBefore(npc, npc.roam.toX, npc.roam.toZ, speed, dt, &npc.roam) {
		npc.roam.walking = false
		npc.roam.restUntil = now.Add(w.restBefore(npc))
	}
}

// findBefore is findRoamersLocked as it was: a query a player.
func (w *World) findBefore(now time.Time) {
	w.linkCompanionsLocked()
	const (
		roamUnseen = iota // not yet asked (or not sharing a player's place)
		roamFound         // it wanders: one of the roamers
		roamStands        // it does not wander
	)
	seen := make(map[EntityID]int)
	var next []*NPC
	var nearby []EntityID
	for _, p := range w.Players {
		nearby = w.SpatialIndex.appendRadius(nearby[:0], p.X, p.Z, roamActiveRange)
		for _, id := range nearby {
			if seen[id] != roamUnseen {
				continue
			}
			npc, ok := w.NPCs[id]
			if !ok || !w.npcSharesLocked(npc, p) {
				continue
			}
			if !w.movementBefore(npc) {
				seen[id] = roamStands
				continue
			}
			seen[id] = roamFound
			next = append(next, npc)
		}
	}
	for _, npc := range w.roamers {
		if seen[npc.ServerID] != roamFound {
			npc.stopMoving()
			npc.roam = roamState{}
		}
	}
	for _, npc := range next {
		if !npc.roam.nearPlayer {
			npc.roam = roamState{nearPlayer: true, restUntil: now.Add(w.diceLocked(npc).duration(0, roamFirstRest)), last: now}
		}
	}
	if next == nil {
		next = []*NPC{}
	}
	w.roamers = next
	w.roamKnown, w.roamGen, w.roamLen = true, w.npcGen, len(w.NPCs)
}

// roamBefore is roamSystem as it was.
func (w *World) roamBefore(now time.Time) {
	if w.TickCount%roamRefreshTicks == roamRefreshPhase || w.roamers == nil {
		w.findBefore(now)
	}
	for _, npc := range w.roamers {
		if w.NPCs[npc.ServerID] == npc {
			w.roamStepBefore(npc, now)
		}
		w.companionsFollowLocked(npc, now)
	}
}

// wavyGround is hills no steeper than a leg's fall, a pit with no floor and a
// wall across them.
type wavyGround struct{}

func (wavyGround) Floor(_ uint8, x, y, z float32) (float32, bool) {
	if x > 1060 && x < 1080 {
		return y, false
	}
	h := float32(4 * math.Sin(float64(x)/19) * math.Cos(float64(z)/23))
	return h, h <= y+2
}

func (wavyGround) Wall(_ uint8, x0, _, z0, x1, _, z1 float32) bool {
	return (x0 < 940) != (x1 < 940) && min(z0, z1) < 1040
}

// walked is all a wander leaves of a creature.
type walked struct {
	x, y, z, vx, vy, vz, facing float32
	loco                        byte
	swimming, under, wasUnder   bool
	walking, near, usable       bool
	toX, toZ, legX, legZ, leg   float32
	rest, last                  int64
}

func walkedOf(n *NPC) walked {
	r := &n.roam
	return walked{n.X, n.Y, n.Z, n.VelX, n.VelY, n.VelZ, n.Facing, n.Loco, n.swimming, n.under, n.wasUnder,
		r.walking, r.nearPlayer, r.legUsable, r.toX, r.toZ, r.legX, r.legZ, r.legLen, r.restUntil.UnixNano(), r.last.UnixNano()}
}

func TestRoamSplitIsSerial(t *testing.T) {
	if roamParMin > 1 {
		t.Fatal("roamParMin is past 1: TestMain sets it")
	}
	defer tickWorkersSet.Store(tickWorkersSet.Load())
	const n = 500
	// with no ground each step asks for its height; on the hills a leg's floor
	// is kept
	for _, g := range []struct {
		name string
		g    Ground
	}{{"no ground", nil}, {"hills", wavyGround{}}} {
		type side struct {
			name    string
			workers int32 // 0: the code before
			w       *World
			npcs    []*NPC
		}
		sides := []*side{{name: "before"}, {name: "one thread", workers: 1}, {name: "split", workers: 4}}
		rules := map[string]database.NPCMoveRule{
			"dshinn necromancer": {Roam: true, Speed: 3},
			"spectral minion":    {Roam: true},
			"statue":             {},
			"large beetle":       {Roam: true, Speed: 8, Radius: 30},
		}
		for _, s := range sides {
			w := NewWorld()
			w.roamRnd = rand.New(rand.NewSource(11))
			w.SetPlayerModels(map[uint32]bool{humanModel: true})
			w.SetMoveRules(rules)
			w.SetBodyWalks(map[uint32]float32{ratModel: 2.4, giantModel: 6})
			w.SetGround(g.g)
			for i, at := range [][2]float32{{1000, 1000}, {1100, 1050}} {
				p := &Player{ServerID: EntityID(1 + i), X: at[0], Z: at[1]}
				w.Players[p.ServerID] = p
				w.SpatialIndex.Insert(p.ServerID, p.X, p.Z)
			}
			names := []string{"beetle", "beetle", "large beetle", "statue", "Beetle", "dshinn necromancer", "spectral minion", "beetle", "guard"}
			for i := range n {
				x, z := 880+float32(i%25)*12, 880+float32(i/25)*12
				name := names[i%len(names)]
				if name == "spectral minion" {
					x -= 10.6 // beside its necromancer
				}
				model := int64(creatureModel)
				switch {
				case i%31 == 0:
					model = int64(humanModel)
				case i%4 == 1: // a body with a pace of its own
					model = int64(ratModel)
				}
				npc := &NPC{ServerID: EntityID(100 + i), Name: name, X: x, Z: z, SpawnX: x, SpawnZ: z, ModelID: model, Level: 5, HP: 50, MaxHP: 50,
					Size: float32(i%3) * 0.6}
				if f, ok := (wavyGround{}).Floor(0, x, 50, z); ok && g.g != nil {
					npc.Y, npc.SpawnY = f, f
				}
				w.applyNPCSettingsLocked(npc)
				w.mu.Lock()
				w.putNPCLocked(npc)
				w.mu.Unlock()
				w.SpatialIndex.Insert(npc.ServerID, x, z)
				s.npcs = append(s.npcs, npc)
			}
			s.w = w
		}
		event := func(w *World, npcs []*NPC, tick int, now time.Time) {
			rnd := rand.New(rand.NewSource(int64(tick)))
			some := func(do func(npc *NPC)) {
				for range 12 {
					do(npcs[rnd.Intn(n)])
				}
			}
			switch tick % 97 {
			case 5:
				some(func(npc *NPC) { npc.CurrentEnemy = 1 })
			case 30:
				some(func(npc *NPC) { npc.chase.returning = true })
			case 41:
				for _, npc := range npcs {
					npc.CurrentEnemy, npc.chase.returning = 0, false
				}
			case 12:
				some(func(npc *NPC) {
					npc.Effects = append(npc.Effects, &ActiveEffect{Root: true, Until: now.Add(3 * time.Second)})
				})
			case 14:
				some(func(npc *NPC) {
					npc.Effects = append(npc.Effects, &ActiveEffect{Snare: true, Until: now.Add(6 * time.Second)},
						&ActiveEffect{Rules: EffectRules{SpeedPct: -20 * rnd.Intn(6)}, Until: now.Add(4 * time.Second)})
				})
			case 20: // moved off its leg by something else
				some(func(npc *NPC) {
					x, z := npc.X+3, npc.Z-2
					w.SpatialIndex.Update(npc.ServerID, npc.X, npc.Z, x, z)
					npc.X, npc.Z = x, z
				})
			case 23:
				some(func(npc *NPC) { npc.swimming = !npc.swimming })
			case 26: // taken out of the world, and put back before the creatures are found again
				some(func(npc *NPC) { w.dropNPCLocked(npc) })
			case 28:
				for _, npc := range npcs {
					if w.NPCs[npc.ServerID] != npc {
						w.putNPCLocked(npc)
					}
				}
			case 33: // two walking are a creature and its pet from now on
				w.linkCompanionsLocked()
				for range 3 {
					i := rnd.Intn(n - 1)
					a, b := npcs[i], npcs[i+1]
					if rnd.Intn(2) == 0 {
						a, b = b, a // the pet's turn before its owner's
					}
					if w.companionOf[a.ServerID] == 0 && w.companionOf[b.ServerID] == 0 {
						w.companionOf[b.ServerID] = a.ServerID
						w.companions[a.ServerID] = append(w.companions[a.ServerID], b.ServerID)
					}
				}
			case 37: // held by a locked content pack, or let go (contenthold.go)
				some(func(npc *NPC) { npc.contentHeld = !npc.contentHeld })
			case 45:
				some(func(npc *NPC) { npc.DummyTarget = 1 - npc.DummyTarget })
			case 48: // another kind in place
				some(func(npc *NPC) {
					npc.Name = []string{"beetle", "statue", "large beetle"}[rnd.Intn(3)]
					w.npcChangedLocked(npc)
				})
			case 52:
				some(func(npc *NPC) {
					npc.ModelID = []int64{int64(creatureModel), int64(humanModel), 0, int64(ratModel), int64(giantModel)}[rnd.Intn(5)]
					npc.Size = float32(rnd.Intn(4)) / 2
					if w.NPCs[npc.ServerID] == npc {
						w.fileNPCLocked(npc) // npcfind.go: a row is filed by its body too
					}
				})
			case 55:
				some(func(npc *NPC) { npc.Dead = !npc.Dead })
			case 60: // the tables set again, as a GM's edit does
				w.mu.Unlock()
				w.SetRowWander(map[EntityID]float32{npcs[rnd.Intn(n)].ServerID: -1, npcs[rnd.Intn(n)].ServerID: 12, npcs[3].ServerID: 25})
				w.mu.Lock()
			case 63:
				w.mu.Unlock()
				r := map[string]database.NPCMoveRule{"beetle": {ByKind: true, Speed: float32(2 + rnd.Intn(9))}}
				for k, v := range rules {
					r[k] = v
				}
				r["statue"] = database.NPCMoveRule{Roam: rnd.Intn(2) == 0}
				w.SetMoveRules(r)
				w.SetBodyWalks(map[uint32]float32{ratModel: 1 + float32(rnd.Intn(5)), giantModel: 6})
				w.mu.Lock()
			case 66:
				w.mu.Unlock()
				w.SetUndeadTags(map[string]bool{"beetle": rnd.Intn(3) == 0})
				w.mu.Lock()
			case 70: // a path
				some(func(npc *NPC) { w.setPathLocked(npc.ServerID, &NPCPath{}) })
			case 80:
				for _, npc := range npcs {
					delete(w.paths.byNPC, npc.ServerID)
					npc.contentHeld = false
				}
			}
		}
		now := time.Unix(1_800_000_000, 0)
		strides, picks, pets := 0, 0, 0
		var was []walked
		for tick := range 1200 {
			for _, s := range sides {
				s.w.mu.Lock()
				event(s.w, s.npcs, tick, now)
				s.w.TickCount++
				if s.workers == 0 {
					s.w.roamBefore(now)
				} else {
					tickWorkersSet.Store(s.workers)
					s.w.roamSystem(now)
				}
				s.w.mu.Unlock()
			}
			a := sides[0]
			for _, s := range sides[1:] {
				for i := range a.npcs {
					x, y := a.npcs[i], s.npcs[i]
					if walkedOf(x) != walkedOf(y) || x.dice != y.dice || !slices.Equal(x.roam.heights, y.roam.heights) {
						t.Fatalf("%s, tick %d, creature %d (%s): %s\n%+v, before\n%+v", g.name, tick, i, x.Name, s.name, walkedOf(y), walkedOf(x))
					}
					if want := s.w.movementBefore(y); s.w.roamsLocked(y) != want {
						t.Fatalf("%s, tick %d, creature %d (%s): it wanders %v, before %v", g.name, tick, i, x.Name, !want, want)
					}
				}
				if len(a.w.roamers) != len(s.w.roamers) {
					t.Fatalf("%s, tick %d: %s, %d creatures near a player, before %d", g.name, tick, s.name, len(s.w.roamers), len(a.w.roamers))
				}
				if !slices.Equal(a.w.SpatialIndex.QueryRadius(1000, 1000, 400), s.w.SpatialIndex.QueryRadius(1000, 1000, 400)) {
					t.Fatalf("%s, tick %d: %s, the spatial index's order is another", g.name, tick, s.name)
				}
			}
			for i, npc := range a.npcs {
				is := walkedOf(npc)
				if was != nil && is.walking && was[i].walking && is.toX == was[i].toX && is.x != was[i].x {
					strides++
				}
				if was != nil && is.walking && is.toX != was[i].toX {
					picks++
				}
				if a.w.companionOf[npc.ServerID] != 0 && npc.moving() {
					pets++
				}
			}
			was = was[:0]
			for _, npc := range a.npcs {
				was = append(was, walkedOf(npc))
			}
			now = now.Add(100 * time.Millisecond)
		}
		if strides < 20000 || picks < 1000 || pets < 500 {
			t.Errorf("%s, too plain a test: %d strides, %d legs picked, %d steps of a creature's pet", g.name, strides, picks, pets)
		}
		t.Logf("%s: %d strides, %d legs picked, %d steps of a creature's pet", g.name, strides, picks, pets)
	}
}

// TestTickRigRoam times the wander on the tick rig's world (tickrig_real_test.go)
// by the code before, on one thread and split, a tick each in turn, so that
// whatever else the machine does weighs on the three alike.
func TestTickRigRoam(t *testing.T) {
	r := newTickRig(t, rigEnv("EQOA_RIG_PLAYERS", 36), int64(rigEnv("EQOA_RIG_SEED", 1)))
	defer tickWorkersSet.Store(tickWorkersSet.Load())
	workers := tickWorkersSet.Load()
	for range 100 {
		r.step()
	}
	w := r.w
	ways := []struct {
		name string
		do   func()
		took [2][]time.Duration // a tick's, and one's that finds the creatures again
	}{
		{name: "before", do: func() { w.roamBefore(r.now) }},
		{name: "one thread", do: func() { tickWorkersSet.Store(1); w.roamSystem(r.now) }},
		{name: "split", do: func() { tickWorkersSet.Store(workers); w.roamSystem(r.now) }},
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	for i := range 3 * rigEnv("EQOA_RIG_TICKS", 600) {
		r.now = r.now.Add(100 * time.Millisecond)
		w.TickCount++
		way, find := &ways[i%3], 0
		if w.TickCount%roamRefreshTicks == roamRefreshPhase {
			find = 1
		}
		start := time.Now()
		way.do()
		way.took[find] = append(way.took[find], time.Since(start))
	}
	t.Logf("%d creatures near the players", len(w.roamers))
	for _, way := range ways {
		t.Logf("  %-10s p50 %6.3f ms  mean %6.3f ms; finding them again p50 %6.3f ms", way.name, ms(pctDur(way.took[0], 50)), ms(meanDur(way.took[0])), ms(pctDur(way.took[1], 50)))
	}
}
