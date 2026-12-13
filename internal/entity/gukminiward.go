package entity

import (
	"time"

	"github.com/eqoa/server/internal/worlds"
)

const mummyRow EntityID = 166030

func (w *World) warnGukCasterLocked(f *gukMini, party gukParty, now time.Time) {
	b := f.boss
	if b.CopyOf == vahkRow {
		w.warnMaskLocked(f, party, maskPet, now)
		return
	}
	a, c, ok := w.gukPairLocked(b, gukSpot{25036, 41.42, 29306}, gukSpot{25042, 41.32, 29306})
	if !ok {
		f.Next = now.Add(time.Second)
		return
	}
	p := party.pick(b.CurrentEnemy)
	f.begin(thunderOne, now, 4)
	f.Target = p.ServerID
	for key, spot := range map[string]gukSpot{"west": a, "east": c} {
		w.showGukMarkLocked(f, key, "Storm fork", worlds.GukFork, spot, b.Facing, 1)
		w.showGukMarkLocked(f, key+" ring", "Ground lightning", worlds.ShutakiBlueRing.Safe, spot, 0, 2/worlds.ShutakiBedRadius)
	}
	w.showGukMarkLocked(f, "storm", "Borrowed Thunder", worlds.GukCloud, playerSpot(p), p.Facing, 1)
	w.gukTellLocked(b, party, "One storm. Two strikes. Run, %s! Reach one fork in 4s, then the other in 3s.", p.Name)
}

func (w *World) stepGukCasterLocked(f *gukMini, party gukParty, now time.Time) {
	b := f.boss
	if b.CopyOf == vahkRow {
		if !now.Before(f.At) {
			w.screamLocked(f, party, now)
		}
		return
	}
	p := party.get(f.Target)
	if p == nil {
		w.finishGukCastLocked(f)
		return
	}
	spot := playerSpot(p)
	w.showGukMarkLocked(f, "storm", "Borrowed Thunder", worlds.GukCloud, spot, p.Facing, 1)
	if now.Before(f.At) {
		return
	}
	w.broadcastNPCCastLocked(b, p.ServerID, 0, worlds.BuggupAir.Effect)
	grounded := false
	for _, key := range [...]string{"west", "east"} {
		if m := f.Marks[key]; m != nil && w.gukNearLocked(spot, m.Spot, 2) {
			w.dropGukMarkLocked(f, key)
			w.dropGukMarkLocked(f, key+" ring")
			grounded = true
			f.Grounded++
			break
		}
	}
	if !grounded {
		for _, q := range party {
			if w.gukNearLocked(spot, playerSpot(q), 4) {
				w.gukHurtLocked(b, q, 25, "Borrowed Thunder", now)
			}
		}
	}
	if p.IsDead() || p.respawnPending() {
		w.finishGukCastLocked(f)
		return
	}
	if f.Phase == thunderOne {
		f.begin(thunderTwo, now, 3)
		w.gukTellLocked(b, party, "%s, reach a lit fork! Second strike in 3s.", p.Name)
		return
	}
	if f.Grounded == 2 {
		f.Exposed = now.Add(5 * time.Second)
		w.gukTellLocked(b, party, "Both bolts grounded! Mugwerp takes 25%% more damage for 5s.")
	} else {
		pct := 4 * (2 - f.Grounded)
		b.HP = min(b.MaxHP, b.HP+b.MaxHP*pct/100)
		w.gukTellLocked(b, party, "Unused forks restore %d%% of Mugwerp's health.", pct)
	}
	w.finishGukCastLocked(f)
}

func (w *World) maskSpotLocked(f *gukMini) gukSpot {
	if f.buried {
		return f.grave
	}
	for _, pet := range w.creaturePetsOfLocked(f.boss.ServerID) {
		if pet.CopyOf == mummyRow && pet.Instance == f.boss.Instance && !pet.Dead {
			f.grave = npcSpot(pet)
			break
		}
	}
	if f.grave != (gukSpot{}) {
		return f.grave
	}
	if t := w.NPCs[mummyRow]; t != nil && t.World == 14 {
		return gukSpot{t.SpawnX, t.SpawnY, t.SpawnZ}
	}
	return gukSpot{24931.3, -9, 28939.6}
}

func (w *World) warnMaskLocked(f *gukMini, party gukParty, phase gukPhase, now time.Time) {
	f.begin(phase, now, 3)
	b := f.boss
	if phase == maskPet {
		f.Origin = w.maskSpotLocked(f)
		w.gukTellLocked(b, party, "Look upon my servant and join the dead. Turn your back to the mask in 3s!")
	} else {
		f.Origin = npcSpot(b)
		w.gukTellLocked(b, party, "Now look upon me! Turn away from my mask in 3s!")
	}
	w.showGukMarkLocked(f, "mask", "Death Mask", worlds.GukMask, f.Origin, b.Facing, 1)
	w.showGukMarkLocked(f, "wail", "Death Mask", worlds.ShutakiBlueRing.Unsafe, f.Origin, 0, .7)
}

func (w *World) screamLocked(f *gukMini, party gukParty, now time.Time) {
	b := f.boss
	for _, p := range party {
		s := playerSpot(p)
		if !w.gukNearLocked(f.Origin, s, gukRoomReach) {
			continue
		}
		// Facing is the avatar's heading. A perpendicular stance or standing
		// directly under the mask is not showing it a clear rear half-circle.
		if s.forward(f.Origin, p.Facing) < -.001 {
			continue
		}
		w.gukHurtLocked(b, p, 30, "Death Mask", now)
		w.applyGukEffectLocked(f, p, gukWeak, now.Add(4*time.Second))
		w.gukTellLocked(b, gukParty{p}, "The scream halves your damage for 4s.")
	}
	if f.Phase == maskPet && b.HP*100 < b.MaxHP*40 {
		w.warnMaskLocked(f, party, maskBoss, now)
		return
	}
	w.finishGukCastLocked(f)
}
