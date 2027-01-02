package handlers

import (
	"log"
	"math"
	"math/rand"
	"strings"
	"sync"
	"time"

	"github.com/eqoa/server/internal/database"
	"github.com/eqoa/server/internal/entity"
)

// droprules.go: a drop's chance by how many characters brought its creature down (jibrish, 2027-01-02:
// "we want solo players to have a higher drop rate for hunt and gather quests, but quad boxes to have the
// regular drop rate"). The rules are table droprules (database/droprules.go has what each column means),
// set in the GM panel (gmweb/ops_droprules.go) and read again within dropRulesEvery, so a change needs no
// restart. Who took part is the World's count (entity/fightshare.go), never who is in the group.
//
//   - A quest's loot step rolls once, at the kill (questpreloot.go): it rolls at the rule's chance.
//   - A creature's own loot was rolled at its spawn, before anyone fought it. That roll stands, and an
//     item a rule names that it did not give has one more roll when the corpse is made, at the chance that
//     makes the two together the rule's (extraDrops).
//
// The narrowest rule that is on and fits a drop holds alone: its item's, then its quest's, then the hunt
// and gathers', and of two alike the one that names the creature, then the older. So an item's rule with
// nothing but zeros keeps that item at its regular chance. A creature's loot chart (mobdetails.go) shows
// the regular chances.

// dropRulesEvery is how soon a changed rule holds.
const dropRulesEvery = 5 * time.Second

// dropRules is the rules in force, for the quests and the corpses each.
type dropRules struct {
	db *database.SQLiteDB

	mu   sync.Mutex
	read time.Time
	on   []database.DropRule
	hunt map[int]bool // the quests whose import key alone says hunt and gather
}

