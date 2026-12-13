package entity

import (
	"math"
	"strings"
	"time"

	"github.com/eqoa/server/internal/worlds"
)

// The lesser names each have one move. All use the same pull, targeting,
// cleanup and damage paths as the ward casters and upper halls.
func (w *World) warnGukMoveLocked(f *gukMini, party gukParty, now time.Time) {
	b := f.boss
	at := npcSpot(b)
	switch b.CopyOf {
	case templarRow:
		f.begin(shieldTurn, now, 4)
		f.Heading = b.Facing
		b.stopMoving()
		w.showGukMarkLocked(f, "shield", "Shield Turn", worlds.GukShield, at.ahead(b.Facing, 1), b.Facing, 1)
		w.gukTellLocked(b, party, "Shield Turn! A direct hit from behind breaks the shield. Front hits deal 75%% less for 4s.")
	case wardenRow:
		p := party.farthest(b)
		seconds := 5
		if len(party) == 1 {
			seconds = 2
		}
		f.begin(shackles, now, seconds)
		f.Target = p.ServerID
		w.applyGukEffectLocked(f, p, gukRoot, f.At)
		w.showGukMarkLocked(f, "lock", "Ankle Lock", worlds.GukLock, playerSpot(p), p.Facing, 1)
		w.gukTellLocked(b, party, "%s is shackled for %ds! An ally can strike the lock to break it.", p.Name, seconds)
	case captainRow:
		f.begin(threeBeats, now, 1)
		f.Check = (4*b.MaxHP + 99) / 100
		w.pauseGukMiniLocked(f)
		w.showBeatLocked(f)
		w.gukTellLocked(b, party, "Three Beats! Deal %d damage before beat three to stop the rally!", f.Check)
	case invokerRow:
		p := party.pick(b.CurrentEnemy)
		f.begin(jadeFirst, now, 2)
		f.Origin = playerSpot(p)
		w.showGukMarkLocked(f, "echo", "Jade Echo", worlds.ShutakiGreenRing.Unsafe, f.Origin, 0, 2/worlds.ShutakiBedRadius)
		w.showGukMarkLocked(f, "jade", "Jade Totem", worlds.ShutakiGreenCap, f.Origin, 0, .45)
		w.gukTellLocked(b, party, "Jade Echo at %s! Leave the circle. It hits in 2s and again 2s later.", p.Name)
	case cabalisRow:
		f.begin(staffRaised, now, 2)
		w.showGukMarkLocked(f, "staff", "Retribution", worlds.GukFork, at, b.Facing, 1.5)
		w.gukTellLocked(b, party, "The staff rises! Stop direct attacks in 2s. Breaking three skulls hurts everyone.")
	case channelerRow:
		p := party.farthest(b)
		f.begin(stolenBreath, now, 1)
		f.Target, f.Count = p.ServerID, 4
		w.gukLinkLocked(f, "drain", at, playerSpot(p))
		w.gukTellLocked(b, party, "Stealing %s's breath! Cross the beam or move into melee.", p.Name)
	case gathererRow:
		f.begin(quickHarvest, now, 5)
		for i, key := range [...]string{"left", "right"} {
			s := w.nearGukSpotLocked(at, b.Facing+float32(i)*math.Pi, 2.5)
			w.showGukMarkLocked(f, key, "Quick Harvest", worlds.ShutakiGreenCap, s, 0, .55)
		}
		w.gukTellLocked(b, party, "Quick Harvest! Trample both mushrooms in 5s or each shields me for 6%%.")
	case devoutRow:
		f.begin(spores, now, 1)
		w.showGukMarkLocked(f, "spores", "Sleeping Spores", worlds.ShutakiBlueCap, at, 0, .6)
		w.gukTellLocked(b, party, "Sleeping Spores in 2s! Stand still for the last second. Keep casting.")
	case executionerRow:
		for _, p := range party {
			if p.HP*100 >= 40*p.MaxHP {
				continue
			}
			f.begin(verdict, now, 4)
			f.Target, f.Check = p.ServerID, (4*b.MaxHP+99)/100
			w.showGukMarkLocked(f, "sentence", "Stay of Sentence", worlds.GukVerdict, playerSpot(p), p.Facing, 1)
			w.gukTellLocked(b, party, "Sentence on %s in 4s! Heal above half or deal %d damage to me.", p.Name, f.Check)
			break
		}
	}
}

