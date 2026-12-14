package entity

import (
	"time"

	"github.com/eqoa/pkg/pkg/buffer"
	"github.com/eqoa/server/internal/protocol"
	"github.com/eqoa/server/internal/session"
)

const (
	icetombRimeMarker byte = 0xFF
	icetombRimeCircle byte = 1
	icetombRimeBreath byte = 2
	icetombRimeMarks  byte = 3
)

// One cast has a single impact time and up to four targets. Only the local
// player is represented by zero. All other IDs belong to the viewer's slots.
type icetombRimeView struct {
	impact   time.Time
	instance uint32
	objects  [4]uint32
	world, n byte
}

// Run after visibility, even if the player has personal NPC debuffs off.
// A late viewer or a newly visible target gets only the remaining warning.
func (w *World) icetombRimeViewLocked(s *session.Session, p *Player, now time.Time) {
	vs, _ := s.VisibilityState().(*VisibilityState)
	if vs == nil {
		return
	}
	var view icetombRimeView
	if in := w.dungeons.insts[p.Instance]; in != nil && in.icetomb != nil {
		f := in.icetomb
		if !f.done && f.raid != nil && now.Before(f.kit.brandImpact) && w.dungeons.defs[in.def].World == p.World {
			for _, m := range f.raid.marks {
				target := w.Players[m.id]
				if target == nil || target.World != p.World || target.Instance != in.id || target.IsDead() {
					continue
				}
				var id uint32
				if target != p {
					id = w.objectIDForEntityLocked(s, m.id)
					if id == 0 {
						continue
					}
				}
				view.objects[view.n] = id
				view.n++
				if int(view.n) == len(view.objects) {
					break
				}
			}
			if view.n > 0 {
				view.impact, view.instance, view.world = f.kit.brandImpact, in.id, p.World
			}
		}
	}
	last := vs.rimeSent
	if view == last {
		return
	}
	vs.rimeSent = view
	var left uint32
	if view.n == 0 {
		view.world, view.instance = last.world, last.instance
	} else {
		left = uint32(max(1, view.impact.Sub(now)/time.Millisecond))
	}
	// Rime kind 3 replaces the entire set. Older outline readers ignore
	// unknown kinds. A zero time and count clear just this instance's marks.
	sendGroupMsg(s, protocol.OpcodeCinderPool, func(b *buffer.Writer) {
		b.WriteByte(icetombRimeMarker)
		b.WriteByte(view.world)
		b.WriteUint32(view.instance)
		b.WriteByte(icetombRimeMarks)
		b.WriteUint32(left)
		b.WriteByte(view.n)
		for _, id := range view.objects[:view.n] {
			b.WriteUint32(id)
		}
	})
}

type icetombSacrificeView struct {
	instance, object uint32
	world, stacks    byte
}

// Use the King's id on this viewer's channels, including after a slot change
// or reconnect. No targeting, aggro, caster or party membership is required.
func (w *World) icetombSacrificeViewLocked(s *session.Session, p *Player) {
	vs, _ := s.VisibilityState().(*VisibilityState)
	if vs == nil {
		return
	}
	var view icetombSacrificeView
	if in := w.dungeons.insts[p.Instance]; in != nil && in.icetomb != nil && !in.icetomb.done && in.icetomb.raid != nil {
		f := in.icetomb
		if b := w.NPCs[f.boss]; b != nil && !b.Dead && b.World == p.World && b.Instance == p.Instance {
			if oid := w.objectIDForEntityLocked(s, f.boss); oid != 0 {
				view = icetombSacrificeView{instance: in.id, object: oid, world: b.World, stacks: byte(f.raid.stacks)}
			}
		}
	}
	last := vs.sacrificeSent
	if view == last {
		return
	}
	vs.sacrificeSent = view
	if view.object == 0 {
		if last.stacks == 0 {
			return
		}
		view = last
		view.stacks = 0
	}
	sendGroupMsg(s, protocol.OpcodeCutscene, func(b *buffer.Writer) {
		b.WriteByte(protocol.DungeonSacrifice)
		b.WriteUint32(view.instance)
		b.WriteUint32(view.object)
		b.WriteByte(view.world)
		b.WriteByte(view.stacks)
	})
}

