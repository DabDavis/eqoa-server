package entity

import (
	"fmt"
	"log"
	"math"
	"slices"
	"strconv"
	"strings"
	"time"
)

const EncounterMythicSkyTwins = "mythic_sky_twins"

const (
	SkyTwinsTalonName   = "Mythic Veeshan's Talon"
	SkyTwinsBulwarkName = "Mythic Veeshan's Bulwark"

	// The twins deal and take skyTwinsDistanceMax more when skyTwinsClose
	// apart or less. That falls evenly to as much less at skyTwinsFar and
	// beyond, with the tuned damage halfway. It is the raid's choice between
	// speed and safety, so it raises Talon's damage in full too, over the
	// swing caps.
	skyTwinsClose       = 8.0
	skyTwinsFar         = 50.0 // well inside the isle's width (skyTwinsLeash)
	skyTwinsDistanceMax = 0.30

	// skyTwinsLeash is how far a twin follows from where its fight began, its
	// npcaggro row's leash whatever that says (leashLocked). The isle's top, its
	// ground baked from the disc, is about 132 east to west and 137 north to
	// south, 142 at the most across, and nowhere on it is more than 106 from
	// either perch; this is its width and some (the owner, 2026-12-06: "reset too
	// quickly when pulling them apart, remeasure the island they are on and adjust
	// so its that width with a little generosity for the damage buff distance").
	// The 55 before let a tank pulling its twin out to the far-apart 30% reset the
	// fight. The isle's edge holds a twin on it (skytwinsfall.go), not this.
	skyTwinsLeash float32 = 150
	// Chat says either end's full 30% is on as the twins reach it, and that it
	// fades once they are this many units inside it: past 11 apart, or under
	// 47. A pair moving about the line is not told each time.
	skyTwinsPlaceSlack = 3.0

	// The healthier twin deals the whole health gap more, Talon as much as
	// Bulwark, once the gap is this many percentage points. A smaller one
	// adds nothing (the owner, 2026-12-04: from 1%, was 2%).
	skyTwinsGapFrom = 1
	// Chat names the gap bonus again at each further step of ten points, or
	// once it is this far under the last step named.
	skyTwinsGapSlack = 0.05
	// Chat says the gap bonus is over after this many checks without it, so
	// a gap going back and forth over the line is not told each time.
	skyTwinsEvenChecks = 3

	skyTwinsTalonSwingCap   = 1950
	skyTwinsBulwarkSwingCap = 900
	skyTwinsBalancePeriod   = 2 * time.Second
	skyTwinsIdleGrace       = 8 * time.Second
	skyTwinsAreaGap         = 4 * time.Second
)

// skyTwinsLeashNow is the twins' leash, skyTwinsLeash. The fall rule's tests
// set it inside the isle, as it was, to try a twin led past it.
var skyTwinsLeashNow = skyTwinsLeash

// Each twin carries its own scaled ability template and threat list. Only
// opening threat is shared, so the off-tank can take either twin through
// ordinary taunts without moving the other's threat.
type skyTwinsFight struct {
	bosses, rows [2]EntityID
	defeated     [2]bool
	healthBonus  [2]float64
	locked       float64 // the survivor's distance bonus, from the first death on
	// the raiders' lines of the bonuses (skytwinsshow.go), made again at bonusNext
	bonusLines   []skyTwinsShowLine
	bonusNext    time.Time
	nextBalance  time.Time
	nextArea     time.Time
	areaCast     *npcCast
	warn         skyTwinsWarning // a breath's, on its way (skytwinswarn.go)
	rampage      EntityID        // the twin whose rampage is on its way, 0 for none
	rampageLands time.Time
	rampageWarn  skyTwinsWarning // its ring
	idleSince    time.Time
	active       bool
	evaded       bool
	completed    bool
	held         [2]skyTwinsHeld      // each twin's, by its falling target (skytwinsfall.go)
	phase        skyTwinsPhase        // the run home at 75%, and the red and blue sides (skytwinssides.go)
	fell         map[uint32]time.Time // when each character's last counted fall ended

	// The death that completed the fight, which alone drops its marks
	// (heroicmarks.go). Neither a reset nor a restart carries it over.
	lastTwin EntityID
	lastDied time.Time

	// State last announced, to keep positioning and health feedback out of
	// chat unless the pressure meaningfully changes.
	place   int // 1 close together, -1 far apart
	leader  int // 1 Talon, -1 Bulwark, 0 no gap bonus
	gapStep int
	even    int // checks since the gap bonus ended
}

