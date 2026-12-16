package entity

import (
	"fmt"
	"log"
	"math"
	"slices"
	"strings"
	"time"

	"github.com/eqoa/server/internal/session"
)

const icetombQueenName = "The Red Queen"

type IcetombRaid struct {
	QueenMeleeTakenPct int                       `json:"queen_melee_taken_pct"`
	QueenColdImmune    bool                      `json:"queen_cold_immune"`
	FinalBreathFX      uint32                    `json:"final_breath_fx"`
	ChestModel         uint32                    `json:"chest_model"`
	RelicItem          IcetombRelicItem          `json:"relic_item"`
	Chests             [2][3]float32             `json:"chest_positions"`
	RoomSeals          *[icetombRooms][3]float32 `json:"room_seals,omitempty"`
	Corners            [4][3]float32             `json:"corners"`
	Walkers            [4][][3]float32           `json:"sacrifice_routes"`
	QueenRoute         [][3]float32              `json:"queen_route"`
	RampSeal           [3]float32                `json:"ramp_seal"`
	RampScale          float32                   `json:"ramp_seal_scale"`
	RampArt            *IcetombRampArt           `json:"ramp_seal_art,omitempty"`
	RampOpening        *[4]float32               `json:"ramp_opening,omitempty"` // the stairwell the seal fills (x0, z0, x1, z1); unset: icetombRampOpening
	SacrificeModel     uint32                    `json:"sacrifice_model"`
	CornerModel        uint32                    `json:"corner_model"`
	SacrificeHP        int                       `json:"sacrifice_hp"`
	CornerMeleePct     int                       `json:"corner_melee_pct"`
	QueenHP            int                       `json:"queen_hp"`
	FinalBreathBase    int                       `json:"final_breath_pre_resist_per_second"`
}

type IcetombRampArt struct {
	Model    uint32     `json:"model"`
	Position [3]float32 `json:"position"`
	Scale    float32    `json:"scale"`
}

type IcetombRelicItem struct {
	Name  string `json:"name"`
	Model int32  `json:"model"`
}

func (c *IcetombRaid) valid() bool {
	if strings.TrimSpace(c.RelicItem.Name) == "" || c.RelicItem.Model == 0 || c.ChestModel == 0 {
		return false
	}
	if c.SacrificeModel == 0 || c.CornerModel == 0 || c.SacrificeHP <= 0 ||
		c.CornerMeleePct <= 0 ||
		c.QueenHP <= 0 || c.QueenMeleeTakenPct <= 0 || c.QueenMeleeTakenPct > 100 || c.FinalBreathBase <= 0 || c.FinalBreathFX == 0 || c.RampScale <= 0 || len(c.QueenRoute) < 2 {
		return false
	}
	points := [][][3]float32{c.Chests[:], c.Corners[:], c.QueenRoute, {c.RampSeal}}
	if o := c.rampOpening(); o[2]-o[0] < 1 || o[3]-o[1] < 1 {
		return false
	} else {
		points = append(points, [][3]float32{{o[0], c.RampSeal[1], o[1]}, {o[2], c.RampSeal[1], o[3]}})
	}
	if c.RampArt != nil {
		if c.RampArt.Model == 0 || c.RampArt.Model == BlockerBody || c.RampArt.Scale <= 0 {
			return false
		}
		points = append(points, [][3]float32{c.RampArt.Position})
	}
	if c.RoomSeals != nil {
		points = append(points, c.RoomSeals[:])
	}
	for _, route := range c.Walkers {
		if len(route) < 2 {
			return false
		}
		points = append(points, route)
	}
	for _, group := range points {
		for _, p := range group {
			if p[0] < 8790 || p[0] > 9040 || p[1] < 28 || p[1] > 70 || p[2] < 4000 || p[2] > 4187 {
				return false
			}
		}
	}
	return true
}

type icetombRaidPhase uint8

