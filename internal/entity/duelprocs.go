package entity

import (
	"log"
	"strings"
	"time"

	"github.com/eqoa/server/internal/session"
)

// duelprocs.go — what a melee hit sets off in a duel (petition 1135: "proc items
// dont work in duels, Bpoa or sbpb do not work in duels tested both multi times"). A duel's
// melee went straight to duelHurtLocked, so nothing a hit sets off on a creature ever ran.
// Now, as on a creature:
//
//   - a melee hit on a duelist, by its opponent or the opponent's pet, is answered by its spell
//     shields, its worn items (wornshield.go: the Breastplate of the Anointed, the Seraphic
//     Planar) and its defensive procs, at whoever struck;
//   - a duelist's melee hit runs its own procs: its effects' (proc.go, workbookmore.go) and its
//     weapon's (weaponproc.go).
//
// Their damage goes through duelHurtLocked as any duel hit does, so it is halved
// (DuelDamageShare), and leaves the loser standing. A heal or power given is whole: it is the
// item's figure, not a hit. A weapon's proc rolls no resist (a duel's spells roll their elements' under the elemental model: duelfight.go); its
// calm has no hate to take here. Must be called with the lock held.

// duelMark is what a hit in a duel lands on: a duelist, or a duelist's pet.
type duelMark struct {
	t   *Player
	pet *NPC
}

func (m duelMark) id() EntityID {
	if m.t != nil {
		return m.t.ServerID
	}
	return m.pet.ServerID
}

func (m duelMark) level() int {
	if m.t != nil {
		return m.t.Level
	}
	return m.pet.Level
}

func (m duelMark) name() string {
	if m.t != nil {
		return m.t.Name
	}
	return m.pet.Name
}

// Player-origin hits retain the legacy duel rule when that rollback is active.
func (m duelMark) hit(d *Duel, raw int, element Stat, now time.Time) int {
	if legacyResists() && (m.t != nil || m.pet.isMerc()) {
		element = StatNone
	}
	return m.elementalHit(d, raw, element, now)
}

// duelResistPct is the percent of that resist a duel's charmed pet has of its
// own kind (Charm.resists); 0 for any other pet, and for a duelist (a nil pet),
// whose resists are a player's (ours).
func (pet *NPC) duelResistPct(resist Stat, now time.Time) int {
	if pet == nil || pet.Charm == nil {
		return 0
	}
	return pet.effectiveResistPct(resist, now)
}

// elementalHit applies the defender's model and the fight's share once.
func (m duelMark) elementalHit(d *Duel, raw int, element Stat, now time.Time) int {
	if raw <= 0 {
		return 0
	}
	if !elementStat(element) {
		return d.hit(raw)
	}
	if m.pet != nil && !m.pet.isMerc() {
		return npcElementalDamage(raw, m.pet.effectiveResistPct(element, now), d.share())
	}
	target := m.t
	if target == nil {
		target = m.pet.merc.body
	}
	return resolvePlayerElemental(playerElem{d0: raw, resist: target.StatNow(element), fight: d.share()}).Taken
}

// duelHurtMarkAtLocked applies a resolved hit from a duelist or its pet.
func (w *World) duelHurtMarkAtLocked(d *Duel, from *Player, src EntityID, m duelMark, damage, raw int, now time.Time, kind numberKind) bool {
	if damage <= 0 {
		return false
	}
	if m.t != nil {
		return w.duelHurtAtLocked(d, from, src, m.t, damage, raw, now, kind)
	}
	w.duelHurtPetAtLocked(d, from, m.pet, damage, raw, now, kind)
	return d.petOut[m.pet.Owner]
}

// duelAnswerLocked answers a melee hit landed on t with what t has that answers one, at the mark
// that struck (the file's doc). It reports the duel over, or the pet that struck out of it.
func (w *World) duelAnswerLocked(d *Duel, t *Player, m duelMark, now time.Time) bool {
	sess := w.findSessionByEntityIDLocked(t.ServerID)
	if len(t.Effects) > 0 {
		hits, _ := shieldAnswers(t.Effects, t.Level, m.level(), 0, func() bool { return false }, now, procIntn)
		for _, h := range hits {
			if h.heal > 0 {
				w.procHealLocked(t, sess, t, h.heal)
			}
			fx, self := h.look()
			w.playerProcLookLocked(t, m.id(), fx, self)
			damage := m.hit(d, h.n, h.resist, now)
			log.Printf("%s: %s's %q answers %s for %d (proc %v)", d.tag(), t.Name, h.name, m.name(), damage, h.proc)
			if w.duelHurtMarkAtLocked(d, t, t.ServerID, m, damage, h.n, now, h.kind()) {
				return true
			}
		}
	}
	for _, s := range t.Gear.Shields {
		damage, heal, power := s.forWearer(t, procIntn)
		heal = s.atResist(heal, m.pet.duelResistPct(s.HealResist, now))
		if damage > 0 && !s.Undead {
			w.broadcastCastLocked(t, m.id(), 0, fxShieldHit)
			log.Printf("%s: %s's %q answers %s for %d", d.tag(), t.Name, s.Item, m.name(), damage)
			if w.duelHurtMarkAtLocked(d, t, t.ServerID, m, d.hit(damage), damage, now, numberProc) {
				return true
			}
		}
		w.wornGiveLocked(t, sess, s, heal, power)
	}
	w.procHealsAtLocked(t, t.Effects, nil, m.id(), true, now)
	w.duelProcSpellsLocked(d, t, sess, t.Effects, m, true, now)
	return w.duelOverForLocked(d, t, m)
}

