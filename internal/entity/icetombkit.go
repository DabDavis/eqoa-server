package entity

import (
	"fmt"
	"log"
	"math"
	"strings"
	"time"
)

// icetombkit.go — Mythic Lord Nagafen's own abilities (mythicnagafen.go) on an Icetomb boss, in an element of the
// recipe's (IcetombEncounter.Kit): a breath along a line, a brand that bursts into a pool, and a rising pulse on every
// player in the arena. Their timings and figures are Nagafen's (the mythic* constants); what the kit chooses is which
// of them the boss has, the resist that checks them, from what share of his hit points his brand begins, and their
// effects. Nagafen's valves, guard and aura stay his island's: the Icetomb's shield phases (icetomb.go) take their
// place. While the boss's ice shield holds he gathers no breath and brands no one (a breath or brand under way is
// dropped, as at Nagafen's gates), and the pulse lands at Nagafen's shielded figure; when the shield breaks his breath
// begins again from its first.
//
// The kit's state is the pull's: a wipe (icetomb.go's no one standing) or his death ends it with its pools. A restart
// that keeps the sessions keeps the Icetomb's phases, not the kit's clocks: they begin again at the next tick of the
// pull, as at a pull.

// IcetombKit is the recipe's choice of abilities ("kit").
type IcetombKit struct {
	Resist        string `json:"resist"`          // the element: FR, CR, LR, AR, PR or DR (shieldResistStat)
	Breath        bool   `json:"breath"`          // a breath along a line (Nagafen's Furnace Breath)
	Brand         bool   `json:"brand"`           // a brand bursting into a pool (his Cinder Brand)
	BrandBelowPct int    `json:"brand_below_pct"` // the brand begins once he is below this share of his hit points; 0 at the pull
	Heat          bool   `json:"heat"`            // a rising pulse on every player (his Rising Heat)
	ResistBrand   bool   `json:"resist_brand"`    // the pool's burns checked against the element (Nagafen's are not)
	ResistHeat    bool   `json:"resist_heat"`     // the pulse checked against the element (Nagafen's is not)
	BreathFX      uint32 `json:"breath_fx,omitempty"`
	BeamFX        uint32 `json:"beam_fx,omitempty"`
	BrandFX       uint32 `json:"brand_fx,omitempty"`
	PoolFX        uint32 `json:"pool_fx,omitempty"`
	MeleeProcFX   uint32 `json:"melee_proc_fx,omitempty"` // visual of the template's built-in proc
}

func (w *World) templateProcVisualLocked(npc *NPC) uint32 {
	if in, ok := w.icetombBossLocked(npc); ok {
		if kit := in.icetomb.config.Kit; kit != nil && kit.MeleeProcFX != 0 {
			return kit.MeleeProcFX
		}
	}
	return templateSpecialFX
}

func (k *IcetombKit) valid() bool {
	r := strings.ToUpper(strings.TrimSpace(k.Resist))
	switch r {
	case "FR", "CR", "LR", "AR", "PR", "DR":
	default:
		return false
	}
	return (k.Breath || k.Brand || k.Heat) && k.BrandBelowPct >= 0 && k.BrandBelowPct <= 100 &&
		(k.Brand || k.BrandBelowPct == 0 && !k.ResistBrand) && (k.Heat || !k.ResistHeat)
}

// stat is the resist the element's damage is checked against.
func (k *IcetombKit) stat() Stat {
	return shieldResistStat(strings.ToUpper(strings.TrimSpace(k.Resist)))
}

// kitWords are an element's names for the abilities and its verb.
type kitWords struct{ breath, brand, pool, heat, verb string }

var kitElementWords = map[string]kitWords{
	"FR": {"Furnace Breath", "Cinder Brand", "cinder pool", "Rising Heat", "burns"},
	"CR": {"Frost Breath", "Rime Brand", "rime pool", "Rising Cold", "freezes"},
}

