package entity

import (
	"fmt"
	"math"
	"math/rand/v2"
	"slices"
	"time"

	"github.com/eqoa/server/internal/database"
	"github.com/eqoa/server/internal/worlds"
)

const (
	buggupRow          EntityID = 166042
	buggupShellName             = "Summoner Buggup (Ward)"
	buggupGap                   = 5 * time.Second
	buggupLaneWarning           = 2 * time.Second
	buggupLaneDuration          = 10 * time.Second
	buggupPulsePct              = 30
	buggupFacing                = 1.59534
)

// Necromancer's two Heirloom marks. The lip faces east; the walkable apron
// ends at X 24787 before dropping into the water at the second mark.
var buggupPool = PathPoint{X: 24775.7, Y: 4.2, Z: 29006.1}
var buggupFront = PathPoint{X: 24785.7, Y: 4, Z: 29006.1}
var buggupWater = GateSpot{World: 14, X: 24790.1, Y: -0.4, Z: 29006.1, Place: "Buggup's pool"}
var buggupTint = database.NPCTint{Name: "summoner buggup (ward)", Color: 0xFFFFFFFF, Glow: 0x30FF40FF, AuraKind: database.AuraShell}

type buggupElement struct {
	spell                int
	summon, name         string
	resist               Stat
	art                  worlds.BuggupLaneArt
	attack, call, defeat string
}

var buggupElements = [...]buggupElement{
	{701086, "Summon Badi Elder", "Earth", StatDR, worlds.BuggupEarth, "Faultline", "Stone remembers every oath. Badi Elder, honor yours!", "Even stone gives way."},
	{701087, "Summon Efreeti Lord", "Fire", StatFR, worlds.BuggupFire, "Efreeti's Cinder Trail", "Efreeti Lord! Let them feel the heat of your forge!", "Cold ash. That is all you leave me?"},
	{900761, "Summon Djinni Vizier (60)", "Air", StatLR, worlds.BuggupAir, "Vizier's Squall", "Djinni Vizier, loose the storm!", "So the storm falls silent."},
	{701088, "Summon Ghilan Noble", "Water", StatCR, worlds.BuggupWater, "Riptide Lash", "Ghilan Noble, rise! Drag them under!", "The tide turns against me."},
}

type buggupPhase byte

const (
	buggupIdle buggupPhase = iota
	buggupWalking
	buggupWave
	buggupWaiting
	buggupFighting
)

type buggupTrial struct {
	seals             [2][2]EntityID
	blockers          [2]EntityID
	phase             buggupPhase
	boss, player, pet EntityID
	order             [4]int
	waves             int
	due               time.Time
	beam              mythicBeam
	reach             float32
	marks             []EntityID
	hits              int
	impact, nextCast  time.Time
	fx                uint32
}

func (w *World) openBuggupLocked(in *dungeonInst) {
	for _, id := range in.npcs {
		n := w.NPCs[id]
		if n != nil && n.CopyOf == buggupRow && !n.stepPlaced && !n.Dead && n.Instance == in.id {
			in.buggup = &buggupTrial{boss: id}
			w.resetBuggupLocked(in.buggup, n)
			return
		}
	}
}

// TalkBuggup starts the script only from a talk to this instance's copy.
func (w *World) TalkBuggup(p *Player, id EntityID) bool {
	w.mu.Lock()
	defer w.mu.Unlock()
	if p == nil {
		return false
	}
	in := w.dungeons.insts[p.Instance]
	if in == nil || in.buggup == nil || in.buggup.boss != id {
		return false
	}
	b := w.NPCs[id]
	if b == nil || b.Dead || !w.npcSharesLocked(b, p) || p.IsDead() || p.respawnPending() || p.visitsRaid(in.id) || dist3(b.X, b.Y, b.Z, p.X, p.Y, p.Z) > InteractRange {
		return false
	}
	f := in.buggup
	if f.phase != buggupIdle {
		return f.phase != buggupFighting
	}
	for _, e := range buggupElements {
		if w.templates.sheets[e.spell] == nil {
			w.gukSayLocked(b, "The circle is incomplete.")
			return true
		}
	}
	for i := range f.order {
		f.order[i] = i
	}
	rand.Shuffle(len(f.order), func(i, j int) { f.order[i], f.order[j] = f.order[j], f.order[i] })
	f.player, f.phase = p.ServerID, buggupWalking
	w.sealBuggupRoomLocked(f, b)
	w.gukSayLocked(b, "Come to the pool. We shall see what answers me.")
	w.buggupWalkLocked(b)
	return true
}

