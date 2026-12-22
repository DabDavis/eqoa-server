package entity

import (
	"fmt"
	"log"
	"math"
	"math/rand"
	"sort"
	"strings"
	"time"

	"github.com/eqoa/pkg/pkg/buffer"
	"github.com/eqoa/server/internal/protocol"
	"github.com/eqoa/server/internal/session"
)

// mythicnagafen.go — Mythic Lord Nagafen, an instanced raid on his island (work board 2429, a GM's request
// approved as submitted: "publish Mythic Nagafen's Island through the northwest Heroic Raids NPC").
//
// The island is Lavastorm's cell (2, 2) served as a dungeon of its own world (DungeonDef.World;
// tools/worlds/mythic_nagafen.json), entered only at the Heroic Raids NPC by Permafrost (DungeonDef.Via:
// handlers/heroicraids.go). Each party's instance holds its own copy of the boss, the East and West Valves and the
// way out; the fight below is the instance's alone (dungeonInst.enc): its actors stand in the instance, its damage
// lands on the instance's players and mercenaries, and its completion is the instance's, once.
//
// One set of numbers for every roster (the request's):
//
//   - Lord Nagafen, level 65, 2,000,158 hit points (his template's hp_pct 11927 on a level 65's 16,770); his melee
//     a fixed 570 a hit, four hits a six-second round (a level 65 warrior's Attack4): 380 a second on his tank, 2,280
//     a round, under the 3,000 the request allows (melee_fixed, the data tool's).
//   - Furnace Breath: its first warning 18 s after the pull (or a gate's release), then every 32 s. The warning is
//     seven seconds, a fire gathering before his mouth, and he fights on until the last two, when he stops, turns to
//     the one the warning named (or else his foe) and the beam's line is set: mythicBreathReach long and
//     mythicBeamHalf to each side. Then he breathes along it for two seconds, not moving or swinging until it ends.
//     Its four hits share what a whole beam takes of those in it at each: a fire spell's on a player (its fire resist
//     taking its share of mythicBreathFire, with no cap), and at most 29% of a mercenary's most hit points.
//   - Furnace Valves at 70%, 50% and 35%. His hit points are held at each threshold (npcTakesLocked), where he shields
//     (no damage lands), stops his swings and drops a breath or brand under way. He runs to his spawn, calls his
//     minions as he gets there (the valves slam shut), and a second later one Fire Giant Forgeguard (60,000 hit
//     points, its template's 200 a second) comes from the forge. The Rising Heat's wait is held from the shield to
//     the guard, when it goes on from where it was; and from the guard to the release fire round him burns each
//     player in his melee reach for 500 every 2 s. The gate opens when the guard is dead and both valves have
//     turned, in either order, by two different living players, the second within 15 s of the first.
//     Each successful turn burns its player's hands for 60 s, locking them out of both valves. A missed window
//     resets the first valve. A completed pair stays latched, and the guard's wounds and Nagafen's hate persist.
//   - Cinder Brand starts after the 50% gate. Its first warning is 10 s after the release, then every 28 s. A living
//     player other than his tank is marked and has six seconds to carry it away. It bursts where that player stands
//     as the six seconds end, wherever that is, on a valve too: misplacing it is a mistake they can make. The fire
//     pool has a ten-unit radius and lasts 13 s. Its first burn is a second after the burst, so the player who
//     drops it can get out, then every 2 s (six burns), each 22% of the maximum HP of each player inside.
//   - Avoidable impacts (the breath's, the brand's) at least 10 s apart, a Rising Heat pulse at least 3 s from
//     either: a warning that would break that waits until it does not, and its next comes from when it began.
//   - Rising Heat pulses every 20 s, starting at 1,000 damage to players and rising to 4,500 at 10 min on the
//     nominal schedule. Mercenaries take 70% of the damage calculated from a 150 base and the same ramp.
//     The valve shield boosts each pulse to 5/3 of normal, reaching 7,500 on players at 10 min as the ramp continues.
//   - A wipe (no living player of the instance on the island for mythicWipeGrace, or the boss out of every fight for
//     mythicIdleGrace outside a gate) puts the room back to staging: the boss at his spawn at full health, his gates
//     closed again, the guard and the pools gone. His death completes the instance, once, and locks it to those
//     in the fight until it closes (raidclose.go).
//
// A restart that keeps the sessions pauses the encounter and restores its progress (keepraidencounter.go).

// EncounterMythicNagafen is the dungeon recipe's "encounter" for this fight.
const EncounterMythicNagafen = "mythic_nagafen"

// The fight's actors, by name (the data tool's rows of its world; the guard and the pool are its DungeonDef.Spawned).
const (
	MythicBossName      = "Mythic Lord Nagafen"
	MythicGuardName     = "Fire Giant Forgeguard"
	MythicPoolName      = "cinder pool"
	MythicEastValveName = "East Valve"
	MythicWestValveName = "West Valve"
)

// The fight's numbers (the file's doc).
const (
	MythicBossHP  = 2_000_158
	MythicGuardHP = 60_000

	mythicBreathFirst = 18 * time.Second
	mythicBreathEvery = 32 * time.Second
	mythicBreathWarn  = 7 * time.Second
	mythicBreathAim   = 2 * time.Second // before the beam: he stops, turns to his mark, and its line is set
	mythicBeamFor     = 2 * time.Second
	mythicBeamEvery   = 500 * time.Millisecond
	mythicBeamHits    = int(mythicBeamFor / mythicBeamEvery)
	mythicBreathFire  = 12000 // a whole beam's, shared between its hits: 3,000 each before resists
	mythicBreathMerc  = 29    // % of a mercenary's most hit points at most, a whole beam's

	mythicCallPause = time.Second     // from his call to the guard
	mythicRunSpare  = 2 * time.Second // past the run's own time, when he is put at his spawn

	mythicAuraEvery  = 2 * time.Second
	mythicAuraDamage = 500

	mythicValveWindow    = 15 * time.Second
	mythicBurnedHandsFor = time.Minute

	mythicBrandGate  = 2 // the 50% gate
	mythicBrandFirst = 10 * time.Second
	mythicBrandEvery = 28 * time.Second
	mythicBrandWarn  = 6 * time.Second
	mythicPoolFor    = 13 * time.Second
	mythicPoolDelay  = time.Second // from the burst to the first burn
	mythicPoolEvery  = 2 * time.Second
	mythicPoolPct    = 22

	mythicImpactGap = 10 * time.Second
	mythicHeatGap   = 3 * time.Second

	mythicHeatEvery        = 20 * time.Second
	mythicHeatPlayer       = 1000
	mythicHeatMerc         = 150
	mythicHeatMercPct      = 70
	mythicHeatTargetDamage = 4500
	mythicHeatTargetTime   = 10 * time.Minute
	mythicHeatValveTarget  = 7500

	mythicWipeGrace = 3 * time.Second
	mythicIdleGrace = 6 * time.Second
)

// The fight's places' sizes (world units; the layout's choices, claude-notes/mythic-nagafen-20261127.md).
const (
	mythicBreathReach float32 = 35 // the beam's length from his middle
	mythicBeamHalf    float32 = 4  // how far to each side of its line the beam burns
	mythicAuraHeight  float32 = 6  // how far over or under him a player stands in the aura
	mythicPoolRadius  float32 = 10
	mythicPoolHeight  float32 = 4  // how far over or under a pool's floor a player stands in it
	mythicValveReach  float32 = 10 // how near a valve a player turns it
)

// mythicGates are the gates' thresholds, in percent of his most hit points.
var mythicGates = [...]int{70, 50, 35}

// mythicIntn is the brand's pick (a test's own).
var mythicIntn = rand.Intn

// The fight's FX: his breath's warning is Lava Breath's, its beam the disc's dragon fire (a record no spell here
// has), the rings on the ground along it and round him in his aura Fingers of Flame's, the brand Flame Arrow's, a
// pool's Fire Storm's.
//
// An effect is a man's size whatever its caster's, so one cast by him is lost at his feet but the dragon fire, which
// is made for a dragon and comes from his mouth as he lunges. The rest are cast by marks (mythicMarkLocked) stood
// where they are to be seen. A cast names one mark: the others of an area's show nothing. CLIENT plays 24 effects at
// once, everyone's, and these hold their places 4 to 6 s, long after their fire is gone: the aura holds 9 and a
// breath 11 at most (measured on the client's own effects).
const (
	mythicBreathFX uint32 = 0x4FC10801
	mythicBeamFX   uint32 = 0xED1D7C83
	mythicFlameFX  uint32 = 0x889D7E79
	mythicBrandFX  uint32 = 0x2425AAFC
	mythicPoolFX   uint32 = 0x1AF4AF0D
)