func (k *IcetombKit) words() kitWords {
	if w, ok := kitElementWords[strings.ToUpper(strings.TrimSpace(k.Resist))]; ok {
		return w
	}
	return kitWords{"Breath", "Brand", "pool", "Rising Pulse", "strikes"}
}

// kitFight is the kit's state on one pull.
type kitFight struct {
	active bool
	pulled time.Time
	walled bool // the shield held at the last tick
	summon icetombSummon

	nextBreath   time.Time
	breathImpact time.Time // when the beam begins; zero: no warning under way
	breathOn     EntityID
	pauseFrom    time.Time // he stands and does not swing: from the beam's aim to its end
	pauseUntil   time.Time
	beam         mythicBeam
	beamSet      bool
	beamHits     int
	beamUntil    time.Time

	brandArmed  bool
	nextBrand   time.Time
	brandImpact time.Time
	brandOn     EntityID
	brandX      float32
	brandY      float32
	brandZ      float32

	nextHeat   time.Time
	heatPulses int
	lastImpact time.Time

	pools []mythicPool
}

// holds reports him standing for his beam now.
func (k *kitFight) holds(now time.Time) bool {
	return !k.pauseFrom.IsZero() && !now.Before(k.pauseFrom) && now.Before(k.pauseUntil)
}

func (k *kitFight) dropBreath() {
	k.breathImpact, k.beamUntil, k.pauseFrom, k.pauseUntil = time.Time{}, time.Time{}, time.Time{}, time.Time{}
	k.breathOn, k.beamSet, k.beamHits = 0, false, 0
}

// icetombKitEndLocked ends the kit's pull: its pools gone from every view. Must be called with the lock held.
func (w *World) icetombKitEndLocked(in *dungeonInst) {
	f := in.icetomb
	if f == nil {
		return
	}
	world := w.dungeons.defs[in.def].World
	w.icetombClearBreathLocked(in)
	for i := range f.kit.pools {
		f.kit.pools[i].clearBoundary(world, in.id)
		w.icetombDropLocked(in, f.kit.pools[i].npc)
	}
	f.kit = kitFight{}
}

func (w *World) icetombKitTellLocked(in *dungeonInst, line string) {
	w.dungeonTellLocked(in.id, w.dungeons.defs[in.def].World, line, mythicWarnRGB)
}

// stepIcetombKitLocked is a tick of the kit on a pull with a living player in it. Must be called with the lock held.
func (w *World) stepIcetombKitLocked(in *dungeonInst, b *NPC, now time.Time) {
	f := in.icetomb
	kit := f.config.Kit
	if kit == nil {
		return
	}
	k := &f.kit
	if !k.active {
		*k = kitFight{active: true, pulled: now}
		if kit.Breath {
			k.nextBreath = now.Add(mythicBreathFirst)
		}
		if kit.Heat {
			k.nextHeat = now.Add(mythicHeatEvery)
		}
		log.Printf("Icetomb: instance %d: %s's %s kit begins", in.id, b.Name, kit.Resist)
	}
	switch {
	case f.walled && !k.walled:
		if !k.breathImpact.IsZero() || !k.beamUntil.IsZero() || !k.brandImpact.IsZero() {
			w.icetombKitTellLocked(in, "The ice shield smothers what "+b.Name+" was gathering.")
		}
		k.dropBreath()
		k.brandImpact, k.brandOn = time.Time{}, 0
	case !f.walled && k.walled:
		if kit.Breath {
			k.nextBreath = now.Add(mythicBreathFirst)
		}
		if k.brandArmed {
			k.nextBrand = now.Add(mythicBrandFirst)
		}
	}
	k.walled = f.walled
	if kit.Brand && !k.brandArmed && (kit.BrandBelowPct == 0 || int64(b.HP)*100 < int64(b.MaxHP)*int64(kit.BrandBelowPct)) {
		k.brandArmed, k.nextBrand = true, now.Add(mythicBrandFirst)
		log.Printf("Icetomb: instance %d: %s's brand armed at %d/%d", in.id, b.Name, b.HP, b.MaxHP)
	}
	if !f.walled {
		if kit.Breath {
			w.icetombBreathStepLocked(in, kit, b, now)
		}
		if kit.Brand && k.brandArmed {
			w.icetombBrandStepLocked(in, kit, b, now)
		}
	}
	if kit.Heat {
		w.icetombHeatStepLocked(in, kit, b, now)
	}
	w.icetombPoolsStepLocked(in, kit, b, now)
}

