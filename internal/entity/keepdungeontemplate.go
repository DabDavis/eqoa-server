package entity

import (
	"slices"
	"time"
)

type keptDungeonTemplate struct {
	Name       string       `json:"name,omitempty"`
	Summoned   uint32       `json:"summoned,omitempty"`
	EnragedAt  time.Time    `json:"enraged_at,omitzero"`
	EnrageNext time.Time    `json:"enrage_next,omitzero"`
	LastStand  time.Time    `json:"last_stand,omitzero"`
	Warded     time.Time    `json:"warded,omitzero"`
	Held       [2]time.Time `json:"held,omitzero"`
	BuffNext   []time.Time  `json:"buff_next,omitempty"`
	MomentNext []time.Time  `json:"moment_next,omitempty"`
	RampNext   time.Time    `json:"ramp_next,omitzero"`
	Hoptor     *keptHoptor  `json:"hoptor,omitempty"`
	Chareek    *keptChareek `json:"chareek,omitempty"`
}

func keepDungeonTemplate(n *NPC) *keptDungeonTemplate {
	f := n.tfight
	if f == nil {
		return nil
	}
	k := &keptDungeonTemplate{Name: n.TemplateName(), Summoned: f.summoned, RampNext: f.rampNext,
		BuffNext: slices.Clone(f.buffNext), MomentNext: slices.Clone(f.momentNext),
		Hoptor: keepHoptor(n, f.hoptor), Chareek: keepChareek(f.chareek)}
	if e := f.enraged; e != nil {
		k.EnragedAt, k.EnrageNext = e.at, e.next
	}
	if f.lastStand != nil {
		k.LastStand = f.lastStand.at
	}
	if f.warded != nil {
		k.Warded = f.warded.at
	}
	if h := f.held; h != nil {
		k.Held = [2]time.Time{h.at, h.until}
	}
	return k
}

func (w *World) restoreDungeonTemplateLocked(n *NPC, k *keptDungeonTemplate, ids map[EntityID]EntityID, pause time.Duration) {
	if k == nil || n.Dead {
		return
	}
	w.restoreGukTemplateLocked(n, k, ids)
	t := n.tmpl
	if t == nil || k.Name != t.Name {
		return
	}
	f := n.fight()
	f.summoned, f.rampNext = k.Summoned, k.RampNext
	shiftDungeonTimes(pause, &f.rampNext)
	if len(k.BuffNext) == len(t.selfBuffs) {
		f.buffNext = shiftedDungeonTimes(k.BuffNext, pause)
	}
	if len(k.MomentNext) == len(t.moments) {
		f.momentNext = shiftedDungeonTimes(k.MomentNext, pause)
	}
	if t.enrage != nil && !k.EnragedAt.IsZero() {
		e := &enrageOn{at: k.EnragedAt, size: n.Size, next: k.EnrageNext, e: t.enrage}
		shiftDungeonTimes(pause, &e.at, &e.next)
		f.enraged = e
		if t.enrage.Grow > 0 {
			n.Size *= float32(100+t.enrage.Grow) / 100
		}
	}
	if t.lastStand != nil && !k.LastStand.IsZero() {
		f.lastStand = &lastStandOn{at: k.LastStand.Add(pause), a: t.lastStand}
	}
	if t.ward != nil && !k.Warded.IsZero() {
		f.warded = &wardOn{at: k.Warded.Add(pause), a: t.ward}
	}
	if !k.Held[0].IsZero() {
		f.held = &holdOn{at: k.Held[0].Add(pause), until: k.Held[1].Add(pause)}
	}
}

func shiftedDungeonTimes(times []time.Time, pause time.Duration) []time.Time {
	shifted := slices.Clone(times)
	for i := range shifted {
		shiftDungeonTimes(pause, &shifted[i])
	}
	return shifted
}
