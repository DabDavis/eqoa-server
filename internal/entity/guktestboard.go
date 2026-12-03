package entity

import "slices"

const (
	GukTestBoardName   = "Heroic Guk Test Board"
	gukTestKey         = "guk_test"
	gukTestPetTemplate = "heroic guk test swarming death"
)

// Use the public dungeon's map, spawn rows and entrance with a separate key,
// party instance, lockout and board. The board is recreated on server start.
func (w *World) configureGukTestBoardLocked(on bool, defs []DungeonDef) []DungeonDef {
	if b := w.NPCs[w.gukTestBoard]; b != nil && w.gukTestBoard != 0 {
		w.removeNPCLocked(b)
	}
	w.gukTestBoard = 0
	defs = slices.DeleteFunc(defs, func(d DungeonDef) bool { return d.Key == gukTestKey })
	if !on || !w.gukWardEnabled {
		return defs
	}
	for _, d := range defs {
		if d.Key != "guk" || d.World != 14 {
			continue
		}
		d.Key, d.Name, d.Via = gukTestKey, "Heroic Guk (Test)", GukTestBoardName
		b := &NPC{ServerID: w.allocFreeIDLocked(), Name: GukTestBoardName, ModelID: 638497839, Size: 1, World: 0,
			X: 4796.5, Y: 180.7, Z: 4112.4, Facing: 3.0434182, Level: 60, MaxHP: 1, HP: 1, NPCType: 0x80, NoLoot: true, Temporary: true}
		b.SpawnX, b.SpawnY, b.SpawnZ, b.SpawnFacing = b.X, b.Y, b.Z, b.Facing
		w.putNPCLocked(b)
		w.SpatialIndex.Insert(b.ServerID, b.X, b.Z)
		w.gukTestBoard = b.ServerID
		return append(defs, d)
	}
	return defs
}

func (w *World) IsGukTestBoard(id EntityID) bool {
	w.mu.RLock()
	defer w.mu.RUnlock()
	return id != 0 && id == w.gukTestBoard && w.NPCs[id] != nil
}

// Additional loot is only rolled by the Shutaki spawned by the test board.
func (n *NPC) GukTestLootKey() string {
	if n.gukTest && n.CopyOf == shutakiRow && !n.stepPlaced {
		return "heroic guk test shutaki"
	}
	return ""
}
