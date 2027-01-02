package entity

// hothate.go — whose hate a heal over time's tick is (jibrish, 2027-01-02: "fix the HoT buffs going to
// the caster"; Slagbreath petitions 8294, 8547, 8639 and 9046).
//
// Each tick was the hate of whoever cast the spell, so a magician's Burnout on a pet, or a Ghilan
// Noble's blessing on its owner, turned the pet's fight on the magician a tick at a time. Now:
//   - a tick on a pet (summoned, charmed, or a merc's) is the pet's own hate, whoever cast it;
//   - a tick of a pet's buff on its owner (ActiveEffect.hatePet) is the pet's while the pet lives, as
//     its heals cast at its owner are; once it is gone, the caster's as before.
//
// Every other tick is its caster's: one on a player or on a merc. A heal cast at a pet is not a tick:
// its hate stays its caster's. The figure, the meter and who is told are as they were.

// livePetOfLocked is the living pet id is, a merc or a familiar not among them; nil for none. Must be
// called with the lock held.
func (w *World) livePetOfLocked(id EntityID) *NPC {
	n := w.NPCs[id]
	if n == nil || n.Dead || n.isMerc() || n.isFamiliar() || w.petStateOfNPCLocked(n) == nil {
		return nil
	}
	return n
}

// hotHaterLocked is whose hate a tick of ae on bearer is (the file's doc). Must be called with the
// lock held.
func (w *World) hotHaterLocked(ae *ActiveEffect, bearer EntityID) EntityID {
	if w.livePetOfLocked(bearer) != nil {
		return bearer
	}
	if ae.hatePet != 0 && w.livePetOfLocked(ae.hatePet) != nil {
		return ae.hatePet
	}
	return ae.Caster
}

// statHoTHateLocked credits each active spell's contribution to a regen tick
// to whose hate it is (hotHaterLocked), one sum each. Must be called with the
// lock held.
func (w *World) statHoTHateLocked(target EntityID, effects []*ActiveEffect) {
	type share struct {
		by EntityID
		n  int
	}
	var shares []share
next:
	for _, ae := range withoutWaiting(effects) { // buffwait.go
		if !hasSpellStatHoT(ae) {
			continue
		}
		by := w.hotHaterLocked(ae, target)
		if by != ae.Caster {
			w.noteBuffedLocked(ae.Caster, target) // its caster took part all the same (fightshare.go)
		}
		for i := range shares {
			if shares[i].by == by {
				shares[i].n += ae.Mods.HoT
				continue next
			}
		}
		shares = append(shares, share{by, ae.Mods.HoT})
	}
	for _, s := range shares {
		w.healHateLocked(s.by, target, s.n)
	}
}
