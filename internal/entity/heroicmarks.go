package entity

import (
	"fmt"
	"slices"
	"time"

	"github.com/eqoa/server/internal/database"
	"github.com/eqoa/server/internal/session"
)

// LoadHeroicMarks enables the feature after checking the reference taunts and
// installing the catalog. A load failure leaves the reward paths closed, and
// the server runs without them.
func (w *World) LoadHeroicMarks(db *database.SQLiteDB) error {
	book := database.NewSpellbookStore(db)
	taunts := make(map[int][]SpellEffect)
	for id := range database.HeroicTauntSpellIDs() {
		row, err := book.SpellPattern(id)
		if err != nil {
			return fmt.Errorf("read taunt %d: %w", id, err)
		}
		fx, _, err := book.SpellEffectRow(id)
		if err != nil {
			return fmt.Errorf("read taunt %d effects: %w", id, err)
		}
		spell := SpellOfRow(row, 0, fx.Line, fx.Effects, fx.FX)
		for _, e := range spell.Def.Effects {
			if e.Kind == EffectHate && e.Amount > 0 && !e.Self {
				taunts[id] = append(taunts[id], e)
			}
		}
		if len(taunts[id]) == 0 || !isTaunt(&spell) {
			return fmt.Errorf("reference spell %d is not a taunt", id)
		}
	}
	if err := db.InstallHeroicMarks(); err != nil {
		return err
	}
	w.mu.Lock()
	w.heroicMarks, w.heroicTaunts = true, taunts
	w.mu.Unlock()
	return nil
}

func (w *World) HeroicMarksEnabled() bool {
	w.mu.RLock()
	defer w.mu.RUnlock()
	return w.heroicMarks
}

// heroicMarkBossLocked is the boss whose marks npc's death drops, "" for none.
func (w *World) heroicMarkBossLocked(npc *NPC) string {
	switch {
	case !w.heroicMarks || npc.Instance == 0:
		return ""
	case npc.mythic != nil && npc.ServerID == npc.mythic.boss:
		return EncounterMythicNagafen
	case npc.skyTwinsLastDeath(): // the death that completed the fight alone
		return EncounterMythicSkyTwins
	}
	return ""
}

// heroicRelic is the role and element of the player's one working relic buff
// (a relic's Use: database.installHeroicRelic), which every relic effect goes by.
func (p *Player) heroicRelic() (database.HeroicRole, string) {
	spells := p.heroicRelicBuffs()
	if len(spells) == 0 {
		return database.HeroicRole{}, ""
	}
	return database.HeroicRelicFor(p.Class, spells)
}

// heroicRelicBuffs is the spell IDs of the relic buffs on the player, nil for none.
func (p *Player) heroicRelicBuffs() (spells []int) {
	for _, e := range p.Effects {
		if _, _, ok := database.HeroicRelicOfBuff(e.SpellID); ok {
			spells = append(spells, e.SpellID)
		}
	}
	return spells
}

// heroicRelicBuff is whether the effect is a relic's buff, which only a
// server with heroic marks on puts on a player or brings back at a login.
func heroicRelicBuff(spell int) bool {
	_, _, ok := database.HeroicRelicOfBuff(spell)
	return ok
}

func heroicElement(element string) Stat {
	switch element {
	case "fire":
		return StatFR
	case "cold":
		return StatCR
	case "lightning":
		return StatLR
	case "arcane":
		return StatAR
	case "poison":
		return StatPR
	case "disease":
		return StatDR
	}
	return StatNone
}

func (w *World) heroicDamageLocked(sess *session.Session, p *Player, npc *NPC, amount int, element string, now time.Time) bool {
	damage := -creatureResists(heroicElement(element), npc, -amount, now)
	w.broadcastCastLocked(p, npc.ServerID, 0, fxShieldHit)
	return w.spellHitLocked(p, sess, npc, damage, numberProc)
}

// Each landed auto attack rolls the relic buff on alongside the usual weapon
// and effect procs. Threat is additive, including when another player leads.
func (w *World) heroicAttackProcsLocked(sess *session.Session, p *Player, npc *NPC, now time.Time) bool {
	if archetypeOf(p.Class) == archTank {
		role, _ := p.heroicRelic()
		if spell := role.Taunts[WireClass(p.Class)]; spell != 0 && procIntn(100) < role.AttackChance {
			var hate int
			for _, effect := range w.heroicTaunts[spell] {
				hate += spellAmount(effect, p)
			}
			w.updateAggro(npc, p.ServerID, int(pctOf(int64(playerTauntHate(hate)), playerTauntHatePct(p.Class))))
		}
	}
	return p.heroicDamageProcs(false, func(amount int, element string) bool {
		return w.heroicDamageLocked(sess, p, npc, amount, element, now)
	})
}

