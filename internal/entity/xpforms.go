package entity

import "fmt"

// xpforms.go — a spell's share of its bearer's experience (the Elephant Graveyard's class stones,
// forumotion t608, the owner 2026-12-03):
//
//   - EffectXPBonus (spell JSON "xp_bonus", its amount a percent): each experience award (a kill's, a
//     quest's: awardXP) is that many percent more while it lasts, the best one on the bearer counting,
//     after a boon, Moogie's Insight and a GM's reward (the bard's Song of Ages: "5% xp boost to group,
//     dur 30 min");
//   - EffectNoXP (spell JSON "no_xp"): every award is nothing while it lasts, whatever else is on (the
//     Rune of the White Wolf's form: "no xp while using it"); the award's line names the effect.
//
// Both are the effect's rules (EffectRules.XPPct, NoXP), kept over a logout as the rest are
// (buffsave.go); a strip, a cure or the form's end takes them off with their effect.

// xpBonusOf is the best experience bonus on p, in percent, and its effect's name; 0 for none.
func xpBonusOf(p *Player) (int, string) {
	best, name := 0, ""
	for _, e := range p.Effects {
		if e.Rules.XPPct > best {
			best, name = e.Rules.XPPct, e.Name
		}
	}
	return best, name
}

// noXPOf names the effect on p that stops its experience, "" for none.
func noXPOf(p *Player) string {
	for _, e := range p.Effects {
		if e.Rules.NoXP {
			if e.Name == "" {
				return "a form"
			}
			return e.Name
		}
	}
	return ""
}

// xpBonusTag is an award's words for a spell's bonus: "Song of Ages +5%".
func xpBonusTag(name string, pct int) string {
	if name == "" {
		return fmt.Sprintf("+%d%%", pct)
	}
	return fmt.Sprintf("%s +%d%%", name, pct)
}

// noXPLine is the bearer's line for an award a form takes whole.
const noXPLine = "You gain no experience while under %s."
