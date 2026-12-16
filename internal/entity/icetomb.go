package entity

import (
	"fmt"
	"strings"
	"time"

	"github.com/eqoa/server/internal/session"
)

// IcetombEncounter configures the test arena's boss, interactable chest
// templates, relic item pattern and pulse. The geometry comes from the arena.
type IcetombEncounter struct {
	Raid         *IcetombRaid `json:"raid,omitempty"`
	Boss         string       `json:"boss"`
	King         *IcetombKing `json:"king,omitempty"`
	Chests       [2]string    `json:"chests"`
	Relic        int          `json:"relic"`
	PulsePercent int          `json:"pulse_percent"`
	PulseSeconds int          `json:"pulse_seconds"`
	ShieldFX     uint32       `json:"shield_fx,omitempty"`
	SealModel    uint32       `json:"seal_model,omitempty"`
	ShatterFX    uint32       `json:"shatter_fx,omitempty"`
	// FirstShieldSeconds previews the 70% shield with a timed thaw and no relics.
	FirstShieldSeconds int32   `json:"first_shield_seconds,omitempty"`
	IceBlockModel      uint32  `json:"ice_block_model,omitempty"`
	IceBlockScale      float32 `json:"ice_block_scale,omitempty"`
	// Kit is the boss's own abilities (icetombkit.go), nil for none.
	Kit *IcetombKit `json:"kit,omitempty"`
}

func (c *IcetombEncounter) Valid() bool {
	if strings.TrimSpace(c.Boss) == "" || c.King != nil && !c.King.valid() || c.Kit != nil && !c.Kit.valid() {
		return false
	}
	if c.Raid != nil {
		return c.King != nil && c.Kit != nil && c.Kit.stat() == StatCR && c.Relic == 0 &&
			c.FirstShieldSeconds == 0 && c.IceBlockModel != 0 && c.IceBlockScale > 0 &&
			c.SealModel != 0 && c.ShatterFX != 0 && c.Raid.valid()
	}
	if c.FirstShieldSeconds < 0 ||
		(c.IceBlockModel != 0) != (c.IceBlockScale > 0) || c.IceBlockScale < 0 ||
		c.FirstShieldSeconds == 0 && c.IceBlockModel != 0 {
		return false
	}
	if c.Relic == 0 {
		return c.King != nil && c.Chests == [2]string{} && c.PulsePercent == 0 && c.PulseSeconds == 0 &&
			(c.ShieldFX == 0 || c.FirstShieldSeconds > 0) && c.SealModel == 0 && c.ShatterFX == 0
	}
	return c.FirstShieldSeconds == 0 && strings.TrimSpace(c.Chests[0]) != "" &&
		strings.TrimSpace(c.Chests[1]) != "" && !strings.EqualFold(c.Chests[0], c.Chests[1]) &&
		!strings.EqualFold(c.Boss, c.Chests[0]) && !strings.EqualFold(c.Boss, c.Chests[1]) &&
		c.Relic > 0 && c.PulsePercent > 0 && c.PulsePercent <= 100 && c.PulseSeconds > 0
}

type icetombFight struct {
	finaleUntil time.Time
	rally       *icetombRally
	casualties  map[uint32]uint32
	icetombResonance
	raid      *icetombRaidFight
	config    IcetombEncounter
	boss      EntityID
	chests    [icetombRooms]EntityID
	blockers  [icetombRooms]EntityID
	seals     [icetombRooms]EntityID
	relic     int              // exact character inventory row fitted by the handler
	owner     *session.Session // used to notify the handler even after an instance exit
	returning bool             // no new claim until the old inventory row is retired
	pulseAt   time.Time
	homeBy    time.Time // deadline for the 70% run
	thawAt    time.Time // preview shield ends this long after arrival
	iceBlock  EntityID
	started   bool
	serial    uint64
	phases    bool
	done      bool
	kit       kitFight // the kit's pull (icetombkit.go)
}