func skyTwinIndex(name string) int {
	switch {
	case strings.EqualFold(name, SkyTwinsTalonName):
		return 0
	case strings.EqualFold(name, SkyTwinsBulwarkName):
		return 1
	default:
		return -1
	}
}

func (f *skyTwinsFight) index(n *NPC) int {
	if n.ServerID == f.bosses[0] {
		return 0
	}
	return 1
}

func (w *World) skyTwinsOpenLocked(in *dungeonInst) {
	f := &skyTwinsFight{}
	for _, id := range in.npcs {
		n := w.NPCs[id]
		if n == nil || n.Instance != in.id {
			continue
		}
		if i := skyTwinIndex(n.Name); i >= 0 {
			f.rows[i], f.bosses[i] = n.row(), n.ServerID
			n.skyTwins = f
		}
	}
	in.skyTwins = f
	if w.skyTwinsGroundLocked(in) == nil {
		log.Printf("Sky twins: instance %d has no ground with a floor at its landing: falls go by height alone, and none counts", in.id)
	}
}

func (w *World) skyTwinLocked(f *skyTwinsFight, i int) *NPC {
	n := w.NPCs[f.bosses[i]]
	if n == nil || n.skyTwins != f {
		return nil
	}
	return n
}

// skyTwinsPullLocked starts the pull on the first threat on either twin, and
// with it saves the raid's roster (dungeonraid.go). Must be called with the
// lock held.
func (w *World) skyTwinsPullLocked(in *dungeonInst, f *skyTwinsFight) {
	if f.active {
		return
	}
	f.active = true
	if in != nil && in.skyTwins == f {
		in.raidPull = w.raidOccupantsLocked(in)
	}
}

func (w *World) skyTwinsEngageLocked(n *NPC) {
	f := n.skyTwins
	if f == nil || f.completed || n.Dead || n.CurrentEnemy == 0 {
		return
	}
	w.skyTwinsPullLocked(w.dungeons.insts[n.Instance], f)
	other := w.skyTwinLocked(f, 1-f.index(n))
	if other != nil && !other.Dead && other.HP > 0 && other.CurrentEnemy == 0 {
		w.addThreatLocked(other, n.CurrentEnemy, 1)
	}
}

// skyTwinsRoomRowLocked reports row a row of the room itself, never an
// instance's copy. Must be called with the lock held.
func (w *World) skyTwinsRoomRowLocked(d *DungeonDef, row *NPC) bool {
	return w.dungeonTemplateLocked(row) && d.holds(row.World, row.SpawnX, row.SpawnZ)
}

// skyTwinHP is n's hit points and the most it has, 0 of 1 for a dead twin.
func skyTwinHP(n *NPC) (hp, most int64) {
	if n == nil || n.Dead || n.MaxHP <= 0 {
		return 0, 1
	}
	return int64(min(max(0, n.HP), n.MaxHP)), int64(n.MaxHP)
}

// skyTwinsGap is how far a's health is above b's, below 0 when b's is higher,
// and 0 when the gap is under skyTwinsGapFrom points. That is decided in whole
// hit points, as in decimals a gap of exactly 2 can come to just under it
// (int64 holds the sums to 300 million hit points each).
func skyTwinsGap(a, b *NPC) float64 {
	aHP, aMost := skyTwinHP(a)
	bHP, bMost := skyTwinHP(b)
	lead, whole := aHP*bMost-bHP*aMost, aMost*bMost
	if 100*max(lead, -lead) < skyTwinsGapFrom*whole {
		return 0
	}
	return float64(lead) / float64(whole)
}