const (
	icetombOpening icetombRaidPhase = iota
	icetombReturnWest
	icetombShieldWest
	icetombBetween
	icetombReturnEast
	icetombShieldEast
	icetombWalkToSeal
	icetombBreakSeal
	icetombWalkToQueen
	icetombHealGrace
	icetombQueenFight
	icetombFinal
)

const (
	icetombWalkLevel     = 52
	icetombCornerHP      = 20000
	icetombStackPercent  = 5
	icetombMaxStacks     = 15
	icetombMarchDuration = 26 * time.Second
	icetombMarchInterval = 5 * time.Second
	icetombSacrificeSize = 0.55
	icetombHealGraceTime = 3 * time.Second
	icetombQueenTime     = 60 * time.Second
)

// icetombCornerMilestones are the King's hit points (in %) that each call four
// corner guards: three before the Queen, then every 10% after her and once
// more at 3% for the final push (jibrish, 2026-12-11).
var icetombCornerMilestones = [...]int{60, 50, 40, 20, 10, 3}

// The first three cuts (40%, 25%, 10%) apply to both melee and the 1,100 crit.
const (
	icetombCornerDamagePermille = 405
	icetombCornerCrit           = (1100*icetombCornerDamagePermille + 500) / 1000
)

// Only the four regular swings take the extra 5% cut. Scale before dividing
// so the recipe's 3,200 becomes 1,231 while the fixed crit stays at 446.
func icetombCornerMeleePct(recipePct int) int {
	return recipePct * icetombCornerDamagePermille * 95 / (1000 * 100)
}

// icetombSacrificeHPPct is the share of the recipe's sacrifice_hp the
// sacrifices spawn with: 30% less (jibrish, 2026-12-12: "reduce the health on
// the sacrifices by 30%"). Kept in code like the guards' damage.
const icetombSacrificeHPPct = 70

type icetombMarch struct {
	id     EntityID
	route  int
	next   int
	endsAt time.Time
}

type icetombRaidFight struct {
	breathTarget  EntityID
	breathViewers map[*session.Session]struct{}
	stage         icetombRaidPhase
	adds          []EntityID
	waves         int
	stacks        int
	queen         EntityID
	queenPunchAt  time.Time
	ramp          []EntityID
	rampArt       EntityID
	routeNext     int
	at            time.Time
	tank          EntityID
	swords        [icetombRooms]icetombSword
	claimed       map[uint32]icetombRoom
	marks         []icetombMark

	marches        []icetombMarch
	nextMarchAt    time.Time
	nextMarchRoute int
}

func (f *icetombRaidFight) holds() bool {
	return f.stage != icetombOpening && f.stage != icetombBetween && f.stage != icetombQueenFight && f.stage != icetombFinal
}

func (f *icetombRaidFight) immune() bool {
	return f.holds() || f.stage == icetombQueenFight
}

func (f *icetombRaidFight) shielded() bool {
	return f.stage == icetombShieldWest || f.stage == icetombShieldEast
}

func (w *World) icetombRaidBlockLocked(n *NPC) *dungeonInst {
	if n.Instance == 0 {
		return nil
	}
	if in := w.dungeons.insts[n.Instance]; in != nil && in.icetomb != nil && in.icetomb.iceBlock == n.ServerID &&
		in.icetomb.raid != nil && in.icetomb.raid.shielded() {
		return in
	}
	return nil
}

func icetombHP(b *NPC, pct int) int {
	return max(1, int(int64(b.MaxHP)*int64(pct)/100))
}

