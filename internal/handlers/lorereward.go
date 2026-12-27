package handlers

import (
	"fmt"
	"log"
	"sort"
	"strings"

	"github.com/eqoa/server/internal/database"
	"github.com/eqoa/server/internal/session"
)

// lorereward.go — a quest's Lore reward the player already holds is swapped for an unheld piece of
// its set, else paid for in tunar (Live petitions 5721 and 5722, Wreckage, a magician; the owner,
// 2026-11-29: "yes fix wreckage issue"). The city level 17 quests give each class pieces of its level's
// set (the magician's Chromatic Tome, Sash, Tabbard, Circlet, Tunic, Boots, Dagger and Gloves) over eleven
// quests, so some give a piece another already gave: "GM: gave Wreckage 0 of Chromatic Tome", the
// reward lost to the Lore rule.
//
// The set of a reward is read off the quests as they reward the class (questSetLocked): every item the
// enabled quests of the same level (Quest.MinLevel) give that class, by a step's own rewards, its
// rewards by class or a choice's options, that the class may wear (its class mask) and that has an
// equipment slot. A path quest's options (ChoiceOption.Path) are no pieces of it: the player picks one of
// them, at that quest ("The Shaman's Reward, Level 30": a second weapon of it was given for a held tunic,
// Live petition 7640). The piece given instead is the first of them, by patternid, the player holds nowhere
// a Lore item counts (worn, the pack, the bank, the shared bank: invList.loreHeld) and whose name and
// slot are not another held piece's (two records of one piece). With every piece held, the reward's
// value (itempattern.itemcost) is given in tunar. A reward not Lore, or not held, is given as ever; so is
// one with no equipment slot (a key, a token: no piece of a set) and every reward of a repeatable quest
// (its Lore reward held, a round again would pay a piece or its value each time).
//
// A quest marked swapheld (Quest.SwapHeld) swaps a held reward that is not Lore the same way: the
// city level 17 quests give some classes one piece twice, Lore on none of them (board entry 3697).
// With every piece held, one not Lore is given as ever.

// questSetLocked is the pieces of the class's set at level (the file's doc), by patternid.
func (q *QuestEngine) questSetLocked(class, level int) []*database.ItemPatternRecord {
	if q.items == nil || class < 0 || class > 30 {
		return nil
	}
	ids := map[int]bool{}
	add := func(items []database.ItemCount) {
		for _, it := range items {
			ids[it.PatternID] = true
		}
	}
	for _, qu := range q.cat.all {
		if qu == nil || !qu.Enabled || qu.MinLevel != level {
			continue
		}
		for i := range qu.Steps {
			st := &qu.Steps[i]
			add(st.RewardItems)
			if cr, ok := st.ByClass[class]; ok {
				add(cr.Items)
			}
			for _, o := range st.Choices.Options {
				if o.Path == "" {
					add(o.Reward.Items)
				}
			}
		}
	}
	keys := make([]int, 0, len(ids))
	for id := range ids {
		keys = append(keys, id)
	}
	sort.Ints(keys)
	var out []*database.ItemPatternRecord
	for _, id := range keys {
		pat, err := q.items.GetItemPattern(id)
		if err != nil || pat == nil || pat.ClassUse&(1<<class) == 0 || pat.EquipSlot < 0 {
			continue
		}
		out = append(out, pat)
	}
	return out
}

// pieceKey is a set piece's name and slot: two records of one piece share it.
func pieceKey(p *database.ItemPatternRecord) string {
	return fmt.Sprintf("%s|%d", strings.ToLower(strings.TrimSpace(p.ItemName)), p.EquipSlot)
}

// swapHeldLoreLocked takes the Lore items (any items, for a quest marked swapheld) of a quest's reward
// the player holds already out of rw and gives, in their place, an unheld piece of the reward's set
// each, else a Lore one's value in tunar (the file's doc). It returns the reward to give and a line for
// each swap.
func (q *QuestEngine) swapHeldLoreLocked(sess *session.Session, class int, qu *database.Quest, rw database.ClassReward, who string) (database.ClassReward, []string) {
	l := sessionInvList(sess)
	if l == nil || q.items == nil || qu == nil || qu.Repeatable || qu.Daily || len(rw.Items) == 0 {
		return rw, nil
	}
	out := rw
	out.Items = make([]database.ItemCount, 0, len(rw.Items))
	var lines []string
	var set []*database.ItemPatternRecord
	setRead := false
	taken := map[int]bool{} // pieces this reward gives already (another swap's, or its own)
	for _, it := range rw.Items {
		taken[it.PatternID] = true
	}
	for _, it := range rw.Items {
		pat, err := q.items.GetItemPattern(it.PatternID)
		if err != nil || pat == nil || (pat.Lore == 0 && !qu.SwapHeld) || pat.EquipSlot < 0 || !l.loreHeld(pat.PatternID) {
			out.Items = append(out.Items, it)
			continue
		}
		if !setRead {
			set, setRead = q.questSetLocked(class, qu.MinLevel), true
		}
		heldKeys := map[string]bool{pieceKey(pat): true}
		for _, piece := range set {
			if l.loreHeld(piece.PatternID) {
				heldKeys[pieceKey(piece)] = true
			}
		}
		var instead *database.ItemPatternRecord
		for _, piece := range set {
			if piece.PatternID == pat.PatternID || taken[piece.PatternID] || l.loreHeld(piece.PatternID) || heldKeys[pieceKey(piece)] {
				continue
			}
			instead = piece
			break
		}
		if instead != nil {
			taken[instead.PatternID] = true
			out.Items = append(out.Items, database.ItemCount{PatternID: instead.PatternID, Count: 1})
			lines = append(lines, fmt.Sprintf("You already have %s: you are given %s instead.", pat.ItemName, instead.ItemName))
			log.Printf("Quests: %s holds the reward %q of %q: given %q of its set instead (lorereward.go)", who, pat.ItemName, qu.Name, instead.ItemName)
			continue
		}
		if pat.Lore == 0 {
			// the whole set held: a reward that is not Lore is given as ever
			out.Items = append(out.Items, it)
			continue
		}
		if pat.ItemCost > 0 {
			out.Tunar += pat.ItemCost
			lines = append(lines, fmt.Sprintf("You already have %s and every piece of its set: you are given %d tunar instead.", pat.ItemName, pat.ItemCost))
		}
		log.Printf("Quests: %s holds the Lore reward %q of %q and its whole set: %d tunar instead (lorereward.go)", who, pat.ItemName, qu.Name, pat.ItemCost)
	}
	return out, lines
}
