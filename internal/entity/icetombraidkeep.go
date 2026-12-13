package entity

import (
	"maps"
	"time"
)

type keptIcetombRaider struct {
	NPC    KeptNPC            `json:"npc"`
	Combat *keptDungeonCombat `json:"combat,omitempty"`
	Route  int                `json:"route,omitempty"`
	Next   int                `json:"next,omitempty"`
	EndsAt time.Time          `json:"ends_at,omitzero"`
}

type keptIcetombMark struct {
	Target keptDungeonRef
	At     [3]float32
}

type keptIcetombHeal struct {
	Caster          keptDungeonRef
	SpellID         int
	Name            string
	Amount, Ticks   int
	Until, NextTick time.Time
}

type keptIcetombHazards struct {
	Pulled, NextBreath, BreathImpact, BeamUntil, PauseFrom, PauseUntil time.Time
	BreathOn                                                           keptDungeonRef
	Beam                                                               [4]float32
	BeamSet                                                            bool
	BeamHits                                                           int
	PointedBreath                                                      bool `json:",omitempty"`
	BrandArmed                                                         bool
	NextBrand, BrandImpact, LastImpact                                 time.Time
	Marks                                                              []keptIcetombMark
	Pools                                                              []keptMythicPool
}

type keptIcetombRaid struct {
	Stage          icetombRaidPhase       `json:"stage"`
	Stacks         int                    `json:"stacks"`
	Waves          int                    `json:"waves"`
	Procs          [icetombRooms]int      `json:"procs,omitzero"` // older keeps recorded one count per sword
	ShieldHP       int                    `json:"shield_hp,omitempty"`
	NextMarchAt    time.Time              `json:"next_march_at,omitzero"`
	NextMarchRoute int                    `json:"next_march_route,omitempty"`
	Marches        []keptIcetombRaider    `json:"marches,omitempty"`
	MarchEnds      time.Time              `json:"march_ends,omitzero"`  // legacy common altar time
	MarchSpawn     [4]time.Time           `json:"march_spawn,omitzero"` // legacy spawn time by route
	Claimed        map[uint32]icetombRoom `json:"claimed,omitempty"`
	Walkers        [4]*keptIcetombRaider  `json:"walkers,omitzero"` // legacy one walker per route
	Corners        []keptIcetombRaider    `json:"corners,omitempty"`
	Hazards        *keptIcetombHazards    `json:"hazards,omitempty"`
	QueenHeals     []keptIcetombHeal      `json:"queen_heals,omitempty"`
	QueenHP        int                    `json:"queen_hp,omitempty"`
	At             time.Time              `json:"at,omitzero"`
	RouteNext      int                    `json:"route_next,omitempty"`
	TankChar       uint32                 `json:"tank_char,omitempty"`
}

