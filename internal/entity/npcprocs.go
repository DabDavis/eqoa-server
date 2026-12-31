package entity

import (
	"log"
	"time"
)

// npcprocs.go — the proc buffs on a pet or a merc fire as a player's do
// (the owner's decision of 2026-12-16 on the master class audit, "work the
// whole batch": pets and mercs fire their buffs' procs like players). Until
// then a pet fired its buffs' offensive damage procs alone (petProcsLocked)
// and, when hit, the heals over time a hit sets off (npcDefenseHealsLocked:
// Tribal Ward's); a merc fired none of its offensive procs. So a buff that
// worked on a player did nothing on a pet or a merc:
//   - Innoruuk's Aura, the Chosen's "Targetable Taunting DS (useable on pets
//     as well)" (Ronson's master class tables, eqoa.forumotion.com t332,
//     2010): a defensive hate proc, a spell proc (ProcSpells);
//   - Spirit Shield's heal when hit, Crusader's Aura's: a defensive proc heal
//     (Rules.ProcHeal with ProcHealDef);
//   - Corrupt's heal and power parts and any life steal's heal (a proc tap:
//     procTapLocked), an offensive heal proc, an offensive spell proc (a hate,
//     a power drain, a stat taken).
//
// The rules (ours where it says so, else the player's as they are):
//   - which offensive proc buff works at a hit is procpick.go's, as before;
//     a spell proc's weight there is now its figure off the pet's owner or
//     the merc's own body (procAt.bearer), so a buff of spell procs alone can
//     be picked;
//   - the chances: a spell proc's or a heal's own, else by the bearer's INT
//     (a pet's stand-in stat, 3 a level, as its damage procs go by; a merc's
//     body); a defensive spell proc with no chance of its own by its caster's
//     INT, as before;
//   - a heal (a tap's, a heal proc's, a spell proc's hit point share for its
//     bearer) heals the pet or merc, its owner told it as its pet's or merc's
//     heal, its own hate (healHateLocked) as a pet's tap is; a group's share
//     of a heal proc heals no one else (a pet has no group);
//   - a spell proc's share for its bearer in power fills a pet's or merc's
//     power where it has any; a heal over time lands on it as its caster's,
//     as before;
//   - what a spell proc puts on the creature: a hate is the bearer's own
//     (the creature's hate for the pet or merc, as a taunting aura on a
//     player is the player's); anything else (a power or stat drain) lands as
//     the owner's spell (landOnNPCLocked), as a pet's hits are the owner's
//     (ours);
//   - a spell proc's figures are its caster's (spellAmount), the player who
//     cast the buff or the merc that did; one whose caster is gone fires
//     nothing, as before.

// procBearer is a pet or a merc bearing proc buffs: who is told its figures,
// its stats, and its damage on a creature.
type procBearer struct {
	npc   *NPC
	owner *Player
	// figure is whose stats a spell proc's weight reads at the pick
	// (procAt.bearer): a pet's owner, a merc's body
	figure *Player
	// own is whose casts are the bearer's own at the pick (procAt.own): a
	// pet's Owner, the merc itself
	own   EntityID
	stat  func(Stat) int
	level int
	hit   func(t *NPC, n int, kind numberKind, now time.Time) bool
	// by is how a figure of the bearer's is told to its owner (numbertags.go)
	by func(numberKind) numberKind
}

// petBearer is a pet's procBearer.
func (w *World) petBearer(ps *petState) *procBearer {
	pet := ps.npc
	return &procBearer{npc: pet, owner: ps.owner, figure: ps.owner, own: pet.Owner, level: pet.Level,
		// a pet has no stats of its own: each is its INT's stand-in, 3 a level
		stat: func(Stat) int { return petIntPerLvl * pet.Level },
		hit: func(t *NPC, n int, kind numberKind, now time.Time) bool {
			return w.petDamageLocked(ps, t, n, now, kind)
		},
		by: numberKind.byPet}
}

