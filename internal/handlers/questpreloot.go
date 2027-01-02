package handlers

import (
	"fmt"
	"log"
	"sort"
	"strings"

	"github.com/eqoa/server/internal/database"
	"github.com/eqoa/server/internal/entity"
	"github.com/eqoa/server/internal/session"
)

// questpreloot.go — a quest's loot step items on a corpse.
//
// A kill of a loot step's creature (stepKill: its target, its other creatures, an area's any
// creature) puts the step's item on the corpse ONCE, at one draw, for whoever may loot the
// corpse: anyone of the group sees it and takes it, on the quest or not, whoever of the kill
// is on the step (the owner, 2026-12-22: "The quest items should just drop, anyone in the
// group can loot it off the corpse. Not per character flagging this"; 2026-11-21: "players
// dont need to be on a quest to obtain a quest drop ... remove lore from quest stacks like
// madmen blood", "no instanced quest items for each character"). The looter's own loot step
// counts it as it is taken (Looted); a pack's items count when their loot step becomes the
// step to do (lootStepHeldLocked); a give or show step takes or looks at what the pack holds,
// as ever.
//
// A copy of its own for each member on the step, seen by that member alone, was the rule
// before 2026-11-21 and again from 2026-11-22; on 2026-12-23 it went into that member's pack
// at the kill instead. Neither is to come back without the owner's word: a drop here is never
// one character's (questloot.go).
//
// One roll per distinct item per corpse (corpseDropsLocked): several
// quests' steps naming the same creature and item (the five quests of Ilenar Crelwin that each
// want a desert madman's blood) roll it once, at the highest of their chances (database.LootChance: a
// chance of 0 is every kill). A step that drops to anyone (openDropLocked) counts; a step
// that does not counts only when a player of the kill is on it, or would have had it ahead of
// it (aheadRefusalLocked, aheadExcludedLocked: the rules below, kept from before).
//
// Not to anyone, where a drop to anyone would break the step's design (those still drop for a
// player of the kill on the step, and ahead of it for one the old rules let):
//   - an area's any-creature step (target '*': every kill in the area is one, the owner
//     2026-11-17: Lord Valkanith's emerald "in this city only"): its quest under way;
//   - an item that an earlier loot or give step of the quest, not yet done, wants too (the
//     Spider Queen Aszec's seven Crystal Spider Shards, one off each of seven named spiders in
//     turn; the Split Ruby's halves): the pack cannot say which creature an item came from, so
//     Fengzel's shard had ahead would do Grosp's step 1 at once and Fengzel's step 3 want
//     another, and the order the quest walks is lost;
//   - a creature the quest brings (a spawn event of any of its steps or of its taking: the
//     Siliskor quest's mirrored soul and its Scepter of Reflection, Jarek's Creation) or one that
//     stands in no world (npcspawnonly: what a trigger raises, Kratas for the harpoon of
//     Telinan): its item is the encounter's, had by fighting the one the step brings. Except for
//     a player on the step that brought that creature (Harbingers of Khalimet, petition 2098:
//     Armis, spawned by step 3, drops step 4's wand on the same kill);
//   - a step whose doing fires a trigger, a spawn or an attack (its done events): those happen
//     where the step is done, and a step done at its start (the items held) would raise them
//     wherever the player stood, at the giver in town;
//   - a key an event reads in the pack (raidportal.go's Tallon's Key, whose one bearer closes
//     the portal behind the raid: one key a raid; skypass.go's isles' keys) and a watched item
//     (a creature's aggro looks for it, a wall or a door opens for it: entity/questwalls.go).
//   - a disabled quest's step: for a player on it alone.
//
// An item dropped with no player of the kill on its step keeps the corpse only aheadKeep
// (questloot.go: Live petition 5118, dead wildlife holding Ant Chitin for no one); one a player
// of the kill is on the step for keeps it as any loot does. A kill no player is credited with
// drops nothing. With /prefarm off (prefarm.go: the group or raid leader's choice, else the
// killer's) an item for no player of the kill on its step is not dropped at all (petition 2975,
// the owner 2026-11-25); with a player of the kill on the step it drops as ever. Nor is one no
// player of the kill could take: a Lore item each of them holds already (Live petition 7771: a
// purse at two of three kills, destroyed each time to empty the next body). With
// world.quest_no_trade_needs_taker (the owner, 2026-12-30), nor is a No Trade item none of
// them could ever use: no player of the kill is of a class and race that may take a quest
// wanting it, and none is on a step of it. The tracker (questprogress.go) shows the items held
// ahead of a later loot step of a quest under way; a kill of a later step's creature says that
// its item drops (laterStepKillLocked).