func (w *World) stepGukMoveLocked(f *gukMini, party gukParty, now time.Time) {
	b := f.boss
	due := !now.Before(f.At)
	switch f.Phase {
	case shieldTurn:
		if due {
			w.finishGukCastLocked(f)
		}
	case shackles:
		if due || party.get(f.Target) == nil || len(party) == 1 && now.Sub(f.Started) >= 2*time.Second {
			w.finishGukCastLocked(f)
		}
	case threeBeats:
		if !due {
			return
		}
		f.Count++
		if f.Count < 3 {
			w.showBeatLocked(f)
			w.gukTellLocked(b, party, "Beat %d! %d damage left.", f.Count, f.Check)
			f.At = now.Add(time.Second)
			return
		}
		w.rallyGukLocked(f, now)
		w.gukTellLocked(b, party, "Beat three! Nearby fighting frogloks gain 30%% melee for 6s.")
		w.finishGukCastLocked(f)
	case jadeFirst, jadeSecond:
		if !due {
			return
		}
		if n := w.NPCs[f.Marks["jade"].id]; n != nil {
			w.broadcastNPCCastLocked(n, n.ServerID, 0, worlds.ShutakiPoisonCloud)
		}
		for _, p := range party {
			if w.gukNearLocked(f.Origin, playerSpot(p), 2) {
				w.gukHurtLocked(b, p, 20, "Jade Echo", now)
			}
		}
		if f.Phase == jadeFirst {
			f.begin(jadeSecond, now, 2)
			w.gukTellLocked(b, party, "Jade Echo repeats here in 2s!")
		} else {
			w.finishGukCastLocked(f)
		}
	case staffRaised:
		if !due {
			return
		}
		w.dropGukMarkLocked(f, "staff")
		f.begin(skulls, now, 4)
		f.Count = 3
		w.showSkullsLocked(f)
		w.gukTellLocked(b, party, "Three skulls for 4s! Hold your attacks.")
	case skulls:
		if due {
			w.finishGukCastLocked(f)
		} else {
			w.showSkullsLocked(f)
		}
	case stolenBreath:
		w.stepStolenBreathLocked(f, party, now)
	case quickHarvest:
		w.stepHarvestLocked(f, party, now)
	case spores, stillness:
		w.stepSporesLocked(f, party, now)
	case verdict:
		p := party.get(f.Target)
		if p == nil || 2*p.HP > p.MaxHP {
			w.gukTellLocked(b, party, "Sentence stayed!")
			w.finishGukCastLocked(f)
		} else if due {
			w.gukHurtLocked(b, p, 30, "Executioner's sentence", now)
			w.finishGukCastLocked(f)
		} else {
			w.showGukMarkLocked(f, "sentence", "Stay of Sentence", worlds.GukVerdict, playerSpot(p), p.Facing, 1)
		}
	}
}

func (w *World) showBeatLocked(f *gukMini) {
	w.showGukMarkLocked(f, "drum", "Three Beats", worlds.ShutakiBlueRing.Ready, npcSpot(f.boss), 0, .6+.35*float32(f.Count))
	w.broadcastNPCCastLocked(f.boss, f.boss.ServerID, 0, worlds.BuggupEarth.Effect)
}

func (w *World) clearGukRallyLocked(f *gukMini) {
	for _, id := range f.Rally {
		if n := w.NPCs[id]; n != nil && n.gukRally == f {
			n.gukRally = nil
		}
	}
	f.Rally = nil
}

func (w *World) rallyGukLocked(f *gukMini, now time.Time) {
	b := f.boss
	w.clearGukRallyLocked(f)
	f.Empowered = now.Add(6 * time.Second)
	for _, id := range w.SpatialIndex.QueryRadius(b.X, b.Z, 10) {
		n := w.NPCs[id]
		if n == nil || n.Dead || n.World != 14 || n.Instance != b.Instance || n.CurrentEnemy == 0 || n.Owner != 0 || n.petOf != 0 || n.gukProp != nil {
			continue
		}
		if n != b && !strings.Contains(strings.ToLower(n.Name), "froglok") && !strings.EqualFold(n.Race, "froglok") {
			continue
		}
		if !w.gukNearLocked(npcSpot(b), npcSpot(n), 10) {
			continue
		}
		n.gukRally = f
		f.Rally = append(f.Rally, id)
		w.broadcastNPCCastLocked(b, id, 0, worlds.BuggupFire.Effect)
	}
}