// rules is the rules that are on. A failed read keeps the last ones.
func (d *dropRules) rules() []database.DropRule {
	if d == nil || d.db == nil {
		return nil
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	now := time.Now()
	if !d.read.IsZero() && now.Sub(d.read) < dropRulesEvery {
		return d.on
	}
	d.read = now
	all, err := d.db.DropRules()
	if err != nil {
		log.Printf("Drop rules: %v", err)
		return d.on
	}
	on, hunts := []database.DropRule(nil), false
	for _, r := range all {
		if !r.Enabled {
			continue
		}
		if err := r.Check(); err != nil { // a row written by hand
			log.Printf("Drop rules: rule %d (%q) is not used: %v", r.ID, r.Name, err)
			continue
		}
		on = append(on, r)
		hunts = hunts || r.Kind == database.DropHuntGather
	}
	if hunts {
		keys, err := d.db.QuestImportKeys()
		if err != nil {
			log.Printf("Drop rules: the quests' keys: %v", err)
			return d.on
		}
		d.hunt = map[int]bool{}
		for id, key := range keys {
			if strings.HasPrefix(key, "HuntAndGather/") {
				d.hunt[id] = true
			}
		}
	}
	d.on = on
	return d.on
}

// isHunt is whether a quest is a hunt and gather, as the map's filter has it.
func (d *dropRules) isHunt(qu *database.Quest) bool {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.hunt[qu.ID] || huntGatherQuest(qu, "")
}

// pick is the rule for an item off creature, for a quest's step (qu) or its own loot (nil); false for none.
func (d *dropRules) pick(creature string, item int, qu *database.Quest) (database.DropRule, bool) {
	var best database.DropRule
	rank := 0
	for _, r := range d.rules() {
		n := 0
		switch {
		case r.Kind == database.DropItem && r.For(item):
			n = 6
		case r.Kind == database.DropQuest && qu != nil && r.For(qu.ID):
			n = 4
		case r.Kind == database.DropHuntGather && qu != nil && d.isHunt(qu):
			n = 2
		default:
			continue
		}
		if r.Creature != "" {
			if database.NPCClassKey(r.Creature) != database.NPCClassKey(creature) {
				continue
			}
			n++
		}
		if n > rank {
			best, rank = r, n
		}
	}
	return best, rank > 0
}

// took is how many characters a rule counts for a kill.
func took(r database.DropRule, fought, buffers int) int {
	if r.Buffers && fought > 0 {
		return fought + buffers
	}
	return fought
}

// questChance is a loot step's chance at a kill: its regular one, or its rule's.
func (d *dropRules) questChance(k entity.KillCredit, qu *database.Quest, item int, regular float64) float64 {
	if r, ok := d.pick(k.NPCName, item, qu); ok {
		return r.Chance(regular, took(r, k.Took, k.Buffers))
	}
	return regular
}

// extraDrops is what the item rules add to a corpse of the death died that holds items (the file's doc).
func (h *NPCWindowHandler) extraDrops(npc *entity.NPC, died time.Time, level int, items []database.CharInventoryEntry) []database.CharInventoryEntry {
	v, ok := h.killRights.Load(npc.ServerID)
	if !ok || h.inv == nil || !rollsCategories(npc) {
		return nil
	}
	right := v.(lootRight)
	if !right.died.Equal(died) || right.took < 1 {
		return nil
	}
	held := map[int]bool{}
	for _, it := range items {
		held[it.Pattern.PatternID] = true
	}
	var chances map[int]ownDrop
	var out []database.CharInventoryEntry
	for _, rule := range h.dropRules.rules() {
		if rule.Kind != database.DropItem {
			continue
		}
		ids, _ := rule.IDs()
		for _, id := range ids {
			if held[id] {
				continue
			}
			held[id] = true // judged once, by its narrowest rule
			r, ok := h.dropRules.pick(npc.Name, id, nil)
			if !ok {
				continue
			}
			if chances == nil {
				chances = h.ownChances(npc, level)
			}
			d, ok := chances[id]
			if !ok || d.chance <= 0 || d.chance >= 1 {
				continue
			}
			n := took(r, right.took, right.buffers)
			want := r.Chance(d.chance, n)
			if want <= d.chance {
				continue
			}
			float := h.lootFloat
			if float == nil {
				float = rand.Float64
			}
			if float() < (want-d.chance)/(1-d.chance) {
				out = append(out, d.item)
				log.Printf("Drop rules: %q gives %q too (%d in its fight, chance %.3f up from %.3f, rule %d)",
					npc.Name, d.item.Pattern.ItemName, n, want, d.chance, r.ID)
			}
		}
	}
	return out
}

// ownDrop is an item of a creature's own loot and its chance a kill.
type ownDrop struct {
	item   database.CharInventoryEntry
	chance float64
}

// ownChances is every item rollSpawn's tables and categories may give npc, by pattern id.
func (h *NPCWindowHandler) ownChances(npc *entity.NPC, level int) map[int]ownDrop {
	out := map[int]ownDrop{}
	add := func(cs []database.LootChoice, chance func(share float64) float64) {
		total := 0
		for _, c := range cs {
			total += max(c.Weight, 0)
		}
		for _, c := range cs {
			if c.Weight <= 0 {
				continue
			}
			p, id := chance(float64(c.Weight)/float64(total)), c.Item.Pattern.PatternID
			if d, ok := out[id]; ok {
				p = 1 - (1-d.chance)*(1-p)
			}
			out[id] = ownDrop{c.Item, p}
		}
	}
	for _, name := range lootNames(npc) {
		rolls, err := h.inv.NPCLootRolls(name, npc.LootLevel())
		if err != nil {
			log.Printf("Drop rules: %q's loot tables (%q): %v", npc.Name, name, err)
			continue
		}
		for _, r := range rolls {
			cs, _ := fitTable(r, openChoices(r.Choices), level)
			add(cs, func(share float64) float64 { return tableItemChance(r, share) })
		}
	}
	cats, err := h.inv.CategoryRollsOf(entity.RowKey(npc.Row()), npc.Name, npc.LootLevel())
	if err != nil {
		log.Printf("Drop rules: %q's loot categories: %v", npc.Name, err)
	}
	for _, r := range cats {
		cs, _ := fitChoices(openChoices(r.Choices), level)
		add(cs, func(share float64) float64 {
			if len(r.Counts) == 0 {
				return max(0, min(r.Rate, 1)) * share
			}
			sum, miss := 0.0, 0.0
			for n, w := range r.Counts {
				sum += max(w, 0)
				miss += max(w, 0) * math.Pow(1-share, float64(n))
			}
			if sum <= 0 {
				return 0
			}
			return 1 - miss/sum
		})
	}
	return out
}