// mercBearer is a merc's procBearer, nil for one with no body.
func (w *World) mercBearer(ms *mercState) *procBearer {
	if ms == nil || ms.body == nil || ms.owner == nil || ms.npc == nil {
		return nil
	}
	return &procBearer{npc: ms.npc, owner: ms.owner, figure: ms.body, own: ms.npc.ServerID, level: ms.npc.Level, stat: ms.body.StatNow,
		hit: func(t *NPC, n int, kind numberKind, now time.Time) bool {
			return w.mercDamageLocked(ms, t, n, kind, now)
		},
		by: numberKind.byMerc}
}

// procBearerOfLocked is n's procBearer as a pet or a merc, nil for neither.
func (w *World) procBearerOfLocked(n *NPC) *procBearer {
	if ps := w.petStateOfNPCLocked(n); ps != nil && ps.owner != nil {
		return w.petBearer(ps)
	}
	if n != nil && n.merc != nil && n.merc.npc == n {
		return w.mercBearer(n.merc)
	}
	return nil
}

// procCasterLocked is the caster whose figures ae's spell procs and heals over
// time go by: the player who cast it, or the merc (its body), nil when gone.
func (w *World) procCasterLocked(ae *ActiveEffect) *Player {
	if c := w.Players[ae.Caster]; c != nil {
		return c
	}
	if m := w.NPCs[ae.Caster]; m != nil && m.merc != nil && m.merc.npc == m && m.merc.body != nil {
		return m.merc.body
	}
	return nil
}

// bearerHealLocked heals b by n, told to its owner as its own heal.
func (w *World) bearerHealLocked(b *procBearer, n int) {
	pet := b.npc
	if n <= 0 || pet.Dead {
		return
	}
	w.healHateLocked(pet.ServerID, pet.ServerID, n)
	if pet.HP >= pet.MaxHP {
		return
	}
	was := pet.HP
	pet.HP = min(pet.HP+n, pet.MaxHP)
	log.Printf("Proc: %s's %q heals itself for %d (%d/%d)", b.owner.Name, pet.Name, n, pet.HP, pet.MaxHP)
	if sess := w.findSessionByEntityIDLocked(b.owner.ServerID); sess != nil {
		if id := w.objectIDForEntityLocked(sess, pet.ServerID); id != 0 {
			w.dpsWorthLocked(pet.HP-was, func() { w.sendDamageIndication(sess, sess.PlayerObjectID(), n, id, b.by(numberHeal)) })
		}
	}
}

// bearerProcsLocked runs b's offensive procs after one of its melee hits on t
// still standing: the proc buff that works at the hit (procpick.go), its
// hits, its tap's heal, its heal procs and its spell procs. It reports a kill.
func (w *World) bearerProcsLocked(b *procBearer, t *NPC, now time.Time) bool {
	beginProcHit() // a together proc rolls once for this hit (procTogether)
	pet := b.npc
	undead := func() bool { return w.undeadLocked(t) }
	// one proc buff works at a hit, the strongest, and those marked to stack (procpick.go)
	picked := procPick(pet.Effects, procAt{stat: b.stat, bearer: b.figure, own: b.own, undead: undead, ranks: w.spellRanks}, now)
	hits, resisted := procRollsOf(picked, b.stat, b.level, t.Level, npcResistOffPct(t, now), undead, now, procIntn)
	if resisted > 0 {
		log.Printf("Proc: the pet %q's proc resisted by %s", pet.Name, t.Name)
	}
	for _, h := range hits {
		damage := -creatureResists(h.petElement(), t, -h.n, now)
		log.Printf("Proc: the pet %q's %q hits %s for %d", pet.Name, h.ae.Name, t.Name, damage)
		// its own look (Largesse of Plague's); a proc of none shows its figure alone, as before
		w.npcProcLookLocked(pet, t.ServerID, h.fx, h.fxAt.onSelf(false))
		killed := damage > 0 && b.hit(t, damage, numberProc, now)
		if h.tap {
			w.bearerTapLocked(b, h.ae, t, now) // a life steal's heal comes with its hit (procTapLocked)
		}
		if killed {
			return true
		}
	}
	if t.Dead || pet.Dead {
		return t.Dead
	}
	w.bearerProcHealsLocked(b, picked, t, false, now) // its offensive heal procs
	w.bearerProcSpellsLocked(b, picked, t, false, now)
	return t.Dead
}