// skyTwinsDistanceBonus is what the distance between the twins adds to all
// they deal and take, below 0 past the midpoint.
func skyTwinsDistanceBonus(a, b *NPC) float64 {
	apart := (float64(distXZ(a.X, a.Z, b.X, b.Z)) - skyTwinsClose) / (skyTwinsFar - skyTwinsClose)
	return skyTwinsDistanceMax * (1 - 2*min(1, max(0, apart)))
}

// skyTwinsProximityLocked is n's distance bonus now. The survivor keeps the
// first death's wherever it goes. The twin that died has none, even if a GM
// brings it back.
func (w *World) skyTwinsProximityLocked(n *NPC) float64 {
	f := n.skyTwins
	i := f.index(n)
	if n.Dead || f.defeated[i] {
		return 0
	}
	if f.defeated[1-i] {
		return f.locked
	}
	other := w.skyTwinLocked(f, 1-i)
	if other == nil || other.Dead {
		return 0
	}
	return skyTwinsDistanceBonus(n, other)
}

// skyTwinsTakesLocked is what a twin takes of a hit above 0 of class: nothing
// while it is immune (skytwinssides.go), else its template's taken_pct (which
// meleeTaken leaves to this), its distance bonus, and its side's share and
// stacks, rounded once, at least 1. npcTakesAsLocked then cuts it at the
// twin's 75% before its run home (gateCap).
// Any other creature's taken_pct is of melee and bows alone.
func (w *World) skyTwinsTakesLocked(npc *NPC, damage int, class hitClass) int {
	f := npc.skyTwins
	i := f.index(npc)
	if f.immune(i) {
		return 0
	}
	taken := float64(damage) * (1 + w.skyTwinsProximityLocked(npc))
	if npc.tmpl != nil {
		taken = taken * float64(npc.tmpl.TakenPct) / 100
	}
	taken *= f.sideTaken(npc, i, class)
	return max(1, int(math.Round(taken)))
}

// tapTake is the damage a life tap on n heals from, before the tap's own
// share. On any creature but a twin it is dealt, that kind of tap's own figure.
// On a twin it is took, what the hit did (the owner, 2026-11-29: "Match the
// damage"), as the hit itself reports it: worked out again after a blow that
// kills a twin, it would have no distance bonus. A killing blow's took is the
// whole hit, as dealt is, not the hit points the twin had left.
func (n *NPC) tapTake(dealt, took int) int {
	if n.skyTwins == nil {
		return dealt
	}
	return took
}

func (w *World) skyTwinsMeleeLocked(npc *NPC, damage int) int {
	f := npc.skyTwins
	if f == nil {
		return damage
	}
	cap := skyTwinsTalonSwingCap
	if f.index(npc) == 1 {
		cap = skyTwinsBulwarkSwingCap
	}
	return w.skyTwinsDamageLocked(npc, min(damage, cap))
}

func (w *World) skyTwinsDamageLocked(npc *NPC, damage int) int {
	f := npc.skyTwins
	if f == nil || damage <= 0 {
		return damage
	}
	return int(math.Round(float64(damage) * (1 + w.skyTwinsProximityLocked(npc)) * (1 + w.skyTwinsHealthBonusLocked(f, f.index(npc)))))
}