type keptIcetomb struct {
	Raid     *keptIcetombRaid   `json:"raid,omitempty"`
	Summon   icetombSummon      `json:"summon,omitzero"`
	Room     icetombRoom        `json:"room"`
	Walled   bool               `json:"walled"`
	Cracks   int                `json:"cracks"`
	Started  bool               `json:"started"`
	PulseAt  time.Time          `json:"pulse_at,omitzero"`
	HomeBy   time.Time          `json:"home_by,omitzero"`
	ThawAt   time.Time          `json:"thaw_at,omitzero"`
	King     *KeptNPC           `json:"king,omitempty"`
	Combat   *keptDungeonCombat `json:"king_combat,omitempty"`
	Defeated bool               `json:"king_defeated,omitempty"`
}

func (w *World) keepIcetombLocked(f *icetombFight, now time.Time) *keptIcetomb {
	if f == nil {
		return nil
	}
	state := &keptIcetomb{Room: f.room, Walled: f.walled, Cracks: f.cracks, Started: f.started, PulseAt: f.pulseAt,
		HomeBy: f.homeBy, ThawAt: f.thawAt}
	if f.raid != nil {
		state.Raid = w.keepIcetombRaidLocked(f, now)
		state.Summon = f.kit.summon
	}
	if f.config.King != nil {
		if n := w.NPCs[f.boss]; n != nil && !n.Dead && n.HP > 0 {
			if kept, ok := w.keptStateLocked(n, now, true); ok {
				state.King, state.Combat = &kept, w.keepDungeonCombatLocked(n)
			}
		} else {
			state.Defeated = true
		}
	}
	return state
}

// Restore the body and its ID mapping before clients' views are restored.
func (w *World) restoreIcetombBodyLocked(in *dungeonInst, state *keptIcetomb, ids map[EntityID]EntityID) {
	config := w.dungeons.defs[in.def].Icetomb
	if config == nil {
		return
	}
	if config.King != nil && state != nil && state.Defeated {
		in.icetomb = &icetombFight{config: *config, done: true}
		return
	}
	w.openIcetombLocked(in, config)
	f := in.icetomb
	if f != nil && config.King != nil && state != nil && state.King != nil {
		n := w.NPCs[f.boss]
		ids[EntityID(state.King.ID)] = n.ServerID
		w.restoreDungeonNPCLocked(n, state.King, state.Combat, true, &NPCsRestored{})
	}
}

func (w *World) resumeIcetombLocked(in *dungeonInst, state *keptIcetomb, ids map[EntityID]EntityID, pause time.Duration) {
	f := in.icetomb
	if f == nil || f.done || state == nil {
		return
	}
	if state.King != nil && state.Combat != nil {
		w.resumeDungeonPullLocked(keptDungeonPull{f.boss, state.King.Home, state.Combat}, ids, pause)
	}
	f.started = state.Started
	if f.raid != nil {
		f.kit.summon = state.Summon
		shiftDungeonTimes(pause, &f.kit.summon.Since, &f.kit.summon.Ready)
		w.resumeIcetombRaidLocked(in, state, ids, pause)
		// Repair an old empty instance saved at full health with a spent
		// shield. A populated raid can still have a breath in flight even
		// after its last threat died.
		if b := w.NPCs[f.boss]; state.Combat == nil && b != nil && b.HP == b.MaxHP &&
			(f.raid.stage == icetombBetween || f.raid.stage == icetombFinal) && len(w.raidOccupantsLocked(in)) == 0 {
			w.icetombResetRaidLocked(in, b)
		}
		return
	}
	if f.config.FirstShieldSeconds > 0 {
		switch {
		case state.Walled && !state.HomeBy.IsZero():
			f.walled, f.homeBy = true, state.HomeBy.Add(pause)
		case state.Walled && !state.ThawAt.IsZero():
			f.walled, f.thawAt = true, state.ThawAt.Add(pause)
			w.showIcetombIceBlockLocked(in, w.NPCs[f.boss])
		case state.Room == icetombRooms:
			f.room = icetombRooms
		}
		return
	}
	if !f.phases || state.Room > icetombRooms || state.Walled && state.Room == icetombRooms {
		return
	}
	f.icetombResonance = icetombResonance{room: state.Room, walled: state.Walled, cracks: state.Cracks}
	f.started, f.pulseAt = state.Started, state.PulseAt.Add(pause)
	// The old bearer gets their original gear on resume. Only the current
	// phase's chest can issue the replacement, with its damage still counted.
	for room := range f.blockers {
		if f.doorBroken(icetombRoom(room)) {
			w.openIcetombDoorLocked(in, icetombRoom(room))
		}
	}
}

