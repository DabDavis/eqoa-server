package entity

import (
	"log"
	"math"
	"time"

	"github.com/eqoa/server/internal/database"
)

// lowhealthrun.go — a humanoid near death turns and runs (world.low_health_run, off unless set).
//
// The live game's: "when a mob is almost dead, he will start to run away. If you let him run to
// far, he may pick up some uninvited guests" (an enchanter's guide of March 2004), and players of
// 2005 and 2006 saved a nuke for "just before it runs away". The figures are the owner's
// (2026-12-27):
//
//   - at 5% of its hit points or less it about-faces and runs from whom it fights, at a snared
//     creature's pace: a quarter of its run. A stronger snare slows it more, and a root holds it;
//   - it does not attack while it runs: its round ends, a cast or a special under way is dropped,
//     and none begins. What it runs into does not join by that: its friends come only to a
//     player's hit on it, as to any hit (socialaggro.go);
//   - after lowRunFor its fight is over. It goes home, and heals as any creature out of a fight
//     (npcregen.go: not whole at once, as one that gave up its chase is). Hit again while still
//     that low, it runs again. Healed over the share by a friend, it fights on.
//
// It runs straight away from its enemy, aimed again every lowRunAim, turning aside where the
// ground, a wall or the water's edge is in the way; with nowhere to go it stands, its back turned.
//
// Who runs: the players' races' bodies and the peoples' of lowRunBodies, by the body, so a named
// one runs as its kind does. Never the undead, a raid's creature (a boss of the raid list, a name of
// a raid stage, an instance's), one scripted to change its fight as its hit points fall, one that
// holds its post, or one that spawned in a raid zone (database.RaidZoneAt), but Solusek's Eye's
// goblins and kobolds and the goblins and giants of Lady Vox's keep.
//
// A restart that keeps the creatures ends their fights, so a run ends with it.

const (
	lowRunPct           = 5
	lowRunFor           = 60 * time.Second
	lowRunPace  float32 = 0.25
	lowRunAim           = time.Second
	lowRunAhead float32 = 4 // how far ahead its way is looked at: more than it runs in lowRunAim
)

// lowRun is a creature's run: until when (zero: it is not running), its heading, and when that is
// looked at again.
type lowRun struct {
	until, aimAt time.Time
	heading      float32
	blocked      bool // nowhere to go when last looked at
}

func (r *lowRun) on() bool { return !r.until.IsZero() }

// runKind is a people that runs.
type runKind uint8

const (
	runNone runKind = iota
	runPeople
	runGnoll
	runOrc
	runGoblin
	runKobold
	runGiant
)