// icetombKitTaken is what of n a player with resist r takes of the element, when checked.
func icetombKitTaken(n, r int, checked bool) int {
	if !checked {
		return n
	}
	return resolvePlayerElemental(playerElem{d0: n, resist: r}).Taken
}

func (w *World) icetombBreathStepLocked(in *dungeonInst, kit *IcetombKit, b *NPC, now time.Time) {
	k := &in.icetomb.kit
	world := w.dungeons.defs[in.def].World
	words := kit.words()
	if k.breathImpact.IsZero() && k.beamUntil.IsZero() {
		if k.nextBreath.IsZero() || now.Before(k.nextBreath) {
			return
		}
		at, clear := impactClear(now.Add(mythicBreathWarn), k.brandImpact, k.lastImpact, k.nextHeat)
		if !clear {
			k.nextBreath = at.Add(-mythicBreathWarn)
			return
		}
		k.breathImpact, k.breathOn = at, b.CurrentEnemy
		k.pauseFrom, k.pauseUntil = at.Add(-mythicBreathAim), at.Add(mythicBeamFor)
		k.nextBreath = now.Add(mythicBreathEvery)
		who := "the tomb"
		if p := w.Players[k.breathOn]; p != nil {
			who = p.Name
		} else if n := w.NPCs[k.breathOn]; n != nil {
			who = n.Name
		}
		if kit.BreathFX != 0 {
			w.broadcastNPCCastLocked(b, b.ServerID, uint32(mythicBreathWarn/time.Millisecond), kit.BreathFX)
		}
		w.icetombKitTellLocked(in, fmt.Sprintf("%s draws a %s toward %s! Get out of its path!", b.Name, strings.ToLower(words.breath), who))
		log.Printf("Icetomb: instance %d: %s toward %s, its beam in %v", in.id, words.breath, who, mythicBreathWarn)
		return
	}
	if !k.beamSet && !now.Before(k.pauseFrom) {
		k.beamSet = true
		x, z, ok := float32(0), float32(0), false
		for _, id := range []EntityID{k.breathOn, b.CurrentEnemy} {
			if p := w.Players[id]; p != nil && p.World == world && p.Instance == in.id && !p.IsDead() {
				x, z, ok = p.X, p.Z, true
			} else if n := w.NPCs[id]; n != nil && !n.Dead && n.World == world && w.npcInstanceLocked(n) == in.id {
				x, z, ok = n.X, n.Z, true
			}
			if ok {
				break
			}
		}
		if ok && distXZ(x, z, b.X, b.Z) > 0.01 {
			b.Facing = headingTo(x-b.X, z-b.Z)
		}
		b.stopMoving()
		sin, cos := math.Sincos(float64(b.Facing))
		k.beam = mythicBeam{b.X, b.Z, float32(sin), float32(cos)}
		w.icetombKitTellLocked(in, b.Name+" plants his feet and takes aim. Move!")
	}
	if in.icetomb.raid != nil && k.beamSet {
		w.icetombBreathOutlineLocked(in, b, now, mythicBreathReach, mythicBeamHalf)
	}
	start := k.pauseUntil.Add(-mythicBeamFor)
	if now.Before(start) {
		return
	}
	if k.beamUntil.IsZero() {
		k.beamUntil, k.lastImpact, k.breathImpact = k.pauseUntil, now, time.Time{}
		if kit.BeamFX != 0 {
			w.broadcastNPCCastLocked(b, b.ServerID, 0, kit.BeamFX)
		}
	}
	stat := kit.stat()
	for k.beamHits < mythicBeamHits && !now.Before(start.Add(time.Duration(k.beamHits)*mythicBeamEvery)) {
		i := k.beamHits
		k.beamHits++
		share := func(whole int) int { return whole*(i+1)/mythicBeamHits - whole*i/mythicBeamHits }
		line := words.breath + " " + words.verb + " you for %d."
		for _, p := range w.raidPlayersLocked(world, in.id) {
			if k.beam.holds(p.X, p.Z) && (in.icetomb.raid == nil || absf(p.Y-b.Y) <= icetombBreathHeight) {
				w.mythicHurtPlayerLocked(b, p, w.icetombStackedLocked(b, share(icetombKitTaken(mythicBreathFire, p.StatNow(stat), true))), line, now)
			}
		}
		for _, m := range w.raidMercsLocked(world, in.id) {
			if k.beam.holds(m.X, m.Z) && (in.icetomb.raid == nil || absf(m.Y-b.Y) <= icetombBreathHeight) {
				w.mythicHurtMercLocked(b, m, w.icetombStackedLocked(b, share(min(mythicBreathFire, m.MaxHP*mythicBreathMerc/100))), words.breath)
			}
		}
	}
	if !now.Before(k.beamUntil) {
		w.icetombClearBreathLocked(in)
		k.dropBreath()
	}
}

