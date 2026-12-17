package entity

import (
	"math/rand/v2"

	"github.com/eqoa/server/internal/database"
)

// The Hunt has two pools of roaming raging rhinoceroses. Their level bands
// do not overlap, so a rolled level still identifies the same pool next life.
// The original level 46 stays fixed. Use the spawn, even after a long pull.
func (n *NPC) huntRhinoBand() (low, high int) {
	home := n.World
	if n.Charm != nil {
		home = n.Charm.world
	}
	if n.Level < 46 || n.Level > 50 || n.Temporary || home != 2 ||
		n.SpawnX < 4000 || n.SpawnX >= 6000 || n.SpawnZ < 10000 || n.SpawnZ >= 12000 ||
		database.NPCClassKey(n.Name) != "raging rhinoceros" {
		return 0, 0
	}
	if n.Level >= 48 {
		return 48, 50
	}
	if n.ServerID == 118691 {
		return 0, 0
	}
	return 46, 47
}

func (n *NPC) huntRhinoImmune() bool {
	low, _ := n.huntRhinoBand()
	return low == 48
}

// A kept life retains its level only if it still fits the row's band.
// On a new life (kept == 0) roll before applying balance and template HP.
func (n *NPC) setHuntRhinoLevel(kept int) bool {
	low, high := n.huntRhinoBand()
	if low == 0 {
		return false
	}
	if kept == 0 {
		kept = low + rand.IntN(high-low+1)
	}
	if kept < low || kept > high || n.Level == kept {
		return false
	}
	n.Level = kept
	n.OffMod, n.DefMod = NPCOffMod(kept), NPCDefMod(kept)
	n.WeaponDamage = NPCWeaponDamage(kept)
	return true
}
