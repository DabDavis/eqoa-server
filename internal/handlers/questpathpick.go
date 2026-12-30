package handlers

import (
	"github.com/eqoa/server/internal/database"
	"github.com/eqoa/server/internal/entity"
)

// questpathpick.go — a path quest's pick against the path the Spell Archivist wrote (Heirloom
// petition 3200, 2026-11-26: a necromancer set to level 20 by Dabrish took the path of Blood
// Squall from the archivist, Blood Gale written in, then picked Power Gale at the level 20
// class quest, "Specialization", and held both paths).
//
// A quest cannot grant a path choice that conflicts with a path spell in the
// book unless that spell came from a quest. The Archivist can swap the lower
// path first. Paths mixed by quest choices still use the normal quest rules.
//
// questPathHeld is the giver's refusal (ours): %s is the path held, by its line's first spell.
const questPathHeld = "The Spell Archivist wrote the path of %s into your book. Choose that path, or ask him to change it first."

// pathLineOf is which of the class's path lines a spell or scroll of this name is of: its index,
// false for none.
func pathLineOf(class int, name string) (int, bool) {
	key := exactKey(name)
	if key == "" {
		return 0, false
	}
	for i, line := range playerPathLines(class) {
		for _, n := range line {
			if exactKey(n) == key {
				return i, true
			}
		}
	}
	return 0, false
}

// pathPickRefusedLocked is whether opt, picked by p at a step, is of a path other than one the
// archivist wrote into p's book, and that path's name. Must be called with q.mu held.
func (q *QuestEngine) pathPickRefusedLocked(p *entity.Player, opt *database.StepOption) (string, bool) {
	if p == nil || opt == nil || q.spells == nil || len(playerPathLines(p.Class)) == 0 {
		return "", false
	}
	picked, ok := -1, false
	for _, id := range opt.Reward.Spells {
		if pat, err := q.spells.SpellPattern(id); err == nil && pat != nil {
			if k, is := pathLineOf(p.Class, pat.SpellName); is {
				picked, ok = k, true
				break
			}
		}
	}
	if !ok && q.items != nil {
		for _, it := range opt.Reward.Items {
			if pat, err := q.items.GetItemPattern(it.PatternID); err == nil && pat != nil {
				if k, is := pathLineOf(p.Class, pat.ItemName); is {
					picked, ok = k, true
					break
				}
			}
		}
	}
	if !ok {
		return "", false
	}
	book, err := q.spells.GetCharacterSpells(p.CharServerID)
	if err != nil {
		return "", false
	}
	var kept map[int]bool
	for _, e := range book {
		k, is := pathLineOf(p.Class, e.Pattern.SpellName)
		if !is || k == picked {
			continue
		}
		if kept == nil {
			kept = q.spellsKeptButLocked(p.CharServerID, p.Class, 0, 0)
		}
		if !kept[e.Pattern.SpellID] {
			lines := archivistPathLines[p.Class]
			for _, n := range lines[k] {
				if exactKey(n) == exactKey(e.Pattern.SpellName) {
					return lines[k][0], true
				}
			}
			return e.Pattern.SpellName, true // the cleric's Elemental, on the resist path (playerPathLines)
		}
	}
	return "", false
}
