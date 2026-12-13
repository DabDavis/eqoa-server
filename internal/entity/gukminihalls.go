package entity

import (
	"math"
	"time"
)

func (w *World) warnGukHallLocked(f *gukMini, party gukParty, now time.Time) {
	b := f.boss
	switch b.CopyOf {
	case trubRow:
		if w.fallenKnightsLocked(f) == 2 {
			return
		}
		f.begin(formation, now, 5)
		w.braceKnightsLocked(f, true)
		w.gukTellLocked(b, party, "Vis knights, plant your feet! Pull Trub more than 4m from both knights.")
		w.stepFormationLocked(f, party, now)
	case gukAgraRow:
		p := party.pick(b.CurrentEnemy)
		f.Target = p.ServerID
		f.begin(backMark, now, 3)
		w.gukTellLocked(b, party, "Guard %s's back in 3s! An ally or wall turns the mist into a wisp.", p.Name)
		w.stepBackMarkLocked(f, party, now)
	case gnawtoothRow:
		w.warnBiteLocked(f, party, now)
	}
}

func (w *World) stepGukHallLocked(f *gukMini, party gukParty, now time.Time) {
	switch f.Phase {
	case formation:
		w.stepFormationLocked(f, party, now)
	case backMark:
		w.stepBackMarkLocked(f, party, now)
	case biteWindup:
		if !now.Before(f.At) {
			w.snapLocked(f, party, now)
		}
	case deathRoll:
		w.stepRollLocked(f, party, now)
	}
}

func (w *World) gukKnightLocked(f *gukMini, id EntityID) *NPC {
	k := w.NPCs[id]
	if k == nil || k.Dead || k.Instance != f.boss.Instance || (k.CopyOf != 165973 && k.CopyOf != 165976) {
		return nil
	}
	return k
}

func (w *World) fallenKnightsLocked(f *gukMini) int {
	n := 0
	for _, id := range f.knights {
		if w.gukKnightLocked(f, id) == nil {
			n++
		}
	}
	return n
}

func (w *World) braceKnightsLocked(f *gukMini, on bool) {
	for _, id := range f.knights {
		if k := w.gukKnightLocked(f, id); k != nil {
			k.gukBraced = on && k.Owner == 0
			if k.gukBraced {
				k.stopMoving()
			}
		}
	}
}

// Recheck the two real bodies on every hit as well as every visible update.
// A death or a pull across the four-unit boundary takes effect immediately.
func (w *World) trubLinksLocked(f *gukMini, draw bool) int {
	n := 0
	for i, keys := range knightLinks {
		k := w.gukKnightLocked(f, f.knights[i])
		if k != nil && k.gukBraced && k.Owner == 0 && w.gukNearLocked(npcSpot(f.boss), npcSpot(k), 4) {
			n++
			if draw {
				w.gukLinkLocked(f, keys, npcSpot(f.boss), npcSpot(k))
			}
		} else if draw {
			for _, key := range keys {
				w.dropGukMarkLocked(f, key)
			}
		}
	}
	return n
}

func (w *World) stepFormationLocked(f *gukMini, party gukParty, now time.Time) {
	if !now.Before(f.At) {
		w.finishGukCastLocked(f)
		return
	}
	if w.trubLinksLocked(f, true) == 0 && !f.Broken {
		f.Broken = true
		w.staggerGukMiniLocked(f, now, 3*time.Second)
		w.gukTellLocked(f.boss, party, "The line has broken! Trub staggers for 3s.")
	}
}

func (w *World) gukAgraCalledLocked(agra *NPC, now time.Time) {
	f := agra.gukMini
	if f == nil {
		return
	}
	w.pullGukMiniLocked(f, now)
	w.finishGukCastLocked(f)
	f.Next = now.Add(5 * time.Second)
}

func (w *World) backCoveredLocked(p *Player, party gukParty) bool {
	at := playerSpot(p)
	for _, q := range party {
		if q == p {
			continue
		}
		s := playerSpot(q)
		d := at.distance(s)
		if d > 0 && at.forward(s, p.Facing) <= -d*float32(math.Cos(math.Pi/4)) && w.gukNearLocked(at, s, 2.5) {
			return true
		}
	}
	// A wall at torso height counts, a slope underfoot does not.
	back := at.ahead(p.Facing, -1.5)
	g, ok := w.ground.(Sight)
	return ok && !g.Sees(p.World, p.X, p.Y+1.2, p.Z, back.X, back.Y+1.2, back.Z)
}

func (w *World) stepBackMarkLocked(f *gukMini, party gukParty, now time.Time) {
	p := party.get(f.Target)
	if p == nil {
		w.finishGukCastLocked(f)
		return
	}
	covered := w.backCoveredLocked(p, party)
	if now.Before(f.At) {
		body := gukMist
		if covered {
			body = gukMending
		}
		w.showGukMarkLocked(f, "hand", "Watch Your Back", body, playerSpot(p).ahead(p.Facing, -1), p.Facing, 1)
		return
	}
	if covered {
		w.staggerGukMiniLocked(f, now, 3*time.Second)
		w.gukTellLocked(f.boss, party, "%s is covered! Agra staggers for 3s.", p.Name)
	} else {
		w.gukHurtLocked(f.boss, p, 35, "Agra's back strike", now)
		w.applyGukEffectLocked(f, p, gukSlow, now.Add(3*time.Second))
	}
	w.finishGukCastLocked(f)
}

