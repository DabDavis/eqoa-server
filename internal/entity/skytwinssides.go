package entity

import (
	"fmt"
	"log"
	"math"
	"slices"
	"time"
)

// skytwinssides.go — the Mythic Sky Twins' second half (the owner, 2026-12-04).
//
// At 75% of its hit points a twin goes immune: no hit takes it past that line
// before, and none lands at all after. It drops its fight's casts and runs to
// where it spawned, and there pulses its violet ring (its rampage, on no one in
// particular) over and over, skyTwinsPulseRest apart. The other twin fights on
// as before until its own 75%, and does the same. Once both are home (or the
// other is dead), the isle splits in two halves, red on Talon's side and blue
// on Bulwark's, the line halfway between where they spawned. skyTwinsWake
// later both come back and fight to the end.
//
// From then on a twin on red takes skyTwinsSideMore more of melee (a weapon's
// swing, a bow's shot, an ability's pierce, slash or blunt strike: hitClass)
// and skyTwinsSideLess less of spells (a spell's, a proc's, a damage shield's,
// anything elemental); one on blue the other way round. Every
// skyTwinsStackEvery, one tick for both, a twin still on the colour it stood on
// at the last tick takes a stack of skyTwinsStackPct less damage of every kind,
// to skyTwinsStackMost stacks; two stacks a tick while both twins share a
// colour (the owner: "Stacks build twice as fast"). One on the other colour at
// the tick loses them all and starts again from there.
//
// Its marks (skytwinswarn.go's model 0 copies of the sign) show the halves:
// skyTwinsSideMarks on each side of the line, each its colour's FX every
// skyTwinsSideShow, spread along the line across the isle where it has ground
// (the owner, 2026-12-06: "It wasnt clear which side was red or blue": two
// marks a side lit 14 of the line's 130 or so). Each raider's effects name its
// own colour and each twin's too (skytwinsshow.go). CLIENT plays 24 effects at
// once: one twin home, its pulse ring (skyTwinsPulseMarks) beside the other's
// breath (10) or ring (8); both home, two pulse rings, the sides' marks and the
// pulses' swings, 22; both back, a breath or a ring and the sides', 18. A pulse
// lands clear of the other twin's breath or rampage, skyTwinsPulseClear either
// side of it.

const (
	skyTwinsPhasePct   = 75 // a twin's hit points, in percent, where it goes home
	skyTwinsRunSpare   = 2 * time.Second
	skyTwinsWake       = 10 * time.Second
	skyTwinsPulseRest  = 2 * time.Second // between one pulse landing and the next one's warning
	skyTwinsPulseMarks = 6
	skyTwinsPulseClear = 1500 * time.Millisecond

	skyTwinsSideMore = 0.25
	skyTwinsSideLess = 0.90

	skyTwinsStackEvery = 30 * time.Second
	skyTwinsStackPct   = 10
	skyTwinsStackMost  = 9

	skyTwinsSideMarks         = 4
	skyTwinsSideSpread        = 30.0 // between marks along the line: 90 of the isle's width
	skyTwinsSideInset         = 2.5  // from the line into its half
	skyTwinsSideShow          = 5 * time.Second
	skyTwinsSideCast   uint32 = 4000 // ms
)

// skyTwinStage is where a twin is in the fight's halves.
type skyTwinStage uint8

const (
	twinFights skyTwinStage = iota // before its 75%: no hit takes it past that
	twinRuns                       // immune, on its way to where it spawned
	twinHome                       // immune where it spawned, pulsing its ring
	twinBack                       // back from home: the sides' rules on it
)

// The sides: red, Talon's half, and blue, Bulwark's.
const (
	sideRed  = 0
	sideBlue = 1
)

var skyTwinsSideNames = [2]string{"red", "blue"}

var (
	skyTwinsRedRGB  = [3]byte{255, 90, 80}
	skyTwinsBlueRGB = [3]byte{110, 170, 255}
)