func (w *World) icetombRaidTakesLocked(in *dungeonInst, b *NPC, damage int, now time.Time) int {
	f, r := in.icetomb, in.icetomb.raid
	if r.immune() {
		return 0
	}
	taken := 100 - r.stacks*icetombStackPercent
	damage = damage/100*taken + damage%100*taken/100
	var gate int
	switch r.stage {
	case icetombOpening:
		gate = icetombHP(b, 70)
		if b.HP-damage <= gate {
			r.stage = icetombReturnWest
		}
	case icetombBetween:
		gate = icetombHP(b, 30)
		w.icetombCornerWavesLocked(in, b, min(damage, b.HP-gate), 30, now)
		if b.HP-damage <= gate {
			r.stage = icetombReturnEast
			r.tank = w.icetombPlayerTankLocked(b)
		}
	case icetombFinal:
		w.icetombCornerWavesLocked(in, b, damage, 0, now)
	}
	if r.stage != icetombReturnWest && r.stage != icetombReturnEast {
		return damage
	}
	w.icetombStopKingLocked(f, b, now)
	w.icetombClearBreathLocked(in)
	r.marks, f.kit.brandImpact = nil, time.Time{}
	f.homeBy = now.Add(time.Duration(float64(distXZ(b.X, b.Z, b.SpawnX, b.SpawnZ)/b.chaseSpeed())*float64(time.Second)) + mythicRunSpare)
	w.icetombKitTellLocked(in, b.Name+" retreats to his throne as frost gathers around him!")
	return max(0, b.HP-gate)
}

// icetombCornerWavesLocked calls the guards of every milestone this hit
// crosses above floor (in %). After the Queen (floor 0) a milestone above her
// 30% that was never called (a keep from before the final waves) is passed
// over, and so is one crossed by the killing blow.
func (w *World) icetombCornerWavesLocked(in *dungeonInst, b *NPC, damage, floor int, now time.Time) {
	r := in.icetomb.raid
	for r.waves < len(icetombCornerMilestones) && icetombCornerMilestones[r.waves] > floor {
		pct := icetombCornerMilestones[r.waves]
		if floor == 0 && pct > 30 {
			r.waves++
			continue
		}
		if b.HP-damage > icetombHP(b, pct) {
			return
		}
		r.waves++
		if b.HP-damage > 0 {
			w.icetombCornerWaveLocked(in, b, pct, now)
		}
	}
}

func (w *World) icetombStopKingLocked(f *icetombFight, b *NPC, now time.Time) {
	b.stopMoving()
	b.endRound()
	b.chaseStepDT(now)
	w.npcCasts = slices.DeleteFunc(w.npcCasts, func(c *npcCast) bool { return c.npc == b })
	f.kit.dropBreath()
}

func (w *World) icetombRaidSpawnLocked(in *dungeonInst, name string, p [3]float32, model uint32, size float32, hp int, scenery bool) *NPC {
	n := &NPC{ServerID: w.allocFreeIDLocked(), Name: name, World: w.dungeons.defs[in.def].World, Instance: in.id,
		ModelID: int64(int32(model)), Size: size, Level: icetombWalkLevel, HP: hp, MaxHP: hp,
		X: p[0], Y: p[1], Z: p[2], SpawnX: p[0], SpawnY: p[1], SpawnZ: p[2], Temporary: true, NoLoot: true}
	if scenery {
		n.NPCType = 0x80
	}
	w.putNPCLocked(n)
	w.SpatialIndex.Insert(n.ServerID, n.X, n.Z)
	return n
}

func (w *World) openIcetombRaidLocked(in *dungeonInst) {
	f := in.icetomb
	f.raid = &icetombRaidFight{}
	for i, p := range f.config.Raid.Chests {
		// The original base and lid remain the visible chest. The targetable
		// base sits slightly inside the disc prop to give the pointer a body.
		n := w.icetombRaidSpawnLocked(in, [...]string{"West Relic Chest", "East Relic Chest"}[i], p, f.config.Raid.ChestModel, .93, 1, true)
		f.chests[i] = n.ServerID
	}
	w.sealIcetombLocked(in)
	w.icetombSealRampLocked(in)
}

