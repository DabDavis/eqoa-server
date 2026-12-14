package entity

import (
	"maps"
	"time"

	"github.com/eqoa/server/internal/database"
)

const (
	lavaWorld       = 3
	lavaMega        = 122685
	lavaProtector   = 121433
	lavaFirstPatrol = 121428
	lavaLastPatrol  = 121432
)

var lavaWaves = [...]struct {
	name  string
	level int
	hp    int
}{
	{"Smoldering Millipede", 60, 14400},
	{"Mesothermal Millipede", 62, 20000},
	{"Epithermal Millipede", 64, 30000},
}

// LavaReady reports whether the named spawn-only switches have actually
// hidden every source row needed by this encounter.
func (w *World) LavaReady(boss EntityID) bool {
	w.mu.RLock()
	defer w.mu.RUnlock()
	return w.lavaReadyLocked(boss)
}

func (w *World) lavaReadyLocked(boss EntityID) bool {
	switch boss {
	case lavaMega:
		return w.lavaRootLocked(boss, "Megametamilipizon")
	case lavaProtector:
		if !w.lavaRootLocked(boss, "fire imp protector") {
			return false
		}
		for id := EntityID(lavaFirstPatrol); id <= lavaLastPatrol; id++ {
			if !w.lavaRootLocked(id, "gargoyle patroller") {
				return false
			}
		}
		return true
	default:
		return false
	}
}

func (w *World) lavaRootLocked(id EntityID, name string) bool {
	n := w.NPCs[id]
	return n != nil && !n.Temporary && n.Owner == 0 && n.World == lavaWorld &&
		n.Instance == 0 && n.SpawnOnly && !w.spawnStands[id] && w.spawnOnlyLocked(name) &&
		database.NPCClassKey(n.Name) == database.NPCClassKey(name)
}

// SpawnLava copies the specified source row at its spawn. Millipede cohorts
// share the boss's model but have their own figures and fight with basic melee.
// The caller passes its enrollment while it owns that map. The world keeps
// an independent copy under its own lock for kill credit.
func (w *World) SpawnLava(source EntityID, tier int, seat int, members map[uint32]bool) (EntityID, bool) {
	w.mu.Lock()
	defer w.mu.Unlock()
	boss := source
	patrol := source >= lavaFirstPatrol && source <= lavaLastPatrol
	if patrol {
		boss = lavaProtector
	}
	wave := tier > 0
	if tier < 0 || tier > len(lavaWaves) || wave && (source != lavaMega || seat < 0 || seat > 1) ||
		!w.lavaReadyLocked(boss) {
		return 0, false
	}
	root := *w.NPCs[source]
	x, y, z := root.SpawnX, root.SpawnY, root.SpawnZ
	if wave {
		spec := lavaWaves[tier-1]
		root.Name, root.Level, root.MaxHP = spec.name, spec.level, spec.hp
		root.Class = classWarrior
		root.tmpl, root.tbase = nil, templateBase{}
		root.lavaWave = true
		x += float32(6*seat - 3)
		y = w.lavaFloorLocked(x, y, z)
	}
	root.RoamRadius = 0
	root.QuestSpawn, root.EventAggro = true, true
	root.NPCType &^= 0x80
	root.abilityReady = nil
	root.questWeakened, root.questWeakenHP = false, 0
	root.lava = &lavaSpawn{final: !patrol && !wave, sourceNoLoot: root.NoLoot}
	if root.lava.final {
		root.lava.members = maps.Clone(members)
	}
	// All copies start with a closed corpse. Only an eligible final kill
	// restores the source's regular corpse rules.
	root.NoLoot = true
	npc := w.spawnCopyAsLocked(&root, x, y, z, root.SpawnFacing, lavaWorld, 0)
	return npc.ServerID, true
}

func (w *World) lavaFloorLocked(x, y, z float32) float32 {
	if w.ground == nil {
		return y
	}
	if support, ok := w.ground.(supportGround); ok {
		if floor, ok := support.Support(lavaWorld, x, y, z, eventStandReach, eventStandReach); ok {
			return floor
		}
	}
	if floor, ok := w.ground.Floor(lavaWorld, x, y+3, z); ok && floor-y <= triggerFloorReach && y-floor <= triggerFloorReach {
		return floor
	}
	return y
}

// LavaCorpse checks for a restored corpse before a missing quest piece can
// be replaced. KeepCopies may remap the ID across a rolling restart.
func (w *World) LavaCorpse(source EntityID) bool {
	w.mu.RLock()
	defer w.mu.RUnlock()
	now := time.Now()
	for _, n := range w.NPCs {
		if n.CopyOf == source && n.World == lavaWorld && w.keepsCopyCorpse(n, now) {
			return true
		}
	}
	return false
}

// LavaState distinguishes a tracked corpse from a live or missing copy.
func (w *World) LavaState(id EntityID) (exists, dead bool) {
	w.mu.RLock()
	defer w.mu.RUnlock()
	npc := w.NPCs[id]
	if npc == nil || npc.lava == nil {
		return false, false
	}
	return true, npc.Dead
}

type lavaSpawn struct {
	final        bool
	sourceNoLoot bool
	members      map[uint32]bool
}

// lavaCreditedLocked checks the same group and proximity used by KillCredit,
// including a member who fell in this fight.
func (w *World) lavaCreditedLocked(killer *Player, npc *NPC) bool {
	members := npc.lava.members
	if members[killer.CharServerID] && !w.hcBarredLocked(npc, killer) {
		return true
	}
	group := w.groups[killer.GroupID]
	if group == nil {
		return false
	}
	for _, id := range group.Members {
		m := w.Players[id]
		if m == nil || m.GroupID != group.ID || !members[m.CharServerID] || w.hcBarredLocked(npc, m) {
			continue
		}
		dx, dz := m.X-npc.X, m.Z-npc.Z
		if m.World == npc.World && dx*dx+dz*dz <= KillShareRange*KillShareRange {
			return true
		}
		for _, fallen := range w.raids.fallen[npc.ServerID] {
			if fallen.player == id && fallen.group == group.ID {
				return true
			}
		}
	}
	return false
}