func (w *World) buggupWalkLocked(b *NPC) {
	w.setPathLocked(b.ServerID, &NPCPath{World: b.World, Mode: PathOnce, Points: []PathPoint{{X: buggupPool.X, Y: buggupPool.Y, Z: buggupPool.Z, Pause: -1}}})
}

// The lower approach and the pool chamber meet at Z 28998. Guk also
// has occupied corridors beneath this room and beyond both sealed doors.
func (w *World) buggupArenaPlayerLocked(b *NPC, p *Player) bool {
	return !p.IsDead() && !p.respawnPending() && !p.visitsRaid(b.Instance) && w.npcSharesLocked(b, p) && inBuggupArena(p.X, p.Y, p.Z)
}

func inBuggupArena(x, y, z float32) bool {
	if y < -5 || y > 11 {
		return false
	}
	if z < 28998 {
		return z >= 28990 && x >= 24781 && x <= buggupDoors[0].plane
	}
	return z <= buggupDoors[1].plane && x >= 24772 && x <= 24805
}

func (w *World) buggupPlayerLocked(b *NPC, id EntityID) *Player {
	eligible := func(p *Player) bool {
		return p != nil && !p.IsDead() && !p.respawnPending() &&
			!p.visitsRaid(b.Instance) && w.npcSharesLocked(b, p) &&
			p.X <= buggupDoors[0].plane && p.Z <= buggupDoors[1].plane &&
			dist3(b.X, b.Y, b.Z, p.X, p.Y, p.Z) <= 48
	}
	if p := w.Players[id]; eligible(p) {
		return p
	}
	var best *Player
	for _, p := range w.Players {
		if eligible(p) && (best == nil || p.ServerID < best.ServerID) {
			best = p
		}
	}
	return best
}

func (w *World) stepBuggupLocked(in *dungeonInst, now time.Time) {
	f := in.buggup
	b := w.NPCs[f.boss]
	if b == nil || b.Dead {
		w.clearBuggupWaveLocked(f)
		w.openBuggupRoomLocked(f, in.id)
		in.buggup = nil
		return
	}
	p := w.buggupPlayerLocked(b, f.player)
	if p == nil {
		w.resetBuggupLocked(f, b)
		return
	}
	for _, member := range w.Players {
		if member.Instance == in.id || member.buggupMud == in.id {
			w.updateBuggupMudLocked(member)
		}
	}
	f.player = p.ServerID
	switch f.phase {
	case buggupFighting:
		if b.CurrentEnemy == 0 {
			w.addThreatLocked(b, p.ServerID, 1)
		}
	case buggupWalking:
		if distXZ(b.X, b.Z, buggupPool.X, buggupPool.Z) > 0.15 {
			return
		}
		b.Facing = buggupFacing
		b.stopMoving()
		b.buggupShell = true
		w.spawnBuggupPetLocked(f, b, p, now)
	case buggupWaiting:
		if !now.Before(f.due) {
			w.spawnBuggupPetLocked(f, b, p, now)
		}
	case buggupWave:
		pet := w.NPCs[f.pet]
		if pet == nil {
			w.resetBuggupLocked(f, b)
			return
		}
		if pet.Dead {
			e := buggupElements[f.order[f.waves-1]]
			w.clearBuggupWaveLocked(f)
			if f.waves == len(f.order) {
				b.buggupShell = false
				b.setGukProtection(false)
				delete(w.paths.byNPC, b.ServerID)
				b.path = pathState{}
				f.phase = buggupFighting
				w.gukSayLocked(b, "Four pacts, four broken promises. My minions have failed me. I'll finish this myself!")
				w.addThreatLocked(b, p.ServerID, 1)
				w.mercCallLocked(p, b)
				return
			}
			w.gukSayLocked(b, e.defeat+" DROWN!")
			for _, q := range w.Players {
				if !w.buggupArenaPlayerLocked(b, q) || w.travelDueLocked(q) {
					continue
				}
				if s := w.findSessionByEntityIDLocked(q.ServerID); s != nil && !s.StateChannelsHeld() {
					w.gates.due = append(w.gates.due, GateTravel{P: q, Sess: s, To: buggupWater, Spell: "Buggup's Undertow"})
				}
			}
			f.phase, f.due = buggupWaiting, now.Add(buggupGap)
			return
		}
		if pet.CurrentEnemy == 0 {
			w.addThreatLocked(pet, p.ServerID, 1)
		}
		w.buggupLaneStepLocked(f, b, p, now)
	}
}