// mythicSpot is a mark's place from him: ahead of him, to his side and up.
type mythicSpot struct{ ahead, side, up float32 }

// The marks' places, for his body at its size (2.25: his mouth 14 ahead of his middle and 18 up as he stands, 20 and
// 13 as he lunges). mythicMouth are the warning's, together before his mouth; mythicLane the beam's: its line's end,
// three on the ground along it (a ring's fire is 4 from its middle, as the beam is to each side), and one at a man's
// height ahead of his feet, which the fire between his lunges is cast from.
var (
	mythicMouth = [...]mythicSpot{{17.5, 0, 16}, {17, 1.2, 15}, {17, -1.2, 15}}
	mythicLane  = [...]mythicSpot{{mythicBreathReach, 0, 0}, {8, 0, 0}, {17, 0, 0}, {26, 0, 0}, {10, 0, 3}}
)

// mythicWarnShow are the warning's two casts at his mouth, from when it begins: from when, and to when it bursts. The
// marks are in every view by the first; its fire fades in some four seconds, and the second's bursts as the beam
// begins.
var mythicWarnShow = [...]struct{ from, to time.Duration }{
	{600 * time.Millisecond, 3500 * time.Millisecond},
	{3500 * time.Millisecond, mythicBreathWarn},
}

// mythicHim is him, in mythicBeamShow.
const mythicHim = -1

// mythicBeamShow is the beam's fire, from when the beam begins: what casts which FX at which mark of mythicLane. A
// lunge's fire comes 0.9 s after it is sent and lasts about one, and his next lunge waits for the last's end; the
// mark ahead of his feet, with no lunge to wait for, keeps the fire going along the line for the whole beam. A ring's
// fire comes half a second after it is sent.
var mythicBeamShow = [...]struct {
	at       time.Duration
	from, to int
	fx       uint32
}{
	{-900 * time.Millisecond, mythicHim, 0, mythicBeamFX},
	{-500 * time.Millisecond, 1, 1, mythicFlameFX},
	{-100 * time.Millisecond, 4, 0, mythicBeamFX},
	{0, 2, 2, mythicFlameFX},
	{500 * time.Millisecond, 3, 3, mythicFlameFX},
	{500 * time.Millisecond, 4, 0, mythicBeamFX},
	{600 * time.Millisecond, mythicHim, 0, mythicBeamFX},
	{1100 * time.Millisecond, 4, 0, mythicBeamFX},
}

// The aura's marks stand in a ring round him, so their own rings of fire reach as far as he does (npcReach: 9.5), and
// their fire, sent mythicAuraLead ahead of a pulse, is up as it burns.
const (
	mythicAuraMarks         = 3
	mythicAuraRing  float32 = 5.5
	mythicAuraLead          = 700 * time.Millisecond
)

// mythicAuraName is the aura's marks'.
const mythicAuraName = "Furnace Flames"

// mythicBreathName is the breath's, in the log and as its marks' name.
const mythicBreathName = "Furnace Breath"

// The valve's encounter effect uses Flame Arrow's fire icon.
const (
	mythicBurnedHandsID          = -1014 // beside the other server-defined player effects
	mythicBurnedHandsName        = "Burned hands"
	mythicBurnedHandsIcon uint32 = 0x31782B37
)

// The fight's lines (ours).
const (
	mythicLinePull      = "Lord Nagafen wakes in his fury, and the island's heat begins to rise!"
	mythicLineBreath    = "Lord Nagafen draws a furnace breath toward %s! Get out of its path!"
	mythicLineAimed     = "Lord Nagafen plants his feet and takes aim. Move!"
	mythicLineBreathHit = "Furnace Breath burns you for %d."
	mythicLineDropped   = "The forge's pull smothers the fire he was gathering."
	mythicLineShield    = "Lord Nagafen shields himself and runs for his lair!"
	mythicLineCall      = "Lord Nagafen says, 'Minions, defend me! I will burst the pipes below!' The valves slam shut."
	mythicLineGate      = "A Fire Giant Forgeguard appears! Rising Heat intensifies and fire surrounds Lord Nagafen while his shield holds. Slay the guard. Two heroes must turn the East and West Valves within 15 seconds of each other to cool the forge."
	mythicLineAuraHit   = "The fire around Lord Nagafen burns you for %d."
	mythicLineTurned    = "%s turns the %s! The %s must turn within 15 seconds, by another hand."
	mythicLinePair      = "%s turns the %s and both valves stand open."
	mythicLinePairWait  = "Both valves stand open. The shield fails when the Forgeguard falls."
	mythicLineMissed    = "The %s grinds shut: both valves must turn within 15 seconds of each other. Try again."
	mythicLineRelease   = "The forge's shield breaks, and Lord Nagafen fights on! Rising Heat returns to normal strength."
	mythicLineBrandYou  = "Nagafen has branded you, move away from others"
	mythicLineBrand     = "%s bears a Cinder Brand!"
	mythicLinePool      = "The Cinder Brand bursts into a pool of fire."
	mythicLinePoolHit   = "The cinder pool burns you for %d."
	mythicLineHeat      = "The island's Rising Heat burns you for %d."
	mythicLineWipe      = "The island falls quiet, and Lord Nagafen returns to his rest."
	mythicLineDone      = "Mythic Lord Nagafen falls! This instance is complete."
	mythicLineValveCold = "The valve is fixed fast; it turns only while Lord Nagafen draws on the forge."
	mythicLineValveSame = "The %s is turned already; the %s must turn."
	mythicLineValveHand = "One pair of hands cannot turn both valves: another must turn the %s."
	mythicLineValveFar  = "You are too far from the valve to turn it."
	mythicLineValveDead = "The dead turn no valves."
)

var (
	mythicInfoRGB = [3]byte{230, 190, 120}
	mythicWarnRGB = [3]byte{255, 140, 40}
	mythicHurtRGB = [3]byte{255, 63, 63}
)

type mythicPhase int

const (
	mythicStaging mythicPhase = iota
	mythicActive
	mythicGate
	mythicDone
)

func (p mythicPhase) String() string {
	return [...]string{"staging", "active", "gate", "done"}[p]
}

// mythicPool is a cinder pool lying.
// reach is the pool's radius: its own, else mythicPoolRadius.
func (pl *mythicPool) reach() float32 {
	if pl.radius > 0 {
		return pl.radius
	}
	return mythicPoolRadius
}

type mythicPool struct {
	cold     bool     // world 20 uses keyed ice circles, without changing the Nagafen wire format
	radius   float32  // its reach (0: mythicPoolRadius)
	npc      EntityID // its body (0: none, no template row)
	x, y, z  float32
	until    time.Time
	nextBurn time.Time
	viewers  map[*session.Session]struct{}
}

// mythicFight is one instance's fight.
type mythicFight struct {
	inst  uint32
	world uint8
	boss  EntityID
	// valves are the East and West Valves' copies
	valves [2]EntityID

	phase  mythicPhase
	pulled time.Time
	gates  int // gates released

	guard EntityID
	// the valves' pair this gate: the first turned (-1 none), by whom and when; latched once both turned
	first   int
	firstBy uint32
	firstAt time.Time
	latched bool

	// a gate's opening: he runs to his spawn until homeBy at the latest, then calls his guard, who comes at
	// guardAt; heatLeft is the Rising Heat's wait meanwhile. Both zero: the gate is on
	homeBy   time.Time
	guardAt  time.Time
	heatLeft time.Duration

	nextAura  time.Time // zero: no aura
	auraShown bool      // its next pulse's fire was sent
	auraMarks []EntityID

	nextBreath   time.Time
	breathImpact time.Time // when the beam begins; zero: no warning under way
	breathOn     EntityID  // whom the warning named
	mouthMarks   []EntityID
	warnShown    int // how many of mythicWarnShow were sent
	beam         mythicBeam
	beamSet      bool // its line is set
	beamShown    int  // how many of mythicBeamShow were sent
	beamHits     int
	beamUntil    time.Time // zero: no beam
	laneMarks    []EntityID
	pauseFrom    time.Time // he stands and does not swing: from the beam's aim to its end
	pauseUntil   time.Time

	nextBrand   time.Time // zero until the 50% gate releases
	brandImpact time.Time
	brandOn     EntityID // the marked player
	brandX      float32
	brandY      float32
	brandZ      float32

	nextHeat   time.Time
	heatPulses int // pulses already dealt on this pull
	// lastImpact is the last avoidable impact landed (a breath's or a brand's burst)
	lastImpact time.Time

	pools []mythicPool

	noneSince time.Time // since when no living player of the instance stands on the island
	idleSince time.Time // since when the boss is out of every fight
	completed bool
}

