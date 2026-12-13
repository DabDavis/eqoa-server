package entity

import (
	"slices"
	"time"
)

// These are encounter effects. They never enter a character's spell list,
// stack with a second copy of themselves or survive leaving their source.
type gukEffect struct {
	Kind  string
	Until time.Time
}

const (
	gukRoot = "root"
	gukSlow = "slow"
	gukWeak = "weak"
)

func (p *Player) gukSpeed() float32 {
	speed := float32(1)
	for f, e := range p.gukEffects {
		if p.Instance != f.boss.Instance || p.World != f.boss.World {
			continue
		}
		switch e.Kind {
		case gukRoot:
			return 0
		case gukSlow:
			speed = .5
		}
	}
	return speed
}

func (w *World) sendGukSpeedLocked(p *Player, before float32) {
	if after := p.SpeedNow(); before != after && w.SessionManager != nil {
		if s := w.findSessionByEntityIDLocked(p.ServerID); s != nil {
			sendPlayerSpeed(s, after)
		}
	}
}

func (w *World) applyGukEffectLocked(f *gukMini, p *Player, kind string, until time.Time) {
	if !w.gukMemberLocked(f.boss, p) {
		return
	}
	before := p.SpeedNow()
	if p.gukEffects == nil {
		p.gukEffects = make(map[*gukMini]gukEffect)
	}
	if f.Effects == nil {
		f.Effects = make(map[EntityID]gukEffect)
	}
	e := gukEffect{kind, until}
	p.gukEffects[f], f.Effects[p.ServerID] = e, e
	if kind == gukRoot {
		p.VelX, p.VelY, p.VelZ = 0, 0, 0
	}
	w.sendGukSpeedLocked(p, before)
}

func (w *World) clearGukEffectLocked(f *gukMini, id EntityID) {
	delete(f.Effects, id)
	if p := w.Players[id]; p != nil && p.gukEffects != nil {
		before := p.SpeedNow()
		delete(p.gukEffects, f)
		if len(p.gukEffects) == 0 {
			p.gukEffects = nil
		}
		w.sendGukSpeedLocked(p, before)
	}
}

func (w *World) trimGukEffectsLocked(f *gukMini, now time.Time) {
	for id, e := range f.Effects {
		if !now.Before(e.Until) || !w.gukMemberLocked(f.boss, w.Players[id]) {
			w.clearGukEffectLocked(f, id)
		}
	}
}

// The player's actions and facing still go through. Pin the position even
// on shards running the optional movement checker in observation mode.
func (w *World) holdGukPlayerLocked(p *Player, x, z float32, now time.Time) {
	if absf(x-p.X) > .25 || absf(z-p.Z) > .25 {
		p.mv.serverMoved(p, now, true)
		w.sendMoveBackLocked(p, p.World, p.X, p.Y, p.Z)
	}
}

func (n *NPC) gukPaused(now time.Time) bool {
	f := n.gukMini
	if f == nil || f.gukPull == nil {
		return false
	}
	switch f.Phase {
	case terms, biteWindup, deathRoll, threeBeats:
		return true
	}
	return now.Before(f.Stagger)
}

// Drop attacks already being wound up too. The boss remains damageable.
func (w *World) pauseGukMiniLocked(f *gukMini) {
	b := f.boss
	b.stopMoving()
	b.endRound()
	if b.tfight != nil {
		b.tfight.swings = nil
	}
	w.npcCasts = slices.DeleteFunc(w.npcCasts, func(c *npcCast) bool { return c.npc == b })
	w.critStrikes = slices.DeleteFunc(w.critStrikes, func(c critStrike) bool { return c.npc == b })
}

func (w *World) staggerGukMiniLocked(f *gukMini, now time.Time, d time.Duration) {
	f.Stagger = now.Add(d)
	w.pauseGukMiniLocked(f)
}

// Sample accepted steps as well as encounter ticks. Walking out and back
// between ticks breaks a continuous rescue or a Devout standstill.
func (w *World) noteGukStepLocked(p *Player, now time.Time) {
	in := w.dungeons.insts[p.Instance]
	if in == nil {
		return
	}
	for _, f := range in.gukMinis {
		if f.gukPull == nil || now.After(f.At) {
			continue
		}
		switch f.Phase {
		case stillness:
			f.noteStep(p)
		case deathRoll:
			if f.Rescuer == p.ServerID && !w.gukNearLocked(f.Marks["tail"].Spot, playerSpot(p), tailRadius) {
				f.Rescuer, f.Since = 0, time.Time{}
			}
		}
	}
}
