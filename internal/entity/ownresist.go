package entity

import (
	"fmt"
	"log"
	"math"

	"github.com/eqoa/server/internal/session"
)

// ownresist.go — a beneficial spell's own stat loss, cut by its bearer's resist
// (work #3434, Heirloom petition 4873: Primordial Gator Form's "Decrease INT
// by 50" landed whole on a caster at the arcane cap). The 18 illusion forms'
// effects JSON tags that loss with a resist ("resist":"ar"), but a spell that
// is not harmful never read an effect's resist: only a harmful spell's parts
// were resisted (cast.go's npc path, creature spells, duels). Now, on a
// beneficial spell landing on a player, each part that lowers a stat and names
// an element's resist (priceResist: fire, cold, lightning, poison, disease,
// arcane; "none" and mind are never cut) is cut by the bearer's resist of
// that element, as an elemental hit on a player is (elemental.go's share:
// 90% at the cap, with its partial and full failures). It is rolled once at
// the landing and kept with that cast's effect (parts.go's dispellable parts
// read the same figure); a recast rolls again. The spell's gains, and any
// loss that names no resist, land as before.

// ownCutOf is n as the bearer's resist left it: n itself when no roll cut it.
func (e SpellEffect) ownCutOf(n int) int {
	if !e.ownCut || n >= 0 {
		return n
	}
	return int(math.Round(float64(n) * e.ownKeep))
}

// ownResisted is whether a beneficial spell's part is one its bearer's resist
// cuts: a stat lowered (not set) that names an element's resist.
func ownResisted(e SpellEffect) (Stat, bool) {
	if e.Kind != EffectStat || e.Set || e.Amount >= 0 {
		return StatNone, false
	}
	return priceResist(e)
}

// ownResistRoll is the share a resist of r takes off a loss: a test sets it.
var ownResistRoll = func(r int) (float64, ResistOutcome) { return playerResistShareNow(r, nil) }

// ownResistCastLocked is cs with each resist-tagged stat loss of a beneficial
// spell rolled against t's resist, or cs itself when it has none (or the
// spell is harmful: its own paths resist it).
func (w *World) ownResistCastLocked(cs *castState, t *Player, casterSess *session.Session, caster *Player) *castState {
	if cs == nil || t == nil || cs.spell.Def.Harmful {
		return cs
	}
	idx := -1
	for i, e := range cs.spell.Def.Effects {
		if _, ok := ownResisted(e); ok {
			idx = i
			break
		}
	}
	if idx < 0 {
		return cs
	}
	out := *cs
	out.spell.Def.Effects = append([]SpellEffect(nil), cs.spell.Def.Effects...)
	for i := idx; i < len(out.spell.Def.Effects); i++ {
		e := &out.spell.Def.Effects[i]
		st, ok := ownResisted(*e)
		if !ok {
			continue
		}
		r := t.StatNow(st)
		share, how := ownResistRoll(r)
		keep := min(max(1-share, 0), 2) // a resist below 0 adds (ResistLowered)
		e.ownKeep, e.ownCut = keep, true
		log.Printf("Cast: %s's %s resist (%d) on %q's %s loss of %d: keeps %.0f%% (%s)",
			t.Name, statName(st), r, cs.spell.Name, StatName(e.Stat), -e.Amount, keep*100, resistWords(share, how))
		sess := casterSess
		if t != caster {
			sess = w.sessionOfLocked(t)
		}
		if sess != nil && share != 0 {
			w.sendChatToSession(sess, fmt.Sprintf("%s: %s of its %s loss (%s).", cs.spell.Name,
				ownResistWord(share), StatName(e.Stat), resistWords(share, how)))
		}
	}
	return &out
}

// ownResistWord says what a share did to a loss.
func ownResistWord(share float64) string {
	if share < 0 {
		return "your lowered resist adds to some"
	}
	return "your resist spares you some"
}