func (w *World) keepIcetombRaidLocked(f *icetombFight, now time.Time) *keptIcetombRaid {
	r := f.raid
	k := &keptIcetombRaid{Stage: r.stage, Stacks: r.stacks, Waves: r.waves, Claimed: maps.Clone(r.claimed),
		At: r.at, RouteNext: r.routeNext, NextMarchAt: r.nextMarchAt, NextMarchRoute: r.nextMarchRoute}
	if block := w.NPCs[f.iceBlock]; block != nil {
		k.ShieldHP = block.HP
	}
	if q := w.NPCs[r.queen]; q != nil {
		k.QueenHP = q.HP
		if r.queenHealing() {
			for _, e := range q.Effects {
				if e.HPTick > 0 && now.Before(e.Until) {
					k.QueenHeals = append(k.QueenHeals, keptIcetombHeal{w.keepDungeonRefLocked(e.Caster),
						e.SpellID, e.Name, e.HPTick, e.Ticks, e.Until, e.NextTick})
				}
			}
		}
	}
	if p := w.Players[r.tank]; p != nil {
		k.TankChar = p.CharServerID
	}
	for _, m := range r.marches {
		if n := w.NPCs[m.id]; n != nil && !n.Dead {
			if a, ok := w.keptStateLocked(n, now, true); ok {
				k.Marches = append(k.Marches, keptIcetombRaider{NPC: a, Route: m.route, Next: m.next, EndsAt: m.endsAt})
			}
		}
	}
	for _, id := range r.adds {
		if n := w.NPCs[id]; n != nil && !n.Dead && n.Name == "Icetomb Corner Guard" {
			if a, ok := w.keptStateLocked(n, now, true); ok {
				k.Corners = append(k.Corners, keptIcetombRaider{NPC: a, Combat: w.keepDungeonCombatLocked(n)})
			}
		}
	}
	if h := &f.kit; h.active {
		kept := &keptIcetombHazards{Pulled: h.pulled, NextBreath: h.nextBreath, BreathImpact: h.breathImpact,
			BeamUntil: h.beamUntil, PauseFrom: h.pauseFrom, PauseUntil: h.pauseUntil, BreathOn: w.keepDungeonRefLocked(h.breathOn),
			Beam: keepMythicBeam(h.beam), BeamSet: h.beamSet, BeamHits: h.beamHits,
			PointedBreath: r.breathTarget != 0, BrandArmed: h.brandArmed,
			NextBrand: h.nextBrand, BrandImpact: h.brandImpact, LastImpact: h.lastImpact}
		for _, mark := range r.marks {
			kept.Marks = append(kept.Marks, keptIcetombMark{w.keepDungeonRefLocked(mark.id), [3]float32{mark.x, mark.y, mark.z}})
		}
		for _, pool := range h.pools {
			kept.Pools = append(kept.Pools, keptMythicPool{pool.npc, [3]float32{pool.x, pool.y, pool.z}, pool.until, pool.nextBurn})
		}
		k.Hazards = kept
	}
	return k
}

func (w *World) resumeIcetombRaidLocked(in *dungeonInst, state *keptIcetomb, ids map[EntityID]EntityID, pause time.Duration) {
	f, r := in.icetomb, in.icetomb.raid
	b := w.NPCs[f.boss]
	w.icetombFindQueenLocked(in, b)
	k := state.Raid
	if k == nil {
		// A kept copy from the prototype has no paired relic or wave state.
		w.icetombResetRaidLocked(in, b)
		return
	}
	r.stage, r.stacks, r.waves, r.claimed = k.Stage, min(icetombMaxStacks, max(0, k.Stacks)), k.Waves, k.Claimed
	r.routeNext = k.RouteNext
	if !k.At.IsZero() {
		r.at = k.At.Add(pause)
	}
	if !state.HomeBy.IsZero() {
		f.homeBy = state.HomeBy.Add(pause)
	}
	for _, p := range w.raidPlayersLocked(b.World, in.id) {
		if p.CharServerID == k.TankChar {
			r.tank = p.ServerID
		}
	}
	if r.stage >= icetombShieldWest {
		w.openIcetombDoorLocked(in, icetombWest)
	}
	if r.stage >= icetombShieldEast {
		w.openIcetombDoorLocked(in, icetombEast)
	}
	if r.stage >= icetombWalkToQueen {
		w.icetombBreakRampLocked(in)
	}
	if r.shielded() {
		w.showIcetombIceBlockLocked(in, b)
		if block := w.NPCs[f.iceBlock]; block != nil {
			remaining := k.ShieldHP
			if remaining == 0 {
				remaining = block.MaxHP - 100*(k.Procs[icetombWest]+k.Procs[icetombEast])
			}
			block.HP = min(block.MaxHP, max(1, remaining))
		}
		marches, nextAt, nextRoute := k.Marches, k.NextMarchAt, k.NextMarchRoute
		if nextAt.IsZero() {
			// Continue the old wave from its next pending route, or start a new circuit.
			for route, at := range k.MarchSpawn {
				if !at.IsZero() && (nextAt.IsZero() || at.Before(nextAt)) {
					nextAt, nextRoute = at, route
				}
			}
			for route, a := range k.Walkers {
				if a != nil {
					march := *a
					march.Route = route
					marches = append(marches, march)
				}
			}
		}
		if !nextAt.IsZero() {
			r.nextMarchAt = nextAt.Add(pause)
		}
		r.nextMarchRoute = nextRoute
		for _, a := range marches {
			n := w.icetombSpawnSacrificeLocked(in, a.Route)
			w.restoreDungeonNPCLocked(n, &a.NPC, nil, true, &NPCsRestored{})
			endsAt := a.EndsAt
			if endsAt.IsZero() {
				endsAt = k.MarchEnds
			}
			if !endsAt.IsZero() {
				endsAt = endsAt.Add(pause)
			}
			r.marches = append(r.marches, icetombMarch{id: n.ServerID, route: a.Route, next: a.Next, endsAt: endsAt})
		}
	}
	for _, a := range k.Corners {
		p := [3]float32(a.NPC.Spawn[:3])
		n := w.icetombCornerSpawnLocked(in, p)
		w.restoreDungeonNPCLocked(n, &a.NPC, a.Combat, true, &NPCsRestored{})
		if a.Combat != nil {
			w.restoreDungeonTemplateLocked(n, a.Combat.Fight, ids, pause)
			w.resumeDungeonPullLocked(keptDungeonPull{n.ServerID, a.NPC.Home, a.Combat}, ids, pause)
		}
	}
	if q := w.NPCs[r.queen]; q != nil && r.stage >= icetombHealGrace && r.stage <= icetombQueenFight {
		q.HP = min(q.MaxHP, k.QueenHP)
		q.Dead = q.HP <= 0
		for _, heal := range k.QueenHeals {
			e := &ActiveEffect{Caster: w.dungeonRefLocked(heal.Caster, ids), SpellID: heal.SpellID, Name: heal.Name,
				HPTick: heal.Amount, Ticks: heal.Ticks, Until: heal.Until.Add(pause), NextTick: heal.NextTick.Add(pause)}
			q.Effects = append(q.Effects, e)
		}
		if len(q.Effects) != 0 {
			if w.affected == nil {
				w.affected = make(map[EntityID]*NPC)
			}
			w.affected[q.ServerID] = q
		}
		w.wakeNPCLocked(q)
		if r.stage == icetombQueenFight {
			b.castsAt, b.CurrentEnemy = q.ServerID, q.ServerID
			w.wakeNPCLocked(b)
		}
	}
	if k.Hazards != nil {
		w.resumeIcetombHazardsLocked(in, b, k.Hazards, ids, pause)
	}
}

