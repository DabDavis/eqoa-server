package entity

import "time"

// A lock is selectable and attackable, but not a combatant. Consume the
// strike before hate, equipment procs, kill credit or loot can fire.
func (w *World) hitGukLockLocked(p *Player, n *NPC, now time.Time) bool {
	f := n.gukProp
	if f == nil || f.gukPull == nil || f.Phase != shackles || !now.Before(f.At) || f.Target == p.ServerID {
		return false
	}
	m := f.Marks["lock"]
	if m == nil || m.id != n.ServerID || w.NPCs[n.ServerID] != n {
		return false
	}
	party := w.gukPartyLocked(f.boss)
	if party.get(p.ServerID) != p || !w.seesCreatureLocked(p, n) {
		return false
	}
	w.gukTellLocked(f.boss, party, "%s breaks the lock!", p.Name)
	w.finishGukCastLocked(f)
	return true
}

// The player's own attacks only. Damage over time, procs and reflected
// damage are reduced by the mask too, but none count as a deliberate hit.
func (w *World) gukPlayerHitLocked(p *Player, b *NPC, n int, kind numberKind, now time.Time) int {
	if n <= 0 || p == nil || kind&(numberByMerc|numberByPet) != 0 {
		return n
	}
	for f, e := range p.gukEffects {
		if e.Kind == gukWeak && now.Before(e.Until) && p.Instance == f.boss.Instance && b.Instance == p.Instance && b.World == f.boss.World {
			n /= 2
			break
		}
	}
	f := b.gukMini
	if f == nil || f.gukPull == nil || n <= 0 || !now.Before(f.At) {
		return n
	}
	// Damage checks count player damage, including ticks. Positional
	// breaks and skulls require a direct attack instead.
	switch f.Phase {
	case shieldTurn, skulls:
		if kind != numberSpell && kind != numberMelee {
			return n
		}
	case threeBeats, verdict:
	default:
		return n
	}
	if w.Players[p.ServerID] != p || !w.gukMemberLocked(b, p) || !w.gukNearLocked(npcSpot(b), playerSpot(p), gukRoomReach) {
		return n
	}
	switch f.Phase {
	case threeBeats, verdict:
		f.Check -= min(b.HP, n)
		if f.Check <= 0 {
			if f.Phase == threeBeats {
				w.gukTellLocked(b, w.gukPartyLocked(b), "The drums fall silent!")
			} else {
				w.gukTellLocked(b, w.gukPartyLocked(b), "Sentence stayed!")
			}
			w.finishGukCastLocked(f)
		}
	case shieldTurn:
		if npcSpot(b).forward(playerSpot(p), f.Heading) >= 0 {
			return n / 4
		}
		w.gukTellLocked(b, w.gukPartyLocked(b), "%s breaks Shield Turn!", p.Name)
		w.finishGukCastLocked(f)
	case skulls:
		if kind == numberMelee && !p.RoundStart.IsZero() && p.RoundStart.Before(f.Started) {
			return n
		}
		f.Count--
		w.showSkullsLocked(f)
		if f.Count == 0 {
			w.finishGukCastLocked(f)
			for _, q := range w.gukPartyLocked(b) {
				w.gukHurtLocked(b, q, 25, "Retribution", now)
			}
		}
	}
	return n
}

// Apply defensive modifiers on the common HP path. A helper can still
// damage a boss and deliver the killing blow, including a ward caster's.
func (w *World) gukTakesLocked(f *gukMini, n int, now time.Time) int {
	b := f.boss
	if b.Owner != 0 || b.Dead {
		return n
	}
	if b.CopyOf == ambassadorRow {
		return w.ambassadorTakesLocked(f, n, now)
	}
	if f.gukPull == nil {
		return n
	}
	if now.Before(f.Exposed) {
		switch b.CopyOf {
		case mugwerpRow:
			n = n * 125 / 100
		case gnawtoothRow:
			n = n * 130 / 100
		}
	}
	if f.Shield > 0 {
		blocked := min(f.Shield, n)
		f.Shield -= blocked
		n -= blocked
	}
	if f.Phase == formation && now.Before(f.At) {
		n = n * (100 - 35*w.trubLinksLocked(f, false)) / 100
	}
	return n
}

func (w *World) gukMeleeLocked(n *NPC, damage int, now time.Time) int {
	if f := n.gukMini; f != nil && f.gukPull != nil {
		switch n.CopyOf {
		case trubRow:
			damage = damage * (100 + 15*w.fallenKnightsLocked(f)) / 100
		case ambassadorRow:
			if now.Before(f.Empowered) {
				damage = damage * (100 + f.Steel) / 100
			}
		}
	}
	if f := n.gukRally; f != nil && f.gukPull != nil && now.Before(f.Empowered) {
		damage = damage * 130 / 100
	}
	return damage
}

// A helper attacks its usual target. It faces the Templar's shield like
// anyone else but cannot break it, shatter a skull or pass a damage check.
func (f *gukMini) followerHit(source *NPC, n int, kind numberKind, now time.Time) int {
	if f.gukPull != nil && f.Phase == shieldTurn && now.Before(f.At) &&
		(kind == numberMelee || kind == numberSpell) && npcSpot(f.boss).forward(npcSpot(source), f.Heading) >= 0 {
		return n / 4
	}
	return n
}
