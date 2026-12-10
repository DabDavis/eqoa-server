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
	Boss         string       `json:"boss"`
	King         *IcetombKing `json:"king,omitempty"`
	Chests       [2]string    `json:"chests"`
	Relic        int          `json:"relic"`
	PulsePercent int          `json:"pulse_percent"`
	PulseSeconds int          `json:"pulse_seconds"`
	ShieldFX     uint32       `json:"shield_fx,omitempty"`
	SealModel    uint32       `json:"seal_model,omitempty"`
	ShatterFX    uint32       `json:"shatter_fx,omitempty"`
	// Kit is the boss's own abilities (icetombkit.go), nil for none.
	Kit *IcetombKit `json:"kit,omitempty"`
}

func (c *IcetombEncounter) Valid() bool {
	if strings.TrimSpace(c.Boss) == "" || c.King != nil && !c.King.valid() || c.Kit != nil && !c.Kit.valid() {
		return false
	}
	if c.Relic == 0 {
		return c.King != nil && c.Chests == [2]string{} && c.PulsePercent == 0 && c.PulseSeconds == 0 &&
			c.ShieldFX == 0 && c.SealModel == 0 && c.ShatterFX == 0
	}
	return strings.TrimSpace(c.Chests[0]) != "" &&
		strings.TrimSpace(c.Chests[1]) != "" && !strings.EqualFold(c.Chests[0], c.Chests[1]) &&
		!strings.EqualFold(c.Boss, c.Chests[0]) && !strings.EqualFold(c.Boss, c.Chests[1]) &&
		c.Relic > 0 && c.PulsePercent > 0 && c.PulsePercent <= 100 && c.PulseSeconds > 0
}

type icetombFight struct {
	icetombResonance
	config    IcetombEncounter
	boss      EntityID
	chests    [icetombRooms]EntityID
	blockers  [icetombRooms]EntityID
	seals     [icetombRooms]EntityID
	relic     int              // exact character inventory row fitted by the handler
	owner     *session.Session // used to notify the handler even after an instance exit
	returning bool             // no new claim until the old inventory row is retired
	pulseAt   time.Time
	started   bool
	serial    uint64
	phases    bool
	done      bool
	kit       kitFight // the kit's pull (icetombkit.go)
}

type keptIcetomb struct {
	Room     icetombRoom        `json:"room"`
	Walled   bool               `json:"walled"`
	Cracks   int                `json:"cracks"`
	Started  bool               `json:"started"`
	PulseAt  time.Time          `json:"pulse_at,omitzero"`
	King     *KeptNPC           `json:"king,omitempty"`
	Combat   *keptDungeonCombat `json:"king_combat,omitempty"`
	Defeated bool               `json:"king_defeated,omitempty"`
}

func (w *World) keepIcetombLocked(f *icetombFight, now time.Time) *keptIcetomb {
	if f == nil {
		return nil
	}
	state := &keptIcetomb{Room: f.room, Walled: f.walled, Cracks: f.cracks, Started: f.started, PulseAt: f.pulseAt}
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
	Pattern int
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
	if f.phases && !w.NPCs[f.boss].Dead {
		w.sealIcetombLocked(in)
	}
}

// Each measured throat is about eight units wide at Z 4030.5. Use the
// stock blocker so both the client and the server stop players at the door.
func (w *World) sealIcetombLocked(in *dungeonInst) {
	f := in.icetomb
	world := w.dungeons.defs[in.def].World
	for room, x := range [icetombRooms]float32{8832, 9002} {
		if f.blockers[room] != 0 {
			continue
		}
		const y, z = 66, 4030.5
		n := &NPC{ServerID: w.allocFreeIDLocked(), Name: "Ice Seal", World: world, Instance: in.id,
			ModelID: int64(BlockerBody), Size: 1.8, NPCType: 0x80, Level: 1, HP: 1, MaxHP: 1,
			X: x, Y: y, Z: z, SpawnX: x, SpawnY: y, SpawnZ: z, Temporary: true, NoLoot: true}
		w.putNPCLocked(n)
		w.SpatialIndex.Insert(n.ServerID, x, z)
		f.blockers[room] = n.ServerID
		if f.config.SealModel != 0 {
			s := &NPC{ServerID: w.allocFreeIDLocked(), Name: "Ice Seal", World: world, Instance: in.id,
				ModelID: int64(f.config.SealModel), Facing: 1.5707963, Size: 1, NPCType: 0x80, Level: 1, HP: 1, MaxHP: 1,
				X: x, Y: 62.9, Z: z, Temporary: true, NoLoot: true}
			w.putNPCLocked(s)
			w.SpatialIndex.Insert(s.ServerID, x, z)
			f.seals[room] = s.ServerID
		}
	}
}

func (w *World) openIcetombDoorLocked(in *dungeonInst, room icetombRoom) {
	id := in.icetomb.blockers[room]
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

// icetombHoldsLocked reports the boss holding his swings now: behind his ice shield, or standing for his kit's beam.
func (w *World) icetombHoldsLocked(n *NPC, now time.Time) bool {
	in, ok := w.icetombBossLocked(n)
	return ok && (in.icetomb.walled || in.icetomb.kit.holds(now))
}

func (w *World) returnIcetombThroneLocked(n *NPC) {
	x, z := n.X, n.Z
	n.X, n.Y, n.Z, n.Facing = n.SpawnX, n.SpawnY, n.SpawnZ, n.SpawnFacing
	w.SpatialIndex.Update(n.ServerID, x, z, n.X, n.Z)
	n.stopMoving()
}

func (w *World) icetombTakesLocked(n *NPC, damage int, now time.Time) int {
	in, ok := w.icetombBossLocked(n)
	if !ok {
		return damage
	}
	f := in.icetomb
	f.started = true
	if !f.phases {
		return damage
	}
	damage, begins := f.capHit(n.HP, n.MaxHP, damage)
	if begins {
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
		if w.icetombRelicReturn == nil || f.returning || !f.claim(icetombRoom(room), p.CharServerID) {
			return IcetombClaim{}, "The chest holds no sword you can claim now.", true
		}
		f.serial++
		f.owner = sess
		return IcetombClaim{f.config.Relic, in.id, p.CharServerID, f.serial}, "", true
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
	in, ok := w.icetombBossLocked(n)
	if !ok || !in.icetomb.walled {
		return false
	}
	f := in.icetomb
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
	b := w.NPCs[f.boss]
	if b == nil || b.Dead {
		f.done = f.config.King != nil
		w.returnIcetombRelicLocked(f)
		if f.kit.active {
			w.icetombKitEndLocked(in)
		}
		return
	}
	if !f.started {
		return
	}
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
	if f.walled && !now.Before(f.pulseAt) {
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
