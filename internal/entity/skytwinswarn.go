package entity

import (
	"fmt"
	"math"
	"strings"
	"time"
)

// skytwinswarn.go — what a raid sees of a twin's breath or rampage on its way.
// A spell's FX is a man's size whatever its caster's, so the breath's own cast
// is a few sparks between the twin's front feet. Marks before its mouth cast
// its element too, each on itself: temporary copies of the raid's sign with
// model 0, which CLIENT draws nothing for and nothing stops at. They follow the
// twin from the cast's start, and cast skyTwinsWarnFrom into it, when they are
// in every view. Their FX bursts as the breath lands, and they are taken away
// skyTwinsWarnTail later, or at once when the breath is called off.
//
// A rampage (arearampage.go) has no cast, so it is put off skyTwinsRampageWarn
// behind a line and a ring of such marks on the ground at its edge, violet for
// either twin. Its clock is of when it lands, so it comes as often as it did.
// The twin fights and moves on, and its ring with it. When the time is up it
// hits whoever is in reach then, so one who has stepped out takes nothing.
// Only the twin's death or the fight's end calls it off, as they do a breath:
// not its tank's death, another target, a root, or no one left in reach.
//
// CLIENT plays 24 effects at once, everyone's, and goes on with one whose mark
// is gone. A breath uses four (the twin's and its marks'), each to four seconds
// after it lands, and a ring eight, each to six. At the closest the two twins'
// can come, two rings, that is sixteen.

// SkyTwinsSignName is the hint sign at the landing, whose row the marks copy.
const SkyTwinsSignName = "Twins Raid Sign"

const (
	skyTwinsWarnFrom = 600 * time.Millisecond
	skyTwinsWarnTail = 1500 * time.Millisecond

	skyTwinsRampageWarn = 3 * time.Second

	skyTwinsRingMarks = 8
	// skyTwinsRingFX is violet, for neither twin's element, from its first
	// moments to its cast's end, where it bursts in the colour of frost. So
	// the marks go skyTwinsRingTail after the rampage lands, skyTwinsRingOver
	// before their cast is done.
	skyTwinsRingFX   uint32 = 0x9E32E74E
	skyTwinsRingTail        = 500 * time.Millisecond
	skyTwinsRingOver        = time.Second
	// A mark of the ring stands on the ground within this of the twin's own
	// height, else (a rock, the isle's edge) at that height.
	skyTwinsRingStep float32 = 4
)

// skyTwinsWarnFX is each twin's: Lava Breath's fire, Freeze's frost.
var skyTwinsWarnFX = [2]uint32{0x4FC10801, 0x9E32E750}

// skyTwinsMouth is the marks' places before the mouth of the twins' body at
// its size (1.4), each ahead of its middle, to its side and up.
var skyTwinsMouth = [...][3]float32{{7.6, 0, 8.2}, {7.3, 0.8, 7.5}, {7.3, -0.8, 7.5}}

// skyTwinsWarning is a breath's or a rampage's warning under way.
type skyTwinsWarning struct {
	twin  int
	fx    uint32
	ring  float32 // how far out a rampage's marks stand, 0 for a breath's at the mouth
	marks []EntityID
	from  time.Time // when the marks cast
	lands time.Time // when the breath or rampage does
	until time.Time // when the marks' cast is done
	gone  time.Time // when they are taken away
	sent  bool
}

func skyTwinsMouthOf(n *NPC, at [3]float32) (x, y, z float32) {
	sin, cos := math.Sincos(float64(n.Facing))
	s, c := float32(sin), float32(cos)
	return n.X + s*at[0] + c*at[1], n.Y + at[2], n.Z + c*at[0] - s*at[1]
}