// skyTwinsHealthBonusLocked is what twin i deals more for its lead in health:
// the gap now, at each hit (the owner, 2026-12-06: it was the gap at the last
// skyTwinsBalancePeriod, up to 2 s old), and from the first death the
// survivor's locked at that death (skyTwinDiedLocked). Must be called with the
// lock held.
func (w *World) skyTwinsHealthBonusLocked(f *skyTwinsFight, i int) float64 {
	if f.defeated[0] || f.defeated[1] {
		return f.healthBonus[i]
	}
	talon, bulwark := w.skyTwinLocked(f, 0), w.skyTwinLocked(f, 1)
	if talon == nil || bulwark == nil {
		return f.healthBonus[i]
	}
	gap := skyTwinsGap(talon, bulwark)
	if i == 1 {
		gap = -gap
	}
	return max(0, gap)
}

// Space both twins' breaths and rampages even if movement makes their
// individual template clocks drift. A breath needs the slot when it starts.
// A rampage can warn during the cooldown, so it needs it at impact. Both
// need their impact clear of a perch pulse.
func (n *NPC) skyTwinsAreaReady(slotAt, lands time.Time) bool {
	f := n.skyTwins
	return f == nil || (!f.evaded && !f.completed && !n.skyTwinsHolds() && f.areaCast == nil && f.rampage == 0 &&
		!slotAt.Before(f.nextArea) && f.phase.clearOfPulses(lands))
}

func (n *NPC) skyTwinsReserveArea(impact time.Time) {
	if f := n.skyTwins; f != nil {
		f.nextArea = impact.Add(skyTwinsAreaGap)
	}
}

// Snapshot the first death immediately, even when two hits land in one tick.
// The survivor stays at those exact bonuses as its remaining HP falls and it
// moves: its own health, and the distance between the two at the killing blow.
func (w *World) skyTwinDiedLocked(npc *NPC) {
	f := npc.skyTwins
	in := w.dungeons.insts[npc.Instance]
	if f == nil || in == nil || in.skyTwins != f || f.completed {
		return
	}
	i := f.index(npc)
	w.skyTwinsPullLocked(in, f)
	f.defeated[i] = true
	if f.rampage == npc.ServerID {
		w.skyTwinsDropRampageLocked(f)
	}
	other := w.skyTwinLocked(f, 1-i)
	f.healthBonus[i] = 0
	if !f.defeated[1-i] {
		bonus := skyTwinsGap(other, npc) // the dead twin counts as 0%
		f.healthBonus[1-i] = bonus
		if other != nil {
			f.locked = skyTwinsDistanceBonus(npc, other)
			w.dungeonTellLocked(in.id, npc.World, skyTwinsDeathLine(npc.Name, other.Name, bonus, f.locked), dungeonColour)
		}
		return
	}
	f.completed = true // its roster stays the raid's (raidclose.go)
	f.lastTwin, f.lastDied = npc.ServerID, npc.DeathTime
	w.skyTwinsDropWarningLocked(f)
	w.dungeonTellLocked(in.id, npc.World, "Both twins have fallen. The Plane of Sky raid is complete.", dungeonColour)
	log.Printf("Sky twins: instance %d (%s's) complete", in.id, in.ownerName)
}

// skyTwinsPct is a bonus's size as chat says it, to a tenth of a percent.
func skyTwinsPct(bonus float64) string {
	return strconv.FormatFloat(math.Round(math.Abs(bonus)*1000)/10, 'f', -1, 64)
}

// skyTwinsDeathLine is what chat says of the bonuses the survivor keeps.
func skyTwinsDeathLine(fell, survivor string, health, distance float64) string {
	gains := "gets no health bonus"
	if health > 0 {
		gains = fmt.Sprintf("deals +%s%% damage from its health", skyTwinsPct(health))
	}
	locked := "no change to the damage it deals or takes"
	if pct := skyTwinsPct(distance); pct != "0" {
		change := "more"
		if distance < 0 {
			change = "less"
		}
		locked = fmt.Sprintf("it deals and takes %s%% %s damage", pct, change)
	}
	return fmt.Sprintf("%s falls. Until the fight ends, %s %s. Its distance bonus is locked in too: %s.", fell, survivor, gains, locked)
}

