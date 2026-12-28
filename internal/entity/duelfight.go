package entity

import (
	"log"
	"math"
	"math/rand"
	"time"

	"github.com/eqoa/server/internal/session"
)

// A duel's spells and pets (duel.go): what cast.go and pet.go hand over.

// duelSpellTargetLocked is castTargetsLocked's duel half: a harmful spell at
// p's duel opponent, or at the opponent's pet, is cast at it (a charm never:
// the pet is its owner's). ok false when target is not a duel's.
func (w *World) duelSpellTargetLocked(p *Player, spell *CastSpell, target Entity) (ids []EntityID, refusal string, ok bool) {
	d := &spell.Def
	if !d.Harmful || target == nil || !w.duelFoeLocked(p, target.GetEntityID()) {
		return nil, "", false
	}
	if d.Charms() {
		return nil, castFriendly, true
	}
	x, y, z := target.GetPosition()
	extra := float32(0)
	if npc, isNPC := target.(*NPC); isNPC {
		extra = npcReachExtra(npc)
	}
	if outOfRange(p, x, y, z, spell.Range+extra) {
		return nil, castOutOfRange, true
	}
	spell.duel = true
	return []EntityID{target.GetEntityID()}, "", true
}

// duelLandLocked is landLocked's duel half for a player target: a harmful
// spell on the caster's duel opponent lands as on a creature, each hit at
// DuelDamageShare (duelHurtLocked): its damage, less the opponent's resist of
// each component's element under the elemental model (elemental.go; a life
// tap's take is what landed), its power taken, and what lasts (a damage over time
// halved at each tick, a stat taken, a hold or a slow) put on the opponent
// as the duel's (duelFoe), off it at the duel's end. A harmful spell on a
// player whose duel is over (a cast that outlived it) lands on nothing. It
// reports whether the spell was a harmful one, handled here.
func (w *World) duelLandLocked(cs *castState, caster *Player, casterSess *session.Session, t *Player, now time.Time) bool {
	// only a cast the duel aimed (duelSpellTargetLocked) is the duel's: a
	// self or a group line the parser reads as harmful (a stat lowered beside
	// one raised, a hit-point price, a taunt proc) lands as it did before the
	// duels (a GM's #14, 2026-10-29)
	if !cs.spell.duel {
		return false
	}
	d := w.fightBetweenLocked(caster, t) // their duel, or two flagged players' fight (pvp.go)
	if d == nil || t.IsDead() {
		log.Printf("Duel: %s's %q on %s lands on nothing: no fight between them", caster.Name, cs.spell.Name, t.Name)
		return true
	}
	caster.LastCombatTime = now
	w.foodHostileLocked(t, "a harmful spell") // consumable.go: a hostile act taken ends food and drink
	if d.pvp {
		pvpAttackedLocked(caster, t, now) // pvp.go: both flags held from now
	}
	m := duelMark{t: t}
	for _, e := range cs.spell.Def.Effects {
		switch e.Kind {
		case EffectHP:
			if n := spellAmount(e, caster); n < 0 {
				dmg := m.hit(d, -n, cs.spell.duelResist(e.Resist), now)
				if e.Drain != DrainNone {
					w.drainLocked(cs, caster, casterSess, e, dmg, now)
				}
				if w.duelHurtAtLocked(d, caster, caster.ServerID, t, dmg, -n, now, cs.spell.hitKind()) {
					return true // the duel is over: nothing more of it lands
				}
			}
		case EffectPower:
			if n := spellAmount(e, caster); n < 0 {
				take := min(m.hit(d, -n, cs.spell.duelResist(e.Resist), now), t.Power)
				t.Power -= take
				t.StatsDirty = true
				if e.Drain != DrainNone {
					w.drainLocked(cs, caster, casterSess, e, take, now)
				}
			}
		}
	}
	if ae := lasting(cs, caster, now); ae != nil {
		ae.duelFoe = caster.ServerID
		if ae.PowerCapped {
			pvpPowerCap(ae, t, now)
		}
		// what lasts of a harmful spell is its harm: a heal over time or a
		// stat raised in it is not the opponent's to have
		ae.HPTick = min(ae.HPTick, 0)
		ae.PowerTick = min(ae.PowerTick, 0)
		w.addEffectLocked(t, ae, now)
	}
	if cs.takeHeroicSpellRoll() && w.heroicDuelProcsLocked(d, caster, duelMark{t: t}, true, now) {
		return true
	}
	d.struck[t.ServerID] = true
	log.Printf("%s: %s's %q lands on %s (%d/%d HP)", d.tag(), caster.Name, cs.spell.Name, t.Name, t.HP, t.MaxHPNow())
	return true
}