// IcetombClaim reserves one chest while the item handler equips its relic.
type IcetombClaim struct {
	Item    IcetombRelicItem
	Pattern int
	Raid    bool
	room    icetombRoom
	inst    uint32
	char    uint32
	serial  uint64
}

// OnIcetombRelicReturn receives the exact inventory row to retire when a
// bearer loses a relic. The handler runs outside the World lock.
func (w *World) OnIcetombRelicReturn(fn func(*session.Session, uint32, int) bool) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.icetombRelicReturn = fn
}

func (w *World) openIcetombLocked(in *dungeonInst, config *IcetombEncounter) {
	if in.icetomb != nil {
		return
	}
	f := &icetombFight{config: *config}
	for _, id := range in.npcs {
		if n := w.NPCs[id]; n != nil {
			switch {
			case config.King == nil && strings.EqualFold(n.Name, config.Boss) && dungeonKillable(n):
				f.boss = id
			case strings.EqualFold(n.Name, config.Chests[0]) && n.NPCType&0x80 != 0:
				f.chests[icetombWest] = id
			case strings.EqualFold(n.Name, config.Chests[1]) && n.NPCType&0x80 != 0:
				f.chests[icetombEast] = id
			}
		}
	}
	f.phases = config.Relic > 0 && f.chests[icetombWest] != 0 && f.chests[icetombEast] != 0
	if config.King != nil {
		f.boss = w.spawnIcetombKingLocked(in, config.Boss, config.King)
	}
	if f.boss == 0 || config.King == nil && !f.phases {
		return
	}
	in.icetomb = f
	if config.Raid != nil {
		w.openIcetombRaidLocked(in)
		return
	}
	if f.phases && !w.NPCs[f.boss].Dead {
		w.sealIcetombLocked(in)
	}
}

// Each measured throat is about eight units wide at Z 4030.5. Use the
// stock blocker so both the client and the server stop players at the door.
func (w *World) sealIcetombLocked(in *dungeonInst) {
	f := in.icetomb
	world := w.dungeons.defs[in.def].World
	anchors := [icetombRooms][3]float32{{8832, 62.9, 4030.5}, {9002, 62.9, 4030.5}}
	if f.raid != nil && f.config.Raid.RoomSeals != nil {
		anchors = *f.config.Raid.RoomSeals
	}
	for room, anchor := range anchors {
		if f.blockers[room] != 0 {
			continue
		}
		x, sealY, z := anchor[0], anchor[1], anchor[2]
		const y = 66
		n := &NPC{ServerID: w.allocFreeIDLocked(), Name: "Ice Seal", World: world, Instance: in.id,
			ModelID: int64(BlockerBody), Size: 1.8, NPCType: 0x80, Level: 1, HP: 1, MaxHP: 1,
			X: x, Y: y, Z: z, SpawnX: x, SpawnY: y, SpawnZ: z, Temporary: true, NoLoot: true, NoSelect: f.raid != nil}
		w.putNPCLocked(n)
		w.SpatialIndex.Insert(n.ServerID, x, z)
		f.blockers[room] = n.ServerID
		if f.config.SealModel != 0 {
			s := &NPC{ServerID: w.allocFreeIDLocked(), Name: "Ice Seal", World: world, Instance: in.id,
				ModelID: int64(f.config.SealModel), Facing: 1.5707963, Size: 1, NPCType: 0x80, Level: 1, HP: 1, MaxHP: 1,
				X: x, Y: sealY, Z: z, Temporary: true, NoLoot: true, NoSelect: f.raid != nil}
			w.putNPCLocked(s)
			w.SpatialIndex.Insert(s.ServerID, x, z)
			f.seals[room] = s.ServerID
		}
	}
}