// MythicState is a fight's state for tests and the log.
type MythicState struct {
	Phase                 string
	Gates                 int
	Guard                 EntityID
	Latched               bool
	FirstValve            int
	Opening               bool
	BreathImpact          time.Time
	BeamUntil             time.Time
	NextAura              time.Time
	NextBreath, NextBrand time.Time
	BrandImpact           time.Time
	BrandOn               EntityID
	NextHeat              time.Time
	Pools                 int
	PoolSpots             [][3]float32
	Completed             bool
	Boss                  EntityID
	Valves                [2]EntityID
}

// encounterOpenLocked gives a new instance its dungeon's fight. Must be called with the lock held.
func (w *World) encounterOpenLocked(in *dungeonInst, now time.Time) {
	d := &w.dungeons.defs[in.def]
	if w.gukWardEnabled && d.Key == gukTestKey && d.World == 14 {
		w.openBuggupLocked(in)
		w.openShutakiLocked(in)
		w.openGukMinisLocked(in)
	}
	w.openRaidEncounterLocked(in)
}

func (w *World) openRaidEncounterLocked(in *dungeonInst) {
	d := &w.dungeons.defs[in.def]
	if d.Icetomb != nil {
		w.openIcetombLocked(in, d.Icetomb)
		return
	}
	if strings.EqualFold(d.Encounter, EncounterMythicSkyTwins) {
		w.skyTwinsOpenLocked(in)
		return
	}
	if !strings.EqualFold(d.Encounter, EncounterMythicNagafen) {
		return
	}
	f := &mythicFight{inst: in.id, world: d.World, first: -1}
	for _, id := range in.npcs {
		c := w.NPCs[id]
		if c == nil {
			continue
		}
		switch {
		case strings.EqualFold(c.Name, MythicBossName):
			f.boss = c.ServerID
			c.mythic = f
		case strings.EqualFold(c.Name, MythicEastValveName):
			f.valves[0] = c.ServerID
		case strings.EqualFold(c.Name, MythicWestValveName):
			f.valves[1] = c.ServerID
		}
	}
	in.enc = f
	if f.boss == 0 {
		log.Printf("Mythic: instance %d of %s has no %q among its creatures: no fight", in.id, d.Name, MythicBossName)
	}
	log.Printf("Mythic: instance %d's fight set (boss %d, valves %v)", in.id, f.boss, f.valves)
}

// encounterCloseLocked takes an instance's fight's own spawns out of the world as it closes; it reports how many.
func (w *World) encounterCloseLocked(in *dungeonInst) int {
	if in.icetomb != nil {
		if f := in.icetomb; f.raid != nil {
			w.icetombClearRaidLocked(in)
			w.icetombBreakRampLocked(in)
			for _, id := range f.chests {
				w.icetombDropLocked(in, id)
			}
		}
		w.icetombKitEndLocked(in)
		w.clearIcetombIceBlockLocked(in)
		w.returnIcetombRelicLocked(in.icetomb)
		for room := range in.icetomb.blockers {
			w.openIcetombDoorLocked(in, icetombRoom(room))
		}
	}
	w.endAssassinLocked(in)
	for _, f := range in.gukMinis {
		w.endGukMiniLocked(f)
	}
	if in.shutaki != nil {
		w.clearShutakiLocked(in)
	}
	if in.buggup != nil {
		w.clearBuggupWaveLocked(in.buggup)
		w.openBuggupRoomLocked(in.buggup, in.id)
	}
	if in.skyTwins != nil {
		return w.skyTwinsDropWarningLocked(in.skyTwins)
	}
	if in.enc == nil {
		return 0
	}
	return w.mythicClearSpawnsLocked(in.enc)
}

// mythicClearSpawnsLocked takes the guard and the pools out of the world. Must be called with the lock held.
func (w *World) mythicClearSpawnsLocked(f *mythicFight) int {
	n := 0
	if g := w.NPCs[f.guard]; g != nil && f.guard != 0 && g.Temporary && g.Instance == f.inst {
		w.removeNPCLocked(g)
		n++
	}
	f.guard = 0
	n += w.mythicDropBreathLocked(f) + w.mythicDropAuraLocked(f)
	for _, p := range f.pools {
		p.clearBoundary(f.world, f.inst)
		if c := w.NPCs[p.npc]; c != nil && p.npc != 0 && c.Temporary && c.Instance == f.inst {
			w.removeNPCLocked(c)
			n++
		}
	}
	f.pools = nil
	return n
}

// encounterSystem runs each open instance's fight. Every tick; must be called with the lock held.
func (w *World) encounterSystem(now time.Time) {
	if !w.dungeons.on || len(w.dungeons.insts) == 0 {
		return
	}
	for _, in := range w.dungeons.insts {
		if len(in.intro.Viewers) != 0 {
			continue
		}
		if in.icetomb != nil {
			w.stepIcetombLocked(in, now)
		}
		if len(in.gukMinis) != 0 {
			w.stepGukMinisLocked(in, now)
		}
		if in.assassin != nil {
			w.stepAssassinLocked(in, now)
		}
		if in.shutaki != nil && in.shutaki.party != nil {
			w.stepShutakiLocked(in, now)
		}
		if in.buggup != nil && in.buggup.phase != buggupIdle {
			w.stepBuggupLocked(in, now)
		}
		if in.enc != nil {
			w.mythicStepLocked(in, in.enc, now)
		}
		if in.skyTwins != nil {
			w.skyTwinsFallsLocked(in, now) // pull or not (skytwinsfall.go)
			w.skyTwinsStepLocked(in, now)
		}
	}
}

// mythicPlayersLocked is the living players of the fight's instance on its island, by id. A visiting GM is not in the
// fight (dungeonvisit.go): his moves neither pick nor hurt it, and it alone standing there is a wipe.
func (w *World) mythicPlayersLocked(f *mythicFight) []*Player {
	return w.raidPlayersLocked(f.world, f.inst)
}

// raidPlayersLocked is the living players of an instance in its world, by id, a visiting GM not among them.
func (w *World) raidPlayersLocked(world uint8, inst uint32) []*Player {
	var ps []*Player
	for _, p := range w.Players {
		if p.World == world && p.Instance == inst && !p.visitsRaid(inst) && !p.IsDead() && !p.respawnPending() {
			ps = append(ps, p)
		}
	}
	sortPlayersByID(ps)
	return ps
}

// mythicMercsLocked is the living mercenaries in the fight's instance on its island, by id.
func (w *World) mythicMercsLocked(f *mythicFight) []*NPC {
	return w.raidMercsLocked(f.world, f.inst)
}

// raidMercsLocked is the living mercenaries of an instance in its world, by id.
func (w *World) raidMercsLocked(world uint8, inst uint32) []*NPC {
	var ns []*NPC
	for _, ms := range w.allMercsLocked() {
		if n := ms.npc; n != nil && !n.Dead && n.HP > 0 && n.World == world && w.npcInstanceLocked(n) == inst {
			ns = append(ns, n)
		}
	}
	sort.Slice(ns, func(i, j int) bool { return ns[i].ServerID < ns[j].ServerID })
	return ns
}

// mythicTellLocked tells every player of the instance on its island a line.
func (w *World) mythicTellLocked(f *mythicFight, line string, rgb [3]byte) {
	w.dungeonTellLocked(f.inst, f.world, line, rgb)
}