// skyTwinsLastDeath reports n dead by the death that completed its fight.
// killNPC records that death before the kill is credited. A twin brought back
// and killed again has a death time of its own.
func (n *NPC) skyTwinsLastDeath() bool {
	f := n.skyTwins
	return f != nil && n.Dead && n.ServerID == f.lastTwin && n.DeathTime.Equal(f.lastDied)
}

func (w *World) skyTwinsStepLocked(in *dungeonInst, now time.Time) {
	f := in.skyTwins
	if !f.active || f.completed {
		w.skyTwinsShowLocked(in, f, now) // the raiders' lines off after the fight (skytwinsshow.go)
		return
	}
	world := w.dungeons.defs[in.def].World
	living := false
	for _, p := range w.Players {
		// a visiting GM is not in the fight (dungeonvisit.go)
		if p.World == world && p.Instance == in.id && !p.visitsRaid(in.id) && !p.IsDead() && !p.respawnPending() {
			living = true
			break
		}
	}
	if !living || f.evaded {
		w.skyTwinsResetLocked(in)
		return
	}
	w.skyTwinsRampageStepLocked(f, now)
	w.skyTwinsWarnStepLocked(f, now)
	w.skyTwinsPhaseStepLocked(in, f, now) // skytwinssides.go
	w.skyTwinsShowLocked(in, f, now)      // its sides and stacks as they are now
	talon, bulwark := w.skyTwinLocked(f, 0), w.skyTwinLocked(f, 1)
	var engaged *NPC
	for _, n := range []*NPC{talon, bulwark} {
		if n != nil && !n.Dead && n.CurrentEnemy != 0 {
			engaged = n
			break
		}
	}
	switch {
	case engaged != nil:
		f.idleSince = time.Time{}
		w.skyTwinsEngageLocked(engaged)
	case !f.phase.wake.IsZero():
		f.idleSince = time.Time{} // both home, their return due: no reset in its 10 s (skytwinssides.go)
	case f.idleSince.IsZero():
		f.idleSince = now
	case now.Sub(f.idleSince) >= skyTwinsIdleGrace:
		w.skyTwinsResetLocked(in)
		return
	}
	if now.Before(f.nextBalance) || f.defeated[0] || f.defeated[1] || talon == nil || bulwark == nil {
		return
	}
	if f.nextBalance.IsZero() {
		w.dungeonTellLocked(in.id, world, fmt.Sprintf("Close together, the twins deal and take up to 30%% more damage: faster but more dangerous. Far apart, up to 30%% less: safer but slower. From a %d%% health gap, the healthier twin hits harder.", skyTwinsGapFrom), dungeonColour)
	}
	f.nextBalance = now.Add(skyTwinsBalancePeriod)
	gap := skyTwinsGap(talon, bulwark)
	f.healthBonus = [2]float64{max(0, gap), max(0, -gap)}
	w.skyTwinsFeedbackLocked(in.id, world, talon, bulwark, gap)
}