// lowRunBodies are the peoples' bodies (npcs.modelid), by the names that wear them. Left out:
// animals, insects, plants, dragons, elementals, golems, clockworks, demons and were forms.
var lowRunBodies = map[uint32]runKind{
	// gnolls
	0xCF415561: runGnoll, 0x097BFC70: runGnoll, 0x585E5ED9: runGnoll, 0x223FD6BC: runGnoll, 0x4A9BAB9E: runGnoll,
	0xB7B21DFC: runGnoll, 0xF5F3A450: runGnoll, 0x7492678E: runGnoll, 0x09E0AE7D: runGnoll, 0x2EDA50DC: runGnoll,
	0x17DA0FEB: runGnoll, 0x16BA0BD3: runGnoll, 0xC3B94FA5: runGnoll, 0x71F163CA: runGnoll, 0xB15628DA: runGnoll,
	// orcs
	0x8214A32D: runOrc, 0x37FD13F9: runOrc, 0x0A03EB92: runOrc, 0x84F47767: runOrc, 0xC76F1FA8: runOrc,
	0x656DD4C5: runOrc, 0xDA515962: runOrc, 0x3198F5B1: runOrc, 0x0205D208: runOrc, 0xB086ADA7: runOrc,
	0xE144942F: runOrc, 0x01583BDA: runOrc, 0xB2FBD7EF: runOrc,
	// goblins
	0xE96179D4: runGoblin, 0xBCDF0C04: runGoblin, 0x96371804: runGoblin, 0x6C1308E0: runGoblin, 0x6C7C07ED: runGoblin,
	0x27A4E554: runGoblin, 0x1245E56B: runGoblin, 0xA5F92F43: runGoblin, 0x5937EA22: runGoblin, 0xBE927B85: runGoblin,
	0xF54C2142: runGoblin, 0x581B6A80: runGoblin, 0xEDB4E0AD: runGoblin, 0xCA451BBD: runGoblin, 0xEE1DDFBA: runGoblin,
	0x1F8E11D3: runGoblin, 0xCEF5874A: runGoblin, 0xEC0885EB: runGoblin, 0x507C4A52: runGoblin, 0x5579F105: runGoblin,
	// kobolds
	0xCFC478EE: runKobold, 0x597325B5: runKobold, 0x6B9B7016: runKobold, 0x9CDF3C2D: runKobold,
	// frogloks
	0x141BFE0C: runPeople, 0x429A04AB: runPeople,
	// lizardmen and the Tae Ew
	0x2C1D8724: runPeople, 0x16BB9E24: runPeople, 0x911220E2: runPeople, 0xD45B9F1F: runPeople, 0x7468EAE7: runPeople,
	// cyclopes and Xrags
	0x05F59B65: runPeople, 0xE30827CC: runPeople, 0x084C062F: runPeople, 0xE4C99CD9: runPeople, 0xF483ABF7: runPeople,
	// giants
	0x8117C627: runGiant, 0x286C6E9E: runGiant, 0x7F2604DF: runGiant, 0x72A8FDBB: runGiant, 0x2D686972: runGiant,
	0xFFB1EA2C: runGiant, 0xF34501CB: runGiant, 0xE617303B: runGiant, 0x8E2A6552: runGiant,
	// kappas
	0x31A15F17: runPeople,
	// hobgoblins
	0x2D5528DF: runPeople, 0x326C1BBC: runPeople, 0x476B0F16: runPeople, 0xF6D29943: runPeople,
	// kerrans
	0x0DDD4087: runPeople, 0x78FA8F20: runPeople, 0x39FEAA5F: runPeople, 0x22176258: runPeople, 0xB62092E4: runPeople,
	0x4D9C53EF: runPeople, 0xB749BF57: runPeople, 0xD8E0F980: runPeople,
	// aviaks
	0x3151DF13: runPeople, 0x8B332785: runPeople, 0xB1EEB204: runPeople, 0x8EFD12EA: runPeople, 0x262C572A: runPeople,
	0x3C3DE6CA: runPeople, 0xDC641055: runPeople, 0x41EFF500: runPeople, 0xC04CEC07: runPeople,
	// centaurs, minotaurs, satyrs and fauns
	0xA38175FF: runPeople, 0x07292536: runPeople, 0xC5CBF4CF: runPeople, 0xE7BA6706: runPeople, 0xBE10226F: runPeople,
	0x097ADB18: runPeople, 0x2A699FA9: runPeople,
	// ratmen
	0x0ECC836A: runPeople, 0xBADC25C9: runPeople, 0x46BA26A9: runPeople, 0x133A79CA: runPeople,
	// merfolk and sirens
	0xA316EB78: runPeople, 0x1054249E: runPeople, 0x74BA7C3D: runPeople, 0xBF21FEF5: runPeople, 0x1740427C: runPeople,
	// harpies
	0xF274BBED: runPeople, 0xFCF8C24E: runPeople, 0xBB932DF0: runPeople, 0xACE71E26: runPeople,
	// brownies, faeries and dryads
	0x4376EB52: runPeople, 0x49468331: runPeople, 0x7A85646C: runPeople, 0x70EFCE05: runPeople,
	// the grizz
	0xE0A8C978: runPeople, 0xD1B70C61: runPeople,
}

// SetLowHealthRun turns the run on or off (world.low_health_run). Off in a world NewWorld makes.
func (w *World) SetLowHealthRun(on bool) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.lowHealthRun = on
}

// runsLowLocked reports a creature that runs near death (the file's doc). Must be called with the
// lock held.
func (w *World) runsLowLocked(npc *NPC) bool {
	if npc.Owner != 0 || npc.petOf != 0 || !balanced(npc) || npc.NPCType&0x80 != 0 || npc.challenge != nil ||
		npc.EventAggro || npc.Instance != 0 || IsDungeonWorld(npc.World) || npc.raidBossCombat() || npc.porter() {
		return false
	}
	body := uint32(npc.ModelID)
	kind := lowRunBodies[body]
	if kind == runNone && w.playerModels[body] {
		kind = runPeople
	}
	if kind == runNone || w.undeadLocked(npc) || w.aggro.holdsFor(npc.Name) || database.RaidStageCreature(npc.Name) {
		return false
	}
	if t := npc.tmpl; t != nil && (t.enrage != nil || t.lastStand != nil || t.ward != nil || t.deathHold != nil ||
		len(t.summons) > 0 || len(t.moments) > 0 || len(t.thresholdHeals) > 0) {
		return false
	}
	switch database.RaidZoneAt(int(npc.World), float64(npc.SpawnX), float64(npc.SpawnZ)) {
	case "":
		return true
	case database.RaidZoneSolusek:
		return kind == runGoblin || kind == runKobold
	case database.RaidZoneVox:
		return kind == runGoblin || kind == runGiant
	}
	return false
}

