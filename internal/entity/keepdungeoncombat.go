package entity

import (
	"maps"
	"slices"
	"time"
)

// Combat targets are rebound after the sessions return. Player entity IDs can
// change during a keep restart, even though their character IDs stay the same.
type keptDungeonRef struct {
	NPC      EntityID `json:"npc,omitempty"`
	Char     uint32   `json:"char,omitempty"`
	Follower int      `json:"follower,omitempty"` // 0 player, positive merc slot, -1 pet, -2 side pet
	MercPet  bool     `json:"merc_pet,omitempty"`
}

func (w *World) keepDungeonRefLocked(id EntityID) keptDungeonRef {
	if p := w.Players[id]; p != nil {
		return keptDungeonRef{Char: p.CharServerID}
	}
	n := w.NPCs[id]
	if n == nil {
		return keptDungeonRef{}
	}
	if n.Owner == 0 {
		return keptDungeonRef{NPC: id}
	}
	p := w.Players[n.Owner]
	if p == nil {
		return keptDungeonRef{}
	}
	if pet := w.pets[p.ServerID]; pet != nil && pet.npc == n {
		return keptDungeonRef{Char: p.CharServerID, Follower: -1}
	}
	if pet := w.sidePets[p.ServerID]; pet != nil && pet.npc == n {
		return keptDungeonRef{Char: p.CharServerID, Follower: -2}
	}
	for _, m := range w.mercsOfLocked(p) {
		if m.npc == n {
			return keptDungeonRef{Char: p.CharServerID, Follower: m.slot}
		}
		if m.pet != nil && m.pet.npc == n {
			return keptDungeonRef{Char: p.CharServerID, Follower: m.slot, MercPet: true}
		}
	}
	return keptDungeonRef{}
}

func (w *World) dungeonRefLocked(ref keptDungeonRef, ids map[EntityID]EntityID) EntityID {
	if ref.Char == 0 {
		return ids[ref.NPC]
	}
	p := w.playerByCharLocked(ref.Char)
	if p == nil {
		return 0
	}
	switch ref.Follower {
	case 0:
		return p.ServerID
	case -1:
		if pet := w.pets[p.ServerID]; pet != nil {
			return pet.npc.ServerID
		}
	case -2:
		if pet := w.sidePets[p.ServerID]; pet != nil {
			return pet.npc.ServerID
		}
	default:
		if m := w.mercAtLocked(p, ref.Follower); m != nil {
			if !ref.MercPet {
				return m.npc.ServerID
			}
			if pet := w.mercPetOutLocked(m); pet != nil {
				return pet.npc.ServerID
			}
		}
	}
	return 0
}

type keptDungeonThreat struct {
	Who  keptDungeonRef `json:"who"`
	Hate int64          `json:"hate"`
}

// In-progress casts and swings end at the hold, as they do outside instances.
// Keep the pull, its damage attribution and its chase origin so the creature
// does not walk home and heal while the party is still there.
type keptDungeonCombat struct {
	Enemy       keptDungeonRef       `json:"enemy"`
	Threats     []keptDungeonThreat  `json:"threats,omitempty"`
	Damage      map[uint32]int64     `json:"damage,omitempty"`
	Hardcore    map[uint32]bool      `json:"hardcore,omitempty"`
	LastCombat  time.Time            `json:"last_combat,omitzero"`
	CastsAt     keptDungeonRef       `json:"casts_at"`
	TauntedBy   keptDungeonRef       `json:"taunted_by"`
	TauntUntil  time.Time            `json:"taunt_until,omitzero"`
	Chasing     bool                 `json:"chasing,omitempty"`
	Evading     bool                 `json:"evading,omitempty"`
	ReturnSpawn bool                 `json:"return_spawn,omitempty"`
	Fight       *keptDungeonTemplate `json:"fight,omitempty"`
}

