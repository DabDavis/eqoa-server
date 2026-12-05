package entity

import (
	"maps"
	"slices"
	"time"
)

type keptMythic struct {
	Phase  mythicPhase
	Pulled time.Time
	Gates  int
	Guard  EntityID

	First     int
	FirstBy   uint32
	FirstAt   time.Time
	Latched   bool
	HomeBy    time.Time
	GuardAt   time.Time
	HeatLeft  time.Duration
	NextAura  time.Time
	AuraMarks []EntityID

	NextBreath, BreathImpact         time.Time
	BreathOn                         keptDungeonRef
	MouthMarks, LaneMarks            []EntityID
	Beam                             [4]float32
	BeamSet                          bool
	WarnShown, BeamShown, BeamHits   int
	BeamUntil, PauseFrom, PauseUntil time.Time

	NextBrand, BrandImpact time.Time
	BrandOn                keptDungeonRef
	BrandAt                [3]float32
	NextHeat               time.Time
	HeatPulses             int
	LastImpact             time.Time
	Pools                  []keptMythicPool
	NoneSince, IdleSince   time.Time
}

type keptMythicPool struct {
	NPC             EntityID
	At              [3]float32
	Until, NextBurn time.Time
}

func (w *World) keepMythicLocked(f *mythicFight) *keptMythic {
	if f == nil || f.phase == mythicStaging || f.completed {
		return nil
	}
	k := &keptMythic{Phase: f.phase, Pulled: f.pulled, Gates: f.gates, Guard: f.guard,
		First: f.first, FirstBy: f.firstBy, FirstAt: f.firstAt, Latched: f.latched, HomeBy: f.homeBy,
		GuardAt: f.guardAt, HeatLeft: f.heatLeft, NextAura: f.nextAura, AuraMarks: slices.Clone(f.auraMarks),
		NextBreath: f.nextBreath, BreathImpact: f.breathImpact, BreathOn: w.keepDungeonRefLocked(f.breathOn),
		MouthMarks: slices.Clone(f.mouthMarks), LaneMarks: slices.Clone(f.laneMarks), Beam: keepMythicBeam(f.beam), BeamSet: f.beamSet,
		WarnShown: f.warnShown, BeamShown: f.beamShown, BeamHits: f.beamHits, BeamUntil: f.beamUntil,
		PauseFrom: f.pauseFrom, PauseUntil: f.pauseUntil, NextBrand: f.nextBrand, BrandImpact: f.brandImpact,
		BrandOn: w.keepDungeonRefLocked(f.brandOn), BrandAt: [3]float32{f.brandX, f.brandY, f.brandZ},
		NextHeat: f.nextHeat, HeatPulses: f.heatPulses, LastImpact: f.lastImpact, NoneSince: f.noneSince, IdleSince: f.idleSince}
	for _, p := range f.pools {
		k.Pools = append(k.Pools, keptMythicPool{p.npc, [3]float32{p.x, p.y, p.z}, p.until, p.nextBurn})
	}
	return k
}

func keepMythicBeam(b mythicBeam) [4]float32 { return [4]float32{b.x, b.z, b.dx, b.dz} }

func restoreMythicBeam(b [4]float32) mythicBeam { return mythicBeam{b[0], b[1], b[2], b[3]} }

func (w *World) restoreKeptMythicLocked(f *mythicFight, k *keptMythic, ids map[EntityID]EntityID, pause time.Duration) {
	if f == nil || k == nil || f.completed || f.boss == 0 {
		return
	}
	f.phase, f.pulled, f.gates, f.guard = k.Phase, k.Pulled, k.Gates, ids[k.Guard]
	f.first, f.firstBy, f.firstAt, f.latched = k.First, k.FirstBy, k.FirstAt, k.Latched
	f.homeBy, f.guardAt, f.heatLeft = k.HomeBy, k.GuardAt, k.HeatLeft
	f.nextAura, f.auraMarks = k.NextAura, remapDungeonActors(ids, k.AuraMarks)
	f.nextBreath, f.breathImpact = k.NextBreath, k.BreathImpact
	f.breathOn = w.dungeonRefLocked(k.BreathOn, ids)
	f.mouthMarks, f.laneMarks = remapDungeonActors(ids, k.MouthMarks), remapDungeonActors(ids, k.LaneMarks)
	f.beam, f.beamSet, f.warnShown, f.beamShown, f.beamHits = restoreMythicBeam(k.Beam), k.BeamSet, k.WarnShown, k.BeamShown, k.BeamHits
	f.beamUntil, f.pauseFrom, f.pauseUntil = k.BeamUntil, k.PauseFrom, k.PauseUntil
	f.nextBrand, f.brandImpact = k.NextBrand, k.BrandImpact
	f.brandOn = w.dungeonRefLocked(k.BrandOn, ids)
	f.brandX, f.brandY, f.brandZ = k.BrandAt[0], k.BrandAt[1], k.BrandAt[2]
	f.nextHeat, f.heatPulses, f.lastImpact = k.NextHeat, k.HeatPulses, k.LastImpact
	f.noneSince, f.idleSince = k.NoneSince, k.IdleSince
	shiftDungeonTimes(pause, &f.pulled, &f.firstAt, &f.homeBy, &f.guardAt, &f.nextAura,
		&f.nextBreath, &f.breathImpact, &f.beamUntil, &f.pauseFrom, &f.pauseUntil,
		&f.nextBrand, &f.brandImpact, &f.nextHeat, &f.lastImpact, &f.noneSince, &f.idleSince)
	for _, p := range k.Pools {
		pool := mythicPool{npc: ids[p.NPC], x: p.At[0], y: p.At[1], z: p.At[2], until: p.Until, nextBurn: p.NextBurn}
		shiftDungeonTimes(pause, &pool.until, &pool.nextBurn)
		f.pools = append(f.pools, pool)
	}
}