func (w *World) resumeIcetombHazardsLocked(in *dungeonInst, b *NPC, k *keptIcetombHazards, ids map[EntityID]EntityID, pause time.Duration) {
	f := in.icetomb
	h := &f.kit
	h.active, h.pulled = true, k.Pulled
	h.nextBreath, h.breathImpact, h.beamUntil = k.NextBreath, k.BreathImpact, k.BeamUntil
	h.pauseFrom, h.pauseUntil, h.breathOn = k.PauseFrom, k.PauseUntil, w.dungeonRefLocked(k.BreathOn, ids)
	h.beam, h.beamSet, h.beamHits = restoreMythicBeam(k.Beam), k.BeamSet, k.BeamHits
	h.brandArmed, h.nextBrand, h.brandImpact, h.lastImpact = k.BrandArmed, k.NextBrand, k.BrandImpact, k.LastImpact
	shiftDungeonTimes(pause, &h.pulled, &h.nextBreath, &h.breathImpact, &h.beamUntil, &h.pauseFrom, &h.pauseUntil,
		&h.nextBrand, &h.brandImpact, &h.lastImpact)
	for _, mark := range k.Marks {
		id := w.dungeonRefLocked(mark.Target, ids)
		f.raid.marks = append(f.raid.marks, icetombMark{id, mark.At[0], mark.At[1], mark.At[2]})
	}
	for _, pool := range k.Pools {
		n := w.icetombRaidSpawnLocked(in, "Rime Pool", pool.At, 0, 1, 1, true)
		n.NoSelect = true
		h.pools = append(h.pools, mythicPool{cold: true, npc: n.ServerID, x: n.X, y: n.Y, z: n.Z,
			until: pool.Until.Add(pause), nextBurn: pool.NextBurn.Add(pause)})
	}
	if k.BeamSet && (k.PointedBreath || f.raid.stage == icetombFinal) {
		w.icetombBreathTargetLocked(in, b, h.beam)
	} else {
		// Older checkpoints can contain the standard breath in the first two phases.
		h.dropBreath()
	}
}