func (w *World) keepDungeonCombatLocked(n *NPC) *keptDungeonCombat {
	if n.Dead || n.Owner != 0 || n.CurrentEnemy == 0 && len(n.Threats) == 0 && n.tfight == nil {
		return nil
	}
	k := &keptDungeonCombat{Enemy: w.keepDungeonRefLocked(n.CurrentEnemy), CastsAt: w.keepDungeonRefLocked(n.castsAt),
		LastCombat: n.LastCombat, TauntedBy: w.keepDungeonRefLocked(n.taunt.by), TauntUntil: n.taunt.until,
		Chasing: n.chase.on, Evading: n.chase.evaded, ReturnSpawn: n.chase.returnToSpawn, Fight: keepDungeonTemplate(n)}
	for _, id := range slices.Sorted(maps.Keys(n.Threats)) {
		ref := w.keepDungeonRefLocked(id)
		if ref != (keptDungeonRef{}) && n.Threats[id] > 0 {
			k.Threats = append(k.Threats, keptDungeonThreat{ref, n.Threats[id]})
		}
	}
	k.Damage = make(map[uint32]int64, len(n.damageBy))
	for id, damage := range n.damageBy {
		if p := w.Players[id]; p != nil {
			k.Damage[p.CharServerID] = damage
		}
	}
	k.Hardcore = make(map[uint32]bool, len(n.hcHate))
	for id, holder := range n.hcHate {
		if p := w.Players[id]; p != nil {
			k.Hardcore[p.CharServerID] = holder.hardcore
		}
	}
	return k
}

type keptDungeonPull struct {
	npc    EntityID
	home   *[3]float32
	combat *keptDungeonCombat
}

func (w *World) restoreDungeonNPCLocked(n *NPC, kn *KeptNPC, combat *keptDungeonCombat, onRow bool, r *NPCsRestored) {
	k := *kn
	if combat != nil && onRow && !k.Dead {
		k.Home, k.ToSpawn = nil, false
	}
	w.restoreNPCLocked(n, &k, onRow, r)
}

func (w *World) resumeDungeonPullLocked(pull keptDungeonPull, ids map[EntityID]EntityID, pause time.Duration) {
	n := w.NPCs[pull.npc]
	if n == nil || n.Dead {
		return
	}
	k := pull.combat
	for _, threat := range k.Threats {
		if id := w.dungeonRefLocked(threat.Who, ids); w.dungeonFoeLocked(n, id) {
			if n.Threats == nil {
				n.Threats = make(map[EntityID]int64, len(k.Threats))
			}
			n.Threats[id] = threat.Hate
		}
	}
	if id := w.dungeonRefLocked(k.TauntedBy, ids); w.dungeonFoeLocked(n, id) && !k.TauntUntil.IsZero() {
		n.taunt = tauntHold{by: id, until: k.TauntUntil.Add(pause)}
	}
	if id := w.dungeonRefLocked(k.Enemy, ids); w.dungeonFoeLocked(n, id) {
		n.CurrentEnemy = id
	} else {
		n.CurrentEnemy = w.pickEnemyLocked(n)
	}
	w.wakeNPCLocked(n) // npcsets.go: its fight as it was
	if id := w.dungeonRefLocked(k.CastsAt, ids); w.dungeonFoeLocked(n, id) {
		n.castsAt = id
	}
	if pull.home != nil {
		n.chase = chaseState{on: true, fromX: pull.home[0], fromY: pull.home[1], fromZ: pull.home[2], evaded: k.Evading}
		if !k.Chasing || n.CurrentEnemy == 0 && len(n.Threats) == 0 {
			w.goHomeLocked(n)
		} else {
			n.chase.returnToSpawn = k.ReturnSpawn
		}
	}
	n.LastCombat = k.LastCombat
	shiftDungeonTimes(pause, &n.LastCombat)
	for key, at := range n.abilityReady {
		shiftDungeonTimes(pause, &at)
		n.abilityReady[key] = at
	}
	for char, damage := range k.Damage {
		if p := w.playerByCharLocked(char); p != nil {
			if n.damageBy == nil {
				n.damageBy = make(map[EntityID]int64, len(k.Damage))
			}
			n.damageBy[p.ServerID] = damage
		}
	}
	for char, hardcore := range k.Hardcore {
		if p := w.playerByCharLocked(char); p != nil {
			if n.hcHate == nil {
				n.hcHate = make(map[EntityID]hcHolder, len(k.Hardcore))
			}
			n.hcHate[p.ServerID] = hcHolder{hardcore: hardcore}
		}
	}
}

func (w *World) dungeonFoeLocked(n *NPC, id EntityID) bool {
	if p := w.Players[id]; p != nil {
		return w.npcSharesLocked(n, p) && !p.IsDead() && !p.respawnPending() && !p.visitsRaid(n.Instance)
	}
	foe := w.NPCs[id]
	return foe != nil && foe != n && !foe.Dead && w.npcsShareLocked(n, foe)
}

func shiftDungeonTimes(pause time.Duration, times ...*time.Time) {
	for _, at := range times {
		if !at.IsZero() {
			*at = at.Add(pause)
		}
	}
}
