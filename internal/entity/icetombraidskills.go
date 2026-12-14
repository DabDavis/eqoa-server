package entity

import (
	"math"
	"time"

	"github.com/eqoa/server/internal/database"
)

const (
	icetombRaidAoEStartPct  = 95
	icetombKiteLimit        = 5 * time.Second
	icetombSummonCooldown   = 5 * time.Second
	icetombFinalBreathEvery = 20 * time.Second
	icetombFinalBreathWarn  = 2 * time.Second
	icetombFinalBreathFor   = 2 * time.Second
	icetombFinalBreathReach = float32(39)
	icetombFinalBreathHalf  = float32(7)
	icetombBreathHeight     = float32(5)
	// icetombMarkPoolRadius is a rime mark's pool: 10% inside Nagafen's
	// (jibrish, 2026-12-11: "aoe circles slightly smaller for the targeted
	// AoE, about 10%"); the client's outline is sent the same reach.
	icetombMarkPoolRadius = mythicPoolRadius * 9 / 10
)

const icetombCornerName = "Icetomb Corner Guard"

type icetombMark struct {
	id      EntityID
	x, y, z float32
}

func (w *World) icetombCornerWaveLocked(in *dungeonInst, b *NPC, pct int, now time.Time) {
	eligible := w.raidPlayersLocked(b.World, in.id)
	for _, point := range in.icetomb.config.Raid.Corners {
		n := w.icetombCornerSpawnLocked(in, point)
		// It charges the nearest player first, then everyone else.
		var foe *Player
		best := float32(math.MaxFloat32)
		for _, p := range eligible {
			if d := dist3(p.X, p.Y, p.Z, n.X, n.Y, n.Z); d < best {
				foe, best = p, d
			}
		}
		if foe != nil {
			w.addThreatLocked(n, foe.ServerID, 2)
		}
		w.icetombGuardHatesAllLocked(in, n)
		n.chaseStepDT(now)
	}
	switch pct {
	case 60:
		w.icetombKitTellLocked(in, "Four corner guards charge into the tomb!")
	case 3:
		w.icetombKitTellLocked(in, b.Name+" calls his last guards for the final push!")
	default:
		w.icetombKitTellLocked(in, "Four more corner guards descend on the raid!")
	}
}

// icetombGuardHatesAllLocked gives a corner guard a point of hate for every
// living player and mercenary of the raid that it has none for, so it fights
// on through the whole raid instead of going back to its corner when its
// first foe dies (jibrish, 2026-12-11: "they need to attack everyone till
// dead"). Each tick tops it up for the raised and the late.
func (w *World) icetombGuardHatesAllLocked(in *dungeonInst, n *NPC) {
	for _, p := range w.raidPlayersLocked(n.World, in.id) {
		if _, ok := n.Threats[p.ServerID]; !ok {
			w.addThreatLocked(n, p.ServerID, 1)
		}
	}
	for _, m := range w.raidMercsLocked(n.World, in.id) {
		if _, ok := n.Threats[m.ServerID]; !ok {
			w.addThreatLocked(n, m.ServerID, 1)
		}
	}
}

func (w *World) icetombGuardsHateAllLocked(in *dungeonInst) {
	for _, id := range in.icetomb.raid.adds {
		if n := w.NPCs[id]; n != nil && !n.Dead && n.HP > 0 && n.Instance == in.id && n.Name == icetombCornerName {
			w.icetombGuardHatesAllLocked(in, n)
		}
	}
}

func (w *World) icetombCornerSpawnLocked(in *dungeonInst, point [3]float32) *NPC {
	f := in.icetomb
	n := w.icetombRaidSpawnLocked(in, icetombCornerName, point, f.config.Raid.CornerModel, 1, icetombCornerHP, false)
	n.EventAggro = true
	n.tmpl = &ClassTemplate{ClassTemplate: database.ClassTemplate{
		Name: icetombCornerName, Class: 0, HPPct: 100, TakenPct: 100,
		MeleePct: f.config.Raid.CornerMeleePct * icetombCornerDamagePermille / 1000,
		Special:  "Critical Hit", SpecialFixed: icetombCornerCrit,
		SpecialEvery: 20, SpecialFirst: 20,
	}}
	f.raid.adds = append(f.raid.adds, n.ServerID)
	return n
}

func (w *World) icetombPlayerTankLocked(b *NPC) EntityID {
	if p := w.Players[b.CurrentEnemy]; p != nil && w.npcSharesLocked(b, p) && !p.IsDead() {
		return p.ServerID
	}
	if n := w.NPCs[b.CurrentEnemy]; n != nil && !n.Dead && w.npcsShareLocked(b, n) {
		if p := w.Players[n.Owner]; p != nil && w.npcSharesLocked(b, p) && !p.IsDead() {
			return p.ServerID
		}
	}
	var tank EntityID
	var top int64
	for id, hate := range b.Threats {
		if p := w.Players[id]; p != nil && !p.IsDead() && !p.visitsRaid(b.Instance) && w.npcSharesLocked(b, p) &&
			(hate > top || hate == top && tank != 0 && id < tank) {
			tank, top = id, hate
		}
	}
	return tank
}