// skyTwinsPhase is the fight's second half (the file's doc).
type skyTwinsPhase struct {
	stage      [2]skyTwinStage
	homeBy     [2]time.Time
	pulse      [2]skyTwinsWarning // each twin's ring while home
	pulseLands [2]time.Time
	pulseNext  [2]time.Time
	wake       time.Time // both home: when they come back; zero before and after
	sides      bool      // red and blue are on
	midX, midZ float32   // the line's middle
	dirX, dirZ float32   // from red's spawn towards blue's, of length 1
	side       [2]int    // each twin's colour at the last tick
	stacks     [2]int
	nextStack  time.Time
	marks      []EntityID // red's skyTwinsSideMarks, then blue's, those on ground
	markSide   []int      // each mark's colour
	nextShow   time.Time
	// what the raiders are shown (skytwinsshow.go): each twin's colour (-1:
	// none), and each raider's own
	shown   [2]int
	raider  map[EntityID]int
	showing bool // lines are on raiders, to take off once the sides are over
}

// immune reports twin i taking nothing now: on its way home, at home, or
// waiting there to come back.
func (f *skyTwinsFight) immune(i int) bool {
	s := f.phase.stage[i]
	return s == twinRuns || s == twinHome
}

// skyTwinsHolds stops ordinary attacks as soon as a twin reaches the gate.
// The encounter step starts the run home after combat.
func (n *NPC) skyTwinsHolds() bool {
	f := n.skyTwins
	if f == nil || f.completed || n.Dead {
		return false
	}
	i := f.index(n)
	return f.immune(i) || f.phase.stage[i] == twinFights && n.HP <= skyTwinsGateHP(n)
}

// skyTwinsGateHP is the hit points at its 75%, which no hit takes it past
// before its run.
func skyTwinsGateHP(n *NPC) int {
	return int((int64(n.MaxHP)*skyTwinsPhasePct + 99) / 100)
}

// skyTwinsGateCap is what of a hit of n lands on twin i before its run: never
// past its 75%.
func (f *skyTwinsFight) gateCap(npc *NPC, i, n int) int {
	if f.phase.stage[i] != twinFights || npc.Dead {
		return n
	}
	if th := skyTwinsGateHP(npc); npc.HP-n < th {
		return max(0, npc.HP-th)
	}
	return n
}

// sideOf is the colour of the half (x, z) stands in.
func (ph *skyTwinsPhase) sideOf(x, z float32) int {
	if (x-ph.midX)*ph.dirX+(z-ph.midZ)*ph.dirZ < 0 {
		return sideRed
	}
	return sideBlue
}

// sideTaken is the share of a hit of class a twin takes from its side and its
// stacks: 1 before the sides, and on a twin not back from home.
func (f *skyTwinsFight) sideTaken(n *NPC, i int, class hitClass) float64 {
	ph := &f.phase
	if !ph.sides || ph.stage[i] != twinBack {
		return 1
	}
	share := 1.0
	melee := class == hitMelee
	if (ph.sideOf(n.X, n.Z) == sideRed) == melee {
		share += skyTwinsSideMore
	} else {
		share -= skyTwinsSideLess
	}
	return share * (1 - float64(skyTwinsStackPct*ph.stacks[i])/100)
}