// lootRef is one quest's loot step.
type lootRef struct {
	qu *database.Quest
	st *database.QuestStep
}

// lootStepsForLocked is every quest's loot step a creature's kill matches (stepKill: an
// AnyCreature step's area too), a disabled quest's included (its players on the step).
func (q *QuestEngine) lootStepsForLocked(k entity.KillCredit) []lootRef {
	var out []lootRef
	for _, qu := range q.cat.all {
		for i := range qu.Steps {
			st := &qu.Steps[i]
			if st.Kind == database.StepLoot && stepKill(st, k) {
				out = append(out, lootRef{qu, st})
			}
		}
	}
	return out
}

// noQuests is a character with no quest at all: the one a drop to anyone is judged for.
var noQuests = &questChar{}

// openDropLocked is whether a loot step's item drops on a kill of the creature named killed
// for anyone, no quest asked (the file's doc).
func (q *QuestEngine) openDropLocked(qu *database.Quest, st *database.QuestStep, pat *database.ItemPatternRecord, killed string) bool {
	return qu.Enabled && q.aheadRefusalLocked(noQuests, qu, st, killed) == "" && q.aheadExcludedLocked(qu, st, pat) == ""
}

// onLootStep is whether a character is on a loot step and wants more of its item.
func onLootStep(c *questChar, qu *database.Quest, st *database.QuestStep) bool {
	cq := c.quests[qu.ID]
	_, need, ok := st.LootItem()
	return ok && cq != nil && cq.Active() && cq.Step == st.Step && cq.Count < need
}

// questCopies is how many of an item one drop puts on the corpse, each a record of its own, for a
// group, one each (Lore patterns, so a take-all leaves the rest): the Dynmath chain's smudged totems, the pestilence
// rats' 3 and the keepers' 4 (a 2010 player guide), the Tae Ew Tunneler's ore (700824), 2 (player
// guides, 2007 to 2010), and 4 of each Clockwork Invasion boss's Operations, Stage 2 to 6
// (1000976-1000980, 1000619-1000623 on Heirloom): Riddik's by the owner, 2026-12-24, the rest by
// work board 3716.
var questCopies = map[int]int{700824: 2, 701338: 3, 701341: 4, 701344: 4, 701347: 4, 701350: 4,
	1000976: 4, 1000977: 4, 1000978: 4, 1000979: 4, 1000980: 4,
	1000619: 4, 1000620: 4, 1000621: 4, 1000622: 4, 1000623: 4}

// questDrop is one item a kill's corpse rolls: once, at the highest chance of the steps that
// drop it, for whoever may loot the corpse.
type questDrop struct {
	pat    *database.ItemPatternRecord
	chance float64
	onStep bool   // a player of the kill is on a step of it who still needs it: it keeps the corpse
	why    string // the step whose chance it is, for the log
	seq    int    // its place among the kill's items: the steps' order
	// takable is whether one of those players could take it off the corpse: none can whose
	// stack of it is full, and with no other it is counted at the kill (lootKillLocked)
	takable bool
}