func icetombMarkTargets(players []*Player, tank EntityID, count int, roll func(int) int) []*Player {
	can := make([]*Player, 0, len(players))
	for _, p := range players {
		if p.ServerID != tank {
			can = append(can, p)
		}
	}
	count = min(count, len(can))
	for i := range count {
		j := i + roll(len(can)-i)
		can[i], can[j] = can[j], can[i]
	}
	return can[:count]
}

func (w *World) stepIcetombRaidKitLocked(in *dungeonInst, b *NPC, now time.Time) {
	f, r, k := in.icetomb, in.icetomb.raid, &in.icetomb.kit
	kit := f.config.Kit
	if kit == nil {
		return
	}
	if !k.active {
		k.active, k.pulled = true, now
		k.nextBreath = now.Add(mythicBreathFirst)
	}
	aoeActive := b.HP <= icetombHP(b, icetombRaidAoEStartPct)
	if aoeActive {
		switch r.stage {
		case icetombOpening, icetombBetween:
			if kit.Breath {
				w.icetombFinalBreathLocked(in, b, now)
			}
		case icetombFinal:
			w.icetombFinalBreathLocked(in, b, now)
		}
		if kit.Brand && !k.brandArmed {
			k.brandArmed, k.nextBrand = true, now.Add(mythicBrandFirst)
		}
	}
	canMark := aoeActive && (r.stage == icetombOpening || r.stage == icetombBetween || r.stage >= icetombWalkToSeal)
	w.icetombRaidMarkStepLocked(in, b, canMark, now)
	w.icetombPoolsStepLocked(in, kit, b, now)
	w.icetombSummonLocked(in, b, now)
}

// Track the current chase by character so it survives a keep restart.
// The cooldown belongs to the King even when his target changes.
type icetombSummon struct {
	TargetChar uint32    `json:"target_char,omitempty"`
	Since      time.Time `json:"since,omitzero"`
	Ready      time.Time `json:"ready,omitzero"`
}

func (w *World) icetombSummonLocked(in *dungeonInst, b *NPC, now time.Time) {
	f := in.icetomb
	s := &f.kit.summon
	p := w.Players[b.CurrentEnemy]
	if f.raid.immune() || f.kit.holds(now) || p == nil || p.World != b.World || p.Instance != in.id ||
		p.visitsRaid(in.id) || p.IsDead() || p.respawnPending() || inMeleeReach(b, p.X, p.Y, p.Z) || w.travelDueLocked(p) {
		s.TargetChar, s.Since = 0, time.Time{}
		return
	}
	sess := w.findSessionByEntityIDLocked(p.ServerID)
	if sess == nil || sess.StateChannelsHeld() {
		s.TargetChar, s.Since = 0, time.Time{}
		return
	}
	if s.TargetChar != p.CharServerID || s.Since.IsZero() {
		s.TargetChar, s.Since = p.CharServerID, now
		return
	}
	if now.Sub(s.Since) <= icetombKiteLimit || now.Before(s.Ready) {
		return
	}
	// Use his own footing. An offset landing by the stairs can be on another level.
	w.gates.due = append(w.gates.due, GateTravel{Sess: sess, P: p, Spell: b.Name + "'s summon",
		To: GateSpot{World: b.World, X: b.X, Y: b.Y, Z: b.Z, Place: "beside " + b.Name}})
	w.sendColoredLocked(sess, b.Name+" summons you to his side!", duelOrange)
	*s = icetombSummon{Ready: now.Add(icetombSummonCooldown)}
}