// skyTwinsPhaseStepLocked is a tick of the fight's second half. Must be called
// with the lock held.
func (w *World) skyTwinsPhaseStepLocked(in *dungeonInst, f *skyTwinsFight, now time.Time) {
	ph := &f.phase
	for i := range 2 {
		n := w.skyTwinLocked(f, i)
		if n == nil || n.Dead || f.defeated[i] {
			if len(ph.pulse[i].marks) > 0 { // a twin a GM killed at home: its ring with it
				w.skyTwinsDropMarksLocked(&ph.pulse[i])
				ph.pulseLands[i] = time.Time{}
			}
			continue
		}
		switch ph.stage[i] {
		case twinFights:
			if ph.wake.IsZero() && !ph.sides && n.HP <= skyTwinsGateHP(n) {
				w.skyTwinRunLocked(in, f, n, i, now)
			}
		case twinRuns:
			if w.stepNPCToward(n, n.SpawnX, n.SpawnZ, n.chaseSpeed(), n.chaseStepDT(now)) || !now.Before(ph.homeBy[i]) {
				x, z := n.X, n.Z
				n.X, n.Y, n.Z, n.Facing = n.SpawnX, n.SpawnY, n.SpawnZ, n.SpawnFacing
				n.stopMoving()
				if w.SpatialIndex != nil {
					w.SpatialIndex.Update(n.ServerID, x, z, n.X, n.Z)
				}
				ph.stage[i], ph.homeBy[i] = twinHome, time.Time{}
				ph.pulseNext[i] = now
				log.Printf("Sky twins: instance %d: %s home, %.1f from where its run ended", in.id, n.Name, distXZ(x, z, n.X, n.Z))
			}
		case twinHome:
			if n.CurrentEnemy == 0 {
				w.retargetLocked(n) // its hate kept: no way home of the fight's (aiSystem)
			}
			if n.X != n.SpawnX || n.Z != n.SpawnZ {
				x, z := n.X, n.Z
				n.X, n.Y, n.Z = n.SpawnX, n.SpawnY, n.SpawnZ
				n.stopMoving()
				if w.SpatialIndex != nil {
					w.SpatialIndex.Update(n.ServerID, x, z, n.X, n.Z)
				}
			}
			w.skyTwinPulseStepLocked(f, n, i, now)
		}
	}
	world := w.dungeons.defs[in.def].World
	if !ph.sides && ph.wake.IsZero() && w.skyTwinsAllHomeLocked(f) {
		w.skyTwinsSidesLocked(in, f, now)
		ph.wake = now.Add(skyTwinsWake)
		w.dungeonTellLocked(in.id, world, skyTwinsSplitLine(ph, w.dungeons.defs[in.def].Entrance), dungeonColour)
		w.dungeonTellLocked(in.id, world, "On RED a twin takes 25% more melee and 90% less from spells.", skyTwinsRedRGB)
		w.dungeonTellLocked(in.id, world, "On BLUE a twin takes 25% more from spells and 90% less melee.", skyTwinsBlueRGB)
		w.dungeonTellLocked(in.id, world, "Every 30 seconds on one colour a twin hardens: 10% less damage a stack, up to 90%. Both on one colour harden twice as fast. Move a twin to the other colour to strip its stacks.", dungeonColour)
	}
	if !ph.wake.IsZero() && !now.Before(ph.wake) {
		w.skyTwinsWakeLocked(in, f, now)
	}
	if !ph.sides {
		return
	}
	w.skyTwinsSidesShowLocked(f, now)
	if !ph.nextStack.IsZero() && !now.Before(ph.nextStack) {
		w.skyTwinsStackTickLocked(in, f, now)
	}
}

// skyTwinsSplitLine is what the raid is told as the isle splits: each colour's
// twin, and which half has the landing, a place every raider knows.
func skyTwinsSplitLine(ph *skyTwinsPhase, landing HomeSpot) string {
	where := [2]string{"Talon's half", "Bulwark's half"}
	where[ph.sideOf(landing.X, landing.Z)] += ", the landing's side"
	return fmt.Sprintf("The isle splits in two: RED is %s; BLUE is %s. Your effects show the colour you stand on. The twins return in %d seconds.",
		where[sideRed], where[sideBlue], int(skyTwinsWake/time.Second))
}

// skyTwinsAllHomeLocked reports the second half due: no twin fighting or on its
// way, and at least one home. Must be called with the lock held.
func (w *World) skyTwinsAllHomeLocked(f *skyTwinsFight) bool {
	home := false
	for i := range 2 {
		n := w.skyTwinLocked(f, i)
		if n == nil || n.Dead || f.defeated[i] {
			continue
		}
		if f.phase.stage[i] != twinHome {
			return false
		}
		home = true
	}
	return home
}