// skyTwinsMarkAtLocked is where a warning's mark i stands. Must be called with
// the lock held.
func (w *World) skyTwinsMarkAtLocked(n *NPC, warn *skyTwinsWarning, i int) (x, y, z float32) {
	if warn.ring == 0 {
		return skyTwinsMouthOf(n, skyTwinsMouth[i])
	}
	sin, cos := math.Sincos((float64(i) + 0.5) * 2 * math.Pi / skyTwinsRingMarks)
	x, y, z = n.X+warn.ring*float32(sin), n.Y, n.Z+warn.ring*float32(cos)
	if w.ground != nil {
		// from high enough to find one that far up, not only a creature's step
		if floor, ok := w.floorLocked(n.World, x, y+skyTwinsRingStep-floorStepUp, z); ok && absf(floor-y) <= skyTwinsRingStep {
			y = floor
		}
	}
	return x, y, z
}

// skyTwinsWarnLocked begins the warning of a twin's breath: the line that
// names its target, and its marks. Must be called with the lock held.
func (w *World) skyTwinsWarnLocked(npc *NPC, c *npcCast, now time.Time) {
	f := npc.skyTwins
	f.areaCast = c
	w.dungeonTellLocked(npc.Instance, npc.World, fmt.Sprintf("%s prepares %s on %s. Spread from the target!",
		npc.Name, c.spell.Name, w.entityNameLocked(c.target)), dungeonColour)
	w.skyTwinsDropMarksLocked(&f.warn)
	f.warn = w.skyTwinsMarksLocked(npc, c.spell.Name, len(skyTwinsMouth), skyTwinsWarning{fx: skyTwinsWarnFX[f.index(npc)],
		from: now.Add(skyTwinsWarnFrom), lands: c.lands, until: c.lands, gone: c.lands.Add(skyTwinsWarnTail)})
}

// rampageWarning is how long before its rampage lands n warns of it: none but
// for a Sky Twin.
func (n *NPC) rampageWarning() time.Duration {
	if n.skyTwins == nil {
		return 0
	}
	return skyTwinsRampageWarn
}

// skyTwinsRampageWarnLocked begins the warning of a twin's rampage: its line
// and its ring. Must be called with the lock held.
func (w *World) skyTwinsRampageWarnLocked(npc *NPC, now, lands time.Time) {
	f, a := npc.skyTwins, npc.tmpl.areaRampage
	w.dungeonTellLocked(npc.Instance, npc.World, fmt.Sprintf("%s is about to rampage. Step back!", npc.Name), dungeonColour)
	w.skyTwinsDropRampageLocked(f)
	f.rampage, f.rampageLands = npc.ServerID, lands
	gone := lands.Add(skyTwinsRingTail)
	f.rampageWarn = w.skyTwinsMarksLocked(npc, areaRampageName(a), skyTwinsRingMarks, skyTwinsWarning{fx: skyTwinsRingFX,
		ring: float32(a.RadiusOr()), from: now.Add(skyTwinsWarnFrom), lands: lands, until: gone.Add(skyTwinsRingOver), gone: gone})
}

// skyTwinsRampageStepLocked lands the rampage on its way once its time comes,
// on whoever it reaches then: the twin's enemy if still in its melee reach,
// and all within its radius. It reserves the twins' slot even when that is no
// one, as a breath does. Must be called with the lock held.
func (w *World) skyTwinsRampageStepLocked(f *skyTwinsFight, now time.Time) {
	if f.rampage == 0 {
		return
	}
	twin := w.NPCs[f.rampage]
	if twin == nil || twin.skyTwins != f || twin.Dead || twin.Owner != 0 || twin.tmpl == nil || twin.tmpl.areaRampage == nil {
		w.skyTwinsDropRampageLocked(f)
		return
	}
	if now.Before(f.rampageLands) {
		return
	}
	f.rampage = 0
	twin.skyTwinsReserveArea(now)
	target := twin.CurrentEnemy
	if x, y, z, world, ok := w.fightSpotLocked(target); !ok || world != twin.World ||
		distXZ(twin.X, twin.Z, x, z) > npcReach(twin) || absf(y-twin.Y) > routeLevel {
		target = 0
	}
	w.areaRampageLocked(twin, target, now)
}

