package entity

import (
	"math"
	"slices"

	"github.com/eqoa/server/internal/worlds"
)

// Heirloom world 14. Each six-unit throat has a ceiling six units above its floor.
// The entrance crosses X at the end of the lower hall. The upper exit crosses Z.
type buggupDoor struct {
	acrossX           bool // travel across X, panel spanning Z
	plane, low, floor float32
}

var buggupDoors = [...]buggupDoor{
	{true, 24814, 28991, -2},
	{false, 29023, 24782, 4},
}

func (d buggupDoor) axes(x, z float32) (normal, along float32) {
	if d.acrossX {
		return x, z
	}
	return z, x
}

func (d buggupDoor) crosses(from [3]float32, x, y, z float32) bool {
	a, u := d.axes(from[0], from[2])
	b, v := d.axes(x, z)
	if a == b || (a-d.plane)*(b-d.plane) > 0 {
		return false
	}
	// A login exactly on the threshold can step into the room.
	if a == d.plane && b < a {
		return false
	}
	t := (d.plane - a) / (b - a)
	height, along := from[1]+t*(y-from[1]), u+t*(v-u)
	return height >= d.floor-.5 && height <= d.floor+6 && along >= d.low-.25 && along <= d.low+6.25
}

func (w *World) sealBuggupRoomLocked(f *buggupTrial, b *NPC) {
	for i, d := range buggupDoors {
		spawn := func(model int64, size, along, y float32) EntityID {
			x, z := along, d.plane
			facing := float32(0)
			if d.acrossX {
				x, z = z, x
				facing = math.Pi / 2
			}
			n := &NPC{ServerID: w.allocFreeIDLocked(), Name: "Buggup's Ward", Temporary: true, NoLoot: true,
				Instance: b.Instance, World: b.World, ModelID: model, Size: size, NPCType: 0x80, Level: 1, HP: 1, MaxHP: 1,
				X: x, Y: y, Z: z, SpawnX: x, SpawnY: y, SpawnZ: z, Facing: facing, SpawnFacing: facing}
			w.putNPCLocked(n)
			w.SpatialIndex.Insert(n.ServerID, x, z)
			return n.ServerID
		}
		for j := range f.seals[i] {
			f.seals[i][j] = spawn(worlds.GukDoorBarrier, 2, d.low+1.5+3*float32(j), d.floor)
		}
		// The stock collision box is five units wide at scale one. Center
		// it vertically so it spans the opening from sill to lintel.
		f.blockers[i] = spawn(int64(BlockerBody), 6.5/(2*blockerHalf), d.low+3, d.floor+3)
	}
}

func (w *World) openBuggupRoomLocked(f *buggupTrial, inst uint32) {
	if f.seals[0][0] == 0 {
		return
	}
	for i, row := range f.seals {
		if n := w.NPCs[f.blockers[i]]; n != nil {
			w.removeNPCLocked(n)
		}
		for _, id := range row {
			if n := w.NPCs[id]; n != nil {
				w.removeNPCLocked(n)
			}
		}
	}
	for _, p := range w.Players {
		for _, row := range f.seals {
			delete(p.door.outside, row[0]) // turnBackLocked records the first panel of each door
		}
		if p.door.back && (slices.Contains(f.seals[0][:], p.door.backDoor) || slices.Contains(f.seals[1][:], p.door.backDoor)) {
			p.door.back = false
		}
		if p.buggupMud == inst {
			w.setBuggupMudLocked(p, 0)
		}
	}
	f.seals = [2][2]EntityID{}
	f.blockers = [2]EntityID{}
}

func (w *World) sealedBuggupRoomLocked(p *Player) *buggupTrial {
	if p.World == 14 && p.Instance != 0 {
		if in := w.dungeons.insts[p.Instance]; in != nil && in.buggup != nil && in.buggup.seals[0][0] != 0 {
			return in.buggup
		}
	}
	return nil
}

func (w *World) updateBuggupMudLocked(p *Player) {
	var mud uint32
	// This single basin is flagged as slime in world 14. Sample just above
	// the feet so the slow starts on landing and ends as the player climbs out.
	nearPool := p.X >= 24786 && p.X <= 24795 && p.Z >= 29002 && p.Z <= 29011 && p.Y >= -1 && p.Y < 4
	if nearPool && p.HP > 0 && !p.respawnPending() && w.sealedBuggupRoomLocked(p) != nil {
		if (w.env == nil && p.inLiquid()) || w.waterAtLocked(p.World, p.X, p.Y+.1, p.Z) {
			mud = p.Instance
		}
	}
	w.setBuggupMudLocked(p, mud)
}

func (w *World) setBuggupMudLocked(p *Player, inst uint32) {
	if p.buggupMud == inst {
		return
	}
	before := p.SpeedNow()
	p.buggupMud = inst
	if after := p.SpeedNow(); after != before && w.SessionManager != nil {
		if s := w.findSessionByEntityIDLocked(p.ServerID); s != nil {
			sendPlayerSpeed(s, after)
		}
	}
}