func (w *World) icetombSealRampLocked(in *dungeonInst) {
	f, c := in.icetomb, in.icetomb.config.Raid
	if len(f.raid.ramp) != 0 {
		return
	}
	for _, p := range c.rampSealBoxes() {
		blocker := w.icetombRaidSpawnLocked(in, "Ice Seal", p.at, BlockerBody, p.size, 1, true)
		blocker.NoSelect = true
		f.raid.ramp = append(f.raid.ramp, blocker.ServerID)
	}
	// The visible cover spans the opening at deck height. The movement gate is separate.
	art := IcetombRampArt{Model: f.config.SealModel, Position: c.RampSeal, Scale: c.RampScale}
	art.Position[1] -= 3
	if c.RampArt != nil {
		art = *c.RampArt
	}
	n := w.icetombRaidSpawnLocked(in, "Ice Seal", art.Position, art.Model, art.Scale, 1, true)
	n.NoSelect = true
	f.raid.rampArt = n.ServerID
}

// icetombRampOpening is the Named King's stairwell between the inner faces of
// its rails: X 8910 to 8922.5, from the upper lip where the path down starts
// (Z 4045) to the end rail opposite it (Z 4063.5).
var icetombRampOpening = [4]float32{8910, 4045, 8922.5, 4063.5}

func (c *IcetombRaid) rampOpening() [4]float32 {
	if c.RampOpening != nil {
		o := *c.RampOpening
		return [4]float32{min(o[0], o[2]), min(o[1], o[3]), max(o[0], o[2]), max(o[1], o[3])}
	}
	return icetombRampOpening
}

type icetombSealBox struct {
	at   [3]float32
	size float32
}

// rampSealBoxes fill the stairwell with the client's blocker cubes. A cube's
// side is the opening's narrow width, so none reaches past the rails onto the
// deck, and overlapping cubes run its length, so none leaves a gap at the end
// rail to jump down through. They are centered at the seal's height: from 6 under
// the deck, below the path down, to 6 over it, more than any jump.
func (c *IcetombRaid) rampSealBoxes() []icetombSealBox {
	o := c.rampOpening()
	wide, long := o[2]-o[0], o[3]-o[1]
	side := min(wide, long)
	h := side / 2
	n := int(math.Ceil(float64(max(wide, long) / side)))
	out := make([]icetombSealBox, n)
	for i := range out {
		t := float32(0)
		if n > 1 {
			t = float32(i) / float32(n-1)
		}
		x, z := o[0]+h, o[1]+h
		if wide > long {
			x += t * (wide - side)
		} else {
			z += t * (long - side)
		}
		out[i] = icetombSealBox{at: [3]float32{x, c.RampSeal[1], z}, size: h / blockerHalf}
	}
	return out
}

func (w *World) icetombDropLocked(in *dungeonInst, id EntityID) {
	if n := w.NPCs[id]; n != nil && n.Instance == in.id {
		w.removeNPCLocked(n)
	}
}

func (w *World) icetombBreakRampLocked(in *dungeonInst) {
	f := in.icetomb
	if n := w.NPCs[f.raid.rampArt]; n != nil && f.config.ShatterFX != 0 {
		w.broadcastNPCCastLocked(n, n.ServerID, 0, f.config.ShatterFX)
	}
	for _, id := range f.raid.ramp {
		w.clearIcetombSealTurnBackLocked(in, id)
		w.icetombDropLocked(in, id)
	}
	w.icetombDropLocked(in, f.raid.rampArt)
	f.raid.ramp, f.raid.rampArt = nil, 0
}