func (p *Player) heroicDamageProcs(spell bool, hit func(int, string) bool) bool {
	role, element := p.heroicRelic()
	chance, damage := role.AttackChance, role.AttackDamage
	if spell {
		chance, damage = role.SpellChance, role.SpellDamage
	}
	return damage > 0 && procIntn(100) < chance && hit(damage, element)
}

// One roll per spell with landed damage effects, including DoTs and area
// casts. Copies of the cast for splash and resists share its roll state.
func (cs *castState) takeHeroicSpellRoll() bool {
	if cs.heroicProcUsed == nil || *cs.heroicProcUsed {
		return false
	}
	for _, e := range cs.spell.Def.Effects {
		if (e.Kind == EffectHP || e.Kind == EffectHPTick) && e.Amount < 0 && !e.Self {
			*cs.heroicProcUsed = true
			return true
		}
	}
	return false
}

func (w *World) heroicDuelProcsLocked(d *Duel, p *Player, m duelMark, spell bool, now time.Time) bool {
	return p.heroicDamageProcs(spell, func(amount int, element string) bool {
		resist := heroicElement(element)
		w.broadcastCastLocked(p, m.id(), 0, fxShieldHit)
		if m.t != nil {
			damage := d.hit(amount)
			if !legacyResists() && elementStat(resist) {
				damage = resolvePlayerElemental(playerElem{d0: amount, resist: m.t.StatNow(resist), fight: d.share()}).Taken
			}
			return w.duelHurtAtLocked(d, p, p.ServerID, m.t, damage, amount, now, numberProc)
		}
		damage := m.pet.duelElementalHit(amount, resist, now)
		return damage > 0 && w.duelHurtMarkLocked(d, p, m, damage, now, numberProc)
	})
}

// healsTarget is whether the effects give their target hit points, now or a tick.
func healsTarget(effects []SpellEffect) bool {
	return slices.ContainsFunc(effects, func(e SpellEffect) bool {
		return !e.Self && e.Amount > 0 && (e.Kind == EffectHP || e.Kind == EffectHPTick)
	})
}

// heroicHealEffects is what a cast lands on one target, with the caster's relic
// bonus on it once for what it heals now and once for each of its ticks,
// however many parts either has (Radiance's two ticks, Ascended Divinity's two
// heals). Ticks given only as a HoT stat count in a spell that also heals
// (Flowering Health's, Divinity's group's), never a regeneration buff's
// (Regenerative Aura's). An item's cast, a potion's too, takes no bonus.
func heroicHealEffects(cs *castState, caster *Player, effects []SpellEffect) []SpellEffect {
	if cs.spell.ItemCast {
		return effects
	}
	bonus := heroicHealBonus(caster)
	if bonus == 0 {
		return effects
	}
	now, tick, stat := -1, -1, -1
	for i, e := range effects {
		switch {
		case e.Amount <= 0:
		case e.Kind == EffectHP && now < 0:
			now = i
		case e.Kind == EffectHPTick && tick < 0:
			tick = i
		case e.Kind == EffectStat && e.Stat == StatHoT && !e.Set && stat < 0:
			stat = i
		}
	}
	if tick < 0 && (now >= 0 || cs.heals) {
		tick = stat
	}
	if now < 0 && tick < 0 {
		return effects
	}
	out := slices.Clone(effects)
	for _, i := range []int{now, tick} {
		if i >= 0 {
			out[i].HealBonus = bonus
		}
	}
	return out
}

// heroicHealCast is the cast as it lands on one target: heroicHealEffects's.
func heroicHealCast(cs *castState, caster *Player) *castState {
	if heroicHealBonus(caster) == 0 {
		return cs
	}
	out := *cs
	out.spell.Def.Effects = heroicHealEffects(cs, caster, cs.spell.Def.Effects)
	return &out
}

// heroicHealBonus is what the player's relics add to a heal. A spell's landing
// takes it once a target (heroicHealEffects), a life tap's and a proc's heal
// each once (drainLocked, procHealLocked).
func heroicHealBonus(p *Player) int {
	role, _ := p.heroicRelic()
	if role.HealCharismaPct == 0 {
		return 0
	}
	return p.StatNow(StatCha) * role.HealCharismaPct / 100
}