var skullKeys = [3]string{"one", "two", "three"}

func (w *World) showSkullsLocked(f *gukMini) {
	b := f.boss
	for i, key := range skullKeys {
		if i < f.Count {
			s := npcSpot(b).ahead(b.Facing+math.Pi/2, 1.25*float32(i-1))
			w.showGukMarkLocked(f, key, "Retribution", worlds.GukSkull, s, b.Facing, 1)
		} else {
			w.dropGukMarkLocked(f, key)
		}
	}
}

func (w *World) stepStolenBreathLocked(f *gukMini, party gukParty, now time.Time) {
	b := f.boss
	p := party.get(f.Target)
	if p == nil {
		w.finishGukCastLocked(f)
		return
	}
	a, z := npcSpot(b), playerSpot(p)
	if a.distance(z) <= npcReach(b) {
		w.finishGukCastLocked(f)
		return
	}
	dx, dz := z.X-a.X, z.Z-a.Z
	for _, q := range party {
		if q == p {
			continue
		}
		// The closest point on the finite segment must be between its ends.
		t := ((q.X-a.X)*dx + (q.Z-a.Z)*dz) / (dx*dx + dz*dz)
		if t <= 0 || t >= 1 {
			continue
		}
		cross := gukSpot{a.X + t*dx, a.Y + t*(z.Y-a.Y), a.Z + t*dz}
		if cross.distance(playerSpot(q)) <= .75 && absf(cross.Y-q.Y) <= 1.5 {
			w.gukTellLocked(b, party, "%s breaks the beam!", q.Name)
			w.finishGukCastLocked(f)
			return
		}
	}
	w.gukLinkLocked(f, "drain", a, z)
	if now.Before(f.At) {
		return
	}
	w.gukHurtLocked(b, p, 5, "Stolen Breath", now)
	f.Count--
	if f.Count == 0 || p.IsDead() {
		w.finishGukCastLocked(f)
		return
	}
	f.At = now.Add(time.Second)
}

func (w *World) stepHarvestLocked(f *gukMini, party gukParty, now time.Time) {
	for key, m := range f.Marks {
		for _, p := range party {
			if w.gukNearLocked(m.Spot, playerSpot(p), 1) {
				w.dropGukMarkLocked(f, key)
				break
			}
		}
	}
	if len(f.Marks) == 0 || !now.Before(f.At) {
		if n := len(f.Marks); n > 0 {
			f.Shield += n * 6 * f.boss.MaxHP / 100
			w.gukTellLocked(f.boss, party, "Quick Harvest! %d damage absorbed by my shield.", f.Shield)
		}
		w.finishGukCastLocked(f)
	}
}

func (w *World) stepSporesLocked(f *gukMini, party gukParty, now time.Time) {
	b := f.boss
	if f.Phase == spores {
		if now.Before(f.At) {
			return
		}
		f.begin(stillness, now, 1)
		f.Steps = make(map[EntityID]gukStep)
		for _, p := range party {
			f.Steps[p.ServerID] = gukStep{Start: playerSpot(p)}
		}
		w.showGukMarkLocked(f, "spores", "Hold still", worlds.GukFeet, npcSpot(b), 0, 1.5)
		w.gukTellLocked(b, party, "Hold still now!")
		return
	}
	for _, p := range party {
		f.noteStep(p)
		if !now.Before(f.At) && f.Steps[p.ServerID].Moved {
			w.gukHurtLocked(b, p, 20, "Sleeping Spores", now)
			w.applyGukEffectLocked(f, p, gukSlow, now.Add(3*time.Second))
		}
	}
	if !now.Before(f.At) {
		w.finishGukCastLocked(f)
	}
}

type gukStep struct {
	Start gukSpot
	Moved bool
}

func (f *gukMini) noteStep(p *Player) {
	if s, ok := f.Steps[p.ServerID]; ok && !s.Moved && s.Start.distance(playerSpot(p)) > .15 {
		s.Moved = true
		f.Steps[p.ServerID] = s
	}
}