// corpseDropsLocked rolls the loot steps' items of a kill (the file's doc), chars being the kill's
// players' quests (by k.Players' order): the items that dropped, by pattern id, for
// placeDropsLocked to put on the corpse once the kill's steps are counted. Each item is one
// roll and one drop, however many players of the kill are on a step of it.
func (q *QuestEngine) corpseDropsLocked(k entity.KillCredit, chars []*questChar) map[int]*questDrop {
	if q.drop == nil || k.NPCID == 0 || len(k.Players) == 0 {
		if q.drop != nil && k.NPCID != 0 && len(q.lootStepsForLocked(k)) > 0 {
			log.Printf("Quests: %q's kill has no player credited: its loot steps roll nothing", k.NPCName) // Heirloom 4649
		}
		return nil
	}
	var order []int
	byItem := map[int]*questDrop{}
	pats := map[int]*database.ItemPatternRecord{}
	for _, ref := range q.lootStepsForLocked(k) {
		qu, st := ref.qu, ref.st
		pid, _, ok := st.LootItem()
		if !ok {
			continue
		}
		pat, seen := pats[pid]
		if !seen {
			if p, err := q.items.GetItemPattern(pid); err == nil {
				pat = p
			} else {
				log.Printf("Quests: %q step %d's item %d: %v", qu.Name, st.Step, pid, err)
			}
			pats[pid] = pat
		}
		if pat == nil {
			continue
		}
		ch := q.dropRules.questChance(k, qu, pid, database.LootChance(st.Chance)) // in (0, 1]; by who fought (droprules.go)
		drops := q.openDropLocked(qu, st, pat, k.NPCName)
		onStep, takable := false, false
		for i, c := range chars {
			switch {
			case onLootStep(c, qu, st):
				onStep = true
				takable = takable || !fullStack(sessionInvList(k.Players[i].Session), pat)
			case !drops && qu.Enabled && q.aheadRefusalLocked(c, qu, st, k.NPCName) == "" && q.aheadExcludedLocked(qu, st, pat) == "":
				drops = true
			}
		}
		if !drops && !onStep {
			continue
		}
		d := byItem[pid]
		if d == nil {
			d = &questDrop{pat: pat, seq: len(order)}
			byItem[pid] = d
			order = append(order, pid)
		}
		if ch > d.chance { // the first sets it
			d.chance, d.why = ch, fmt.Sprintf("step %d of %q", st.Step, qu.Name)
		}
		d.onStep = d.onStep || onStep
		d.takable = d.takable || takable
	}
	for _, pid := range order {
		d := byItem[pid]
		r := q.roll()
		if r < d.chance {
			continue
		}
		delete(byItem, pid)
		if d.onStep {
			// a miss said too (Heirloom 4582/4649: Hoggie's hundreds of goo-less ghosts left
			// no line to say whether his kills rolled at all)
			log.Printf("Quests: %q's kill rolled %.3f for %q (%s, chance %.3f, %d in its fight): none",
				k.NPCName, r, d.pat.ItemName, d.why, d.chance, k.Took)
		}
	}
	return byItem
}

