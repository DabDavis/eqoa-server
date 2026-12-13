package entity

import "sync/atomic"

// gukFloorMarks enables the exposed-ground hatching from the optional large
// floor art pack. Shutaki's cap rings ship in the compact combat art.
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
	y = w.gukDrawHeightLocked(b, gukSpot{x, y, z})
	n := &NPC{ServerID: w.allocFreeIDLocked(), Name: name, ModelID: model,
		World: b.World, Instance: b.Instance, Temporary: true, NoLoot: true, NoSelect: true, NPCType: 0x80,
		Size: size, Level: 1, HP: 1, MaxHP: 1, X: x, Y: y, Z: z, Facing: facing,
		SpawnX: x, SpawnY: y, SpawnZ: z, SpawnFacing: facing}
	w.putNPCLocked(n)
	w.SpatialIndex.Insert(n.ServerID, x, z)
	return n.ServerID
}

func (w *World) gukDrawHeightLocked(b *NPC, s gukSpot) float32 {
	x, y, z := s.X, s.Y, s.Z
	if w.ground != nil {
		if h, _, _, ok := w.standLocked(b.World, x, y, z); ok && absf(h-y) <= 6 {
			y = h
		}
	}
	if surface, ok := w.waterSurfaceLocked(b.World, x, y+.1, z, b.Y); ok {
		y = surface
	}
	return y + .08
}