// bearerTapLocked heals b by the heal of the effect whose proc just hit t, as
// procTapLocked heals a player.
func (w *World) bearerTapLocked(b *procBearer, ae *ActiveEffect, t *NPC, now time.Time) {
	r := ae.Rules
	if r.ProcHeal <= 0 || r.ProcHealDef || (r.ProcHealUndead && !w.undeadLocked(t)) {
		return
	}
	n := r.ProcHeal
	if r.ProcHealScale != StatNone && r.ProcHealScalePct != 0 {
		n += b.stat(r.ProcHealScale) * r.ProcHealScalePct / 100
	}
	if more := procDebuffedMore(ae, t, b.owner.ServerID, now); more > 0 {
		n = n * (100 + more) / 100
	}
	w.npcProcLookLocked(b.npc, t.ServerID, r.ProcHealFX, r.ProcHealFXAt.onSelf(true))
	w.bearerHealLocked(b, n)
}

// bearerProcHealsLocked fires b's proc heals of the kind (procHealsLocked's
// rules): the offensive ones at its hit on npc, the defensive ones at npc's
// hit on it.
func (w *World) bearerProcHealsLocked(b *procBearer, effects []*ActiveEffect, npc *NPC, defense bool, now time.Time) {
	for _, ae := range append([]*ActiveEffect(nil), effects...) {
		r := ae.Rules
		if r.ProcHeal <= 0 || r.ProcHealDef != defense || !now.Before(ae.Until) || b.npc.Dead {
			continue
		}
		// its heal comes with its hit (bearerTapLocked) where the hit can fire
		if !defense && ae.Proc > 0 && (!ae.ProcUndead || w.undeadLocked(npc)) {
			continue
		}
		if r.ProcHealUndead && !w.undeadLocked(npc) {
			continue
		}
		if !defense && r.ProcTogether {
			if !ae.procTogether(b.stat, procIntn) {
				continue
			}
		} else {
			chance := r.ProcHealChance
			if chance <= 0 {
				chance = procChancePct(b.stat(StatInt))
			}
			if procIntn(100) >= chance {
				continue
			}
		}
		n := r.ProcHeal
		if r.ProcHealScale != StatNone && r.ProcHealScalePct != 0 {
			n += b.stat(r.ProcHealScale) * r.ProcHealScalePct / 100
		}
		w.npcProcLookLocked(b.npc, npc.ServerID, r.ProcHealFX, r.ProcHealFXAt.onSelf(true))
		w.bearerHealLocked(b, n)
		if defense {
			w.procUsedOnNPCLocked(b.npc, ae, now) // a once-only proc is spent (procOnce)
		}
	}
}