// skyTwinsMarksLocked puts a warning's n marks round its twin: none without
// the sign's row to copy, when its line is all there is. Must be called with
// the lock held.
func (w *World) skyTwinsMarksLocked(npc *NPC, name string, n int, warn skyTwinsWarning) skyTwinsWarning {
	f := npc.skyTwins
	in := w.dungeons.insts[npc.Instance]
	if in == nil || in.skyTwins != f {
		return skyTwinsWarning{}
	}
	var sign *NPC
	for _, row := range w.NPCs {
		if w.skyTwinsRoomRowLocked(&w.dungeons.defs[in.def], row) && strings.EqualFold(row.Name, SkyTwinsSignName) {
			sign = row
			break
		}
	}
	if sign == nil {
		return skyTwinsWarning{}
	}
	warn.twin = f.index(npc)
	for i := range n {
		x, y, z := w.skyTwinsMarkAtLocked(npc, &warn, i)
		m := w.spawnCopyLocked(sign, x, y, z, npc.Facing, npc.World)
		m.Name, m.ModelID, m.Size, m.Instance = name, 0, 1, in.id
		warn.marks = append(warn.marks, m.ServerID)
	}
	return warn
}

// skyTwinsWarnStepLocked is a tick of the warnings under way. Must be called
// with the lock held.
func (w *World) skyTwinsWarnStepLocked(f *skyTwinsFight, now time.Time) {
	w.skyTwinsMarksStepLocked(f, &f.warn, f.areaCast != nil, now)
	w.skyTwinsMarksStepLocked(f, &f.rampageWarn, f.rampage != 0, now)
}

// skyTwinsMarksStepLocked is a tick of one warning's marks; coming is whether
// what it warns of still is. Must be called with the lock held.
func (w *World) skyTwinsMarksStepLocked(f *skyTwinsFight, warn *skyTwinsWarning, coming bool, now time.Time) {
	if len(warn.marks) == 0 {
		return
	}
	twin := w.skyTwinLocked(f, warn.twin)
	calledOff := !coming && now.Before(warn.lands)
	if twin == nil || twin.Dead || calledOff || !now.Before(warn.gone) {
		w.skyTwinsDropMarksLocked(warn)
		return
	}
	for i, id := range warn.marks {
		if m := w.NPCs[id]; m != nil {
			x, z := m.X, m.Z
			m.X, m.Y, m.Z = w.skyTwinsMarkAtLocked(twin, warn, i)
			m.Facing = twin.Facing
			w.SpatialIndex.Update(id, x, z, m.X, m.Z)
		}
	}
	if warn.sent || now.Before(warn.from) {
		return
	}
	warn.sent = true
	for _, id := range warn.marks {
		if m := w.NPCs[id]; m != nil {
			w.broadcastNPCCastLocked(m, id, uint32(max(0, warn.until.Sub(now)).Milliseconds()), warn.fx)
		}
	}
}

// skyTwinsDropWarningLocked calls off a rampage on its way and takes every
// warning's marks away; it reports how many. Must be called with the lock held.
func (w *World) skyTwinsDropWarningLocked(f *skyTwinsFight) int {
	return w.skyTwinsDropMarksLocked(&f.warn) + w.skyTwinsDropRampageLocked(f)
}

// skyTwinsDropRampageLocked calls off a rampage on its way, which frees the
// twins' slot, and takes its ring away; it reports how many marks. Must be
// called with the lock held.
func (w *World) skyTwinsDropRampageLocked(f *skyTwinsFight) int {
	f.rampage, f.rampageLands = 0, time.Time{}
	return w.skyTwinsDropMarksLocked(&f.rampageWarn)
}

// skyTwinsDropMarksLocked takes one warning's marks away; it reports how many.
// Must be called with the lock held.
func (w *World) skyTwinsDropMarksLocked(warn *skyTwinsWarning) int {
	n := 0
	for _, id := range warn.marks {
		if m := w.NPCs[id]; m != nil && m.Temporary {
			w.removeNPCLocked(m)
			n++
		}
	}
	*warn = skyTwinsWarning{}
	return n
}