func (w *World) openIcetombDoorLocked(in *dungeonInst, room icetombRoom) {
	id := in.icetomb.blockers[room]
	if in.icetomb.raid != nil {
		w.clearIcetombSealTurnBackLocked(in, id)
	}
	if n := w.NPCs[id]; n != nil && n.Instance == in.id {
		w.removeNPCLocked(n)
	}
	in.icetomb.blockers[room] = 0
	if n := w.NPCs[in.icetomb.seals[room]]; n != nil && n.Instance == in.id {
		w.removeNPCLocked(n)
	}
	in.icetomb.seals[room] = 0
}

func (w *World) icetombBossLocked(n *NPC) (*dungeonInst, bool) {
	if n.Instance == 0 {
		return nil, false
	}
	in := w.dungeons.insts[n.Instance]
	return in, in != nil && in.icetomb != nil && in.icetomb.boss == n.ServerID
}

// icetombRecoveryLocked handles the raid King's out-of-combat healing. A
// survivor can keep the instance alive after the last threat disappears.
// Losing aggro during a scripted phase must not heal through its HP gate.
// Otherwise, reaching full health ends the pull just like an all-dead wipe.
func (w *World) icetombRecoveryLocked(n *NPC, hp int) bool {
	if !n.icetombKing {
		return false
	}
	in, ok := w.icetombBossLocked(n)
	if !ok || in.icetomb.raid == nil || !in.icetomb.started || in.icetomb.done {
		return false
	}
	if in.icetomb.raid.immune() {
		return true
	}
	if hp < n.MaxHP {
		return false
	}
	// The wipe also drops hate via giveUpLocked. Make that nested
	// return home see a King already at full health.
	n.HP, n.healing, n.regenAt = n.MaxHP, false, time.Time{}
	w.icetombResetRaidLocked(in, n)
	return true
}

// icetombHoldsLocked reports the boss holding his swings now: behind his ice shield, or standing for his kit's beam.
func (w *World) icetombHoldsLocked(n *NPC, now time.Time) bool {
	in, ok := w.icetombBossLocked(n)
	if !ok {
		return false
	}
	f := in.icetomb
	return f.walled || f.raid != nil && f.raid.holds() || f.kit.holds(now)
}

func (w *World) returnIcetombThroneLocked(n *NPC) {
	x, z := n.X, n.Z
	n.X, n.Y, n.Z, n.Facing = n.SpawnX, n.SpawnY, n.SpawnZ, n.SpawnFacing
	if w.SpatialIndex != nil {
		w.SpatialIndex.Update(n.ServerID, x, z, n.X, n.Z)
	}
	n.stopMoving()
}

func (w *World) icetombTakesLocked(n *NPC, damage int, now time.Time) int {
	if w.icetombRaidBlockLocked(n) != nil {
		return 0
	}
	in, ok := w.icetombBossLocked(n)
	if !ok {
		return damage
	}
	f := in.icetomb
	f.started = true
	if f.raid != nil {
		return w.icetombRaidTakesLocked(in, n, damage, now)
	}
	if !f.phases && f.config.FirstShieldSeconds == 0 {
		return damage
	}
	damage, begins := f.capHit(n.HP, n.MaxHP, damage)
	if begins {
		if f.config.FirstShieldSeconds > 0 {
			n.stopMoving()
			n.endRound()
			n.chaseStepDT(now)
			run := float64(distXZ(n.X, n.Z, n.SpawnX, n.SpawnZ) / n.chaseSpeed())
			f.homeBy = now.Add(time.Duration(run*float64(time.Second)) + mythicRunSpare)
			w.dungeonTellLocked(in.id, n.World, n.Name+" retreats to his throne as frost gathers around him!", dungeonColour)
			return damage
		}
		// The boss template's spawn is its throne position. Return it there
		// before opening the door, so the bearer has a fixed destination.
		w.returnIcetombThroneLocked(n)
		if seal := w.NPCs[f.seals[f.room]]; seal != nil && f.config.ShatterFX != 0 {
			w.broadcastNPCCastLocked(seal, seal.ServerID, 0, f.config.ShatterFX)
		}
		w.openIcetombDoorLocked(in, f.room)
		f.pulseAt = now.Add(time.Duration(f.config.PulseSeconds) * time.Second)
		if f.config.ShieldFX != 0 {
			w.broadcastNPCCastLocked(n, n.ServerID, 0, f.config.ShieldFX)
		}
		room := [...]string{"west", "east"}[f.room]
		w.dungeonTellLocked(in.id, n.World, "The boss freezes behind an ice shield. The "+room+" seal shatters! Bring its relic sword back to the boss.", dungeonColour)
	}
	return damage
}