func (w *World) spawnBuggupPetLocked(f *buggupTrial, b *NPC, p *Player, now time.Time) {
	e := buggupElements[f.order[f.waves]]
	hp := max(1, (b.HP*15+50)/100)
	n := w.makeBuggupPetLocked(e, b.World, b.Instance, hp)
	if n == nil {
		w.resetBuggupLocked(f, b)
		return
	}
	n.ServerID = w.allocFreeIDLocked()
	w.putNPCLocked(n)
	w.SpatialIndex.Insert(n.ServerID, n.X, n.Z)
	w.addThreatLocked(n, p.ServerID, 1)
	w.mercCallLocked(p, n)
	f.pet, f.phase, f.waves = n.ServerID, buggupWave, f.waves+1
	f.fx = templateSpecialFX
	for _, a := range w.templates.sheets[e.spell].abilities {
		if a.pinned != nil && (a.Kind == database.AbilityNuke || a.Kind == database.AbilityDebuff) {
			f.fx = a.pinned.visual()
			if a.Kind == database.AbilityNuke {
				break
			}
		}
	}
	w.gukSayLocked(b, e.call)
	w.buggupAimLocked(f, b, p, now)
}

func (w *World) makeBuggupPetLocked(e buggupElement, world uint8, inst uint32, hp int) *NPC {
	s := w.templates.sheets[e.spell]
	if s == nil {
		return nil
	}
	spell := &CastSpell{SpellID: e.spell, Name: e.summon}
	pt := petSheetTemplate(s, spell, w.petTemplateForLocked(spell))
	// Pet sheets include casts intended for a player's pet bar and its owner.
	// Give hostile summons their offensive casts, self heals and self buffs.
	abilities := pt.tmpl.abilities[:0]
	for _, a := range pt.tmpl.abilities {
		switch a.Kind {
		case database.AbilityBuff:
			if a.Target == "self" && a.pinned != nil {
				pt.tmpl.selfBuffs = append(pt.tmpl.selfBuffs, *selfBuffOf(a.pinned))
			}
		case database.AbilityTaunt:
			// This is a player's tank pet taunting an NPC. Players have no hate list.
		default:
			if a.Target != "group" && a.Target != "owner" {
				abilities = append(abilities, a)
			}
		}
	}
	pt.tmpl.abilities = abilities
	n := &NPC{Name: s.Name, Level: s.Level, World: world, Instance: inst, Temporary: true, NoLoot: true, Size: 1, MaxHP: hp, HP: hp,
		X: buggupFront.X, Y: buggupFront.Y, Z: buggupFront.Z, SpawnX: buggupFront.X, SpawnY: buggupFront.Y, SpawnZ: buggupFront.Z, tmpl: pt.tmpl}
	applyPetSheet(n, s)
	w.applyPetTemplateLocked(n, pt)
	return n
}

func (w *World) clearBuggupMarksLocked(f *buggupTrial) {
	for _, id := range f.marks {
		if n := w.NPCs[id]; n != nil {
			w.removeNPCLocked(n)
		}
	}
	f.marks = nil
	f.impact = time.Time{}
	f.hits = 0
}