// mythicStepLocked is a tick of the fight. Must be called with the lock held.
func (w *World) mythicStepLocked(in *dungeonInst, f *mythicFight, now time.Time) {
	boss := w.NPCs[f.boss]
	if boss == nil || f.completed {
		return
	}
	if boss.Dead {
		w.mythicCompleteLocked(in, f, now)
		return
	}
	engaged := boss.CurrentEnemy != 0 || len(boss.Threats) > 0
	if f.phase == mythicStaging {
		if engaged {
			w.mythicPullLocked(f, now)
		}
		return
	}
	// a wipe: no living player of the instance on the island, or the boss out of every fight
	if len(w.mythicPlayersLocked(f)) == 0 {
		if f.noneSince.IsZero() {
			f.noneSince = now
		}
		if now.Sub(f.noneSince) >= mythicWipeGrace {
			w.mythicResetLocked(f, "no one standing", now)
			return
		}
	} else {
		f.noneSince = time.Time{}
	}
	if !engaged && f.phase != mythicGate {
		if f.idleSince.IsZero() {
			f.idleSince = now
		}
		if now.Sub(f.idleSince) >= mythicIdleGrace {
			w.mythicResetLocked(f, "out of every fight", now)
			return
		}
	} else {
		f.idleSince = time.Time{}
	}
	if f.phase == mythicActive && f.gates < len(mythicGates) && boss.HP <= mythicThreshold(boss, f.gates) {
		w.mythicGateLocked(f, boss, now)
	}
	switch f.phase {
	case mythicGate:
		w.mythicOpeningStepLocked(in, f, boss, now)
		w.mythicGateStepLocked(f, now)
		w.mythicAuraStepLocked(f, boss, now)
	case mythicActive:
		w.mythicBreathStepLocked(in, f, boss, now)
		w.mythicBrandStepLocked(in, f, boss, now)
	}
	w.mythicHeatStepLocked(f, now)
	w.mythicPoolsStepLocked(f, now)
}

// mythicThreshold is gate k's hit points: k's percent of his most, rounded down.
func mythicThreshold(boss *NPC, k int) int {
	return int(int64(boss.MaxHP) * int64(mythicGates[k]) / 100)
}

// mythicPullLocked begins the fight. Must be called with the lock held.
func (w *World) mythicPullLocked(f *mythicFight, now time.Time) {
	if in := w.dungeons.insts[f.inst]; in != nil {
		in.raidPull = w.raidOccupantsLocked(in)
	}
	f.phase = mythicActive
	f.pulled = now
	f.nextBreath = now.Add(mythicBreathFirst)
	f.nextHeat = now.Add(mythicHeatEvery)
	f.nextBrand = time.Time{}
	if f.gates >= mythicBrandGate {
		f.nextBrand = now.Add(mythicBrandFirst)
	}
	f.noneSince, f.idleSince = time.Time{}, time.Time{}
	w.mythicTellLocked(f, mythicLinePull, mythicWarnRGB)
	log.Printf("Mythic: instance %d pulled", f.inst)
}

// mythicTakesLocked is what of a hit of n lands on the boss: nothing while he shields, and never past his next
// gate's hit points. Called by npcTakesLocked for an NPC with a fight; must be called with the lock held.
func (w *World) mythicTakesLocked(npc *NPC, n int, now time.Time) int {
	f := npc.mythic
	if f == nil || npc.ServerID != f.boss || f.completed || npc.Dead {
		return n
	}
	if f.phase == mythicGate {
		return 0 // shielded
	}
	if f.gates < len(mythicGates) {
		th := mythicThreshold(npc, f.gates)
		if npc.HP-n < th {
			n = max(0, npc.HP-th)
		}
	}
	return n
}

// mythicHoldsLocked reports the boss holding his swings now: shielded at a gate, or aiming or breathing his beam.
func (w *World) mythicHoldsLocked(npc *NPC, now time.Time) bool {
	f := npc.mythic
	if f == nil || npc.ServerID != f.boss || f.completed {
		return false
	}
	if f.phase == mythicGate {
		return true
	}
	return !f.pauseFrom.IsZero() && !now.Before(f.pauseFrom) && now.Before(f.pauseUntil)
}

// mythicGateLocked begins gate f.gates: the shield, a breath or brand under way dropped, the Rising Heat held, and
// his run to his spawn (mythicOpeningStepLocked).
func (w *World) mythicGateLocked(f *mythicFight, boss *NPC, now time.Time) {
	f.phase = mythicGate
	if !f.breathImpact.IsZero() || !f.beamUntil.IsZero() || !f.brandImpact.IsZero() {
		w.mythicTellLocked(f, mythicLineDropped, mythicInfoRGB)
	}
	w.mythicDropBreathLocked(f)
	f.brandImpact, f.brandOn = time.Time{}, 0
	f.first, f.firstBy, f.firstAt, f.latched = -1, 0, time.Time{}, false
	boss.HP = min(boss.HP, mythicThreshold(boss, f.gates))
	boss.stopMoving()
	boss.endRound()
	boss.chaseStepDT(now) // the run's first step is from now
	f.guard = 0
	f.heatLeft, f.nextHeat = max(0, f.nextHeat.Sub(now)), time.Time{}
	run := float64(distXZ(boss.X, boss.Z, boss.SpawnX, boss.SpawnZ) / boss.chaseSpeed())
	f.homeBy = now.Add(time.Duration(run*float64(time.Second)) + mythicRunSpare)
	w.mythicTellLocked(f, mythicLineShield, mythicWarnRGB)
	log.Printf("Mythic: instance %d gate %d at %d/%d hit points, %.1f s from his spawn", f.inst, f.gates+1, boss.HP, boss.MaxHP, run)
}

// opening reports a gate not on yet: he runs to his spawn, or has called his guard.
func (f *mythicFight) opening() bool { return !f.homeBy.IsZero() || !f.guardAt.IsZero() }

// mythicOpeningStepLocked is a gate's opening: his run to his spawn, his call as he reaches it (put there when
// something holds him up past homeBy), and mythicCallPause later his guard, with the Rising Heat's wait taken up
// where it was held and his aura lit.
func (w *World) mythicOpeningStepLocked(in *dungeonInst, f *mythicFight, boss *NPC, now time.Time) {
	switch {
	case !f.homeBy.IsZero():
		if !w.stepNPCToward(boss, boss.SpawnX, boss.SpawnZ, boss.chaseSpeed(), boss.chaseStepDT(now)) && now.Before(f.homeBy) {
			return
		}
		x, z := boss.X, boss.Z
		boss.X, boss.Y, boss.Z, boss.Facing = boss.SpawnX, boss.SpawnY, boss.SpawnZ, boss.SpawnFacing
		boss.stopMoving()
		if w.SpatialIndex != nil {
			w.SpatialIndex.Update(boss.ServerID, x, z, boss.X, boss.Z)
		}
		f.homeBy, f.guardAt = time.Time{}, now.Add(mythicCallPause)
		for i := range mythicAuraMarks {
			f.auraMarks = append(f.auraMarks, w.mythicMarkLocked(in, f, mythicAuraName, boss.X, boss.Y, boss.Z,
				float32(i)*2*math.Pi/mythicAuraMarks, mythicSpot{ahead: mythicAuraRing}))
		}
		w.mythicTellLocked(f, mythicLineCall, mythicWarnRGB)
		log.Printf("Mythic: instance %d: he calls his guard from his spawn, %.1f from where his run ended", f.inst,
			distXZ(x, z, boss.X, boss.Z))
	case !f.guardAt.IsZero() && !now.Before(f.guardAt):
		f.guardAt = time.Time{}
		w.mythicGuardLocked(in, f, boss)
		f.nextHeat, f.heatLeft = now.Add(f.heatLeft), 0
		f.nextAura, f.auraShown = now.Add(mythicAuraEvery), false
		w.mythicTellLocked(f, mythicLineGate, mythicWarnRGB)
		log.Printf("Mythic: instance %d gate %d on (guard %d), the Rising Heat due in %v", f.inst, f.gates+1, f.guard,
			f.nextHeat.Sub(now))
	}
}

// mythicGuardLocked brings a gate's guard, at everyone on the boss's hate list.
func (w *World) mythicGuardLocked(in *dungeonInst, f *mythicFight, boss *NPC) {
	g := w.mythicSpawnLocked(in, f, MythicGuardName, 0, 0, 0, false)
	if g == nil {
		return
	}
	g.tbase.maxHP = MythicGuardHP // a template's hp_pct scales from it (classtemplate.go)
	g.MaxHP, g.HP = MythicGuardHP, MythicGuardHP
	ids := make([]EntityID, 0, len(boss.Threats))
	for id := range boss.Threats {
		ids = append(ids, id)
	}
	sort.Slice(ids, func(i, j int) bool { return ids[i] < ids[j] })
	for _, id := range ids {
		if boss.Threats[id] > 0 {
			w.addThreatLocked(g, id, 1)
		}
	}
	w.retargetLocked(g)
	f.guard = g.ServerID
}