func (w *World) showIcetombIceBlockLocked(in *dungeonInst, boss *NPC) {
	f := in.icetomb
	if f.iceBlock != 0 || f.config.IceBlockModel == 0 {
		return
	}
	n := &NPC{ServerID: w.allocFreeIDLocked(), Name: "Ice Block", World: boss.World, Instance: in.id,
		ModelID: int64(f.config.IceBlockModel), Size: f.config.IceBlockScale, Facing: boss.Facing,
		NPCType: 0x80, Level: 1, HP: 1, MaxHP: 1, Temporary: true, NoLoot: true, NoSelect: true,
		X: boss.X, Y: boss.Y, Z: boss.Z, SpawnX: boss.X, SpawnY: boss.Y, SpawnZ: boss.Z}
	if f.raid != nil {
		n.NPCType, n.NoSelect = 0, false
		n.reachOverride = ReachHuge
		n.noHeal = true
		n.MaxHP = f.raid.shieldHP()
		n.HP = n.MaxHP
		boss.NoSelect = true
	}
	w.putNPCLocked(n)
	w.SpatialIndex.Insert(n.ServerID, n.X, n.Z)
	f.iceBlock = n.ServerID
}

func (w *World) clearIcetombIceBlockLocked(in *dungeonInst) {
	f := in.icetomb
	if n := w.NPCs[f.iceBlock]; n != nil && n.Instance == in.id {
		w.removeNPCLocked(n)
	}
	if boss := w.NPCs[f.boss]; f.raid != nil && f.iceBlock != 0 && boss != nil {
		boss.NoSelect = w.npcNoSelect[boss.ServerID]
	}
	f.iceBlock = 0
}

func (w *World) stepIcetombFirstShieldLocked(in *dungeonInst, boss *NPC, now time.Time) {
	f := in.icetomb
	switch {
	case !f.homeBy.IsZero():
		// The same ground step and deadline as Nagafen's run keep hate intact.
		if !w.stepNPCToward(boss, boss.SpawnX, boss.SpawnZ, boss.chaseSpeed(), boss.chaseStepDT(now)) && now.Before(f.homeBy) {
			return
		}
		w.returnIcetombThroneLocked(boss)
		f.homeBy = time.Time{}
		f.thawAt = now.Add(time.Duration(f.config.FirstShieldSeconds) * time.Second)
		w.showIcetombIceBlockLocked(in, boss)
		if f.config.ShieldFX != 0 {
			w.broadcastNPCCastLocked(boss, boss.ServerID, 0, f.config.ShieldFX)
		}
		w.dungeonTellLocked(in.id, boss.World, boss.Name+" encases himself in ice!", dungeonColour)
	case !f.thawAt.IsZero() && !now.Before(f.thawAt):
		f.thawAt = time.Time{}
		f.icetombResonance = icetombResonance{room: icetombRooms}
		w.clearIcetombIceBlockLocked(in)
		w.dungeonTellLocked(in.id, boss.World, "The ice around "+boss.Name+" breaks!", dungeonColour)
	}
}