// Icetomb's outlines share the pool channel after the client advertises
// support. The marker distinguishes the added shape and key from world IDs.
func sendIcetombRime(s *session.Session, world uint8, inst uint32, shape byte, id EntityID,
	left uint32, x, y, z, radius, dx, dz, width float32) {
	if !s.DungeonAnnouncements() {
		return
	}
	sendGroupMsg(s, protocol.OpcodeCinderPool, func(b *buffer.Writer) {
		b.WriteByte(icetombRimeMarker)
		b.WriteByte(world)
		b.WriteUint32(inst)
		b.WriteByte(shape)
		b.WriteUint32(uint32(id))
		b.WriteUint32(left)
		if left > 0 {
			b.WriteFloat32(x)
			b.WriteFloat32(y)
			b.WriteFloat32(z)
			b.WriteFloat32(radius)
			if shape == icetombRimeBreath {
				b.WriteFloat32(dx)
				b.WriteFloat32(dz)
				b.WriteFloat32(width)
			}
		}
	})
}

func (w *World) icetombClearBreathLocked(in *dungeonInst) {
	f := in.icetomb
	if f.raid == nil {
		return
	}
	if f.raid.breathTarget != 0 {
		w.icetombDropLocked(in, f.raid.breathTarget)
		f.raid.breathTarget = 0
	}
	world := w.dungeons.defs[in.def].World
	for sess := range f.raid.breathViewers {
		if sess.CharacterInWorld() {
			sendIcetombRime(sess, world, in.id, icetombRimeBreath, f.boss, 0, 0, 0, 0, 0, 0, 0, 0)
		}
	}
	f.raid.breathViewers = nil
}

func (w *World) icetombBreathTargetLocked(in *dungeonInst, b *NPC, beam mythicBeam) {
	at := [3]float32{beam.x + beam.dx*icetombFinalBreathReach, b.Y, beam.z + beam.dz*icetombFinalBreathReach}
	n := w.icetombRaidSpawnLocked(in, "Frost Breath", at, 0, 1, 1, true)
	n.NoSelect = true
	in.icetomb.raid.breathTarget = n.ServerID
}

func (w *World) icetombBreathOutlineLocked(in *dungeonInst, b *NPC, now time.Time, reach, halfWidth float32) {
	f := in.icetomb
	left := f.kit.pauseUntil.Sub(now)
	if left <= 0 {
		return
	}
	for sess := range f.raid.breathViewers {
		p := w.sessionPlayerLocked(sess)
		if !sess.CharacterInWorld() || p == nil || p.World != b.World || p.Instance != in.id {
			if sess.CharacterInWorld() {
				sendIcetombRime(sess, b.World, in.id, icetombRimeBreath, b.ServerID, 0, 0, 0, 0, 0, 0, 0, 0)
			}
			delete(f.raid.breathViewers, sess)
		}
	}
	for _, p := range w.raidPlayersLocked(b.World, in.id) {
		sess := w.findSessionByEntityIDLocked(p.ServerID)
		if sess == nil || !sess.DungeonAnnouncements() {
			continue
		}
		if _, shown := f.raid.breathViewers[sess]; shown {
			continue
		}
		if f.raid.breathViewers == nil {
			f.raid.breathViewers = make(map[*session.Session]struct{})
		}
		f.raid.breathViewers[sess] = struct{}{}
		beam := f.kit.beam
		sendIcetombRime(sess, b.World, in.id, icetombRimeBreath, b.ServerID, uint32(max(1, left/time.Millisecond)),
			beam.x, b.Y, beam.z, reach, beam.dx, beam.dz, halfWidth)
	}
}