// mythicDropAuraLocked ends the aura; it reports how many marks went.
func (w *World) mythicDropAuraLocked(f *mythicFight) int {
	n := w.mythicDropMarksLocked(f, f.auraMarks)
	f.nextAura, f.auraShown, f.auraMarks = time.Time{}, false, nil
	return n
}

// mythicAuraStepLocked is the aura's tick: its marks' fire, sent mythicAuraLead ahead of each pulse, and the pulse
// on every player within his melee reach.
func (w *World) mythicAuraStepLocked(f *mythicFight, boss *NPC, now time.Time) {
	if f.phase != mythicGate || f.nextAura.IsZero() {
		return
	}
	if !f.auraShown && !now.Before(f.nextAura.Add(-mythicAuraLead)) {
		f.auraShown = true
		for _, id := range f.auraMarks {
			w.mythicMarkCastLocked(id, id, 0, mythicFlameFX)
		}
	}
	if now.Before(f.nextAura) {
		return
	}
	for _, p := range w.mythicPlayersLocked(f) {
		if distXZ(p.X, p.Z, boss.X, boss.Z) <= npcReach(boss) && absf(p.Y-boss.Y) <= mythicAuraHeight {
			w.mythicHurtPlayerLocked(boss, p, mythicAuraDamage, mythicLineAuraHit, now)
		}
	}
	f.nextAura, f.auraShown = f.nextAura.Add(mythicAuraEvery), false
}

// mythicSpawnLocked is a copy of the fight's template row of the name standing in the instance: at its row's spawn,
// or at (x, y, z) when at. Nil when the world holds no such row.
func (w *World) mythicSpawnLocked(in *dungeonInst, f *mythicFight, name string, x, y, z float32, at bool) *NPC {
	var t *NPC
	for _, n := range w.NPCs {
		if w.dungeonTemplateLocked(n) && n.World == f.world && strings.EqualFold(n.Name, name) && (t == nil || n.ServerID < t.ServerID) {
			t = n
		}
	}
	if t == nil {
		log.Printf("Mythic: no %q row in world %d", name, f.world)
		return nil
	}
	if !at {
		x, y, z = t.SpawnX, t.SpawnY, t.SpawnZ
	}
	c := w.spawnCopyLocked(t, x, y, z, t.SpawnFacing, t.World)
	c.Instance = in.id
	return c
}

// mythicMarkLocked stands a mark at a spot from (x, y, z) along the heading h and facing it: a body of model 0, which
// CLIENT draws nothing for and nothing stops at, for FX to be cast from and at. 0 when the world has no row to copy
// (the pool's).
func (w *World) mythicMarkLocked(in *dungeonInst, f *mythicFight, name string, x, y, z, h float32, at mythicSpot) EntityID {
	mx, my, mz := at.from(x, y, z, h)
	c := w.mythicSpawnLocked(in, f, MythicPoolName, mx, my, mz, true)
	if c == nil {
		return 0
	}
	c.Name, c.ModelID, c.Facing, c.SpawnFacing = name, 0, h, h
	return c.ServerID
}

// from is the spot's place from (x, y, z) along the heading h.
func (at mythicSpot) from(x, y, z, h float32) (float32, float32, float32) {
	sin, cos := math.Sincos(float64(h))
	s, c := float32(sin), float32(cos)
	return x + s*at.ahead + c*at.side, y + at.up, z + c*at.ahead - s*at.side
}

// mythicDropMarksLocked takes marks out of the world; it reports how many.
func (w *World) mythicDropMarksLocked(f *mythicFight, marks []EntityID) int {
	n := 0
	for _, id := range marks {
		if c := w.NPCs[id]; c != nil && id != 0 && c.Temporary && c.Instance == f.inst {
			w.removeNPCLocked(c)
			n++
		}
	}
	return n
}

// mythicMarkCastLocked is a mark's cast of fx at another, or at itself.
func (w *World) mythicMarkCastLocked(from, to EntityID, ms uint32, fx uint32) {
	if c := w.NPCs[from]; c != nil && from != 0 && w.NPCs[to] != nil {
		w.broadcastNPCCastLocked(c, to, ms, fx)
	}
}

// MythicTurnValve is a player's turn of a valve (handlers/heroicraids.go's talk to it); it reports the line for the
// player ("" for none: the instance was told) and whether the NPC is a fight's valve at all.
func (w *World) MythicTurnValve(p *Player, valve EntityID, now time.Time) (line string, ok bool) {
	w.mu.Lock()
	defer w.mu.Unlock()
	v := w.NPCs[valve]
	if p == nil || v == nil || v.Instance == 0 {
		return "", false
	}
	in := w.dungeons.insts[v.Instance]
	if in == nil || in.enc == nil {
		return "", false
	}
	f := in.enc
	which := -1
	for i, id := range f.valves {
		if id == valve {
			which = i
		}
	}
	if which < 0 {
		return "", false
	}
	names := [2]string{MythicEastValveName, MythicWestValveName}
	switch {
	case p.IsDead() || p.respawnPending():
		return mythicLineValveDead, true
	case p.World != v.World || p.Instance != v.Instance || distXZ(p.X, p.Z, v.X, v.Z) > mythicValveReach:
		return mythicLineValveFar, true
	case f.phase != mythicGate || f.opening():
		return mythicLineValveCold, true
	case f.latched:
		return mythicLinePairWait, true
	}
	if f.first >= 0 && now.Sub(f.firstAt) > mythicValveWindow {
		w.mythicMissLocked(f)
	}
	for _, effect := range p.Effects {
		if effect.SpellID == mythicBurnedHandsID && now.Before(effect.Until) {
			seconds := int(math.Ceil(effect.Until.Sub(now).Seconds()))
			return fmt.Sprintf("Your hands are still burned. You can turn a valve again in %ds.", seconds), true
		}
	}
	switch {
	case f.first < 0:
		f.first, f.firstBy, f.firstAt = which, p.CharServerID, now
		w.mythicTellLocked(f, fmt.Sprintf(mythicLineTurned, p.Name, names[which], names[1-which]), mythicWarnRGB)
		log.Printf("Mythic: instance %d: %s turns the %s (gate %d)", f.inst, p.Name, names[which], f.gates+1)
	case which == f.first:
		return fmt.Sprintf(mythicLineValveSame, names[which], names[1-which]), true
	case p.CharServerID == f.firstBy:
		return fmt.Sprintf(mythicLineValveHand, names[which]), true
	default:
		f.latched = true
		w.mythicTellLocked(f, fmt.Sprintf(mythicLinePair, p.Name, names[which]), mythicWarnRGB)
		log.Printf("Mythic: instance %d: %s turns the %s %.1fs after the first: the pair holds (gate %d)", f.inst, p.Name,
			names[which], now.Sub(f.firstAt).Seconds(), f.gates+1)
		w.mythicGateStepLocked(f, now)
	}
	w.addEffectLocked(p, &ActiveEffect{
		SpellID: mythicBurnedHandsID, Name: mythicBurnedHandsName, Icon: mythicBurnedHandsIcon,
		Caster: valve, Until: now.Add(mythicBurnedHandsFor), Rules: EffectRules{Harm: true, NoCure: true},
	}, now)
	if sess := w.findSessionByEntityIDLocked(p.ServerID); sess != nil {
		w.sendColoredLocked(sess, "The valve burns your hands. You cannot turn either valve for 60 seconds.", mythicWarnRGB)
	}
	return "", true
}

// mythicMissLocked turns a pair's first valve back: its window passed.
func (w *World) mythicMissLocked(f *mythicFight) {
	names := [2]string{MythicEastValveName, MythicWestValveName}
	w.mythicTellLocked(f, fmt.Sprintf(mythicLineMissed, names[f.first]), mythicWarnRGB)
	log.Printf("Mythic: instance %d: the %s's window passed", f.inst, names[f.first])
	f.first, f.firstBy, f.firstAt = -1, 0, time.Time{}
}

// mythicGateStepLocked is a gate's tick: a missed window, and the release once the guard is dead and the pair holds.
func (w *World) mythicGateStepLocked(f *mythicFight, now time.Time) {
	if f.phase != mythicGate || f.opening() {
		return
	}
	if f.first >= 0 && !f.latched && now.Sub(f.firstAt) > mythicValveWindow {
		w.mythicMissLocked(f)
	}
	g := w.NPCs[f.guard]
	guardDown := f.guard == 0 || g == nil || g.Dead
	if !guardDown || !f.latched {
		return
	}
	f.gates++
	f.phase = mythicActive
	f.first, f.latched = -1, false
	w.mythicDropAuraLocked(f)
	f.nextBreath = now.Add(mythicBreathFirst)
	if f.gates >= mythicBrandGate {
		f.nextBrand = now.Add(mythicBrandFirst)
	}
	w.mythicTellLocked(f, mythicLineRelease, mythicWarnRGB)
	log.Printf("Mythic: instance %d gate %d released", f.inst, f.gates)
}