// ClaimIcetombChest validates the interact target and reserves the active
// chest. The item handler must finish the reservation, even on a failed give.
func (w *World) ClaimIcetombChest(sess *session.Session, id EntityID) (IcetombClaim, string, bool) {
	w.mu.Lock()
	defer w.mu.Unlock()
	p := w.sessionPlayerLocked(sess)
	if p == nil || p.Instance == 0 {
		return IcetombClaim{}, "", false
	}
	in := w.dungeons.insts[p.Instance]
	if in == nil || in.icetomb == nil {
		return IcetombClaim{}, "", false
	}
	f := in.icetomb
	for room, chest := range f.chests {
		if chest != id {
			continue
		}
		n := w.NPCs[chest]
		if n == nil || n.World != p.World || n.Instance != p.Instance || p.IsDead() || p.visitsRaid(in.id) ||
			dist3(n.X, n.Y, n.Z, p.X, p.Y, p.Z) > InteractRange {
			return IcetombClaim{}, "Move closer to the relic chest.", true
		}
		if f.raid != nil && w.icetombRelicReturn != nil {
			if _, blocked := w.blockerBetweenLocked(p, p.World, p.X, p.Y+1, p.Z, n.X, n.Y+1, n.Z, time.Now()); blocked {
				return IcetombClaim{}, "The ice seal blocks the chest.", true
			}
			return f.claimRaidSword(in.id, icetombRoom(room), p, sess)
		}
		if w.icetombRelicReturn == nil || f.returning || !f.claim(icetombRoom(room), p.CharServerID) {
			return IcetombClaim{}, "The chest holds no sword you can claim now.", true
		}
		f.serial++
		f.owner = sess
		return IcetombClaim{Pattern: f.config.Relic, inst: in.id, char: p.CharServerID, serial: f.serial}, "", true
	}
	return IcetombClaim{}, "", false
}

func (w *World) FinishIcetombClaim(claim IcetombClaim, itemID int) bool {
	w.mu.Lock()
	defer w.mu.Unlock()
	in := w.dungeons.insts[claim.inst]
	if in == nil || in.icetomb == nil {
		return false
	}
	f := in.icetomb
	if f.raid != nil {
		return w.finishRaidSwordLocked(f, claim, itemID)
	}
	if !f.walled || f.bearer != claim.char || f.serial != claim.serial {
		return false
	}
	if itemID <= 0 {
		w.returnIcetombRelicLocked(f)
		return false
	}
	f.relic = itemID
	return true
}

func (w *World) returnIcetombRelicLocked(f *icetombFight) {
	w.retireIcetombRelicLocked(f, f.bearer)
	f.release(f.bearer)
}

func (w *World) retireIcetombRelicLocked(f *icetombFight, char uint32) {
	if f.relic > 0 && w.icetombRelicReturn != nil {
		f.returning = true
		go w.finishIcetombReturn(f, w.icetombRelicReturn, f.owner, char, f.relic)
	}
	f.relic, f.owner = 0, nil
}

func (w *World) finishIcetombReturn(f *icetombFight, fn func(*session.Session, uint32, int) bool, owner *session.Session, char uint32, item int) {
	for attempt := 0; attempt < 3; attempt++ {
		if fn(owner, char, item) {
			w.mu.Lock()
			f.returning = false
			w.mu.Unlock()
			return
		}
		time.Sleep(time.Second)
	}
}

