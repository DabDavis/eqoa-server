package entity

import "slices"

const (
	GukTestBoardName            = "Heroic Guk Test Board"
	gukTestBoardRow    EntityID = 199961 // the dedicated board placed on Heirloom
	gukTestKey                  = "guk_test"
	gukTestPetTemplate          = "heroic guk test swarming death"
)

// Use the public dungeon's map, spawn rows and entrance with a separate key,
// party instance, lockout and board. Use the placed board on Heirloom or create one at the same mark on a fresh database.
func (w *World) configureGukTestBoardLocked(on bool, defs []DungeonDef) []DungeonDef {
	if b := w.NPCs[w.gukTestBoard]; b != nil && b.Temporary && w.gukTestBoard != 0 {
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
		if placed := w.NPCs[gukTestBoardRow]; placed != nil && !placed.Temporary && placed.World == 0 && placed.Name == GukTestBoardName {
			w.gukTestBoard = placed.ServerID
			return append(defs, d)
		}
		b := &NPC{ServerID: w.allocFreeIDLocked(), Name: GukTestBoardName, ModelID: 638497839, Size: 1, World: 0,
			X: 21136.5, Y: 56, Z: 5576.4, Facing: 2.9943306, Level: 60, MaxHP: 1, HP: 1, NPCType: 0x80, NoLoot: true, Temporary: true}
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

// gukCriticalName names the existing timed melee special of each scripted
// boss. An assassin image must give the same cue as the real assassin.
func (n *NPC) gukCriticalName() string {
	if n.shadowOf != nil {
		n = n.shadowOf
	}
	if !n.gukTest || n.stepPlaced {
		return ""
	}
	switch n.CopyOf {
	case 166246:
		return "Scepter of the Mire"
	case hoptorRow:
		return "Graveknight's Reprisal"
	case gukAssassinRow:
		return "Blackveil Shiv"
	case buggupRow:
		return "Pactbreaker's Fist"
	case shutakiRow:
		return "Splitcap Strike"
	case chareekRow:
		return "Flanking Thrust"
	case 166193:
		return "Carrion Bite"
	}
	return ""
}