// duelProcsLocked runs p's procs after its melee hit on the mark (the file's doc); it reports the
// duel over, or the pet hit out of it.
func (w *World) duelProcsLocked(d *Duel, p *Player, m duelMark, now time.Time) bool {
	beginProcHit() // a together proc rolls once for this hit (proc.go's procTogether)
	sess := w.findSessionByEntityIDLocked(p.ServerID)
	never := func() bool { return false }
	// one proc buff works at a hit, the strongest, and those marked to stack (procpick.go)
	picked := procPick(p.Effects, procAt{stat: p.StatNow, bearer: p, own: p.ServerID, undead: never, ranks: w.spellRanks}, now)
	hits, resisted := procRollsOf(picked, p.StatNow, p.Level, m.level(), 0, never, now, procIntn)
	if resisted > 0 {
		log.Printf("Duel %d: %s's proc resisted by %s", d.ID, p.Name, m.name())
	}
	for _, h := range p.procsOfRound(hits) {
		damage := m.hit(d, h.n, h.resist, now)
		log.Printf("%s: %s's proc hits %s for %d", d.tag(), p.Name, m.name(), damage)
		w.playerProcLookLocked(p, m.id(), h.fx, h.fxAt.onSelf(false)) // its own look alone (proclook.go)
		over := w.duelHurtMarkAtLocked(d, p, p.ServerID, m, damage, h.n, now, numberProc)
		if h.tap {
			w.procTapLocked(p, sess, h.ae, nil, m.id(), 0)
		}
		if over {
			return true
		}
	}
	w.procHealsAtLocked(p, picked, nil, m.id(), false, now)
	w.duelProcSpellsLocked(d, p, sess, picked, m, false, now)
	if w.duelOverForLocked(d, p, m) {
		return true
	}
	if p.Swing.Potion != 0 && m.t != nil {
		return false // a thrown potion's: its thrower's spell procs alone (potion.go)
	}
	return w.duelWeaponProcLocked(d, p, sess, m, now) || w.heroicDuelProcsLocked(d, p, m, false, now)
}

// duelOverForLocked reports the duel over for p, or the mark's pet out of it.
func (w *World) duelOverForLocked(d *Duel, p *Player, m duelMark) bool {
	if d.pvp {
		// in no table: over when either side is down, or no longer foes
		return !d.who[0].pvpFoe(d.who[1]) || (m.pet != nil && (d.petOut[m.pet.Owner] || m.pet.Dead))
	}
	return w.duelOnLocked(p.ServerID) != d || (m.pet != nil && d.petOut[m.pet.Owner])
}

// duelProcSpellsLocked fires the spell procs of effects (p's own) at the mark, as procSpellsLocked
// does at a creature.
func (w *World) duelProcSpellsLocked(d *Duel, p *Player, sess *session.Session, effects []*ActiveEffect, m duelMark, defense bool, now time.Time) {
	standing := func() bool { return !w.duelOverForLocked(d, p, m) }
	w.procSpellsOnLocked(p, sess, effects, defense, now, standing, func() bool { return false }, nil, m.name(), m.id(), func(cs *castState) {
		cs.spell.duel = true
		cs.targets = []EntityID{m.id()}
		if m.t != nil {
			w.duelLandLocked(cs, p, sess, m.t, now)
		} else {
			w.duelLandPetLocked(cs, p, m.pet, now)
		}
	})
}

// duelWeaponProcLocked runs the proc of the hand that landed p's hit, if it procs; it reports the
// duel over, or the pet hit out of it.
func (w *World) duelWeaponProcLocked(d *Duel, p *Player, sess *session.Session, m duelMark, now time.Time) bool {
	wp := handProcLocked(p, p.RoundHits)
	if wp == nil || p.IsDead() {
		return false
	}
	if wp.Only == procOnUndead || wp.Only != "" && !strings.Contains(strings.ToLower(m.name()), wp.Only) {
		return false // a proc for the undead alone: no duellist is one
	}
	if wp.Kind == ProcForm {
		w.formProcLocked(sess, p, wp, now)
		return false
	}
	if wp.misses(p) {
		return false
	}
	if wp.Kind == ProcMysteryTravel {
		w.mysteryTravelLocked(sess, p)
		return false
	}
	if wp.Kind == ProcPower {
		w.powerProcLocked(p, wp)
		return false
	}
	n := wp.Damage
	if wp.DamageTo > wp.Damage {
		n += procIntn(wp.DamageTo - wp.Damage + 1)
	}
	switch wp.Kind {
	case ProcRestore:
		w.restoreProcLocked(sess, p, wp, n)
		return false
	case ProcCalm, ProcRoot, ProcSnare, ProcDebuff: // a duel holds no root, snare nor debuff (ours): its look alone
		w.broadcastCastLocked(p, p.ServerID, 0, wp.FX)
		return false
	case ProcDoT:
		w.broadcastCastLocked(p, m.id(), 0, wp.FX)
		log.Printf("%s: %s's %q lays %d a tick on %s", d.tag(), p.Name, wp.Item, n, m.name())
		cs := weaponDoTCast(p, wp, m.id(), n)
		cs.spell.duel = true
		cs.spell.resist = wp.Resist
		if m.t != nil {
			w.duelLandLocked(cs, p, sess, m.t, now)
		} else {
			w.duelLandPetLocked(cs, p, m.pet, now)
		}
		return w.duelOverForLocked(d, p, m)
	}
	w.broadcastCastLocked(p, m.id(), 0, wp.FX)
	damage := m.hit(d, n, wp.Resist, now)
	log.Printf("%s: %s's %q hits %s for %d", d.tag(), p.Name, wp.Item, m.name(), damage)
	over := w.duelHurtMarkAtLocked(d, p, p.ServerID, m, damage, n, now, numberProc)
	if wp.Kind == ProcTap && !p.IsDead() {
		w.tapBackLocked(p, sess, wp, damage)
	}
	return over
}