type keptSkyTwins struct {
	Rows                         [2]EntityID
	Defeated                     [2]bool
	HealthBonus                  [2]float64
	Locked                       float64
	NextBalance, NextArea        time.Time
	IdleSince                    time.Time
	Active, Evaded               bool
	Fell                         map[uint32]time.Time
	Place, Leader, GapStep, Even int

	Stage             [2]skyTwinStage
	HomeBy, PulseNext [2]time.Time
	Wake              time.Time
	Sides             bool
	Line              [4]float32
	Side, Stacks      [2]int
	NextStack         time.Time
	Marks             []EntityID
}

func keepSkyTwins(f *skyTwinsFight) *keptSkyTwins {
	if f == nil || f.completed || !f.active && len(f.fell) == 0 && f.defeated == [2]bool{} {
		return nil
	}
	ph := &f.phase
	return &keptSkyTwins{Rows: f.rows, Defeated: f.defeated, HealthBonus: f.healthBonus, Locked: f.locked,
		NextBalance: f.nextBalance, NextArea: f.nextArea, IdleSince: f.idleSince, Active: f.active, Evaded: f.evaded,
		Fell: maps.Clone(f.fell), Place: f.place, Leader: f.leader, GapStep: f.gapStep, Even: f.even,
		Stage: ph.stage, HomeBy: ph.homeBy, PulseNext: ph.pulseNext, Wake: ph.wake, Sides: ph.sides,
		Line: [4]float32{ph.midX, ph.midZ, ph.dirX, ph.dirZ}, Side: ph.side, Stacks: ph.stacks,
		NextStack: ph.nextStack, Marks: slices.Clone(ph.marks)}
}

func restoreKeptSkyTwins(f *skyTwinsFight, k *keptSkyTwins, ids map[EntityID]EntityID, pause time.Duration) {
	if f == nil || k == nil || f.completed {
		return
	}
	for i, row := range k.Rows {
		if f.rows[i] == 0 {
			f.rows[i] = row // a defeated twin's corpse may already be gone
		}
	}
	f.defeated, f.healthBonus, f.locked = k.Defeated, k.HealthBonus, k.Locked
	f.nextBalance, f.nextArea, f.idleSince = k.NextBalance, k.NextArea, k.IdleSince
	f.active, f.evaded = k.Active, k.Evaded
	f.fell = maps.Clone(k.Fell)
	for char, at := range f.fell {
		f.fell[char] = at.Add(pause)
	}
	f.place, f.leader, f.gapStep, f.even = k.Place, k.Leader, k.GapStep, k.Even
	ph := &f.phase
	ph.stage, ph.homeBy, ph.pulseNext, ph.wake = k.Stage, k.HomeBy, k.PulseNext, k.Wake
	ph.sides, ph.side, ph.stacks, ph.nextStack = k.Sides, k.Side, k.Stacks, k.NextStack
	ph.midX, ph.midZ, ph.dirX, ph.dirZ = k.Line[0], k.Line[1], k.Line[2], k.Line[3]
	ph.marks = remapDungeonActors(ids, k.Marks)
	// A pending pulse starts its warning again. No pre-hold cast is due on the first tick.
	shiftDungeonTimes(pause, &f.nextBalance, &f.nextArea, &f.idleSince, &ph.homeBy[0], &ph.homeBy[1],
		&ph.pulseNext[0], &ph.pulseNext[1], &ph.wake, &ph.nextStack)
}

func (w *World) restoreLegacyTwinsLocked(in *dungeonInst, f *skyTwinsFight, originalCount int) {
	// Old snapshots omitted expired corpses but kept the room's starting
	// creature count. Use the room's prototypes to identify an absent twin.
	d := &w.dungeons.defs[in.def]
	for i := range f.bosses {
		if n := w.skyTwinLocked(f, i); n != nil {
			f.defeated[i] = n.Dead
			continue
		}
		if originalCount < len(f.bosses) {
			continue
		}
		for _, row := range w.NPCs {
			if w.skyTwinsRoomRowLocked(d, row) && skyTwinIndex(row.Name) == i && (f.rows[i] == 0 || row.ServerID < f.rows[i]) {
				f.rows[i], f.defeated[i] = row.ServerID, true
			}
		}
	}
	f.completed = f.defeated[0] && f.defeated[1]
}