// mythicImpactClear is impact at, as a warning of kind self ("breath" or "brand") would land it, checked against
// the other impact under way and the last one landed (mythicImpactGap) and the next heat pulse (mythicHeatGap):
// false and the earliest impact that might be clear when it is not.
func (f *mythicFight) mythicImpactClear(at time.Time, self string) (time.Time, bool) {
	other := f.brandImpact
	if self == "brand" {
		other = f.breathImpact
	}
	return impactClear(at, other, f.lastImpact, f.nextHeat)
}

// impactClear is an avoidable impact at, checked against the other one under way and the last one landed
// (mythicImpactGap) and the next heat pulse (mythicHeatGap): false and the earliest time that might be clear when
// it is not.
func impactClear(at, other, last, nextHeat time.Time) (time.Time, bool) {
	for _, o := range []time.Time{other, last} {
		if !o.IsZero() {
			if d := at.Sub(o); d < mythicImpactGap && d > -mythicImpactGap {
				return o.Add(mythicImpactGap), false
			}
		}
	}
	if !nextHeat.IsZero() {
		if d := at.Sub(nextHeat); d < mythicHeatGap && d > -mythicHeatGap {
			return nextHeat.Add(mythicHeatGap), false
		}
	}
	return at, true
}

// mythicBeam is the breath's beam: from his middle along the unit direction (dx, dz), mythicBreathReach long and
// mythicBeamHalf to each side.
type mythicBeam struct{ x, z, dx, dz float32 }

func (b *mythicBeam) holds(x, z float32) bool {
	return b.contains(x, z, mythicBreathReach, mythicBeamHalf)
}

func (b *mythicBeam) contains(x, z, reach, halfWidth float32) bool {
	ox, oz := x-b.x, z-b.z
	along := ox*b.dx + oz*b.dz
	return along >= 0 && along <= reach && absf(ox*b.dz-oz*b.dx) <= halfWidth
}

// mythicSpotLocked is where the fight's living player or creature id stands.
func (w *World) mythicSpotLocked(f *mythicFight, id EntityID) (x, z float32, name string, ok bool) {
	if p := w.Players[id]; p != nil && p.World == f.world && p.Instance == f.inst && !p.IsDead() && !p.respawnPending() {
		return p.X, p.Z, p.Name, true
	}
	if n := w.NPCs[id]; n != nil && !n.Dead && n.World == f.world && w.npcInstanceLocked(n) == f.inst {
		return n.X, n.Z, n.Name, true
	}
	return 0, 0, "", false
}

// mythicBreathStepLocked is the breath's tick: a warning due begun, the beam's line set mythicBreathAim before it,
// its fire sent and its hits landed.
func (w *World) mythicBreathStepLocked(in *dungeonInst, f *mythicFight, boss *NPC, now time.Time) {
	if f.breathImpact.IsZero() && f.beamUntil.IsZero() {
		w.mythicBreathWarnLocked(in, f, boss, now)
		return
	}
	if !f.beamSet && !now.Before(f.pauseFrom) {
		w.mythicBeamAimLocked(in, f, boss)
	}
	start := f.pauseUntil.Add(-mythicBeamFor)
	w.mythicBreathShowLocked(f, boss, start, now)
	if now.Before(start) {
		return
	}
	if f.beamUntil.IsZero() {
		f.beamUntil, f.lastImpact, f.breathImpact = f.pauseUntil, now, time.Time{}
	}
	for f.beamHits < mythicBeamHits && !now.Before(start.Add(time.Duration(f.beamHits)*mythicBeamEvery)) {
		w.mythicBeamHitLocked(f, boss, now)
	}
	if !now.Before(f.beamUntil) {
		w.mythicDropBreathLocked(f)
	}
}

// mythicBreathShowLocked is the breath's FX: the fire its warning gathers before his mouth, which goes where he goes,
// and the beam's (mythicBeamShow).
func (w *World) mythicBreathShowLocked(f *mythicFight, boss *NPC, start, now time.Time) {
	for i, id := range f.mouthMarks {
		if c := w.NPCs[id]; c != nil && id != 0 {
			x, z := c.X, c.Z
			c.X, c.Y, c.Z = mythicMouth[i].from(boss.X, boss.Y, boss.Z, boss.Facing)
			c.Facing = boss.Facing
			if w.SpatialIndex != nil {
				w.SpatialIndex.Update(id, x, z, c.X, c.Z)
			}
		}
	}
	for began := start.Add(-mythicBreathWarn); f.warnShown < len(mythicWarnShow) && !now.Before(began.Add(mythicWarnShow[f.warnShown].from)); {
		bursts := began.Add(mythicWarnShow[f.warnShown].to)
		f.warnShown++
		for _, id := range f.mouthMarks {
			w.mythicMarkCastLocked(id, id, uint32(max(0, bursts.Sub(now)).Milliseconds()), mythicBreathFX)
		}
	}
	for f.beamSet && f.beamShown < len(mythicBeamShow) && !now.Before(start.Add(mythicBeamShow[f.beamShown].at)) {
		show := mythicBeamShow[f.beamShown]
		f.beamShown++
		from := boss.ServerID
		if show.from != mythicHim {
			from = f.laneMarks[show.from]
		}
		w.mythicMarkCastLocked(from, f.laneMarks[show.to], 0, show.fx)
	}
}

// mythicBreathWarnLocked begins a breath due: its fire before his mouth, and the line naming his foe of the moment.
func (w *World) mythicBreathWarnLocked(in *dungeonInst, f *mythicFight, boss *NPC, now time.Time) {
	if f.nextBreath.IsZero() || now.Before(f.nextBreath) {
		return
	}
	at, clear := f.mythicImpactClear(now.Add(mythicBreathWarn), "breath")
	if !clear {
		f.nextBreath = at.Add(-mythicBreathWarn) // waits; its next comes from when it begins
		return
	}
	f.breathImpact, f.breathOn = at, boss.CurrentEnemy
	f.pauseFrom, f.pauseUntil = at.Add(-mythicBreathAim), at.Add(mythicBeamFor)
	f.nextBreath = now.Add(mythicBreathEvery)
	_, _, tank, ok := w.mythicSpotLocked(f, f.breathOn)
	if !ok {
		tank = "the island"
	}
	for _, at := range mythicMouth {
		f.mouthMarks = append(f.mouthMarks, w.mythicMarkLocked(in, f, mythicBreathName, boss.X, boss.Y, boss.Z, boss.Facing, at))
	}
	w.mythicTellLocked(f, fmt.Sprintf(mythicLineBreath, tank), mythicWarnRGB)
	log.Printf("Mythic: instance %d: Furnace Breath toward %s, its beam in %v", f.inst, tank, mythicBreathWarn)
}

// mythicBeamAimLocked sets the beam's line from where he stands now through the one the warning named, or else his
// foe of the moment, and stands its marks along it. He faces along it until it ends.
func (w *World) mythicBeamAimLocked(in *dungeonInst, f *mythicFight, boss *NPC) {
	f.beamSet = true
	x, z, _, ok := w.mythicSpotLocked(f, f.breathOn)
	if !ok {
		x, z, _, ok = w.mythicSpotLocked(f, boss.CurrentEnemy)
	}
	if ok && distXZ(x, z, boss.X, boss.Z) > 0.01 {
		boss.Facing = headingTo(x-boss.X, z-boss.Z)
	}
	boss.stopMoving()
	sin, cos := math.Sincos(float64(boss.Facing))
	f.beam = mythicBeam{boss.X, boss.Z, float32(sin), float32(cos)}
	for _, at := range mythicLane {
		f.laneMarks = append(f.laneMarks, w.mythicMarkLocked(in, f, mythicBreathName, boss.X, boss.Y, boss.Z, boss.Facing, at))
	}
	w.mythicTellLocked(f, mythicLineAimed, mythicWarnRGB)
	log.Printf("Mythic: instance %d: Furnace Breath's line set (%.2f, %.2f)", f.inst, f.beam.dx, f.beam.dz)
}

