package handlers

import (
	"log"
	"slices"
	"strings"

	"github.com/eqoa/server/internal/database"
	"github.com/eqoa/server/internal/entity"
)

type pathBookPolicy struct {
	names, eligible, chosen map[string]bool
	// free is the spell ids (level 60's policy alone) the class is given by
	// level, with no epic done: holding one claims no epic ability.
	free map[int]bool
}

const rehabPathBookConflict = "Another path ability for this level would remain in your book. Ask a GM to review your rewards first."

func pathAbilityKey(name string) string {
	return strings.TrimPrefix(exactKey(name), "ascended ")
}

// pathBookChoices uses the same catalog and eligibility as quest hand-ins.
// Scribing also enforces the saved reward choice for that tier.
func (q *QuestEngine) pathBookChoices(p *entity.Player, tier int) pathBookPolicy {
	if q == nil || p == nil || p.Class < 0 || p.Class >= len(database.TransferClassSlugs) {
		return pathBookPolicy{}
	}
	switch tier {
	case 20, 30, 40, 49, 60:
	default:
		return pathBookPolicy{}
	}
	q.mu.Lock()
	defer q.mu.Unlock()
	return q.pathBookChoicesLocked(p, tier)
}

// pathBookChoicesAs is pathBookChoices with the book read as holding the path
// line (its name as the quests' options' Path give it) at every tier with no
// path quest: the Spell Archivist's plan of that path (archivistPathChoices).
func (q *QuestEngine) pathBookChoicesAs(p *entity.Player, tier int, line string) pathBookPolicy {
	if q == nil || p == nil || p.Class < 0 || p.Class >= len(database.TransferClassSlugs) {
		return pathBookPolicy{}
	}
	switch tier {
	case 20, 30, 40, 49, 60:
	default:
		return pathBookPolicy{}
	}
	q.mu.Lock()
	defer q.mu.Unlock()
	if key := database.PathKey(line); q.isPathLocked(database.TransferClassSlugs[p.Class], key) {
		q.assumeLine = key
		defer func() { q.assumeLine = "" }()
	}
	return q.pathBookChoicesLocked(p, tier)
}

// isPathLocked reports a path (its PathKey) one of the class's 20, 30 or 40
// path quests' options names: a line the Archivist names otherwise (its
// quests disabled, the 49 alone left) is read off the book, as with no plan.
// Must be called with q.mu held.
func (q *QuestEngine) isPathLocked(class, key string) bool {
	if key == "" {
		return false
	}
	for id, slot := range q.cat.pathRewardSlots {
		if slot.class != class || slot.tier < 20 || slot.tier > 40 {
			continue
		}
		qu := q.cat.byID[id]
		if qu == nil || !qu.Enabled {
			continue
		}
		for i := range qu.Steps {
			for _, o := range qu.Steps[i].Choices.Options {
				if database.PathKey(o.Path) == key {
					return true
				}
			}
		}
	}
	return false
}

func (q *QuestEngine) pathBookChoicesLocked(p *entity.Player, tier int) pathBookPolicy {
	slot := pathRewardSlot{tier: tier, class: database.TransferClassSlugs[p.Class]}
	policy := pathBookPolicy{names: map[string]bool{}, eligible: map[string]bool{}, chosen: map[string]bool{}}
	if tier == 60 && q.spells != nil {
		// The basic grant gives every wizard the plain Vylinnuza's Merciless
		// Inferno and Blizzard, an enchanter Eldrich Rune and a shadow knight
		// Infectious Aura, all of them names an epic reward offers: each had
		// its owner refused every epic ability (Heirloom petition 4749).
		free, err := q.spells.LevelSpellIDs(p.Class)
		if err != nil {
			log.Printf("Quests: the level spells of class %d: %v", p.Class, err)
		}
		policy.free = free
	}
	c := q.charLocked(p.CharServerID)
	paid := map[int]database.CharQuest{}
	for id, row := range q.pathQuestRowsLocked(c) {
		if q.cat.pathRewardSlots[id] == slot && !q.pathMirrorLocked(c, q.cat.byID[id], row) {
			paid[id] = row
		}
	}
	seen := map[int]string{}
	scrolls := map[int]string{}
	record := func(name string, allowed, selected bool) {
		policy.record(name, allowed)
		if selected && name != "" {
			policy.chosen[name] = true
		}
	}
	for id, found := range q.cat.pathRewardSlots {
		if found != slot {
			continue
		}
		qu := q.cat.byID[id]
		if !qu.Enabled {
			continue
		}
		row := paid[id]
		picks := database.ParsePicks(row.Picks)
		for i := range qu.Steps {
			st := &qu.Steps[i]
			shown := q.shownOptionsLocked(c, st)
			pick, picked := picks[st.Step]
			// At 49 a menu of spells offers each to the path it names in For,
			// one spell each (shownOptionsWithPickLocked). An option nobody is
			// offered makes no path ability: the magician's Incinerating Aura,
			// sold by merchants, is any magician's to scribe (petition 7123).
			// One picked before it stopped being offered still is its picker's.
			menu := tier == 49 && slices.ContainsFunc(st.Choices.Options, func(o database.StepOption) bool { return len(o.Reward.Spells) > 0 })
			for k, o := range st.Choices.Options {
				selected := picked && pick == k && passed(row, st.Step)
				if o.Stay || menu && !selected && (len(o.Reward.Spells) != 1 || len(o.For) == 0) {
					continue
				}
				allowed := shown == nil || shown[k]
				for _, id := range o.Reward.Spells {
					name, ok := seen[id]
					if !ok && q.spells != nil {
						if pat, err := q.spells.SpellPattern(id); err == nil && pat != nil {
							name = pathAbilityKey(pat.SpellName)
						}
						seen[id] = name
					}
					record(name, allowed, selected)
				}
				if tier != 20 || q.items == nil {
					continue
				}
				for _, it := range o.Reward.Items {
					name, ok := scrolls[it.PatternID]
					if !ok {
						if pat, err := q.items.GetItemPattern(it.PatternID); err == nil && pat != nil && isScroll(pat) {
							name = pathAbilityKey(pat.ItemName)
						}
						scrolls[it.PatternID] = name
					}
					record(name, allowed, selected)
				}
			}
		}
	}
	return policy
}