func (w *World) icetombArriveAtThroneLocked(in *dungeonInst, b *NPC, now time.Time) {
	f, r := in.icetomb, in.icetomb.raid
	if !w.stepNPCToward(b, b.SpawnX, b.SpawnZ, b.chaseSpeed(), b.chaseStepDT(now)) && now.Before(f.homeBy) {
		return
	}
	w.returnIcetombThroneLocked(b)
	f.homeBy = time.Time{}
	room, line := icetombWest, "The west room is open! Claim the relic sword and strike the Ice Block. Don't let the sacrifices reach the King!"
	if r.stage == icetombReturnEast {
		room, line = icetombEast, "The east room is open! Claim its relic if you need it. Either sword can break the Ice Block. Don't let the sacrifices reach the King!"
		r.stage = icetombShieldEast
	} else {
		r.stage = icetombShieldWest
	}
	w.showIcetombIceBlockLocked(in, b)
	if f.config.ShieldFX != 0 {
		w.broadcastNPCCastLocked(b, b.ServerID, 0, f.config.ShieldFX)
	}
	if seal := w.NPCs[f.seals[room]]; seal != nil && f.config.ShatterFX != 0 {
		w.broadcastNPCCastLocked(seal, seal.ServerID, 0, f.config.ShatterFX)
	}
	w.openIcetombDoorLocked(in, room)
	w.icetombQueenLineLocked(in, line)
	w.icetombKitTellLocked(in, b.Name+" calls sacrifices from the water to feed his altar!")
	r.nextMarchAt, r.nextMarchRoute = now, 0
	w.icetombMarchLocked(in, b, now)
}

func (w *World) icetombSpawnSacrificeLocked(in *dungeonInst, i int) *NPC {
	c := in.icetomb.config.Raid
	n := w.icetombRaidSpawnLocked(in, "Icetomb Sacrifice", c.Walkers[i][0], c.SacrificeModel, icetombSacrificeSize, c.SacrificeHP*icetombSacrificeHPPct/100, false)
	n.NoLoot, n.EmptyCorpse = false, true
	return n
}

func (w *World) icetombMarchLocked(in *dungeonInst, b *NPC, now time.Time) {
	f, r := in.icetomb, in.icetomb.raid
	if !r.shielded() {
		return
	}
	active := r.marches[:0]
	for _, march := range r.marches {
		n := w.NPCs[march.id]
		if n == nil {
			continue
		}
		if n.Dead || n.HP <= 0 {
			r.adds = append(r.adds, n.ServerID)
			continue
		}
		route := f.config.Raid.Walkers[march.route]
		if march.endsAt.IsZero() {
			// A legacy keep can have a stored position with no arrival time.
			march.endsAt = now.Add(time.Minute)
		}
		remaining := march.endsAt.Sub(now)
		dt := n.chaseStepDT(now)
		if !w.icetombMarchTowardLocked(n, route, &march.next, remaining, dt) || remaining > 0 ||
			dist3(n.X, n.Y, n.Z, b.SpawnX, b.SpawnY, b.SpawnZ) > 2 {
			active = append(active, march)
			continue
		}
		w.killNPC(n)
		r.adds = append(r.adds, n.ServerID)
		r.stacks = min(r.stacks+1, icetombMaxStacks)
		log.Printf("Icetomb: instance %d: sacrifice %d reached altar, %d stacks", in.id, n.ServerID, r.stacks)
		w.icetombKitTellLocked(in, fmt.Sprintf("%s absorbs a sacrifice's life force (%d).", b.Name, r.stacks))
	}
	r.marches = active
	if now.Before(r.nextMarchAt) {
		return
	}
	r.adds = slices.DeleteFunc(r.adds, func(id EntityID) bool {
		return w.NPCs[id] == nil
	})
	route := r.nextMarchRoute
	n := w.icetombSpawnSacrificeLocked(in, route)
	n.chaseStepDT(now)
	r.marches = append(r.marches, icetombMarch{id: n.ServerID, route: route, next: 1, endsAt: now.Add(icetombMarchDuration)})
	r.nextMarchRoute = (route + 1) % len(f.config.Raid.Walkers)
	r.nextMarchAt = now.Add(icetombMarchInterval)
}