// icetombRelicHitLocked handles attacks on the shield before ordinary hit
// damage or procs. Only the sword's own melee strikes count, once per hit.
func (w *World) icetombRelicHitLocked(p *Player, n *NPC) bool {
	if in := w.icetombRaidBlockLocked(n); in != nil {
		hits := swingHits(p.Swing.Kind)
		if p.RoundHits > 0 && p.RoundHits <= len(hits) {
			at := p.RoundStart.Add(hits[p.RoundHits-1])
			damage := icetombRelicMindDamage(p.Swing.Kind, len(hits))
			if len(hits) > 1 {
				w.icetombRaidStrikeLocked(in, p, n, damage, at)
				return true
			}
			// A one-hit round (a priest's, caster's, bard's or rogue's two-handed
			// swing) lands the relic twice, as the warriors' and knights' double
			// rounds do (jibrish, 2026-12-11: "weapons need to dual hit"); the
			// round's damage is the same, split in two.
			for _, part := range [...]int{damage / 2, damage - damage/2} {
				if w.icetombRaidBlockLocked(n) == nil || n.HP <= 0 {
					break
				}
				w.icetombRaidStrikeLocked(in, p, n, part, at)
			}
		}
		return true
	}
	in, ok := w.icetombBossLocked(n)
	if !ok {
		return false
	}
	f := in.icetomb
	if f.raid != nil {
		return f.raid.immune()
	}
	if !f.walled {
		return false
	}
	if p.Instance != in.id || p.World != n.World || p.visitsRaid(in.id) || rangedSwing(p) || p.Swing.Potion != 0 ||
		f.relic == 0 || p.Gear.WeaponItem != f.relic || p.Gear.OffArmed && p.RoundHits%2 == 0 {
		return true
	}
	procced, broken := f.strike(p.CharServerID, len(swingHits(p.Swing.Kind)))
	if broken {
		w.retireIcetombRelicLocked(f, p.CharServerID)
		w.dungeonTellLocked(in.id, n.World, "The relic sword shatters the ice shield!", dungeonColour)
	} else if procced {
		if sess := w.findSessionByEntityIDLocked(p.ServerID); sess != nil {
			w.sendColoredLocked(sess, fmt.Sprintf("Your relic cracks the ice shield (%d/%d).", f.cracks, icetombShieldStrength), dungeonColour)
		}
	}
	return true
}

func (w *World) stepIcetombLocked(in *dungeonInst, now time.Time) {
	f := in.icetomb
	if f.raid != nil {
		w.stepIcetombRaidLocked(in, now)
		return
	}
	b := w.NPCs[f.boss]
	if b == nil || b.Dead {
		f.done = f.config.King != nil
		w.clearIcetombIceBlockLocked(in)
		w.returnIcetombRelicLocked(f)
		if f.kit.active {
			w.icetombKitEndLocked(in)
		}
		return
	}
	if !f.started && (f.config.FirstShieldSeconds == 0 || b.CurrentEnemy == 0) {
		return
	}
	f.started = true
	var living []*Player
	var bearerPresent bool
	for _, p := range w.Players {
		if p.Instance == in.id && p.World == b.World && !p.IsDead() && !p.respawnPending() && !p.visitsRaid(in.id) {
			living = append(living, p)
			if p.CharServerID == f.bearer && w.findSessionByEntityIDLocked(p.ServerID) == f.owner &&
				(f.relic == 0 || p.Gear.WeaponItem == f.relic) {
				bearerPresent = true
			}
		}
	}
	if f.bearer != 0 && !bearerPresent {
		w.returnIcetombRelicLocked(f)
	}
	if len(living) == 0 {
		w.icetombKitEndLocked(in)
		w.clearIcetombIceBlockLocked(in)
		f.homeBy, f.thawAt = time.Time{}, time.Time{}
		f.icetombResonance, f.started = icetombResonance{}, false
		w.giveUpLocked(b)
		b.chase = chaseState{}
		b.Effects = nil
		b.HP = b.MaxHP
		w.returnIcetombThroneLocked(b)
		if f.phases {
			w.sealIcetombLocked(in)
		}
		return
	}
	if f.config.FirstShieldSeconds > 0 {
		w.stepIcetombFirstShieldLocked(in, b, now)
	}
	if f.phases && f.walled && !now.Before(f.pulseAt) {
		f.pulseAt = now.Add(time.Duration(f.config.PulseSeconds) * time.Second)
		if f.config.ShieldFX != 0 {
			w.broadcastNPCCastLocked(b, b.ServerID, 0, f.config.ShieldFX)
		}
		for _, p := range living {
			w.mythicHurtPlayerLocked(b, p, max(1, p.MaxHPNow()*f.config.PulsePercent/100), "The ice shield pulses for %d damage!", now)
		}
	}
	w.stepIcetombKitLocked(in, b, now)
}