// lowRunLocked is a fighting creature's turn near death: true when it ran, or its run ended its
// fight, and it does nothing else this tick. Must be called with the lock held.
func (w *World) lowRunLocked(npc *NPC, now time.Time) bool {
	if !w.lowHealthRun {
		return false
	}
	r := &npc.lowRun
	x, _, z, world, ok := w.fightSpotLocked(npc.CurrentEnemy)
	if p := w.Players[npc.CurrentEnemy]; p != nil && (p.IsDead() || !w.npcSharesLocked(npc, p)) {
		ok = false // its fight is over: the fight's own rules end it
	}
	if !ok || world != npc.World || npc.HP <= 0 || npc.HP*100 > npc.MaxHP*lowRunPct || !w.runsLowLocked(npc) {
		*r = lowRun{}
		return false
	}
	if !r.on() || now.Sub(r.until) > lowRunAim { // one long past is another fight's (charmed as it ran)
		w.beginLowRunLocked(npc, now)
	}
	if !now.Before(r.until) {
		log.Printf("Run: %s ran for %v and is left alone (HP %d/%d)", npc.Name, lowRunFor, npc.HP, npc.MaxHP)
		*r = lowRun{}
		npc.Threats = nil
		npc.CurrentEnemy = 0
		npc.stopMoving()
		w.wakeNPCLocked(npc)
		w.goHomeLocked(npc)
		return true
	}
	dt := npc.chaseStepDT(now)
	if !now.Before(r.aimAt) {
		w.aimLowRunLocked(npc, x, z)
		r.aimAt = now.Add(lowRunAim)
	}
	npc.Facing = r.heading
	if r.blocked || npc.rooted(now) {
		npc.stopMoving()
		return true
	}
	speed := npc.chaseSpeed() * min(lowRunPace, npc.snareFactor(now))
	dx, dz := headingDir(r.heading)
	oldX, oldZ := npc.X, npc.Z
	w.stepNPCToward(npc, npc.X+dx*lowRunAhead, npc.Z+dz*lowRunAhead, speed, dt)
	if dt > 0 && speed > 0 && npc.X == oldX && npc.Z == oldZ {
		r.aimAt = time.Time{} // its step refused: another way at the next
	}
	return true
}

// beginLowRunLocked starts npc's run: its round, casts and specials dropped, and where it fought
// kept to go home to. Must be called with the lock held.
func (w *World) beginLowRunLocked(npc *NPC, now time.Time) {
	npc.lowRun = lowRun{until: now.Add(lowRunFor), heading: wrapHeading(npc.Facing + math.Pi)}
	npc.openChase()
	npc.chase.route = chaseRoute{}
	npc.endRound()
	if npc.tfight != nil {
		npc.tfight.busy = time.Time{}
		npc.tfight.rampAt = time.Time{}
	}
	casts := w.npcCasts[:0]
	for _, c := range w.npcCasts {
		if c.npc != npc {
			casts = append(casts, c)
		}
	}
	clear(w.npcCasts[len(casts):])
	w.npcCasts = casts
	strikes := w.critStrikes[:0]
	for _, s := range w.critStrikes {
		if s.npc != npc {
			strikes = append(strikes, s)
		} else if s.fight != nil {
			s.fight.dropCritSwings(s.id) // its red swings with it (swingqueue.go)
		}
	}
	clear(w.critStrikes[len(strikes):])
	w.critStrikes = strikes
	log.Printf("Run: %s turns and runs (HP %d/%d)", npc.Name, npc.HP, npc.MaxHP)
}

// lowRunTurns are the ways tried, off straight away from its enemy: never back past it.
var lowRunTurns = []float32{0, math.Pi / 4, -math.Pi / 4, math.Pi / 2, -math.Pi / 2}

// aimLowRunLocked sets npc's heading away from (x, z), by the first way open to it. Must be called
// with the lock held.
func (w *World) aimLowRunLocked(npc *NPC, x, z float32) {
	away := npc.lowRun.heading // its enemy where it stands: on as it goes
	if npc.X != x || npc.Z != z {
		away = headingTo(npc.X-x, npc.Z-z)
	}
	npc.lowRun.blocked = false
	for _, t := range lowRunTurns {
		h := wrapHeading(away + t)
		dx, dz := headingDir(h)
		if w.lowRunOpenLocked(npc, npc.X+dx*lowRunAhead, npc.Z+dz*lowRunAhead) {
			npc.lowRun.heading = h
			return
		}
	}
	npc.lowRun.heading, npc.lowRun.blocked = away, true
}

// lowRunOpenLocked reports the way to (x, z) open to npc: a floor all along it and no wall, and on
// its own side of the water's edge. Must be called with the lock held.
func (w *World) lowRunOpenLocked(npc *NPC, x, z float32) bool {
	if w.staysInWaterLocked(npc) {
		return w.waterAheadLocked(npc, x, z)
	}
	if !w.routesFor(npc) {
		// no floor of its own known, or it swims: straight, but through no wall
		return w.inSightLocked(npc.World, npc.X, npc.Y, npc.Z, x, npc.Y, z)
	}
	y, ok := w.routeLegLocked(npc, npc.X, npc.Y, npc.Z, x, z)
	return ok && (w.npcInWaterLocked(npc) || !w.waterAtLocked(npc.World, x, y+bodyAbove, z))
}

// headingDir is the direction of a heading (headingTo's inverse).
func headingDir(h float32) (dx, dz float32) {
	s, c := math.Sincos(float64(h))
	return float32(s), float32(c)
}
