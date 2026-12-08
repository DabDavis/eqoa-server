package entity

import (
	"slices"
	"time"

	"github.com/eqoa/server/internal/session"
)

const (
	GukTestWorld                = 14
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
		if d.Key != "guk" || d.World != GukTestWorld {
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

// Apply the test encounter's HP after the class template has rounded its figure.
func (n *NPC) gukTestMaxHP(normal int) int {
	if !n.gukTest || n.stepPlaced {
		return normal
	}
	switch n.CopyOf {
	case shutakiRow:
		return (5*normal + 1) / 2
	case gukAssassinRow:
		if n.shadowOf != nil {
			return assassinShadowHP
		}
		return 100_000
	}
	return normal
}

// Additional loot is only rolled by the Shutaki spawned by the test board.
func (n *NPC) GukTestLootKey() string {
	if n.isTestShutaki() {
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

// StartGukTestRun opens a new copy even if the GM already owns a run or has
// a test-dungeon lockout. The board handler checks current account access and
// client support before passing the nearby party. Queue all travel to this
// exact copy under the world lock, including when two GMs use the board.
func (w *World) StartGukTestRun(sess *session.Session, board EntityID, party []*session.Session, now time.Time) string {
	w.mu.Lock()
	defer w.mu.Unlock()
	p := w.sessionPlayerLocked(sess)
	b := w.NPCs[board]
	if !w.dungeons.on || !w.gukWardEnabled || board == 0 || board != w.gukTestBoard || b == nil || b.Dead || b.Name != GukTestBoardName {
		return "The Guk test board is closed."
	}
	if p == nil || !p.GM {
		return "Only a GM can start a fresh test instance."
	}
	if p.IsDead() || p.respawnPending() || p.Reliving() || w.travelDueLocked(p) || p.World != b.World || distXZ(p.X, p.Z, b.X, b.Z) > DungeonBoardReplyReach {
		return "Return to the Guk test board to start a fresh instance."
	}
	def := w.dungeonByKeyViaLocked(gukTestKey, GukTestBoardName)
	if def < 0 || !sess.HoldsServerWorld(w.dungeons.defs[def].World) {
		return "Your game cannot enter the Guk test dungeon."
	}
	if len(w.dungeons.insts) >= w.dungeons.set.MaxInstances {
		return dungeonLineFull
	}
	in := w.dungeonOpenLocked(def, p, now)
	delete(w.dungeons.lockouts, dungeonLock{p.CharServerID, gukTestKey})
	w.sendIntoDungeonLocked(sess, p, in, now)
	for _, ms := range party {
		m := w.sessionPlayerLocked(ms)
		if m == nil || m == p || p.GroupID == 0 || m.GroupID != p.GroupID || m.IsDead() || m.respawnPending() || m.Reliving() ||
			w.travelDueLocked(m) || m.World != p.World || distXZ(m.X, m.Z, p.X, p.Z) > GroupTravelReach {
			continue
		}
		if why, locked := w.dungeonLockedOutLocked(m.CharServerID, def, in, now); locked {
			w.sendColoredLocked(ms, why, dungeonColour)
			continue
		}
		w.sendIntoDungeonLocked(ms, m, in, now)
	}
	return ""
}