func (w *World) icetombRaidMarkStepLocked(in *dungeonInst, b *NPC, canMark bool, now time.Time) {
	f, r, k := in.icetomb, in.icetomb.raid, &in.icetomb.kit
	kit := f.config.Kit
	if !k.brandImpact.IsZero() {
		for i := range r.marks {
			m := &r.marks[i]
			if p := w.Players[m.id]; p != nil && p.World == b.World && p.Instance == in.id && !p.IsDead() {
				m.x, m.y, m.z = p.X, p.Y, p.Z
			}
			if !now.Before(k.brandImpact) {
				n := w.icetombRaidSpawnLocked(in, "Rime Pool", [3]float32{m.x, m.y, m.z}, 0, 1, 1, true)
				n.NoSelect = true
				k.pools = append(k.pools, mythicPool{x: m.x, y: m.y, z: m.z, npc: n.ServerID, cold: true, radius: icetombMarkPoolRadius,
					until: now.Add(mythicPoolFor), nextBurn: now.Add(mythicPoolDelay)})
			}
		}
		if !now.Before(k.brandImpact) {
			r.marks, k.brandImpact, k.lastImpact = nil, time.Time{}, now
			w.icetombKitTellLocked(in, "The rime marks burst into pools of ice!")
		}
		return
	}
	if !canMark || !k.brandArmed || now.Before(k.nextBrand) {
		return
	}
	count, tank := 2, w.icetombPlayerTankLocked(b)
	if r.stage == icetombOpening {
		count = 1
	} else if r.stage == icetombFinal {
		count = 4
	} else if r.stage >= icetombWalkToSeal {
		tank = r.tank
	}
	k.nextBrand = now.Add(mythicBrandEvery)
	for _, p := range icetombMarkTargets(w.raidPlayersLocked(b.World, in.id), tank, count, mythicIntn) {
		r.marks = append(r.marks, icetombMark{p.ServerID, p.X, p.Y, p.Z})
		if kit.BrandFX != 0 {
			w.broadcastNPCCastLocked(b, p.ServerID, uint32(mythicBrandWarn/time.Millisecond), kit.BrandFX)
		}
		if sess := w.findSessionByEntityIDLocked(p.ServerID); sess != nil {
			w.sendColoredLocked(sess, "The King has marked you with rime. Move away from the raid!", mythicWarnRGB)
		}
	}
	if len(r.marks) != 0 {
		k.brandImpact = now.Add(mythicBrandWarn)
		w.icetombKitTellLocked(in, "Rime marks the chosen heroes. Give them room!")
	}
}

func (w *World) icetombFinalBreathLocked(in *dungeonInst, b *NPC, now time.Time) {
	f, k := in.icetomb, &in.icetomb.kit
	if !k.beamSet {
		if now.Before(k.nextBreath) {
			return
		}
		if p := w.Players[w.icetombPlayerTankLocked(b)]; p != nil && distXZ(p.X, p.Z, b.X, b.Z) > 0.01 {
			b.Facing = headingTo(p.X-b.X, p.Z-b.Z)
		}
		w.icetombStopKingLocked(f, b, now)
		sin, cos := math.Sincos(float64(b.Facing))
		k.beam, k.beamSet = mythicBeam{b.X, b.Z, float32(sin), float32(cos)}, true
		k.pauseFrom, k.breathImpact = now, now.Add(icetombFinalBreathWarn)
		k.pauseUntil = k.breathImpact.Add(icetombFinalBreathFor)
		k.nextBreath = now.Add(icetombFinalBreathEvery)
		w.icetombBreathTargetLocked(in, b, k.beam)
		w.icetombActionLocked(in, b, ActionPoint)
		w.icetombBreathOutlineLocked(in, b, now, icetombFinalBreathReach, icetombFinalBreathHalf)
		w.icetombKitTellLocked(in, b.Name+" points before unleashing an ice breath. Move out of his path!")
		return
	}
	w.icetombBreathOutlineLocked(in, b, now, icetombFinalBreathReach, icetombFinalBreathHalf)
	if now.Before(k.pauseFrom.Add(icetombFinalBreathWarn)) {
		return
	}
	start := k.pauseFrom.Add(icetombFinalBreathWarn)
	if !k.breathImpact.IsZero() {
		k.breathImpact, k.lastImpact = time.Time{}, now
		w.broadcastNPCCastLocked(b, f.raid.breathTarget, 0, f.config.Raid.FinalBreathFX)
	}
	for k.beamHits < int(icetombFinalBreathFor/mythicBeamEvery) && !now.Before(start.Add(time.Duration(k.beamHits)*mythicBeamEvery)) {
		k.beamHits++
		base := f.config.Raid.FinalBreathBase * int(mythicBeamEvery/time.Millisecond) / 1000
		for _, p := range w.raidPlayersLocked(b.World, in.id) {
			if k.beam.contains(p.X, p.Z, icetombFinalBreathReach, icetombFinalBreathHalf) && absf(p.Y-b.Y) <= icetombBreathHeight {
				n := icetombKitTaken(base, p.StatNow(StatCR), true)
				w.mythicHurtPlayerLocked(b, p, w.icetombStackedLocked(b, n), "The King's ice breath freezes you for %d.", now)
			}
		}
		for _, m := range w.raidMercsLocked(b.World, in.id) {
			if k.beam.contains(m.X, m.Z, icetombFinalBreathReach, icetombFinalBreathHalf) && absf(m.Y-b.Y) <= icetombBreathHeight {
				n, _ := m.petElementalHit(StatCR, base, now, 1)
				w.mythicHurtMercLocked(b, m, w.icetombStackedLocked(b, n), "ice breath")
			}
		}
	}
	if !now.Before(k.pauseUntil) {
		w.icetombClearBreathLocked(in)
		k.dropBreath()
	}
}

func (w *World) icetombActionLocked(in *dungeonInst, n *NPC, action byte) {
	for _, p := range w.raidPlayersLocked(n.World, in.id) {
		if s := w.findSessionByEntityIDLocked(p.ServerID); s != nil {
			if id := w.objectIDForEntityLocked(s, n.ServerID); id != 0 {
				w.sendEntityAction(s, id, action)
			}
		}
	}
}