// duelLandPetLocked is landLocked's duel half for a pet: a harmful spell on
// the opponent's pet lands its damage, halved (duelHurtPetLocked); what would
// last on it does not (a pet's effects are its owner's spells). It reports
// whether the spell was the duel's, handled here.
func (w *World) duelLandPetLocked(cs *castState, caster *Player, pet *NPC, now time.Time) bool {
	if !cs.spell.duel {
		return false
	}
	d := w.duelOnLocked(caster.ServerID)
	if d == nil || pet.Owner != d.other(caster.ServerID) || d.petOut[pet.Owner] {
		d = nil
		if o := w.pvpFoePetLocked(caster, pet); o != nil {
			d = w.pvpFightLocked(caster, o) // a foe's pet (pvp.go)
		}
	}
	if d == nil {
		log.Printf("Duel: %s's %q on %s lands on nothing: no duel or PvP fight with its owner", caster.Name, cs.spell.Name, pet.Name)
		return true
	}
	caster.LastCombatTime = now
	for _, e := range cs.spell.Def.Effects {
		if e.Kind != EffectHP {
			continue
		}
		if n := spellAmount(e, caster); n < 0 {
			m := duelMark{pet: pet}
			damage := m.hit(d, -n, cs.spell.duelResist(e.Resist), now)
			if w.duelHurtMarkAtLocked(d, caster, caster.ServerID, m, damage, -n, now, cs.spell.hitKind()) {
				return true
			}
		}
	}
	if cs.takeHeroicSpellRoll() {
		w.heroicDuelProcsLocked(d, caster, duelMark{pet: pet}, true, now)
	}
	return true
}

// duelTickLocked is a damage over time's tick on t (cast.go's
// tickEffectLocked): the duel's, from its opponent, less t's resist of its
// element (elemental.go), halved; anything else's
// (a duel since ended) nothing.
func (w *World) duelTickLocked(t *Player, ae *ActiveEffect, now time.Time) {
	if ae.duelFoe == 0 || ae.HPTick >= 0 {
		return
	}
	caster := w.Players[ae.duelFoe]
	if caster == nil {
		return
	}
	d := w.fightBetweenLocked(caster, t)
	if d == nil {
		return
	}
	src, kind := caster.ServerID, ae.tickKind(false)
	if ae.pet != 0 {
		src, kind = ae.pet, kind.byPet() // its pet's damage over time (duelpet.go)
	}
	m := duelMark{t: t}
	raw := -ae.HPTick
	damage := m.tickDamage(d, ae.damageTicks, raw, ae.Rules.Resist, ae.pet != 0, now)
	w.duelHurtMarkAtLocked(d, caster, src, m, damage, raw, now, kind)
}

func (m duelMark) tickDamage(d *Duel, ticks []*effectPart, raw int, fallback Stat, fromPet bool, now time.Time) int {
	hit := m.hit
	if fromPet {
		hit = m.elementalHit
	}
	if len(ticks) == 0 || (!fromPet && legacyResists()) {
		return hit(d, raw, fallback, now)
	}
	damage := 0
	for _, tick := range ticks {
		if !tick.Ended && tick.HPTick < 0 {
			damage += hit(d, -tick.HPTick, tick.tickResist, now)
		}
	}
	return damage
}

// duelResist selects the component's element. Text-only template spells and
// weapon procs can carry their element on the cast instead.
func (s *CastSpell) duelResist(element Stat) Stat {
	if s.unresistable || s.Def.meleeStrike() {
		return StatNone
	}
	if element == StatNone && !s.Def.Workbook {
		return s.resist
	}
	return element
}

