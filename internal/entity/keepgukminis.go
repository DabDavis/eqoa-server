package entity

import (
	"slices"
	"time"
)

// Only active fights and the mummy's location need a snapshot. In a saved
// pull the player slots hold character IDs, while Rally and Boss are NPC
// references. Marker IDs are ephemeral and are never written to the keep.
type keptGukMini struct {
	Boss    EntityID
	Pull    *gukPull
	Grave   gukSpot
	Buried  bool
	MummyHP int
}

// Copy even the mutable maps. The keep may be encoded after the lock is
// released, when the next visible update has already moved a marker.
func (p *gukPull) copyForPlayers(ref func(EntityID) EntityID) *gukPull {
	c := *p
	c.Target, c.Partner = ref(p.Target), ref(p.Partner)
	if p.Rescuers != nil {
		c.Rescuers = make(map[EntityID]time.Time, len(p.Rescuers))
		for id, s := range p.Rescuers {
			if to := ref(id); to != 0 {
				c.Rescuers[to] = s
			}
		}
	}
	c.LastCarrier, c.LastBearer = ref(p.LastCarrier), ref(p.LastBearer)
	c.Rally = slices.Clone(p.Rally)
	c.Steps = make(map[EntityID]gukStep, len(p.Steps))
	for id, s := range p.Steps {
		if to := ref(id); to != 0 {
			c.Steps[to] = s
		}
	}
	c.Effects = make(map[EntityID]gukEffect, len(p.Effects))
	for id, e := range p.Effects {
		if to := ref(id); to != 0 {
			c.Effects[to] = e
		}
	}
	c.Marks = make(map[string]*gukMark, len(p.Marks))
	for key, mark := range p.Marks {
		m := *mark
		m.id = 0
		c.Marks[key] = &m
	}
	return &c
}

func (w *World) keepGukMinisLocked(in *dungeonInst) []keptGukMini {
	var out []keptGukMini
	for _, f := range in.gukMinis {
		b := f.boss
		if b.Dead || b.Owner != 0 || w.NPCs[b.ServerID] != b {
			continue
		}
		k := keptGukMini{Boss: b.ServerID, Grave: f.grave, Buried: f.buried}
		if b.CopyOf == vahkRow && !f.buried {
			for _, p := range w.creaturePetsOfLocked(b.ServerID) {
				if p.CopyOf == mummyRow && !p.Dead {
					k.Grave, k.MummyHP = npcSpot(p), p.HP
				}
			}
		}
		if f.gukPull != nil && b.CurrentEnemy != 0 {
			k.Pull = f.copyForPlayers(func(id EntityID) EntityID { return EntityID(w.keepDungeonRefLocked(id).Char) })
		}
		if k.Pull != nil || k.Buried || k.MummyHP > 0 {
			out = append(out, k)
		}
	}
	return out
}

func (w *World) restoreGukMinisLocked(saved []keptGukMini, ids map[EntityID]EntityID, pause time.Duration) {
	for _, k := range saved {
		b := w.NPCs[ids[k.Boss]]
		if b == nil || b.gukMini == nil {
			continue
		}
		f := b.gukMini
		if b.CopyOf == vahkRow {
			w.restoreGukMummyLocked(f, k)
		}
		if k.Pull == nil || b.CurrentEnemy == 0 {
			continue
		}
		f.gukPull = k.Pull.copyForPlayers(func(id EntityID) EntityID {
			if id == 0 {
				return 0
			}
			return w.dungeonRefLocked(keptDungeonRef{Char: uint32(id)}, ids)
		})
		shiftDungeonTimes(pause, &f.Next, &f.At, &f.Started, &f.Stagger, &f.Exposed, &f.Empowered)
		for id, s := range f.Rescuers {
			f.Rescuers[id] = s.Add(pause)
		}
		for i, id := range f.Rally {
			f.Rally[i] = ids[id]
			if n := w.NPCs[ids[id]]; n != nil && n.Instance == b.Instance {
				n.gukRally = f
			}
		}
		if f.Phase == formation {
			w.braceKnightsLocked(f, true)
		}
		if k.Pull.Target != 0 && f.Target == 0 {
			w.finishGukCastLocked(f)
			continue
		}
		effects := f.Effects
		f.Effects = nil
		for id, e := range effects {
			w.applyGukEffectLocked(f, w.Players[id], e.Kind, e.Until.Add(pause))
		}
		marks := f.Marks
		f.Marks = nil
		for key, m := range marks {
			// A keep from the earlier prototype may name a patch-only
			// model. Cancel that cast safely, including any root.
			if gukDiscBodies[m.Body] == 0 {
				w.finishGukCastLocked(f)
				break
			}
			w.showGukMarkLocked(f, key, m.Name, m.Body, m.Spot, m.Heading, m.Size)
		}
	}
}

func (w *World) restoreGukMummyLocked(f *gukMini, k keptGukMini) {
	b := f.boss
	f.grave, f.buried = k.Grave, k.Buried
	if k.Buried {
		// The normal creature-pet sweep creates one pet per owner life.
		// This life has already had its servant, even if its corpse decayed.
		for _, pet := range w.creaturePetsOfLocked(b.ServerID) {
			if pet.CopyOf == mummyRow {
				w.removeCreaturePetLocked(pet)
			}
		}
		if w.cpets.owners == nil {
			w.cpets.owners = make(map[EntityID]*creaturePetOwner)
		}
		w.cpets.owners[b.ServerID] = &creaturePetOwner{gen: b.spawnGen, made: true}
	} else if k.MummyHP > 0 {
		w.creaturePetsForLocked(b, time.Now())
		for _, p := range w.creaturePetsOfLocked(b.ServerID) {
			if p.CopyOf != mummyRow {
				continue
			}
			w.SpatialIndex.Update(p.ServerID, p.X, p.Z, k.Grave.X, k.Grave.Z)
			p.X, p.Y, p.Z = k.Grave.X, k.Grave.Y, k.Grave.Z
			p.HP = min(p.MaxHP, k.MummyHP)
			if b.CurrentEnemy != 0 {
				w.joinAddLocked(p, b)
			}
		}
	}
}