func (p pathBookPolicy) record(name string, allowed bool) {
	if name != "" {
		p.names[name] = true
		p.eligible[name] = p.eligible[name] || allowed
	}
}

func (p pathBookPolicy) scribeRefusal(spell database.SpellName, book []database.CharSpellEntry) string {
	name := pathAbilityKey(spell.Name)
	if !p.names[name] {
		return ""
	}
	if !p.eligible[name] || len(p.chosen) > 0 && !p.chosen[name] {
		return "That ability is reserved for a different path."
	}
	for _, row := range book {
		known := pathAbilityKey(row.Pattern.SpellName)
		if known != name && !p.free[row.Pattern.SpellID] && p.names[known] {
			return "You already know a path ability for this level."
		}
	}
	return ""
}

func (p pathBookPolicy) hasOtherAbility(tier int, incoming string, book []database.CharSpellEntry) bool {
	for _, row := range book {
		name := pathAbilityKey(row.Pattern.SpellName)
		if row.Pattern.AbilityLvl == tier && !p.free[row.Pattern.SpellID] && p.names[name] && name != incoming {
			return true
		}
	}
	return false
}

func (q *QuestEngine) pathSwapBookConflict(p *entity.Player, quest int, gains []entity.CMAbility, stays []database.CharSpellEntry) bool {
	if len(gains) == 0 || len(stays) == 0 {
		return false
	}
	q.mu.Lock()
	defer q.mu.Unlock()
	slot := q.cat.pathRewardSlots[quest]
	if slot.tier == 0 || p.Class < 0 || p.Class >= len(database.TransferClassSlugs) ||
		slot.class != database.TransferClassSlugs[p.Class] {
		return false
	}
	policy := q.pathBookChoicesLocked(p, slot.tier)
	for _, ability := range gains {
		if policy.hasOtherAbility(slot.tier, pathAbilityKey(ability.Name), stays) {
			return true
		}
	}
	return false
}

// If a different ability at this tier is already in the book, it must be
// exchanged before the quest awards a second one. A 60 reward may itself
// teach a level-49 spell, so an existing level-49 spell does not occupy 60.
func (q *QuestEngine) pathRewardBookConflictLocked(p *entity.Player, qu *database.Quest, o *database.StepOption) bool {
	slot := q.cat.pathRewardSlots[qu.ID]
	if slot.tier == 0 || q.spells == nil || p.Class < 0 || p.Class >= len(database.TransferClassSlugs) ||
		slot.class != database.TransferClassSlugs[p.Class] {
		return false
	}
	incoming := map[string]bool{}
	for _, id := range o.Reward.Spells {
		if pat, err := q.spells.SpellPattern(id); err == nil && pat != nil {
			incoming[pathAbilityKey(pat.SpellName)] = true
		}
	}
	if slot.tier == 20 && q.items != nil {
		for _, it := range o.Reward.Items {
			if pat, err := q.items.GetItemPattern(it.PatternID); err == nil && pat != nil && isScroll(pat) {
				incoming[pathAbilityKey(pat.ItemName)] = true
			}
		}
	}
	if len(incoming) == 0 {
		return false
	}
	book, err := q.spells.GetCharacterSpells(p.CharServerID)
	if err != nil {
		return true
	}
	policy := q.pathBookChoicesLocked(p, slot.tier)
	for name := range incoming {
		if policy.hasOtherAbility(slot.tier, name, book) {
			return true
		}
	}
	return false
}