func (w *World) clearBuggupWaveLocked(f *buggupTrial) {
	w.clearBuggupMarksLocked(f)
	if n := w.NPCs[f.pet]; n != nil {
		w.dropAggroLocked(n.ServerID)
		w.removeNPCLocked(n)
	}
	f.pet = 0
	f.beam = mythicBeam{}
}

func (w *World) resetBuggupLocked(f *buggupTrial, b *NPC) {
	w.clearBuggupWaveLocked(f)
	w.openBuggupRoomLocked(f, b.Instance)
	delete(w.paths.byNPC, b.ServerID)
	delete(w.paths.home, b.ServerID)
	b.path = pathState{}
	w.giveUpLocked(b)
	b.chase = chaseState{}
	b.endTemplateFight()
	b.stopMoving()
	w.SpatialIndex.Update(b.ServerID, b.X, b.Z, b.SpawnX, b.SpawnZ)
	b.X, b.Y, b.Z, b.Facing = b.SpawnX, b.SpawnY, b.SpawnZ, b.SpawnFacing
	b.HP = b.MaxHP
	b.buggupShell = false
	b.setGukProtection(true)
	*f = buggupTrial{boss: b.ServerID}
}

func (w *World) buggupAimLocked(f *buggupTrial, b *NPC, p *Player, now time.Time) {
	e := buggupElements[f.order[f.waves-1]]
	h := b.Facing
	if distXZ(b.X, b.Z, p.X, p.Z) > .1 {
		h = headingTo(p.X-b.X, p.Z-b.Z)
	}
	sn, cs := math.Sincos(float64(h))
	// Keep aiming at the player unless that would repeat the same lane.
	// Within 30 degrees, turn 45 degrees from the old lane toward the pool.
	if float64(f.beam.dx)*sn+float64(f.beam.dz)*cs > math.Cos(math.Pi/6) {
		h = headingTo(f.beam.dx, f.beam.dz)
		if f.beam.dz >= 0 {
			h += math.Pi / 4
		} else {
			h -= math.Pi / 4
		}
		sn, cs = math.Sincos(float64(h))
	}
	f.beam = mythicBeam{b.X, b.Z, float32(sn), float32(cs)}
	f.reach = 0
	// The floor tiles trace a line along the chosen heading. Stop at
	// the chamber wall instead of projecting Nagafen's outdoor lane through it.
	for f.reach < mythicBreathReach {
		// The raised lip beside the caster changes height within a long
		// tile. Trace its first four units with individually grounded tiles.
		length, model := float32(3), e.art.Body
		if f.reach < 4 {
			length, model = 1, e.art.Lead
		}
		d := f.reach + length
		if d > mythicBreathReach {
			break
		}
		x, z := b.X+d*f.beam.dx, b.Z+d*f.beam.dz
		y := b.Y
		if w.ground != nil {
			floor, _, roof, ok := w.standLocked(b.World, x, b.Y, z)
			if !ok || roof || absf(floor-b.Y) > 6 || !w.inSightLocked(b.World, b.X, b.Y, b.Z, x, floor, z) {
				break
			}
			y = floor
		}
		middle := (f.reach + d) / 2
		id := w.placeGukFloorLocked(b, e.name+" Lane", model, b.X+middle*f.beam.dx, y, b.Z+middle*f.beam.dz, h, 1)
		f.marks = append(f.marks, id)
		f.reach = d
	}
	if len(f.marks) > 0 {
		w.gukSayLocked(b, fmt.Sprintf("%s! The ground is marked. Stand there and perish!", e.attack))
	}
	f.impact = now.Add(buggupLaneWarning)
	f.nextCast = f.impact.Add(buggupLaneDuration)
}