const (
	tailRadius    = 1.5
	biteReach     = 4
	biteHalfAngle = math.Pi / 6
)

func (w *World) warnBiteLocked(f *gukMini, party gukParty, now time.Time) {
	b := f.boss
	s := npcSpot(b)
	f.begin(biteWindup, now, 2)
	if t := party.get(b.CurrentEnemy); t != nil && s.distance(playerSpot(t)) > .01 {
		b.Facing = headingTo(t.X-b.X, t.Z-b.Z)
	}
	f.Origin, f.Heading = s, b.Facing
	w.pauseGukMiniLocked(f)
	// Two pairs on the edges and one at the tip of the locked cone.
	for i, key := range [...]string{"near left", "far left", "near right", "far right"} {
		angle := f.Heading - biteHalfAngle
		if i >= 2 {
			angle = f.Heading + biteHalfAngle
		}
		at := s.ahead(angle, biteReach/2*float32(i%2+1))
		w.showGukMarkLocked(f, key, "Death Roll", gukEmber, at, angle, .5)
	}
	w.showGukMarkLocked(f, "jaw", "Death Roll", gukEmber, s.ahead(f.Heading, biteReach), f.Heading, .5)
	w.gukTellLocked(b, party, "Gnawtooth bites in 2s! Dodge the cone marked by wisps or get over 4m away.")
}

func (w *World) tailRingLocked(f *gukMini) (gukSpot, bool) {
	s, ok := w.gukFloorSpotLocked(f.Origin, f.Origin.ahead(f.Heading, -3))
	if !ok {
		return gukSpot{}, false
	}
	for i := 0; i < 8; i++ {
		if _, ok := w.gukFloorSpotLocked(s, s.ahead(float32(i)*math.Pi/4, tailRadius)); !ok {
			return gukSpot{}, false
		}
	}
	return s, true
}

func (w *World) snapLocked(f *gukMini, party gukParty, now time.Time) {
	var victim *Player
	closest := float32(biteReach)
	for _, p := range party {
		t := playerSpot(p)
		d := f.Origin.distance(t)
		if d > closest || d == closest && victim != nil || f.Origin.forward(t, f.Heading) < d*float32(math.Cos(biteHalfAngle)) {
			continue
		}
		victim, closest = p, d
	}
	w.clearGukMarksLocked(f)
	if victim == nil {
		w.staggerGukMiniLocked(f, now, time.Second)
		w.finishGukCastLocked(f)
		return
	}
	ring, ok := w.tailRingLocked(f)
	if len(party) < 2 || !ok {
		w.gukHurtLocked(f.boss, victim, 25, "Gnawtooth's bite", now)
		w.finishGukCastLocked(f)
		return
	}
	f.Target = victim.ServerID
	f.begin(deathRoll, now, 5)
	f.Rescuers = make(map[EntityID]time.Time)
	w.applyGukEffectLocked(f, victim, gukRoot, f.At)
	w.showGukMarkLocked(f, "tail", "Break the grip", gukMending, ring, 0, 1)
	w.gukRimLocked(f, ring, tailRadius, gukMending)
	w.gukTellLocked(f.boss, party, "%s is caught! Stand among the tail wisps for 1s before the roll in 5s.", victim.Name)
	w.stepRollLocked(f, party, now)
}

func (w *World) stepRollLocked(f *gukMini, party gukParty, now time.Time) {
	victim := party.get(f.Target)
	if victim == nil || len(party) < 2 {
		w.finishGukCastLocked(f)
		return
	}
	ring := f.Marks["tail"].Spot
	// Each ally must complete their own continuous second. Someone leaving
	// the ring neither resets a teammate's progress nor donates time to them.
	for id := range f.Rescuers {
		if party.get(id) == nil {
			delete(f.Rescuers, id)
		}
	}
	for _, p := range party {
		if p == victim || !w.gukNearLocked(ring, playerSpot(p), tailRadius) {
			delete(f.Rescuers, p.ServerID)
			continue
		}
		since, ok := f.Rescuers[p.ServerID]
		if !ok {
			f.Rescuers[p.ServerID] = now
			continue
		}
		if done := since.Add(time.Second); !done.After(f.At) && !now.Before(done) {
			w.finishGukCastLocked(f)
			f.Exposed = now.Add(5 * time.Second)
			w.gukTellLocked(f.boss, party, "%s breaks the grip! Gnawtooth takes 30%% more damage for 5s.", p.Name)
			return
		}
	}
	if now.Before(f.At) {
		return
	}
	at := playerSpot(victim)
	for _, p := range party {
		if p == victim {
			w.gukHurtLocked(f.boss, p, 40, "Death Roll", now)
		} else if w.gukNearLocked(at, playerSpot(p), 4) {
			w.gukHurtLocked(f.boss, p, 20, "Death Roll", now)
		}
	}
	w.finishGukCastLocked(f)
}