// placeDropsLocked puts a kill's rolled items (corpseDropsLocked) on its corpse, each once, for
// whoever may loot it; but one a full stack counted at the kill (lootKillLocked).
func (q *QuestEngine) placeDropsLocked(k entity.KillCredit, dropped map[int]*questDrop) {
	ids := make([]int, 0, len(dropped))
	for pid := range dropped {
		ids = append(ids, pid)
	}
	sort.Slice(ids, func(i, j int) bool { return dropped[ids[i]].seq < dropped[ids[j]].seq })
	for _, pid := range ids {
		d := dropped[pid]
		rec := database.CharInventoryEntry{StackLeft: 1, EquipLoc: -1, Pattern: *d.pat}
		if !d.onStep && q.aheadOffLocked() { // /prefarm off (prefarm.go)
			log.Printf("Quests: %q kept %q off its corpse (%s; no player of the kill on the step; /prefarm off of character %d)", k.NPCName, d.pat.ItemName, d.why, q.prefarm.whose)
			continue
		}
		if !d.onStep && allHoldLore(k, d.pat) {
			log.Printf("Quests: %q kept %q off its corpse (%s; Lore, and every player of the kill holds one)", k.NPCName, d.pat.ItemName, d.why)
			continue
		}
		if !d.onStep && q.needsTaker && d.pat.Trade != 0 && !q.anyTakerLocked(k, pid) {
			log.Printf("Quests: %q kept %q off its corpse (%s; No Trade, and no player of the kill may ever take a quest wanting it)", k.NPCName, d.pat.ItemName, d.why)
			continue
		}
		for range max(1, questCopies[pid]) {
			q.drop(k.NPCID, k.Died, rec, !d.onStep)
		}
		who := "a player of the kill on the step"
		if !d.onStep {
			who = "no player of the kill on the step"
		}
		log.Printf("Quests: %q dropped %q on its corpse for whoever loots it (%s, chance %.3f, %d in its fight; %s)",
			k.NPCName, d.pat.ItemName, d.why, d.chance, k.Took, who)
	}
}

// allHoldLore is whether an item is Lore and every player of a kill holds one already, worn, in the
// pack or the bank (itemlist.go's loreHeld: the refusal at the corpse): no one the kill is credited
// to could take it. A player whose pack is not read yet counts as holding none.
func allHoldLore(k entity.KillCredit, pat *database.ItemPatternRecord) bool {
	if pat.Lore == 0 || len(k.Players) == 0 {
		return false
	}
	for _, kp := range k.Players {
		if !sessionInvList(kp.Session).loreHeld(pat.PatternID) {
			return false
		}
	}
	return true
}

// SetNoTradeNeedsTaker is world.quest_no_trade_needs_taker: a No Trade quest item no player
// of the kill could ever use stays off the corpse (placeDropsLocked).
func (q *QuestEngine) SetNoTradeNeedsTaker(on bool) {
	q.mu.Lock()
	defer q.mu.Unlock()
	q.needsTaker = on
}

// anyTakerLocked is whether a player of a kill is of a class and race that may take a quest
// wanting the item (an enabled one's loot, give or show step's). Level, standing and what a
// player has finished are not asked: only what never changes. A player of the kill who is not
// in the world counts as one who may.
func (q *QuestEngine) anyTakerLocked(k entity.KillCredit, pid int) bool {
	var wanting []*database.Quest
	for _, qu := range q.cat.all {
		if qu.Enabled && questWants(qu, pid) {
			wanting = append(wanting, qu)
		}
	}
	for _, kp := range k.Players {
		var p *entity.Player
		if kp.Session != nil && q.playerOf != nil {
			p = q.playerOf(kp.Session)
		}
		if p == nil {
			return true
		}
		for _, qu := range wanting {
			if (len(qu.Classes) == 0 || containsInt(qu.Classes, p.Class)) && (len(qu.Races) == 0 || questRaceTakes(qu.Races, p.Race)) {
				return true
			}
		}
	}
	return false
}

// questWants is whether a loot, give or show step of the quest names the item, as
// questItemsOf has it.
func questWants(qu *database.Quest, pid int) bool {
	for i := range qu.Steps {
		switch st := &qu.Steps[i]; st.Kind {
		case database.StepLoot, database.StepGive, database.StepShow:
			for _, it := range st.Items {
				if it.PatternID == pid {
					return true
				}
			}
		}
	}
	return false
}