// mythicBeamHitLocked is one of the beam's hits: its share of a whole beam's damage on everyone in its path now.
func (w *World) mythicBeamHitLocked(f *mythicFight, boss *NPC, now time.Time) {
	k := f.beamHits
	f.beamHits++
	share := func(whole int) int { return whole*(k+1)/mythicBeamHits - whole*k/mythicBeamHits }
	hit := 0
	for _, p := range w.mythicPlayersLocked(f) {
		if !f.beam.holds(p.X, p.Z) {
			continue
		}
		n := resolvePlayerElemental(playerElem{d0: mythicBreathFire, resist: p.StatNow(StatFR)}).Taken
		w.mythicHurtPlayerLocked(boss, p, share(n), mythicLineBreathHit, now)
		hit++
	}
	for _, m := range w.mythicMercsLocked(f) {
		if !f.beam.holds(m.X, m.Z) {
			continue
		}
		w.mythicHurtMercLocked(boss, m, share(min(mythicBreathFire, m.MaxHP*mythicBreathMerc/100)), mythicBreathName)
		hit++
	}
	log.Printf("Mythic: instance %d: Furnace Breath hit %d of %d lands on %d", f.inst, k+1, mythicBeamHits, hit)
}

// mythicDropBreathLocked ends a breath: its warning, its beam, his stand and its marks, if any; it reports how many
// marks went.
func (w *World) mythicDropBreathLocked(f *mythicFight) int {
	n := w.mythicDropMarksLocked(f, f.mouthMarks) + w.mythicDropMarksLocked(f, f.laneMarks)
	f.breathImpact, f.beamUntil, f.pauseFrom, f.pauseUntil = time.Time{}, time.Time{}, time.Time{}, time.Time{}
	f.mouthMarks, f.laneMarks = nil, nil
	f.breathOn, f.beamSet, f.warnShown, f.beamShown, f.beamHits = 0, false, 0, 0, 0
	return n
}

// mythicHurtPlayerLocked takes n off p, as a creature's fire: its number on the player, its line, its death. The
// number and the line are the whole hit, as a melee hit's are, whatever hit points p had left: a GM's #testmode at
// 1 HP is shown every hit in full, and a killing hit reads as what it was.
func (w *World) mythicHurtPlayerLocked(boss *NPC, p *Player, n int, line string, now time.Time) {
	if n <= 0 || p.IsDead() {
		return
	}
	n = w.mitigateIncomingLocked(p, n, now) // workbook.go; the number and the line are what it leaves
	p.HP = max(p.HP-n, 0)
	p.StatsDirty = true
	p.LastCombatTime = now
	sess := w.findSessionByEntityIDLocked(p.ServerID)
	if sess != nil {
		me := sess.PlayerObjectID()
		src := me
		if boss != nil {
			if o := w.objectIDForEntityLocked(sess, boss.ServerID); o != 0 {
				src = o
			}
		}
		w.sendDamageIndication(sess, src, -n, me, 0)
		w.sendColoredLocked(sess, fmt.Sprintf(line, n), mythicHurtRGB)
	}
	if p.HP <= 0 {
		name := MythicBossName
		if boss != nil {
			name = boss.Name
		}
		p.setDeathCause(CauseCreature, name) // hardcore.go
		w.playerDiedLocked(sess, p, now)
	}
}

// mythicHurtMercLocked takes n off a mercenary, its death at nothing (merc.go sees to it).
func (w *World) mythicHurtMercLocked(boss *NPC, m *NPC, n int, what string) {
	n = w.npcTakesLocked(m, n, time.Now())
	m.HP = w.dpsTakeHPLocked(m, n)
	log.Printf("Mythic: %s on the mercenary %q for %d (HP %d/%d)", what, m.Name, n, m.HP, m.MaxHP)
	if m.HP == 0 {
		w.killNPC(m)
		w.dropAggroLocked(m.ServerID)
	}
}

// mythicBrandStepLocked starts warnings after the 50% gate on a player other than the tank,
// its burst due a pool where its player stands.
func (w *World) mythicBrandStepLocked(in *dungeonInst, f *mythicFight, boss *NPC, now time.Time) {
	if !f.brandImpact.IsZero() {
		if p := w.Players[f.brandOn]; p != nil && p.World == f.world && p.Instance == f.inst && !p.IsDead() {
			f.brandX, f.brandY, f.brandZ = p.X, p.Y, p.Z // where it bursts: where its player stands
		}
		if !now.Before(f.brandImpact) {
			w.mythicBrandBurstLocked(in, f, now)
		}
		return
	}
	if f.nextBrand.IsZero() || now.Before(f.nextBrand) {
		return
	}
	at, clear := f.mythicImpactClear(now.Add(mythicBrandWarn), "brand")
	if !clear {
		f.nextBrand = at.Add(-mythicBrandWarn)
		return
	}
	f.nextBrand = now.Add(mythicBrandEvery)
	var can []*Player
	for _, p := range w.mythicPlayersLocked(f) {
		if p.ServerID != boss.CurrentEnemy {
			can = append(can, p)
		}
	}
	if len(can) == 0 {
		log.Printf("Mythic: instance %d: no living player but the tank for a Cinder Brand", f.inst)
		return
	}
	p := can[mythicIntn(len(can))]
	f.brandOn, f.brandImpact = p.ServerID, at
	f.brandX, f.brandY, f.brandZ = p.X, p.Y, p.Z
	w.broadcastNPCCastLocked(boss, p.ServerID, uint32(mythicBrandWarn/time.Millisecond), mythicBrandFX)
	for _, q := range w.Players {
		if q.World != f.world || q.Instance != f.inst {
			continue
		}
		if s := w.findSessionByEntityIDLocked(q.ServerID); s != nil {
			if q == p {
				w.sendColoredLocked(s, mythicLineBrandYou, mythicWarnRGB)
			} else {
				w.sendColoredLocked(s, fmt.Sprintf(mythicLineBrand, p.Name), mythicWarnRGB)
			}
		}
	}
	log.Printf("Mythic: instance %d: Cinder Brand on %s, its burst in %v", f.inst, p.Name, mythicBrandWarn)
}

// mythicBrandBurstLocked is the brand's burst: a pool where its player stands, whatever is there. Its fire comes with
// its first burn: its body is in no view yet, so a cast by it now would reach no one.
func (w *World) mythicBrandBurstLocked(in *dungeonInst, f *mythicFight, now time.Time) {
	x, y, z := f.brandX, f.brandY, f.brandZ
	f.brandOn, f.brandImpact = 0, time.Time{}
	f.lastImpact = now
	pool := mythicPool{x: x, y: y, z: z, until: now.Add(mythicPoolFor), nextBurn: now.Add(mythicPoolDelay)}
	if c := w.mythicSpawnLocked(in, f, MythicPoolName, x, y, z, true); c != nil {
		pool.npc = c.ServerID
	}
	f.pools = append(f.pools, pool)
	w.mythicTellLocked(f, mythicLinePool, mythicWarnRGB)
	log.Printf("Mythic: instance %d: a cinder pool at (%.1f, %.1f, %.1f) for %v", f.inst, x, y, z, mythicPoolFor)
}

// mythicPoolsStepLocked burns those in the pools on their clocks, and takes the spent ones away.
func (w *World) mythicPoolsStepLocked(f *mythicFight, now time.Time) {
	if len(f.pools) == 0 {
		return
	}
	boss := w.NPCs[f.boss]
	kept := f.pools[:0]
	for _, pl := range f.pools {
		if now.Before(pl.until) {
			w.mythicShowBoundaryLocked(f.world, f.inst, &pl, now)
		}
		for !pl.nextBurn.After(now) && pl.nextBurn.Before(pl.until) {
			for _, p := range w.mythicPlayersLocked(f) {
				if distXZ(p.X, p.Z, pl.x, pl.z) <= mythicPoolRadius && math.Abs(float64(p.Y-pl.y)) <= float64(mythicPoolHeight) {
					w.mythicHurtPlayerLocked(boss, p, max(1, p.MaxHPNow()*mythicPoolPct/100), mythicLinePoolHit, now)
				}
			}
			if c := w.NPCs[pl.npc]; c != nil && pl.npc != 0 {
				w.broadcastNPCCastLocked(c, c.ServerID, 0, mythicPoolFX)
			}
			pl.nextBurn = pl.nextBurn.Add(mythicPoolEvery)
		}
		if now.Before(pl.until) {
			kept = append(kept, pl)
			continue
		}
		pl.clearBoundary(f.world, f.inst)
		if c := w.NPCs[pl.npc]; c != nil && pl.npc != 0 && c.Temporary {
			w.removeNPCLocked(c)
		}
	}
	f.pools = kept
}

