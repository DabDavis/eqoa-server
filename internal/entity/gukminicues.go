package entity

import (
	"math"

	"github.com/eqoa/server/internal/worlds"
)

// Store the footprint, not the actor's water-adjusted drawing height. Rebuild
// these disposable actors from the footprints after a keep restart.
type gukMark struct {
	Name          string
	Model         int64
	Spot          gukSpot
	Heading, Size float32
	id            EntityID
}

func (w *World) showGukMarkLocked(f *gukMini, key, name string, model int64, s gukSpot, heading, size float32) {
	if f.Marks == nil {
		f.Marks = make(map[string]*gukMark)
	}
	m := f.Marks[key]
	if m != nil && m.Model == model && m.Name == name {
		if n := w.NPCs[m.id]; n != nil && n.gukProp == f {
			if s != m.Spot {
				w.SpatialIndex.Update(n.ServerID, n.X, n.Z, s.X, s.Z)
				n.X, n.Y, n.Z = s.X, w.gukDrawHeightLocked(f.boss, s), s.Z
			}
			n.Facing, n.Size = heading, size
			m.Spot, m.Heading, m.Size = s, heading, size
			return
		}
	}
	w.dropGukMarkLocked(f, key)
	m = &gukMark{Name: name, Model: model, Spot: s, Heading: heading, Size: size}
	m.id = w.placeGukFloorLocked(f.boss, name, model, s.X, s.Y, s.Z, heading, size)
	n := w.NPCs[m.id]
	n.gukProp = f
	switch model {
	case worlds.GukBlood, worlds.GukSteel:
		n.NoSelect = false // Talk only
	case worlds.GukLock:
		n.NoSelect, n.NPCType = false, 0 // takes direct strikes, never regular damage
	}
	f.Marks[key] = m
}

func (w *World) dropGukMarkLocked(f *gukMini, key string) {
	if m := f.Marks[key]; m != nil {
		if n := w.NPCs[m.id]; n != nil && n.gukProp == f {
			w.removeNPCLocked(n)
		}
		delete(f.Marks, key)
	}
}

func (w *World) clearGukMarksLocked(f *gukMini) {
	for key := range f.Marks {
		w.dropGukMarkLocked(f, key)
	}
}

func (w *World) gukLinkLocked(f *gukMini, key string, a, b gukSpot) {
	mid := gukSpot{(a.X + b.X) / 2, (a.Y + b.Y) / 2, (a.Z + b.Z) / 2}
	w.showGukMarkLocked(f, key, "Tether", worlds.GukTether, mid, headingTo(b.X-a.X, b.Z-a.Z), max(.1, a.distance(b)))
}

// Favor the hand-checked room spots, but do not put a solution behind a
// corner when the party pulls a boss down the passage. Try nearby dry or
// level ground in rings, then fall back to the caller's safe solo variant.
func (w *World) gukFloorSpotLocked(from, at gukSpot) (gukSpot, bool) {
	y, ok := w.gukLandingFloorLocked(14, from.X, from.Y, from.Z, at.X, at.Z)
	return gukSpot{at.X, y, at.Z}, ok
}
func (w *World) gukPairLocked(b *NPC, a, c gukSpot) (gukSpot, gukSpot, bool) {
	o := npcSpot(b)
	pair := func(a, c gukSpot) (gukSpot, gukSpot, bool) {
		x, ok := w.gukFloorSpotLocked(o, a)
		z, ok2 := w.gukFloorSpotLocked(o, c)
		clear := ok && ok2 && w.gukNearLocked(x, z, 7)
		if clear && b.CopyOf == mugwerpRow {
			clear = !w.waterAtLocked(14, x.X, x.Y+.1, x.Z) && !w.waterAtLocked(14, z.X, z.Y+.1, z.Z)
		}
		return x, z, clear
	}
	if o.distance(a) <= 10 && o.distance(c) <= 10 {
		if x, z, ok := pair(a, c); ok {
			return x, z, true
		}
	}
	for _, d := range [...]float32{3, 2.25} {
		for i := 0; i < 8; i++ {
			h := float32(math.Pi/8) * float32(i)
			if x, z, ok := pair(o.ahead(h, d), o.ahead(h, -d)); ok {
				return x, z, true
			}
		}
	}
	return gukSpot{}, gukSpot{}, false
}
