package entity

import "sync/atomic"

// gukFloorMarks spawns the Heroic Guk floor markers (Shutaki's exposed ground
// and spore glows): world.guk_floor_marks, off
// unless set. Their bodies are art of tools/art/heirloom-guk-barriers.json,
// which the served ss-art.csf does not carry (the owner, 2026-12-03: today's
// art kept, its 523 KB inflated too much for a PS2's memory); a client
// without the art would draw each marker as a placeholder body.
var gukFloorMarks atomic.Bool

// SetGukFloorMarks turns the Heroic Guk floor markers on or off.
func SetGukFloorMarks(on bool) { gukFloorMarks.Store(on) }

// A small lift clears the floor's depth buffer. In Buggup's basin the visible
// surface is the water above the floor on which the pet and the players stand.
// Off (gukFloorMarks), none is spawned and its id is 0, which no NPC has.
func (w *World) gukFloorMarkerLocked(b *NPC, name string, model int64, x, y, z, facing, size float32) EntityID {
	if !gukFloorMarks.Load() {
		return 0
	}
	return w.placeGukFloorLocked(b, name, model, x, y, z, facing, size)
}

func (w *World) placeGukFloorLocked(b *NPC, name string, model int64, x, y, z, facing, size float32) EntityID {
	if w.ground != nil {
		if h, _, _, ok := w.standLocked(b.World, x, y, z); ok && absf(h-y) <= 6 {
			y = h
		}
	}
	if surface, ok := w.waterSurfaceLocked(b.World, x, y+.1, z, b.Y); ok {
		y = surface
	}
	y += .08
	n := &NPC{ServerID: w.allocFreeIDLocked(), Name: name, ModelID: model,
		World: b.World, Instance: b.Instance, Temporary: true, NoLoot: true, NoSelect: true, NPCType: 0x80,
		Size: size, Level: 1, HP: 1, MaxHP: 1, X: x, Y: y, Z: z, Facing: facing,
		SpawnX: x, SpawnY: y, SpawnZ: z, SpawnFacing: facing}
	w.putNPCLocked(n)
	w.SpatialIndex.Insert(n.ServerID, x, z)
	return n.ServerID
}