func (pl *mythicPool) sendBoundary(s *session.Session, world uint8, inst uint32, left uint32) {
	if pl.cold {
		sendIcetombRime(s, world, inst, icetombRimeCircle, pl.npc, left, pl.x, pl.y, pl.z, pl.reach(), 0, 0, 0)
		return
	}
	sendGroupMsg(s, protocol.OpcodeCinderPool, func(b *buffer.Writer) {
		b.WriteByte(world)
		b.WriteUint32(inst)
		b.WriteUint32(left)
		if left > 0 {
			b.WriteFloat32(pl.x)
			b.WriteFloat32(pl.y)
			b.WriteFloat32(pl.z)
			b.WriteFloat32(mythicPoolRadius)
		}
	})
}

func (pl *mythicPool) clearBoundary(world uint8, inst uint32) {
	for s := range pl.viewers {
		if s.CharacterInWorld() {
			pl.sendBoundary(s, world, inst, 0)
		}
	}
	clear(pl.viewers)
}

// Send on arrival (including a reconnect partway through the burn) and clear on departure.
// Brands are 28 seconds apart, so each instance has at most one 13-second boundary.
func (w *World) mythicShowBoundaryLocked(world uint8, inst uint32, pl *mythicPool, now time.Time) {
	if w.SessionManager == nil {
		return
	}
	for s := range pl.viewers {
		p := w.sessionPlayerLocked(s)
		if !s.CharacterInWorld() || p == nil || p.World != world || p.Instance != inst {
			if s.CharacterInWorld() {
				pl.sendBoundary(s, world, inst, 0)
			}
			delete(pl.viewers, s)
		}
	}
	if pl.viewers == nil {
		pl.viewers = make(map[*session.Session]struct{})
	}
	w.SessionManager.ForEach(func(s *session.Session) bool {
		p := w.sessionPlayerLocked(s)
		if p != nil && p.World == world && p.Instance == inst && s.CharacterInWorld() {
			if _, sent := pl.viewers[s]; !sent {
				pl.sendBoundary(s, world, inst, uint32(max(1, pl.until.Sub(now).Milliseconds())))
				pl.viewers[s] = struct{}{}
			}
		}
		return true
	})
}

// mythicHeatStepLocked is the Rising Heat's pulse when due, away from an impact.
func (w *World) mythicHeatStepLocked(f *mythicFight, now time.Time) {
	if f.nextHeat.IsZero() || now.Before(f.nextHeat) {
		return
	}
	for _, at := range []time.Time{f.breathImpact, f.brandImpact, f.lastImpact} {
		if !at.IsZero() {
			if d := now.Sub(at); d < mythicHeatGap && d > -mythicHeatGap {
				f.nextHeat = at.Add(mythicHeatGap)
				return
			}
		}
	}
	pn, mn := MythicHeat(f.heatPulses)
	if f.phase == mythicGate {
		pn = pn * mythicHeatValveTarget / mythicHeatTargetDamage
		mn = mn * mythicHeatValveTarget / mythicHeatTargetDamage
	}
	boss := w.NPCs[f.boss]
	for _, p := range w.mythicPlayersLocked(f) {
		w.mythicHurtPlayerLocked(boss, p, pn, mythicLineHeat, now)
	}
	for _, m := range w.mythicMercsLocked(f) {
		w.mythicHurtMercLocked(boss, m, mn, "Rising Heat")
	}
	f.heatPulses++
	f.nextHeat = now.Add(mythicHeatEvery)
	log.Printf("Mythic: instance %d: Rising Heat %d / %d (%v in)", f.inst, pn, mn, now.Sub(f.pulled).Round(time.Second))
}

// MythicHeat gives the ordinary player and mercenary damage after the specified number of increases.
func MythicHeat(steps int) (player, merc int) {
	const rampSteps = int(mythicHeatTargetTime/mythicHeatEvery) - 1
	const rampDamage = mythicHeatTargetDamage - mythicHeatPlayer
	increase := (steps*rampDamage + rampSteps/2) / rampSteps // round the cumulative increase to whole HP
	return mythicHeatPlayer + increase, (mythicHeatMerc + increase) * mythicHeatMercPct / 100
}

// mythicResetLocked puts the room back to staging (a wipe): the boss home at full health out of his fight, the guard
// and the pools gone, the gates closed again. Must be called with the lock held.
func (w *World) mythicResetLocked(f *mythicFight, why string, now time.Time) {
	if in := w.dungeons.insts[f.inst]; in != nil {
		in.raidPull = nil
	}
	w.mythicClearSpawnsLocked(f)
	if boss := w.NPCs[f.boss]; boss != nil && !boss.Dead {
		w.respawnNPCLocked(boss)
		boss.endRound()
		boss.endTemplateFight()
		w.wakeNPCLocked(boss)
	}
	w.mythicTellLocked(f, mythicLineWipe, mythicInfoRGB)
	log.Printf("Mythic: instance %d back to staging (%s) after %v, %d gates released", f.inst, why,
		now.Sub(f.pulled).Round(time.Second), f.gates)
	*f = mythicFight{inst: f.inst, world: f.world, boss: f.boss, valves: f.valves, first: -1}
}

// mythicCompleteLocked is the boss's death: the instance complete, once.
func (w *World) mythicCompleteLocked(in *dungeonInst, f *mythicFight, now time.Time) {
	if f.completed {
		return
	}
	if in.raidPull == nil { // killed before the fight's next step saved its roster
		in.raidPull = w.raidOccupantsLocked(in)
	}
	f.completed = true
	f.phase = mythicDone
	w.mythicClearSpawnsLocked(f)
	w.mythicTellLocked(f, mythicLineDone, mythicInfoRGB)
	var who []string
	for _, p := range w.mythicPlayersLocked(f) {
		who = append(who, p.Name)
	}
	log.Printf("Mythic: instance %d (%s's) COMPLETE after %v, standing: %s", f.inst, in.ownerName,
		now.Sub(f.pulled).Round(time.Second), strings.Join(who, ", "))
}

// MythicStateOf is the fight of the instance (tests, the log); false for none.
func (w *World) MythicStateOf(inst uint32) (MythicState, bool) {
	w.mu.RLock()
	defer w.mu.RUnlock()
	in := w.dungeons.insts[inst]
	if in == nil || in.enc == nil {
		return MythicState{}, false
	}
	f := in.enc
	st := MythicState{Phase: f.phase.String(), Gates: f.gates, Guard: f.guard, Latched: f.latched, FirstValve: f.first,
		Opening: f.opening(), BeamUntil: f.beamUntil, NextAura: f.nextAura,
		BreathImpact: f.breathImpact, NextBreath: f.nextBreath, NextBrand: f.nextBrand, BrandImpact: f.brandImpact,
		BrandOn: f.brandOn, NextHeat: f.nextHeat, Pools: len(f.pools), Completed: f.completed, Boss: f.boss, Valves: f.valves}
	for _, p := range f.pools {
		st.PoolSpots = append(st.PoolSpots, [3]float32{p.x, p.y, p.z})
	}
	return st, true
}

// Bind the restored NPCs before the sessions are rebuilt. Apply the active
// encounter state once its player targets are available (keepdungeon.go).
func (w *World) bindKeptRaidLocked(in *dungeonInst, k *KeptDungeonInst, legacy bool) {
	w.openRaidEncounterLocked(in)
	if f := in.skyTwins; f != nil {
		f.completed = k.Done
		if legacy && !k.Done {
			w.restoreLegacyTwinsLocked(in, f, k.Creatures)
		}
		return
	}
	f := in.enc
	if f == nil {
		return
	}
	boss := w.NPCs[f.boss]
	if k.Done || boss != nil && boss.Dead {
		f.completed, f.phase = true, mythicDone
	} else if legacy && boss != nil {
		// Old snapshots contain HP only. A threshold strictly above that HP
		// was already released, since damage is capped at an unreleased gate.
		for f.gates < len(mythicGates) && boss.HP < mythicThreshold(boss, f.gates) {
			f.gates++
		}
	}
}

// encounterDone reports an instance's scripted fight completed (keepdungeon.go).
func (in *dungeonInst) encounterDone() bool {
	return in.enc != nil && in.enc.completed || in.skyTwins != nil && in.skyTwins.completed || in.icetomb != nil && in.icetomb.done
}