// duelPetLocked is petSystem's duel half: a duelist's pet fights the
// opponent (or the opponent's pet) by its stance as it would a creature
// (pet.go): aggressive once its owner fights, defensive once the opponent
// struck its owner or it, neutral once the opponent struck it, passive only
// when told (0x0041 8: duelPetCommandLocked); every hit duel damage. A pet
// left at a hit point is out. It reports whether the pet fought the duel this
// tick (its own fights and following wait). A charmed pet fights as a summoned
// one (Heirloom petition 4322: an enchanter's charmed pet stood still, though
// told to attack and the opponent's foe).
func (w *World) duelPetLocked(ps *petState, dt float32, now time.Time) bool {
	owner, pet := ps.owner, ps.npc
	d := w.duelOnLocked(owner.ServerID)
	if d == nil || d.petOut[owner.ServerID] {
		return false
	}
	foe := d.other(owner.ServerID)
	if !d.pets[owner.ServerID] && !now.Before(ps.heldUntil) {
		join := false
		switch ps.stance {
		case petAggressive:
			join = d.struck[owner.ServerID] || (owner.Attacking() && w.duelFoeLocked(owner, owner.AttackTarget))
		case petDefensive:
			join = d.struck[owner.ServerID]
		case petNeutral:
			join = d.petStruck[owner.ServerID]
		}
		if join {
			d.pets[owner.ServerID] = true
			if owner.AttackTarget != 0 && w.duelFoeLocked(owner, owner.AttackTarget) {
				d.petTarget[owner.ServerID] = owner.AttackTarget
			} else {
				d.petTarget[owner.ServerID] = foe
			}
			log.Printf("Duel %d: %s's pet %q joins the duel", d.ID, owner.Name, pet.Name)
		}
	}
	if !d.pets[owner.ServerID] {
		return false
	}
	target := d.petTarget[owner.ServerID]
	if !w.duelFoeLocked(owner, target) {
		target = foe
		d.petTarget[owner.ServerID] = foe
	}
	return w.duelPetRoundLocked(ps, d, target, dt, now)
}

// duelPetRoundLocked is a pet's turn at its target in a duel or a PvP fight: its way there, and
// its rounds, every hit duel damage. false when its target is gone or past its leash.
func (w *World) duelPetRoundLocked(ps *petState, d *Duel, target EntityID, dt float32, now time.Time) bool {
	owner, pet := ps.owner, ps.npc
	var tx, ty, tz float32
	level := 0
	if t := w.Players[target]; t != nil {
		tx, ty, tz, level = t.X, t.Y, t.Z, t.Level
	} else if tp := w.NPCs[target]; tp != nil {
		tx, ty, tz, level = tp.X, tp.Y, tp.Z, tp.Level
	} else {
		return false
	}
	if distXZ(owner.X, owner.Z, tx, tz) > petLeash {
		return false // too far from its owner: it follows instead
	}
	ps.target = 0
	dist := distXZ(pet.X, pet.Z, tx, tz)
	if dist > petReach {
		x := tx + (pet.X-tx)/dist*(petReach-1)
		z := tz + (pet.Z-tz)/dist*(petReach-1)
		pet.Y = ty
		w.stepNPCToward(pet, x, z, max(pet.petPace(owner, now), petRunSpeed), dt)
		return true
	}
	pet.stopMoving()
	pet.Facing = headingTo(tx-pet.X, tz-pet.Z)
	m, _ := w.duelMarkOfLocked(target)
	if w.duelPetTurnLocked(ps, m, now) { // its template's abilities: casting, no melee (duelpet.go)
		return true
	}
	length, delay, fx, hits := npcRound(pet)
	if ps.letGo || pet.RoundTarget != target {
		// as against a creature (petFightLocked): its round goes on through a back
		// off, a passive or a change of foe, what fell due meanwhile lost
		ps.letGo = false
		pet.loseDueHits(now.Add(-petHitGrace))
		pet.roundTurned = !pet.RoundStart.IsZero()
		pet.RoundTarget = target
	}
	if pet.RoundStart.IsZero() || !now.Before(pet.RoundStart.Add(length)) {
		next := pet.RoundStart.Add(length)
		if pet.RoundStart.IsZero() || pet.roundTurned || now.Sub(next) >= length {
			next = now
		}
		pet.RoundStart, pet.RoundHits, pet.roundTurned = next, 0, false
		breakNPCInvis(pet, "a swing")
		w.broadcastNPCSwingLocked(pet, target, uint32(delay/time.Millisecond), fx)
	}
	for pet.RoundHits < len(hits) && !now.Before(pet.RoundStart.Add(hits[pet.RoundHits])) {
		pet.RoundHits++
		pet.LastCombatTime = now
		n := petMeleeHit(pet, duelStandIn(level), rand.Intn)
		if ps.hitScale > 0 && ps.hitScale != 1 {
			n = int(math.Round(float64(n) * ps.hitScale)) // a recorded kind's (petrotation.go)
		}
		n = ps.meleeOut(n)                           // its template's melee_pct (pettemplate.go)
		n = w.formulaPetInDuel(owner, pet, level, n) // the operator's player_melee, when its file covers pets (petformula.go)
		if t := w.Players[target]; t != nil {
			if w.duelHurtLocked(d, owner, pet.ServerID, t, n, now, numberMelee.byPet()) || w.duelAnswerLocked(d, t, duelMark{pet: pet}, now) { // duelprocs.go
				return true
			}
			if w.duelPetProcsLocked(d, ps, duelMark{t: t}, now) { // its procs (duelpet.go)
				return true
			}
			continue
		}
		if tp := w.NPCs[target]; tp != nil {
			w.duelHurtPetLocked(d, owner, tp, n, now, numberMelee.byPet())
			if !d.petOut[tp.Owner] {
				w.duelPetProcsLocked(d, ps, duelMark{pet: tp}, now)
			}
			if d.petOut[tp.Owner] {
				d.petTarget[owner.ServerID] = d.other(owner.ServerID)
				pet.endRound()
				return true
			}
		}
	}
	return true
}

