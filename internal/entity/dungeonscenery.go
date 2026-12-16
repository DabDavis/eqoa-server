package entity

import (
	"fmt"
	"math"
	"strings"

	"github.com/eqoa/server/internal/database"
)

// DungeonActor places a noncombatant in each copy. Facing uses the same byte as an NPC row.
type DungeonActor struct {
	Name     string                    `json:"name"`
	Position [3]float32                `json:"position"`
	Facing   uint8                     `json:"facing"`
	Size     float32                   `json:"size"`
	Model    int32                     `json:"modelid"`
	Auras    map[int]database.ItemAura `json:"auras,omitempty"`
}

type dungeonActorLook struct {
	dyes  Dyes
	auras PieceAuras
}

func (d *DungeonDef) CheckScenery() error {
	names := make(map[string]bool, len(d.Scenery))
	for _, a := range d.Scenery {
		key := strings.ToLower(strings.TrimSpace(a.Name))
		if key == "" || names[key] || a.Model == 0 || a.Size <= 0 || !d.has(a.Position[0], a.Position[2]) {
			return fmt.Errorf("invalid or duplicate scenery actor %q", a.Name)
		}
		names[key] = true
		for slot, aura := range a.Auras {
			if slot < 0 || slot >= AuraWire || !aura.Shows() {
				return fmt.Errorf("invalid aura %d on scenery actor %q", slot, a.Name)
			}
		}
	}
	return nil
}

func (w *World) spawnDungeonSceneryLocked(in *dungeonInst, previous map[string]EntityID, ids map[EntityID]EntityID) {
	d := &w.dungeons.defs[in.def]
	if len(d.Scenery) == 0 {
		return
	}
	in.scenery = make(map[string]EntityID, len(d.Scenery))
	for _, a := range d.Scenery {
		if in.icetomb != nil && in.icetomb.done && strings.EqualFold(strings.TrimSpace(a.Name), icetombQueenName) {
			continue
		}
		x, y, z := a.Position[0], a.Position[1], a.Position[2]
		facing := float32(a.Facing) / 256 * (2 * math.Pi)
		look := &dungeonActorLook{}
		for slot, aura := range a.Auras {
			look.auras[slot] = aura
		}
		n := &NPC{ServerID: w.allocFreeIDLocked(), Name: a.Name, World: d.World, Instance: in.id,
			X: x, Y: y, Z: z, Facing: facing, SpawnX: x, SpawnY: y, SpawnZ: z, SpawnFacing: facing,
			ModelID: int64(a.Model), Size: a.Size, RobeStyle: "255", NPCType: 0x80, Level: 1, HP: 1, MaxHP: 1,
			Temporary: true, NoLoot: true, dungeonLook: look}
		w.putNPCLocked(n)
		w.SpatialIndex.Insert(n.ServerID, x, z)
		in.npcs = append(in.npcs, n.ServerID)
		key := strings.ToLower(strings.TrimSpace(a.Name))
		in.scenery[key] = n.ServerID
		if old := previous[key]; old != 0 {
			ids[old] = n.ServerID
		}
	}
}