func (w *World) buggupLaneStepLocked(f *buggupTrial, b *NPC, p *Player, now time.Time) {
	// Rotate on the deadline even if the server missed pulse ticks.
	// Older saved fights have a later nextCast, so cap those lanes at ten seconds too.
	if f.impact.IsZero() || !now.Before(f.nextCast) || !now.Before(f.impact.Add(buggupLaneDuration)) {
		w.clearBuggupMarksLocked(f)
		w.buggupAimLocked(f, b, p, now)
		return
	}
	if now.Before(f.impact.Add(time.Duration(f.hits) * mythicBeamEvery)) {
		return
	}
	e := buggupElements[f.order[f.waves-1]]
	for _, id := range f.marks {
		w.mythicMarkCastLocked(id, id, 0, e.art.Effect)
	}
	inside := func(x, y, z float32) bool {
		return f.reach > 0 && absf(y-b.Y) <= 6 && f.beam.contains(x, z, f.reach, worlds.BuggupLaneHalfWidth) && w.inSightLocked(b.World, b.X, b.Y, b.Z, x, y, z)
	}
	// Each pulse checks the lane and the active element's resist again.
	name := e.attack
	for _, q := range w.Players {
		if !q.IsDead() && !q.respawnPending() && !q.visitsRaid(b.Instance) && w.npcSharesLocked(b, q) && inside(q.X, q.Y, q.Z) {
			w.creatureProcStatHitLocked(w.findSessionByEntityIDLocked(q.ServerID), q, b, name, max(1, q.MaxHPNow()*buggupPulsePct/100), e.resist, f.fx, false, now)
		}
	}
	for _, ms := range w.allMercsLocked() {
		m := ms.npc
		if m != nil && !m.Dead && w.npcsShareLocked(b, m) && inside(m.X, m.Y, m.Z) {
			w.creatureProcPetHitStatLocked(b, m, name, max(1, m.MaxHP*buggupPulsePct/100), e.resist, f.fx, false, now)
		}
	}
	f.hits++
}

func (w *World) buggupFightingLocked(b *NPC) bool {
	if b.CopyOf != buggupRow || !b.gukTest {
		return false
	}
	in := w.dungeons.insts[b.Instance]
	return in != nil && in.buggup != nil && in.buggup.boss == b.ServerID && in.buggup.phase == buggupFighting
}

// Buggup's own swings hit the primary once, then everyone in reach around
// him. A positive special is Pactbreaker's Fist instead of a rolled melee hit.
// Report whether the round against the primary must stop.
func (w *World) buggupAreaHitLocked(b *NPC, target EntityID, now time.Time, special int) bool {
	const radius = 10
	const multiplier = 3
	place := npcAreaPlace(b, b.X, b.Y, b.Z, false)
	near := func(x, y, z float32) bool {
		return inBuggupArena(x, y, z) && dist3(b.X, b.Y, b.Z, x, y, z) <= radius && w.reachesLocked(place, x, y, z)
	}
	ids := []EntityID{target}
	// Resolve the primary first, then nearby actors in a stable order.
	// A damage shield can kill Buggup before the next hit.
	for _, id := range w.SpatialIndex.QueryRadius(b.X, b.Z, radius) {
		if id != target {
			ids = append(ids, id)
		}
	}
	slices.Sort(ids[1:])
	stop := false
	for _, id := range slices.Compact(ids) {
		if b.Dead {
			return true
		}
		p, pet := w.areaRampageTargetLocked(b, id, now)
		if p == nil && pet == nil {
			if id == target {
				return true
			}
			continue
		}
		owner := p
		if pet != nil {
			owner = w.Players[pet.Owner]
		}
		if owner != nil && owner.visitsRaid(b.Instance) {
			if id == target {
				return true
			}
			continue
		}
		if id != target {
			if p != nil && (!w.areaTakesPlayerLocked(b, p) || !near(p.X, p.Y, p.Z)) {
				continue
			}
			if pet != nil && !near(pet.X, pet.Y, pet.Z) {
				continue
			}
		}
		if special > 0 {
			w.templateStrikeLandLocked(b, id, now, special*multiplier, specialName(b.tmpl))
		} else if p != nil {
			w.npcMeleeOnPlayerLocked(b, p, 100*multiplier, true, now)
			if id == target {
				stop = p.IsDead()
			}
		} else if w.npcMeleeOnPetLocked(b, pet, 100*multiplier, true, now) && id == target {
			stop = true
		}
	}
	return stop || b.Dead || b.CurrentEnemy != target
}
