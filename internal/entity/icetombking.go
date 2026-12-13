package entity

import (
	"strconv"

	"github.com/eqoa/server/internal/database"
)

// IcetombKingLoot is the private loot binding for world 20's raid.
// An open-world namesake or an encounter preview must never roll it.
const IcetombKingLoot = "icetomb: the named king"

func (n *NPC) IcetombVictory() bool {
	return n.World == 20 && n.Instance != 0 && n.dungeonLook != nil && n.Dead && !n.NoLoot
}

// IcetombKing describes a recipe-owned boss. The held weapon is a visual
// resource ID, so this spawn does not need an item record or a database row.
type IcetombKing struct {
	At     [3]float32                `json:"at"`
	Facing float32                   `json:"facing"`
	Size   float32                   `json:"size"`
	Model  int32                     `json:"modelid"`
	Sword  int32                     `json:"primary_weapon"`
	Head   uint8                     `json:"head"`
	Robe   uint8                     `json:"robe_style"`
	Level  int                       `json:"level"`
	Class  int                       `json:"class"`
	MaxHP  int                       `json:"max_hp"`
	Dyes   map[int]uint32            `json:"dyes"`
	Auras  map[int]database.ItemAura `json:"auras"`
}

func (k *IcetombKing) valid() bool {
	// World 20's upper dais is the recipe's only supported King placement.
	if k.At[0] < 8790 || k.At[0] > 9040 || k.At[2] < 4000 || k.At[2] > 4187 ||
		k.Size <= 0 || k.Model == 0 || k.Sword == 0 || k.MaxHP <= 1 || k.Level <= 0 || k.Class < 0 || k.Class > 14 {
		return false
	}
	for slot := range k.Dyes {
		if slot < 0 || slot >= database.DyeSlots {
			return false
		}
	}
	for slot, aura := range k.Auras {
		if slot < 0 || slot >= AuraWire || !aura.Shows() {
			return false
		}
	}
	return true
}

func (w *World) spawnIcetombKingLocked(in *dungeonInst, name string, king *IcetombKing) EntityID {
	d := &w.dungeons.defs[in.def]
	x, y, z := king.At[0], king.At[1], king.At[2]
	if !d.holds(d.World, x, z) {
		return 0
	}
	look := &dungeonActorLook{}
	for slot, color := range king.Dyes {
		look.dyes[slot] = color
	}
	for slot, aura := range king.Auras {
		look.auras[slot] = aura
	}
	n := &NPC{ServerID: w.allocFreeIDLocked(), Name: name, World: d.World, Instance: in.id,
		X: x, Y: y, Z: z, Facing: king.Facing, SpawnX: x, SpawnY: y, SpawnZ: z, SpawnFacing: king.Facing,
		ModelID: int64(king.Model), Size: king.Size, PrimaryWeapon: int(king.Sword), Head: int(king.Head),
		RobeStyle: strconv.Itoa(int(king.Robe)), HP: king.MaxHP, MaxHP: king.MaxHP, Level: king.Level, Class: king.Class,
		Temporary: true, EventAggro: true, NoLoot: true, dungeonLook: look, icetombKing: true}
	w.putNPCLocked(n)
	w.applyTemplateLocked(n) // npctemplate's for his name, as a reload gives it (classtemplate.go)
	w.SpatialIndex.Insert(n.ServerID, x, z)
	in.npcs = append(in.npcs, n.ServerID)
	in.creatures = max(in.creatures, w.dungeonKillableCountLocked(in))
	return n.ServerID
}