// duelPetCommandLocked is PetCommand's attack (0x0041 8) at the owner's duel
// opponent or its pet: the pet joins the duel and fights it. It reports
// whether the target was the duel's.
func (w *World) duelPetCommandLocked(ps *petState, target Entity) bool {
	owner := ps.owner
	if target == nil || !w.duelFoeLocked(owner, target.GetEntityID()) {
		return false
	}
	d := w.duelOnLocked(owner.ServerID)
	if d.petOut[owner.ServerID] {
		return false
	}
	d.pets[owner.ServerID] = true
	d.petTarget[owner.ServerID] = target.GetEntityID()
	ps.target = 0
	ps.heldUntil = time.Time{}
	return true
}

// meleeStrike is whether a harmful spell is a melee strike: a hit of it grows
// with its caster's STR (Vital Strike, the knights' strike lines, Strike of
// the Serpent, Stake). In a duel no part of a strike is resisted (Heirloom
// petition 2709, 2026-11-23: "vital strike is resisted in duels back on live
// it wasnt", seen on both sides of a duel): its whole figure lands, at the
// fight's share. Against a creature it rolls as every spell does (workbook.go).
func (d *SpellDef) meleeStrike() bool {
	for _, e := range d.Effects {
		if e.Kind == EffectHP && e.Amount < 0 && e.Scale == StatStr {
			return true
		}
	}
	return false
}

// PlayerPowerCapLasts is the longest a player's harmful cap on another
// player's power lasts (the owner, 2026-11-30: "harass is super unfair in
// duels", then "make it 5 seconds for players and return the power after
// duration is up to pre harass level"). Harass (the rogue's 901290: "Set
// Maximum Power to 1, 10sec", instant, 5 min recast) held a caster's power
// under 1 for its 10 s and left it there: in a duel a caster lost its whole
// pool to one instant ability. On a creature it stays as it is.
const PlayerPowerCapLasts = 5 * time.Second

// pvpPowerCap makes ae, a cap on t's power from a duel or PvP opponent, a
// player's: at most PlayerPowerCapLasts, and t's power as it landed given back
// as it comes off (removeEffectLocked). A cap recast while its last is on keeps
// the power the first found, not the capped power it left.
func pvpPowerCap(ae *ActiveEffect, t *Player, now time.Time) {
	if ae.Until.Sub(now) > PlayerPowerCapLasts {
		ae.Until = now.Add(PlayerPowerCapLasts)
	}
	ae.powerBack, ae.powerBackSet = t.Power, true
	for _, e := range t.Effects {
		if e.SpellID == ae.SpellID && e.powerBackSet {
			ae.powerBack = max(ae.powerBack, e.powerBack)
		}
	}
}