// skyTwinRunLocked sends twin i home at its 75%: immune, its breath, rampage
// and casts under way called off, its hate kept. Must be called with the lock
// held.
func (w *World) skyTwinRunLocked(in *dungeonInst, f *skyTwinsFight, n *NPC, i int, now time.Time) {
	ph := &f.phase
	ph.stage[i] = twinRuns
	if c := f.areaCast; c != nil && c.npc == n {
		f.areaCast = nil
		w.skyTwinsDropMarksLocked(&f.warn)
		n.skyTwinsReserveArea(now)
	}
	if f.rampage == n.ServerID {
		w.skyTwinsDropRampageLocked(f)
	}
	w.npcCasts = slices.DeleteFunc(w.npcCasts, func(c *npcCast) bool { return c.npc == n })
	n.HP = min(n.HP, skyTwinsGateHP(n))
	n.stopMoving()
	n.endRound()
	n.chaseStepDT(now) // the run's first step is from now
	run := float64(distXZ(n.X, n.Z, n.SpawnX, n.SpawnZ) / n.chaseSpeed())
	ph.homeBy[i] = now.Add(time.Duration(run*float64(time.Second)) + skyTwinsRunSpare)
	w.dungeonTellLocked(in.id, n.World, fmt.Sprintf("%s is down to %d%%! It turns immune and flies back to its perch, pulsing violet. Stay out of its ring!", n.Name, skyTwinsPhasePct), dungeonColour)
	log.Printf("Sky twins: instance %d: %s at %d/%d runs home, %.1f s", in.id, n.Name, n.HP, n.MaxHP, run)
}

// skyTwinPulseStepLocked is a tick of a home twin's untargeted ring. The
// warning and impact are centered on its perch. Must be called with the lock held.
func (w *World) skyTwinPulseStepLocked(f *skyTwinsFight, n *NPC, i int, now time.Time) {
	ph := &f.phase
	if lands := now.Add(skyTwinsRampageWarn); ph.pulseLands[i].IsZero() && !now.Before(ph.pulseNext[i]) && f.pulseClear(lands) {
		radius, name := float32(10), "Rampage"
		if n.tmpl != nil && n.tmpl.areaRampage != nil {
			radius, name = float32(n.tmpl.areaRampage.RadiusOr()), areaRampageName(n.tmpl.areaRampage)
		}
		gone := lands.Add(skyTwinsRingTail)
		ph.pulse[i] = w.skyTwinsMarksLocked(n, name, skyTwinsPulseMarks, now, skyTwinsWarning{fx: skyTwinsRingFX,
			ring: radius, from: now.Add(skyTwinsWarnFrom), lands: lands, until: gone.Add(skyTwinsRingOver), gone: gone})
		ph.pulseLands[i] = lands
	}
	w.skyTwinsMarksStepLocked(f, &ph.pulse[i], true, now)
	if ph.pulseLands[i].IsZero() || now.Before(ph.pulseLands[i]) {
		return
	}
	if !f.pulseClear(now) {
		// If the tick ran late, give a fresh warning before trying again.
		w.skyTwinsDropMarksLocked(&ph.pulse[i])
		ph.pulseLands[i] = time.Time{}
		return
	}
	ph.pulseLands[i], ph.pulseNext[i] = time.Time{}, now.Add(skyTwinsPulseRest)
	if n.tmpl != nil && n.tmpl.areaRampage != nil {
		w.areaRampageLocked(n, 0, now)
	}
}

// pulseClear checks queued attacks and the last impact that reserved nextArea.
func (f *skyTwinsFight) pulseClear(lands time.Time) bool {
	if lands.Before(f.nextArea.Add(skyTwinsPulseClear - skyTwinsAreaGap)) {
		return false
	}
	if c := f.areaCast; c != nil && skyTwinsImpactsOverlap(c.lands, lands) {
		return false
	}
	return f.rampage == 0 || !skyTwinsImpactsOverlap(f.rampageLands, lands)
}

