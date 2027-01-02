package entity

import (
	"fmt"
	"log"
	"strings"

	"github.com/eqoa/server/internal/session"
)

// werepower.go — a were form's power without its look, as an ability of its
// own (jibrish, 2027-01-02: "give each were form an ability to cast that does
// not stack with the regular wereform buff, but gives them the stats of the
// wereform buff without the illusion. This should still make werehunters agro
// them as normal, and they still have to use remove illusion"; then "any other
// illusions that give stats should NOT hit when this is on, but statless
// illusions should").
//
// A power is a spell named for its form: "Ratwere Power" is Ratwere's, "Feral
// Rat Power" Feral Rat Form's. Its record holds the form's own figures and
// sprite, and it is a were form in all but what it shows (IsWereForm): it
// lasts until dropped, its stats go by its bearer's level (werescale.go), a
// werehunter hunts it and its reveal shows the beast (werehunter.go), and
// Remove Illusion or True Form ends it whole.
//
// Beside other illusions:
//
//   - one that gives stats (the were forms, a Glamour with stats, a druid's
//     or a shaman's beast form, a potion's) does not land on its bearer: one cast
//     or drunk for it alone is refused before it costs anything, a group's gives
//     that player nothing, and a weapon's form does not proc;
//   - one of looks alone lands, shows, and takes the last look off as ever,
//     the power staying on;
//   - the power's own landing takes off an illusion that gives stats, and
//     another power; a look alone stays.
//
// Not the rank "Were Forms Without Illusion" (wereownbody.go), which hides the
// forms themselves and leaves them one illusion among the rest. A merc is not
// offered a power (handlers/mercwere.go).

// werePowerSuffix ends a power's name.
const werePowerSuffix = " power"

// The lines refusing an illusion under a power. The words are ours.
const (
	werePowerSelf  = "That illusion will not take hold while you have %s. Use Remove Illusion first."
	werePowerOther = "That illusion will not take hold on %s."
)

// IsWerePower reports whether a spell (an effect) by this name is a were
// form's power: its form's name with "Power" for "Form", or after it.
func IsWerePower(name string) bool {
	name = strings.TrimSpace(name)
	n := len(name) - len(werePowerSuffix)
	if n <= 0 || !strings.EqualFold(name[n:], werePowerSuffix) {
		return false
	}
	form := strings.ToLower(name[:n])
	return wereForms[form] || wereForms[form+" form"]
}

// werePower is the were's power on p, nil for none.
func (p *Player) werePower() *ActiveEffect {
	for _, e := range p.Effects {
		if IsWerePower(e.Name) {
			return e
		}
	}
	return nil
}

// statIllusion reports an illusion that gives its bearer stats as well as a
// body: a stat raised or set, or hit points or power over time. A speed, a
// size, a faction's regard or a proc is no stat.
func (d *SpellDef) statIllusion() bool {
	if !d.hasIllusion() {
		return false
	}
	for _, e := range d.Effects {
		switch e.Kind {
		case EffectStat:
			if e.Set || e.Amount > 0 || e.AmountMax > 0 || e.ScalePct > 0 || e.LevelPct > 0 {
				return true
			}
		case EffectHPTick, EffectPowerTick:
			if e.Amount > 0 || e.ScalePct > 0 || e.LevelPct > 0 {
				return true
			}
		case EffectStatPin:
			return true
		}
	}
	return false
}

// givesStats is statIllusion of an effect already on.
func (e *ActiveEffect) givesStats() bool {
	return e.Mods.gives() || e.HPTick > 0 || e.PowerTick > 0
}

// heldByWerePower reports an illusion p's power keeps off it.
func (p *Player) heldByWerePower(spell *CastSpell) *ActiveEffect {
	if IsWerePower(spell.Name) || !spell.Def.statIllusion() {
		return nil
	}
	return p.werePower()
}

// werePowerLine tells p that e, t's power, keeps an illusion off t.
func werePowerLine(p, t *Player, e *ActiveEffect) string {
	if t == p {
		return fmt.Sprintf(werePowerSelf, e.Name)
	}
	return fmt.Sprintf(werePowerOther, t.Name)
}

// werePowerRefusalLocked is the line refusing p an illusion that gives stats
// (an ability's, an item's or a potion's) on one player a power is on, before
// it costs anything; "" when it may go. A group's is asked of each of the
// group as it lands. Must be called with the lock held.
func (w *World) werePowerRefusalLocked(p *Player, spell *CastSpell, targets []EntityID) string {
	if spell.Scope == 2 || len(targets) != 1 {
		return ""
	}
	t := w.Players[targets[0]]
	if t == nil {
		return ""
	}
	if e := t.heldByWerePower(spell); e != nil {
		return werePowerLine(p, t, e)
	}
	return ""
}

// werePowerHoldsLocked reports a spell landing on t that t's power keeps off,
// and tells a player who cast it. Must be called with the lock held.
func (w *World) werePowerHoldsLocked(cs *castState, caster *Player, casterSess *session.Session, t *Player) bool {
	e := t.heldByWerePower(&cs.spell)
	if e == nil {
		return false
	}
	log.Printf("Cast: %s's %q does not take on %s: %q is on", caster.Name, cs.spell.Name, t.Name, e.Name)
	if casterSess != nil && cs.playerAction {
		w.sendColoredLocked(casterSess, werePowerLine(caster, t, e), castRefusalRGB)
	}
	return true
}

// makeRoomForIllusionLocked takes off t the illusions a landing one replaces:
// all of them, but a power under a look alone, and a look alone under a power.
// One of stats never lands under a power (werePowerHoldsLocked). Must be
// called with the lock held.
func (w *World) makeRoomForIllusionLocked(t *Player, spell *CastSpell) {
	power := IsWerePower(spell.Name)
	if !power && t.werePower() == nil {
		w.endIllusionsLocked(t, spell.SpellID)
		return
	}
	for _, e := range append([]*ActiveEffect(nil), t.Effects...) {
		if e.Form == 0 && !e.Rules.Raiment || e.SpellID == spell.SpellID {
			continue
		}
		if power && !IsWerePower(e.Name) && !e.givesStats() || !power && IsWerePower(e.Name) {
			continue
		}
		w.removeEffectLocked(t, e.SpellID)
		log.Printf("Cast: %q ends on %s: the illusion is gone", e.Name, t.Name)
	}
}