// Use each route's remaining ground distance to meet its arrival time.
// Carry any unused movement through turns so tick boundaries don't add pauses.
func (w *World) icetombMarchTowardLocked(n *NPC, route [][3]float32, next *int, remaining time.Duration, dt float32) bool {
	if *next >= len(route) {
		return true
	}
	if dt <= 0 {
		return false
	}
	speed := NPCWalkSpeed
	if remaining > 0 {
		x, z := n.X, n.Z
		var distance float32
		for _, point := range route[*next:] {
			distance += distXZ(x, z, point[0], point[2])
			x, z = point[0], point[2]
		}
		if distance > 0 {
			speed = min(speed, distance/(dt+float32(remaining.Seconds())))
		}
	}
	for *next < len(route) {
		point := route[*next]
		distance := distXZ(n.X, n.Z, point[0], point[2])
		if !w.stepNPCToward(n, point[0], point[2], speed, dt) {
			return false
		}
		*next++
		dt -= distance / speed
	}
	return true
}

func (w *World) icetombRouteStepLocked(n *NPC, route [][3]float32, next *int, speed, dt float32) bool {
	if *next >= len(route) {
		return true
	}
	p := route[*next]
	if w.stepNPCToward(n, p[0], p[2], speed, dt) {
		*next++
	}
	return *next >= len(route)
}

func (w *World) icetombClearMarchLocked(in *dungeonInst) {
	r := in.icetomb.raid
	for _, march := range r.marches {
		if n := w.NPCs[march.id]; n != nil && n.Instance == in.id {
			if !n.Dead {
				w.killNPC(n)
			}
			r.adds = append(r.adds, n.ServerID)
		}
	}
	r.marches = nil
	r.nextMarchAt, r.nextMarchRoute = time.Time{}, 0
}

func (w *World) icetombShieldBreakLocked(in *dungeonInst, king *NPC, now time.Time) {
	f, r := in.icetomb, in.icetomb.raid
	w.icetombClearMarchLocked(in)
	if f.config.ShatterFX != 0 {
		w.broadcastNPCCastLocked(king, king.ServerID, 0, f.config.ShatterFX)
	}
	w.clearIcetombIceBlockLocked(in)
	if r.stage == icetombShieldWest {
		w.icetombKitTellLocked(in, "The relic sword shatters the ice shield!")
		r.stage = icetombBetween
		f.kit.nextBreath = now.Add(mythicBreathFirst)
		w.icetombKitTellLocked(in, "Keep the west sword. It can crack the next block too.")
		return
	}
	w.icetombKitTellLocked(in, "Relic strikes shatter the ice shield!")
	w.icetombReleaseSwordsLocked(f)
	r.stage, r.routeNext = icetombWalkToSeal, 0
	if r.tank == 0 {
		r.tank = w.icetombPlayerTankLocked(king)
	}
	king.chase = chaseState{}
	w.icetombStopKingLocked(f, king, now)
	w.icetombRaidLineLocked(in, king.Name, "Enough, I'll take your precious queen down myself")
}

func (w *World) icetombClearRaidLocked(in *dungeonInst) {
	f, r := in.icetomb, in.icetomb.raid
	w.icetombClearMarchLocked(in)
	for _, id := range r.adds {
		w.icetombDropLocked(in, id)
	}
	r.adds = nil
	w.icetombReleaseSwordsLocked(f)
	w.icetombKitEndLocked(in)
	w.clearIcetombIceBlockLocked(in)
}

func (w *World) icetombResetRaidLocked(in *dungeonInst, b *NPC) {
	f, r := in.icetomb, in.icetomb.raid
	in.raidPull = nil
	f.casualties = nil
	w.icetombClearRaidLocked(in)
	// Outstanding transactional returns retain their reservation even after a wipe.
	r.stage, r.waves, r.stacks, r.routeNext, r.tank = icetombOpening, 0, 0, 0, 0
	r.claimed, r.marks, r.at, r.queenPunchAt = nil, nil, time.Time{}, time.Time{}
	f.started, f.homeBy = false, time.Time{}
	w.icetombStopKingLocked(f, b, time.Time{})
	w.giveUpLocked(b)
	b.chase = chaseState{}
	b.castsAt = 0
	b.Effects = nil
	b.HP, b.taunt = b.MaxHP, tauntHold{}
	w.returnIcetombThroneLocked(b)
	w.wakeNPCLocked(b)
	w.sealIcetombLocked(in)
	w.icetombSealRampLocked(in)
	if q := w.NPCs[r.queen]; q != nil {
		q.Dead, q.Effects, q.HP = false, nil, q.MaxHP
		q.Facing = q.SpawnFacing
		w.wakeNPCLocked(q)
	}
}