func (w *World) skyTwinsFeedbackLocked(inst uint32, world uint8, talon, bulwark *NPC, gap float64) {
	f := talon.skyTwins
	proximity := w.skyTwinsProximityLocked(talon)
	const fades = skyTwinsDistanceMax * (1 - 2*skyTwinsPlaceSlack/(skyTwinsFar-skyTwinsClose))
	switch {
	case f.place != 1 && proximity >= skyTwinsDistanceMax:
		f.place = 1
		w.dungeonTellLocked(inst, world, "The twins are close together. Both deal and take the full 30% more damage.", dungeonColour)
	case f.place != -1 && proximity <= -skyTwinsDistanceMax:
		f.place = -1
		w.dungeonTellLocked(inst, world, "The twins are far apart. Both deal and take the full 30% less damage.", dungeonColour)
	case f.place == 1 && proximity < fades:
		f.place = 0
		w.dungeonTellLocked(inst, world, "The twins have moved apart. Their full 30% increase is fading.", dungeonColour)
	case f.place == -1 && proximity > -fades:
		f.place = 0
		w.dungeonTellLocked(inst, world, "The twins have moved closer. Their full 30% reduction is fading.", dungeonColour)
	}
	if gap == 0 {
		if f.leader == 0 {
			return
		}
		if f.even++; f.even >= skyTwinsEvenChecks {
			f.leader, f.gapStep, f.even = 0, 0, 0
			w.dungeonTellLocked(inst, world, fmt.Sprintf("The health gap is under %d%%. Neither twin gets a bonus from it.", skyTwinsGapFrom), dungeonColour)
		}
		return
	}
	f.even = 0
	leader, name := 1, talon.Name
	if gap < 0 {
		leader, name = -1, bulwark.Name
	}
	step := func(gap float64) int { return 1 + int(gap*10+1e-9) }
	size := math.Abs(gap)
	if leader == f.leader && step(size) <= f.gapStep && step(size+skyTwinsGapSlack) >= f.gapStep {
		return
	}
	f.leader, f.gapStep = leader, step(size)
	w.dungeonTellLocked(inst, world, fmt.Sprintf("%s has the higher health and deals +%s%% damage from the gap.", name, skyTwinsPct(gap)), dungeonColour)
}

func (w *World) skyTwinsResetLocked(in *dungeonInst) {
	in.raidPull = nil
	f := in.skyTwins
	w.skyTwinsShowOffLocked(f) // the raid's lines off everyone, a raider just gone too (skytwinsshow.go)
	d := &w.dungeons.defs[in.def]
	w.skyTwinsDropWarningLocked(f)
	w.npcCasts = slices.DeleteFunc(w.npcCasts, func(c *npcCast) bool { return c.npc.skyTwins == f })
	for _, p := range w.Players {
		if p.Instance != in.id || p.World != d.World {
			continue
		}
		for i := len(p.Effects) - 1; i >= 0; i-- {
			e := p.Effects[i]
			if e.Caster != 0 && slices.Contains(f.bosses[:], e.Caster) {
				w.removeEffectLocked(p, e.SpellID)
			}
		}
	}
	for i := range f.bosses {
		n := w.skyTwinLocked(f, i)
		if n == nil {
			// The first corpse may have decayed, or been omitted from a kept
			// instance. Use only this room's own prototype to replace it.
			isPrototype := func(row *NPC) bool {
				return w.skyTwinsRoomRowLocked(d, row) && skyTwinIndex(row.Name) == i
			}
			t := w.NPCs[f.rows[i]]
			if !isPrototype(t) {
				t = nil
				for _, row := range w.NPCs {
					if isPrototype(row) {
						t = row
						break
					}
				}
			}
			if t == nil {
				log.Printf("Sky twins: instance %d missing prototype for twin %d", in.id, i)
				continue
			}
			n = w.spawnCopyLocked(t, t.SpawnX, t.SpawnY, t.SpawnZ, t.SpawnFacing, t.World)
			n.Instance, n.RespawnTime, n.skyTwins = in.id, t.RespawnTime, f
			if slot := slices.Index(in.npcs, f.bosses[i]); slot >= 0 {
				in.npcs[slot] = n.ServerID
			} else {
				in.npcs = append(in.npcs, n.ServerID)
			}
			f.bosses[i], f.rows[i] = n.ServerID, t.ServerID
		} else {
			w.respawnNPCLocked(n)
			n.endRound()
			n.endTemplateFight()
		}
	}
	in.creatures = max(in.creatures, w.dungeonKillableCountLocked(in))
	if f.active {
		w.dungeonTellLocked(in.id, d.World, "The twins retreat and recover. Both are at full health.", dungeonColour)
	}
	*f = skyTwinsFight{bosses: f.bosses, rows: f.rows}
}
