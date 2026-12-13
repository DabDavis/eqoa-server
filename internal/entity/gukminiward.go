package entity

import "time"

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
		w.showGukMarkLocked(f, key, "Ground lightning", gukWisp, spot, b.Facing, 1.7)
	}
	w.showGukMarkLocked(f, "storm", "Borrowed Thunder", gukMist, playerSpot(p), p.Facing, .85)
	w.gukTellLocked(b, party, "Two strikes, %s! Get within 2m of one wisp in 4s, then the other in 3s.", p.Name)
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
	w.showGukMarkLocked(f, "storm", "Borrowed Thunder", gukMist, spot, p.Facing, .85)
	if now.Before(f.At) {
		return
	}
	w.broadcastNPCCastLocked(b, p.ServerID, 0, gukLightningFX)
	grounded := false
	for _, key := range [...]string{"west", "east"} {
		if m := f.Marks[key]; m != nil && w.gukNearLocked(spot, m.Spot, 2) {
			w.dropGukMarkLocked(f, key)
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
		w.gukTellLocked(b, party, "%s, get within 2m of a wisp! Second strike in 3s.", p.Name)
		return
	}
	if f.Grounded == 2 {
		f.Exposed = now.Add(5 * time.Second)
		w.gukTellLocked(b, party, "Both bolts grounded! Mugwerp takes 25%% more damage for 5s.")
	} else {
		pct := 4 * (2 - f.Grounded)
		b.HP = min(b.MaxHP, b.HP+b.MaxHP*pct/100)
		w.gukTellLocked(b, party, "Unused wisps restore %d%% of Mugwerp's health.", pct)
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
		w.gukTellLocked(b, party, "My servant screams in 3s! Turn your back to the skull stone!")
	} else {
		f.Origin = npcSpot(b)
		w.gukTellLocked(b, party, "Now I scream! Turn away from the skull stone by me in 3s!")
	}
	w.showGukMarkLocked(f, "mask", "Death Mask", gukSkullStone, f.Origin, b.Facing, 1.3)
	w.showGukMarkLocked(f, "wail", "Death Mask", gukDusk, f.Origin, 0, 1.9)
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
