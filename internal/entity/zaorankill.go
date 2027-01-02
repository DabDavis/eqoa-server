package entity

import "time"

const zaoranWorld = 5

// inZaoranPlateau checks where the creature spawned. A pull across the edge of
// zone 5 of SECRETS.ESF still belongs to its original zone (tools/seed_zp.py).
func (n *NPC) inZaoranPlateau() bool {
	return n.World == zaoranWorld && n.SpawnX >= 4000 && n.SpawnX < 6000 && n.SpawnZ >= 6000 && n.SpawnZ < 8000
}

// noteZaoranActionLocked records a player's group at the time of a direct
// combat action. The damage tally still includes that group's companions.
func (w *World) noteZaoranActionLocked(p *Player, n *NPC) {
	if !n.inZaoranPlateau() || n.Owner != 0 || n.Dead {
		return
	}
	if n.zaoranGroups == nil {
		n.zaoranGroups = make(map[int64]bool)
	}
	n.zaoranGroups[w.killGroupKeyLocked(p)] = true
}

// noteZaoranSupportLocked credits an effective heal or ward in a fight the
// recipient's group is engaged in. Use the same fight reach as healing hate.
func (w *World) noteZaoranSupportLocked(caster, target *Player) {
	if target.World != zaoranWorld || w.SpatialIndex == nil || w.killGroupKeyLocked(caster) != w.killGroupKeyLocked(target) {
		return
	}
	for _, id := range w.SpatialIndex.QueryRadius(target.X, target.Z, healHateReach) {
		n := w.NPCs[id]
		if n == nil || !n.inZaoranPlateau() || n.CurrentEnemy == 0 || n.chase.returning ||
			!w.npcSharesLocked(n, target) || n.Threats[target.ServerID] <= 0 {
			continue
		}
		w.noteZaoranActionLocked(caster, n)
	}
}

func (ae *ActiveEffect) zaoranCombatSupport() bool {
	m := ae.Mods
	return ae.HPTick > 0 || ae.Shield != nil ||
		max(m.AC, m.MaxHP, m.DefMod, m.FR, m.CR, m.PR, m.DR, m.LR, m.AR) > 0
}

// resetKillCreditLocked clears the old fight. An auto-attack press predating
// the reset cannot qualify a group's subsequent swings in Zaoran Plateau.
func (n *NPC) resetKillCreditLocked() {
	n.damageBy, n.petDamage = nil, 0
	n.fought, n.helped = nil, nil // fightshare.go
	n.zaoranGroups = nil
	n.zaoranUnclaimed = false
	n.zaoranResetAt = time.Time{}
	if n.inZaoranPlateau() {
		n.zaoranResetAt = time.Now()
	}
}