// aheadRefusalLocked is why a loot step's item does not drop ahead of its step for the player
// on a kill of the creature named killed, or "" when it does (the file's doc: whose quest, and
// which steps). Not the item's own tests (aheadExcludedLocked, the pack's holding).
func (q *QuestEngine) aheadRefusalLocked(c *questChar, qu *database.Quest, st *database.QuestStep, killed string) string {
	pid, _, ok := st.LootItem()
	if !ok || st.Kind != database.StepLoot {
		return "not a loot step"
	}
	cq := c.quests[qu.ID]
	underWay := cq != nil && cq.Active()
	from := 0 // the step the player stands at: every step from it to st is still to do
	if underWay {
		if cq.Step == st.Step || cq.Step > st.Step && !qu.Repeatable {
			return "on the step or past it"
		}
		if cq.Step > st.Step {
			// a repeatable quest past its loot step farms ahead for its next round (the
			// owner, 2026-11-18, petition 2383): its later steps take what they need
			return ""
		}
		from = cq.Step
	} else if cq != nil && cq.Done > 0 && !qu.Repeatable {
		return "finished, and it does not repeat"
	} else if st.AnyInArea() {
		// an area's any creature (questanyarea_test.go, the owner 2026-11-17: Lord Valkanith's
		// emerald "in this city only") drops for its quest's players alone: every kill there is
		// one, and one who has not taken the quest is not hunting for it
		return "an area's step, the quest not under way"
	}
	for i := range qu.Steps {
		s := &qu.Steps[i]
		if s.Step < from || s.Step >= st.Step {
			continue
		}
		switch s.Kind {
		case database.StepLoot:
			if spid, _, ok := s.LootItem(); ok && spid == pid {
				return fmt.Sprintf("step %d, still to do, wants the item too", s.Step)
			}
		case database.StepGive:
			for _, it := range s.Items {
				if it.PatternID == pid {
					return fmt.Sprintf("step %d, still to do, takes the item", s.Step)
				}
			}
		}
	}
	if q.questBringsLocked(qu, st) {
		if !underWay {
			return "its creature is the quest's encounter"
		}
		_, names := stepSpawns(qu, qu.Step(cq.Step))
		mine := false
		for _, n := range names {
			mine = mine || foldName(n) == foldName(killed)
		}
		if !mine {
			return "its creature is the quest's encounter, brought by another step"
		}
	}
	return ""
}

// questBringsLocked is whether a loot step's creature is one its quest brings (a spawn event
// of the quest's taking or of any of its steps names it) or one that stands in no world
// (npcspawnonly: a trigger's, a quest's original).
func (q *QuestEngine) questBringsLocked(qu *database.Quest, st *database.QuestStep) bool {
	for _, t := range st.Targets() {
		if t == database.AnyCreature {
			continue
		}
		if q.gw != nil && q.gw.SpawnOnlyNamed(t) {
			return true
		}
		names := func(evs []database.QuestEvent) bool {
			for _, e := range evs {
				if e.Do == database.EventSpawn && foldName(e.NPC) == foldName(t) {
					return true
				}
			}
			return false
		}
		if names(qu.Events) {
			return true
		}
		for i := range qu.Steps {
			if names(qu.Steps[i].Events) {
				return true
			}
		}
	}
	return false
}

// aheadExcludedLocked is why a loot step's item never drops ahead of its step for anyone, or ""
// (the file's doc): the step's doing raises something where it is done, or the item is a key
// an event reads in the pack, or a watched one.
func (q *QuestEngine) aheadExcludedLocked(qu *database.Quest, st *database.QuestStep, pat *database.ItemPatternRecord) string {
	for _, e := range database.EventsOn(st.Events, database.EventDone) {
		switch e.Do {
		case database.EventTrigger, database.EventSpawn, database.EventAttack:
			return "its doing fires a " + e.Do
		}
	}
	if eventKey(pat.ItemName) {
		return "a key an event reads"
	}
	if q.gw != nil {
		for _, id := range q.gw.WatchedItems() {
			if id == pat.PatternID {
				return "a watched item"
			}
		}
	}
	return ""
}

// eventKey is whether an item, by name, is a key an event reads in the pack: a raid portal's
// (raidportal.go) or an isle's passage's (skypass.go).
func eventKey(name string) bool {
	name = strings.TrimSpace(name)
	for _, rp := range raidPortals {
		if strings.EqualFold(rp.Key, name) {
			return true
		}
	}
	for _, sp := range skyPasses {
		if sp.Key != "" && (strings.EqualFold(sp.Key, name) || sp.OldKey != "" && strings.EqualFold(sp.OldKey, name)) {
			return true
		}
	}
	return false
}