// clearOfPulses checks each pulse's queued impact and its last actual impact,
// which leaves pulseNext one rest period in the future.
func (ph *skyTwinsPhase) clearOfPulses(lands time.Time) bool {
	for i, due := range ph.pulseLands {
		if skyTwinsImpactsOverlap(due, lands) || lands.Before(ph.pulseNext[i].Add(skyTwinsPulseClear-skyTwinsPulseRest)) {
			return false
		}
	}
	return true
}

func skyTwinsImpactsOverlap(a, b time.Time) bool {
	return a.Sub(b).Abs() < skyTwinsPulseClear
}

// skyTwinsSidesLocked splits the isle: the line halfway between where the twins
// spawned, and its marks. Must be called with the lock held.
func (w *World) skyTwinsSidesLocked(in *dungeonInst, f *skyTwinsFight, now time.Time) {
	ph := &f.phase
	var spawn [2]*NPC
	for i := range 2 {
		if n := w.skyTwinLocked(f, i); n != nil {
			spawn[i] = n
		} else if row := w.NPCs[f.rows[i]]; row != nil {
			spawn[i] = row
		}
	}
	if spawn[0] == nil || spawn[1] == nil {
		log.Printf("Sky twins: instance %d has no twin to split the isle by", in.id)
		return
	}
	ax, az, bx, bz := spawn[0].SpawnX, spawn[0].SpawnZ, spawn[1].SpawnX, spawn[1].SpawnZ
	dx, dz := bx-ax, bz-az
	l := float32(math.Hypot(float64(dx), float64(dz)))
	if l < 0.01 {
		dx, dz, l = 0, 1, 1
	}
	ph.sides = true
	ph.midX, ph.midZ, ph.dirX, ph.dirZ = (ax+bx)/2, (az+bz)/2, dx/l, dz/l
	ph.nextShow = now
	y := (spawn[0].SpawnY + spawn[1].SpawnY) / 2
	sign := w.skyTwinsSignLocked(in)
	knows, _ := w.ground.(MoveGround) // whether the ground has the raid's world at all
	for side, inset := range [2]float32{-skyTwinsSideInset, skyTwinsSideInset} {
		for k := range skyTwinsSideMarks {
			along := (float32(k) - float32(skyTwinsSideMarks-1)/2) * skyTwinsSideSpread
			x := ph.midX + ph.dirX*inset - ph.dirZ*along
			z := ph.midZ + ph.dirZ*inset + ph.dirX*along
			my := y
			if w.ground != nil {
				floor, ok := w.floorLocked(spawn[0].World, x, y+skyTwinsRingStep-floorStepUp, z)
				switch {
				case ok && absf(floor-y) <= skyTwinsRingStep:
					my = floor
				case knows != nil && knows.Knows(spawn[0].World):
					continue // off the isle's top: no mark in the air
				}
				// a ground with no files for the raid's world: at the perches' height
			}
			name := "Red Side"
			if side == sideBlue {
				name = "Blue Side"
			}
			if sign != nil {
				ph.marks = append(ph.marks, w.skyTwinsMarkFromLocked(in, sign, name, x, my, z, spawn[0].World).ServerID)
				ph.markSide = append(ph.markSide, side)
			}
		}
	}
	log.Printf("Sky twins: instance %d splits at (%.1f, %.1f), %d marks", in.id, ph.midX, ph.midZ, len(ph.marks))
}

// skyTwinsSidesShowLocked lights the sides' marks every skyTwinsSideShow. Must
// be called with the lock held.
func (w *World) skyTwinsSidesShowLocked(f *skyTwinsFight, now time.Time) {
	ph := &f.phase
	if len(ph.marks) == 0 || now.Before(ph.nextShow) {
		return
	}
	ph.nextShow = now.Add(skyTwinsSideShow)
	for k, id := range ph.marks {
		if m := w.NPCs[id]; m != nil {
			w.broadcastNPCCastLocked(m, id, skyTwinsSideCast, skyTwinsWarnFX[ph.markSide[k]])
		}
	}
}