func (w *World) stepIcetombRaidLocked(in *dungeonInst, now time.Time) {
	f, r := in.icetomb, in.icetomb.raid
	if f.done {
		w.stepIcetombRallyLocked(in, now)
		return
	}
	b := w.NPCs[f.boss]
	if b == nil || b.Dead {
		if b != nil && f.finaleUntil.IsZero() {
			w.icetombRaidLineLocked(in, b.Name, icetombKingLastWords)
		}
		f.done = true
		w.icetombQueenGoneLocked(in)
		w.icetombClearRaidLocked(in)
		w.stepIcetombRallyLocked(in, now)
		return
	}
	w.icetombFindQueenLocked(in, b)
	w.icetombQueenLookLocked(in)
	if !f.started && b.CurrentEnemy == 0 {
		return
	}
	f.started = true
	// Freeze the players eligible for this pull's loot, including those
	// who later fall. A wipe starts a fresh roster.
	if in.raidPull == nil {
		in.raidPull = w.raidOccupantsLocked(in)
	}

	living := w.raidPlayersLocked(b.World, in.id)
	if len(living) == 0 {
		if r.stage >= icetombWalkToSeal && r.stage <= icetombQueenFight {
			w.icetombFailQueenLocked(in, b, "The raid has fallen. The tomb resets.")
		} else {
			w.icetombResetRaidLocked(in, b)
		}
		return
	}
	w.icetombUpdateSwordsLocked(f, living)
	w.icetombGuardsHateAllLocked(in)
	switch r.stage {
	case icetombReturnWest, icetombReturnEast:
		w.icetombArriveAtThroneLocked(in, b, now)
	case icetombShieldWest, icetombShieldEast:
		w.icetombMarchLocked(in, b, now)
	case icetombWalkToSeal, icetombBreakSeal, icetombWalkToQueen, icetombHealGrace, icetombQueenFight:
		w.stepIcetombQueenLocked(in, b, now)
	}
	if f.started {
		w.stepIcetombRaidKitLocked(in, b, now)
	}
}

func (w *World) icetombFindQueenLocked(in *dungeonInst, b *NPC) {
	f := in.icetomb
	if f.raid.queen == 0 {
		if q := w.NPCs[in.scenery["the red queen"]]; q != nil {
			f.raid.queen = q.ServerID
			q.Level, q.HP, q.MaxHP = b.Level, f.config.Raid.QueenHP, f.config.Raid.QueenHP
			q.coldImmune = f.config.Raid.QueenColdImmune
			q.icetombQueenMeleePct = uint8(f.config.Raid.QueenMeleeTakenPct)
		}
	}
}

// The add stays killable but ignores hate from attacks, heals and taunts.
func (w *World) icetombIgnoresThreatLocked(n *NPC) bool {
	if n.Instance == 0 {
		return false
	}
	in := w.dungeons.insts[n.Instance]
	if in == nil || in.icetomb == nil || in.icetomb.raid == nil {
		return false
	}
	r := in.icetomb.raid
	if n.ServerID == r.queen || n.ServerID == in.icetomb.iceBlock {
		return true
	}
	for _, march := range r.marches {
		if n.ServerID == march.id {
			return true
		}
	}
	return false
}

func (w *World) icetombStackedLocked(n *NPC, damage int) int {
	if in, ok := w.icetombBossLocked(n); ok && in.icetomb.raid != nil {
		return damage * (100 + in.icetomb.raid.stacks*icetombStackPercent) / 100
	}
	return damage
}