func (w *World) icetombBrandStepLocked(in *dungeonInst, kit *IcetombKit, b *NPC, now time.Time) {
	k := &in.icetomb.kit
	world := w.dungeons.defs[in.def].World
	words := kit.words()
	if !k.brandImpact.IsZero() {
		if p := w.Players[k.brandOn]; p != nil && p.World == world && p.Instance == in.id && !p.IsDead() {
			k.brandX, k.brandY, k.brandZ = p.X, p.Y, p.Z
		}
		if now.Before(k.brandImpact) {
			return
		}
		k.brandOn, k.brandImpact, k.lastImpact = 0, time.Time{}, now
		k.pools = append(k.pools, mythicPool{x: k.brandX, y: k.brandY, z: k.brandZ, until: now.Add(mythicPoolFor),
			nextBurn: now.Add(mythicPoolDelay)})
		w.icetombKitTellLocked(in, "The "+words.brand+" bursts into a "+words.pool+".")
		log.Printf("Icetomb: instance %d: a %s at (%.1f, %.1f, %.1f)", in.id, words.pool, k.brandX, k.brandY, k.brandZ)
		return
	}
	if k.nextBrand.IsZero() || now.Before(k.nextBrand) {
		return
	}
	at, clear := impactClear(now.Add(mythicBrandWarn), k.breathImpact, k.lastImpact, k.nextHeat)
	if !clear {
		k.nextBrand = at.Add(-mythicBrandWarn)
		return
	}
	k.nextBrand = now.Add(mythicBrandEvery)
	var can []*Player
	for _, p := range w.raidPlayersLocked(world, in.id) {
		if p.ServerID != b.CurrentEnemy {
			can = append(can, p)
		}
	}
	if len(can) == 0 {
		return
	}
	p := can[mythicIntn(len(can))]
	k.brandOn, k.brandImpact = p.ServerID, at
	k.brandX, k.brandY, k.brandZ = p.X, p.Y, p.Z
	if kit.BrandFX != 0 {
		w.broadcastNPCCastLocked(b, p.ServerID, uint32(mythicBrandWarn/time.Millisecond), kit.BrandFX)
	}
	for _, q := range w.Players {
		if q.World != world || q.Instance != in.id {
			continue
		}
		if s := w.findSessionByEntityIDLocked(q.ServerID); s != nil {
			if q == p {
				w.sendColoredLocked(s, b.Name+" has branded you, move away from others", mythicWarnRGB)
			} else {
				w.sendColoredLocked(s, fmt.Sprintf("%s bears a %s!", p.Name, words.brand), mythicWarnRGB)
			}
		}
	}
	log.Printf("Icetomb: instance %d: %s on %s", in.id, words.brand, p.Name)
}