// skyTwinsWakeLocked brings the home twins back to their fights, their pulses
// over, and starts the stacks' clock. Must be called with the lock held.
func (w *World) skyTwinsWakeLocked(in *dungeonInst, f *skyTwinsFight, now time.Time) {
	ph := &f.phase
	ph.wake = time.Time{}
	ph.nextStack = now.Add(skyTwinsStackEvery)
	for i := range 2 {
		w.skyTwinsDropMarksLocked(&ph.pulse[i])
		ph.pulseLands[i], ph.pulseNext[i] = time.Time{}, time.Time{}
		n := w.skyTwinLocked(f, i)
		if n == nil || n.Dead || f.defeated[i] {
			continue
		}
		ph.stage[i] = twinBack
		n.HP = min(n.HP, skyTwinsGateHP(n)) // back at its 75%, whatever healed it at home
		ph.side[i] = ph.sideOf(n.X, n.Z)
		ph.stacks[i] = 0
		if n.CurrentEnemy == 0 || !w.templateMayHitLocked(n, n.CurrentEnemy) {
			w.retargetLocked(n)
		}
	}
	w.dungeonTellLocked(in.id, w.dungeons.defs[in.def].World, "The twins return to the fight! Keep one on each colour.", dungeonColour)
	log.Printf("Sky twins: instance %d: the twins are back", in.id)
}

// skyTwinsStackTickLocked is the stacks' tick, one for both twins. Must be
// called with the lock held.
func (w *World) skyTwinsStackTickLocked(in *dungeonInst, f *skyTwinsFight, now time.Time) {
	ph := &f.phase
	ph.nextStack = now.Add(skyTwinsStackEvery)
	world := w.dungeons.defs[in.def].World
	var back [2]*NPC
	for i := range 2 {
		if n := w.skyTwinLocked(f, i); n != nil && !n.Dead && !f.defeated[i] && ph.stage[i] == twinBack {
			back[i] = n
		}
	}
	shared := back[0] != nil && back[1] != nil && ph.sideOf(back[0].X, back[0].Z) == ph.sideOf(back[1].X, back[1].Z)
	for i, n := range back {
		if n == nil {
			continue
		}
		side := ph.sideOf(n.X, n.Z)
		rgb := skyTwinsRedRGB
		if side == sideBlue {
			rgb = skyTwinsBlueRGB
		}
		if side != ph.side[i] {
			had := ph.stacks[i]
			ph.side[i], ph.stacks[i] = side, 0
			if had > 0 {
				w.dungeonTellLocked(in.id, world, fmt.Sprintf("%s was moved to %s: its hardening is gone.", n.Name, skyTwinsSideNames[side]), rgb)
			}
			continue
		}
		add := 1
		if shared {
			add = 2
		}
		ph.stacks[i] = min(skyTwinsStackMost, ph.stacks[i]+add)
		stacks := "1 stack"
		if ph.stacks[i] != 1 {
			stacks = fmt.Sprintf("%d stacks", ph.stacks[i])
		}
		w.dungeonTellLocked(in.id, world, fmt.Sprintf("%s hardens on %s: %s, %d%% less damage taken.", n.Name, skyTwinsSideNames[side],
			stacks, skyTwinsStackPct*ph.stacks[i]), rgb)
	}
	if shared {
		w.dungeonTellLocked(in.id, world, "Both twins share a colour: they harden twice as fast.", dungeonColour)
	}
}

// skyTwinsDropPhaseMarksLocked takes the pulses' and the sides' marks away; it
// reports how many. Must be called with the lock held.
func (w *World) skyTwinsDropPhaseMarksLocked(f *skyTwinsFight) int {
	ph := &f.phase
	n := w.skyTwinsDropMarksLocked(&ph.pulse[0]) + w.skyTwinsDropMarksLocked(&ph.pulse[1])
	for _, id := range ph.marks {
		if m := w.NPCs[id]; m != nil && m.Temporary {
			w.removeNPCLocked(m)
			n++
		}
	}
	ph.marks, ph.markSide = nil, nil
	return n
}