// aheadHeld is the items held ahead of a quest's later loot steps for a player on it: each
// step's item, the pack's holding less what the earlier steps keep (keptForEarlier), up to what
// the step wants; only those with one held at least (the tracker's, questprogress.go).
func aheadHeld(l *invList, qu *database.Quest, cq *database.CharQuest) []progressAhead {
	var out []progressAhead
	for i := range qu.Steps {
		s := &qu.Steps[i]
		if s.Kind != database.StepLoot || s.Step <= cq.Step {
			continue
		}
		pid, need, ok := s.LootItem()
		if !ok {
			continue
		}
		if n := min(l.heldForStep(s, pid)-keptForEarlier(qu, s, pid, cq.Step), need); n > 0 {
			out = append(out, progressAhead{pattern: pid, have: n, need: need})
		}
	}
	return out
}

// progressAhead is one later loot step's items held ahead of it.
type progressAhead struct {
	pattern, have, need int
}

// keptForEarlier is how many of a loot step's item the earlier loot steps of its quest want
// that no give step between them and it hands in: the pack's items of that number are theirs,
// kept for the hand-in that wants them all, not the step's own. The Split Ruby (Oggok, 100535):
// a ruby half off a wandering forager at step 1, one off a fat piranha at step 2, the two given
// to Oligan at step 4; step 2 counted step 1's half as its own when it started, was done at
// once, and the hand-in wanted a second half the quest would never drop again.
// A give step counts as handing them in only once done, before the character's step at:
// one still to do keeps them (Heirloom 4559, Captain Scilond's Scouts: five swords looted at
// step 2 for step 3's hand-in showed as held ahead of every later sword step).
func keptForEarlier(qu *database.Quest, st *database.QuestStep, pid int, at int) int {
	n := 0
	for i := range qu.Steps {
		s := &qu.Steps[i]
		if s.Step >= st.Step {
			continue
		}
		switch s.Kind {
		case database.StepLoot:
			if p, need, ok := s.LootItem(); ok && p == pid {
				n += need
			}
		case database.StepGive:
			if s.Step >= at {
				continue
			}
			for _, it := range s.Items {
				if it.PatternID == pid {
					n = max(0, n-max(it.Count, 1))
				}
			}
		}
	}
	return n
}

// lootStepHeldLocked counts, on a loot step become the step to do, the step's items the pack
// holds already (up to what it wants), and does the step when they are enough (the file's doc).
// It reports whether the step was done.
func (q *QuestEngine) lootStepHeldLocked(sess *session.Session, p *entity.Player, c *questChar, qu *database.Quest, cq *database.CharQuest, st *database.QuestStep) bool {
	if st.Kind != database.StepLoot || sess == nil || p == nil || !cq.Active() || cq.Step != st.Step {
		return false
	}
	pid, need, ok := st.LootItem()
	if !ok {
		return false
	}
	held := min(max(0, sessionInvList(sess).heldForStep(st, pid)-keptForEarlier(qu, st, pid, cq.Step)), need)
	if held <= cq.Count {
		return false
	}
	log.Printf("Quests: %s holds %d of step %d of %q's item %d already: counted", p.Name, held, st.Step, qu.Name, pid)
	if held < need {
		cq.Count = held
		q.saveLocked(cq)
		name := fmt.Sprintf("item %d", pid)
		if pat, err := q.items.GetItemPattern(pid); err == nil && pat != nil {
			name = pat.ItemName
		}
		SendClientMessage(sess, fmt.Sprintf("%s: %d of %d.", name, cq.Count, need))
		return false
	}
	q.countLootLocked(sess, p, c, qu, cq, st, held-cq.Count)
	return true
}