func (w *World) icetombPoolsStepLocked(in *dungeonInst, kit *IcetombKit, b *NPC, now time.Time) {
	k := &in.icetomb.kit
	if len(k.pools) == 0 {
		return
	}
	world := w.dungeons.defs[in.def].World
	words, stat := kit.words(), kit.stat()
	line := "The " + words.pool + " " + words.verb + " you for %d."
	kept := k.pools[:0]
	for _, pl := range k.pools {
		if now.Before(pl.until) {
			w.mythicShowBoundaryLocked(world, in.id, &pl, now)
		}
		for !pl.nextBurn.After(now) && pl.nextBurn.Before(pl.until) {
			for _, p := range w.raidPlayersLocked(world, in.id) {
				if distXZ(p.X, p.Z, pl.x, pl.z) <= pl.reach() && math.Abs(float64(p.Y-pl.y)) <= float64(mythicPoolHeight) {
					n := icetombKitTaken(max(1, p.MaxHPNow()*mythicPoolPct/100), p.StatNow(stat), kit.ResistBrand)
					w.mythicHurtPlayerLocked(b, p, w.icetombStackedLocked(b, n), line, now)
				}
			}
			if kit.PoolFX != 0 {
				if n := w.NPCs[pl.npc]; n != nil {
					w.broadcastNPCCastLocked(n, n.ServerID, 0, kit.PoolFX)
				} else if in.icetomb.raid == nil {
					w.broadcastNPCCastLocked(b, b.ServerID, 0, kit.PoolFX)
				}
			}
			pl.nextBurn = pl.nextBurn.Add(mythicPoolEvery)
		}
		if now.Before(pl.until) {
			kept = append(kept, pl)
			continue
		}
		pl.clearBoundary(world, in.id)
		w.icetombDropLocked(in, pl.npc)
	}
	k.pools = kept
}

func (w *World) icetombHeatStepLocked(in *dungeonInst, kit *IcetombKit, b *NPC, now time.Time) {
	k := &in.icetomb.kit
	if k.nextHeat.IsZero() || now.Before(k.nextHeat) {
		return
	}
	for _, at := range []time.Time{k.breathImpact, k.brandImpact, k.lastImpact} {
		if !at.IsZero() {
			if d := now.Sub(at); d < mythicHeatGap && d > -mythicHeatGap {
				k.nextHeat = at.Add(mythicHeatGap)
				return
			}
		}
	}
	pn, mn := MythicHeat(k.heatPulses)
	if in.icetomb.walled {
		pn = pn * mythicHeatValveTarget / mythicHeatTargetDamage
		mn = mn * mythicHeatValveTarget / mythicHeatTargetDamage
	}
	world := w.dungeons.defs[in.def].World
	words, stat := kit.words(), kit.stat()
	line := "The " + words.heat + " " + words.verb + " you for %d."
	for _, p := range w.raidPlayersLocked(world, in.id) {
		w.mythicHurtPlayerLocked(b, p, icetombKitTaken(pn, p.StatNow(stat), kit.ResistHeat), line, now)
	}
	for _, m := range w.raidMercsLocked(world, in.id) {
		w.mythicHurtMercLocked(b, m, mn, words.heat)
	}
	k.heatPulses++
	k.nextHeat = now.Add(mythicHeatEvery)
	log.Printf("Icetomb: instance %d: %s %d / %d (%v in)", in.id, words.heat, pn, mn, now.Sub(k.pulled).Round(time.Second))
}