// bearerProcSpellsLocked fires b's spell procs of the kind (the file's doc):
// the offensive ones at its hit on npc, the defensive ones at npc's hit on it.
func (w *World) bearerProcSpellsLocked(b *procBearer, effects []*ActiveEffect, npc *NPC, defense bool, now time.Time) {
	pet := b.npc
	for _, ae := range append([]*ActiveEffect(nil), effects...) {
		if len(ae.ProcSpells) == 0 {
			continue
		}
		caster := w.procCasterLocked(ae)
		if caster == nil {
			continue // its figures are its caster's (spellAmount)
		}
		for i, ps := range ae.ProcSpells {
			if !now.Before(ae.Until) || ps.Defense != defense || pet.Dead || npc.Dead || (ps.Undead && !w.undeadLocked(npc)) {
				continue
			}
			var lasts, own, hate, on []SpellEffect
			for _, e := range ps.Effects {
				switch {
				case e.Self && (e.Kind == EffectHPTick || e.Kind == EffectPowerTick):
					e.Self = false // on its bearer as a spell's own target
					lasts = append(lasts, e)
				case e.Self && (e.Kind == EffectHP || e.Kind == EffectPower):
					own = append(own, e)
				case e.Self:
				case e.Kind == EffectHate:
					hate = append(hate, e)
				default:
					on = append(on, e)
				}
			}
			if len(lasts)+len(own)+len(hate)+len(on) == 0 {
				continue
			}
			if !defense && ae.Rules.ProcTogether {
				if !ae.procTogether(b.stat, procIntn) {
					continue
				}
			} else {
				chance := ps.Chance
				if chance <= 0 {
					if defense {
						chance = procChancePct(caster.StatNow(StatInt))
					} else {
						chance = procChancePct(b.stat(StatInt))
					}
				}
				if procIntn(100) >= chance {
					continue
				}
			}
			w.npcProcLookLocked(pet, npc.ServerID, ps.FX, ps.FXAt.onSelf(len(hate)+len(on) == 0))
			for _, e := range own {
				switch n := spellAmount(e, caster); e.Kind {
				case EffectHP:
					w.bearerHealLocked(b, n)
				case EffectPower:
					if pet.MaxPower > 0 {
						pet.Power = min(max(pet.Power+n, 0), pet.MaxPower)
					}
				}
			}
			id := procSpellID(ae.SpellID, i)
			if len(lasts) > 0 {
				// a heal over time set off by a hit (Tribal Ward's): under the
				// proc's id, so another hit renews it and never adds a second
				proc := CastSpell{SpellID: id, Name: ae.Name, Icon: ae.Icon, Level: caster.Level,
					Def: SpellDef{Effects: lasts, Duration: ps.Duration, Workbook: true}, figures: figuresProc}
				w.landOnPetLocked(&castState{spell: proc, caster: caster.ServerID}, caster, w.findSessionByEntityIDLocked(caster.ServerID), pet, now)
			}
			for _, e := range hate {
				n := spellAmount(e, caster)
				log.Printf("Proc: the pet %q's %q moves %s's hate by %d", pet.Name, ae.Name, npc.Name, n)
				w.updateAggro(npc, pet.ServerID, n) // the bearer's own hate
			}
			if len(on) > 0 && !npc.Dead {
				if ps.DebuffedPct > 0 {
					if m := procDebuffedMorePct(ps.DebuffedPct, npc, b.owner.ServerID, now); m > 0 {
						for k := range on {
							on[k].Amount = on[k].Amount * (100 + m) / 100
							on[k].AmountMax = on[k].AmountMax * (100 + m) / 100
						}
					}
				}
				log.Printf("Proc: the pet %q's %q casts on %s", pet.Name, ae.Name, npc.Name)
				cs := &castState{spell: CastSpell{SpellID: id, Name: ae.Name, Icon: ae.Icon, Level: b.owner.Level,
					Scope: 1, Def: SpellDef{Effects: on, Duration: ps.Duration, Harmful: true, Workbook: true}, figures: figuresProc},
					caster: b.owner.ServerID, targets: []EntityID{npc.ServerID}, bearerProc: true}
				w.landOnNPCLocked(cs, b.owner, w.findSessionByEntityIDLocked(b.owner.ServerID), npc, now)
			}
			if defense {
				w.procUsedOnNPCLocked(pet, ae, now) // a once-only proc is spent (procOnce)
			}
		}
	}
}

// bearerDefenceProcsLocked is what a creature's melee hit on a pet or merc
// sets off of its own besides its shields: its defensive proc heals and spell
// procs, as defenceProcsLocked's on a player. A creature no one owns or hires
// fires the heals over time alone (npcDefenseHealsLocked), as before. Must be
// called with the lock held.
func (w *World) bearerDefenceProcsLocked(n, attacker *NPC, now time.Time) {
	if n == nil || n.Dead || len(n.Effects) == 0 {
		return
	}
	b := w.procBearerOfLocked(n)
	if b == nil || attacker == nil {
		w.npcDefenseHealsAtLocked(n, attacker, now)
		return
	}
	w.bearerProcHealsLocked(b, n.Effects, attacker, true, now)
	w.bearerProcSpellsLocked(b, n.Effects, attacker, true, now)
}
