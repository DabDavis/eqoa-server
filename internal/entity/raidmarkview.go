package entity

import (
	"time"

	"github.com/eqoa/pkg/pkg/buffer"
	"github.com/eqoa/server/internal/protocol"
	"github.com/eqoa/server/internal/session"
)

// Keep Rime Mark's existing kind. A client that only knows ice ignores
// kind 4 and still gets Nagafen's chat, cast and ordinary pool boundary.
const (
	icetombRimeMarks  byte = 3
	mythicCinderBrand byte = 4
)

// Zero is the carrier on their own connection. Other IDs are local to the
// viewer. Store the actual deadline so subsequent passes do not restart it.
type raidMarkView struct {
	impact         time.Time
	instance       uint32
	objects        [4]uint32
	world, kind, n byte
}

func (w *World) raidMarksLocked(s *session.Session, p *Player, now time.Time) raidMarkView {
	in := w.dungeons.insts[p.Instance]
	if in == nil {
		return raidMarkView{}
	}
	var view raidMarkView
	add := func(target EntityID) {
		q := w.Players[target]
		if q == nil || q.World != p.World || q.Instance != in.id || q.IsDead() || int(view.n) == len(view.objects) {
			return
		}
		if q != p {
			id := w.objectIDForEntityLocked(s, target)
			if id == 0 {
				return
			}
			view.objects[view.n] = id
		}
		view.n++
	}
	if f := in.enc; f != nil && f.phase == mythicActive && !f.completed && f.world == p.World && f.brandOn != 0 && now.Before(f.brandImpact) {
		view.kind, view.impact = mythicCinderBrand, f.brandImpact
		add(f.brandOn)
	} else if f := in.icetomb; f != nil && !f.done && f.raid != nil && now.Before(f.kit.brandImpact) && w.dungeons.defs[in.def].World == p.World {
		view.kind, view.impact = icetombRimeMarks, f.kit.brandImpact
		for _, m := range f.raid.marks {
			add(m.id)
		}
	}
	if view.n == 0 {
		return raidMarkView{}
	}
	view.world, view.instance = p.World, in.id
	return view
}

// Run after visibility. A new viewer or a changed slot gets only the
// remaining time. A cancellation clears the previous kind and instance.
func (w *World) raidMarkViewLocked(s *session.Session, p *Player, now time.Time) {
	vs, _ := s.VisibilityState().(*VisibilityState)
	if vs == nil {
		return
	}
	view, last := w.raidMarksLocked(s, p, now), vs.raidMarksSent
	if view == last {
		return
	}
	vs.raidMarksSent = view
	var left uint32
	if view.n == 0 {
		view.world, view.instance, view.kind = last.world, last.instance, last.kind
	} else {
		left = uint32(max(1, view.impact.Sub(now)/time.Millisecond))
	}
	sendGroupMsg(s, protocol.OpcodeCinderPool, func(b *buffer.Writer) {
		b.WriteByte(icetombRimeMarker)
		b.WriteByte(view.world)
		b.WriteUint32(view.instance)
		b.WriteByte(view.kind)
		b.WriteUint32(left)
		b.WriteByte(view.n)
		for _, id := range view.objects[:view.n] {
			b.WriteUint32(id)
		}
	})
}
