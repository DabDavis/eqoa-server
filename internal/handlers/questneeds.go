package handlers

import (
	"fmt"
	"log"
	"slices"
	"time"

	"github.com/eqoa/server/internal/database"
	"github.com/eqoa/server/internal/entity"
)

// questneeds.go: a quest's No Trade items kept from a merchant, and handed out
// again to a player who lost one (Slagbreath petitions 6527 and 6773; jibrish,
// 2026-12-24).
//
// Chef Blignart hands over the shipment of froglok legs as step 3 of The Thin
// Cloth Pants is done, and step 4 gives it to Sorceress X`Lottl. A merchant
// bought it for 0 tunar, five more sales pushed it off the buy-back list
// (database/buyback.go), and the quest, deleted and taken again, went on from
// step 4 (questresume.go), past the step that hands it over: the player could
// not go on without a GM. So:
//
//   - a merchant refuses a No Trade item that a quest under way still needs, or
//     one given up that goes on from a kept step. Copies past what the quests
//     need sell as ever, and so does an item that trades;
//   - a quest taken again at its kept step hands over again what the steps
//     behind it handed out and a step still to do wants, as far as the pack and
//     the bank lack it. No Trade items alone: one that trades could be passed
//     on and had again each time round, so the quest goes back to the step
//     that sells it (handoutAgainLocked);
//   - selling one that trades, or destroying any, that a quest under way needs is
//     asked about first (PartingAsks): done once more it goes.

// questItemNotSold is a merchant's refusal of an item a quest needs (ours).
const questItemNotSold = "You still need the %s for %q."

// NeedsItem is the quest that keeps the player from parting with n of an item:
// one under way, one given up with a step kept, or a follow-up of theirs not
// yet taken, whose steps still to do want more of it than would be left. "" when
// it may go.
func (q *QuestEngine) NeedsItem(p *entity.Player, pat *database.ItemPatternRecord, n int) string {
	if q == nil || p == nil || pat == nil || pat.Trade == 0 {
		return ""
	}
	q.mu.Lock()
	defer q.mu.Unlock()
	return q.needsLocked(p, pat, n, false)
}

// needsLocked is NeedsItem's count, whether the item trades or not; underWay:
// of the quests under way alone. Must be called with q.mu held.
func (q *QuestEngine) needsLocked(p *entity.Player, pat *database.ItemPatternRecord, n int, underWay bool) string {
	asc := q.ascendedMapLocked()
	base := func(id int) int {
		if b, ok := asc[id]; ok {
			return b // an Ascended record stands for its base (questascended.go)
		}
		return id
	}
	want := base(pat.PatternID)
	c := q.namedLocked(p.CharServerID, p.Name)
	need, name := 0, ""
	add := func(quest, step int) {
		qu := q.cat.byID[quest]
		if qu == nil {
			return
		}
		if k := stepsNeed(qu, step)[want]; k > 0 {
			need += k
			if name == "" {
				name = qu.Name
			}
		}
	}
	for _, cq := range c.active() {
		add(cq.QuestID, cq.Step)
	}
	if !underWay {
		for id, r := range c.resume {
			if cq := c.quests[id]; cq == nil || !cq.Active() {
				add(id, r.Step)
			}
		}
		for _, id := range q.followUpsLocked(p, c) {
			add(id, 0)
		}
	}
	if need == 0 {
		return ""
	}
	held := 0
	for _, r := range q.heldItems(p) {
		if base(r.Pattern.PatternID) == want {
			held += r.StackLeft
		}
	}
	if held-n >= need {
		return ""
	}
	return name
}

// How a player parts with an item, as the question says it (PartingAsks).
const (
	partSell    = "sell"
	partDestroy = "destroy"
)

// questItemAsked is what a player is told the first time they would sell or
// destroy an item a quest under way still needs (ours).
const questItemAsked = "You still need the %s for %q. Do it once more to %s it anyway."

// partSureFor is how long the second time counts as the answer, and
// partSureAfter how long the same item then goes without being asked again.
const (
	partSureFor   = time.Minute
	partSureAfter = 5 * time.Minute
)

// partAsked is the last item a character was asked about.
type partAsked struct {
	pattern int
	how     string
	until   time.Time
}

// PartingAsks is what is said to a player who would sell or destroy (how) n of
// an item that a quest of theirs under way still needs, the first time: it is
// kept then. Done once more within partSureFor it goes, and more of it for a
// while. "" when it may go. Live petitions 7702 and 7710, both on 2026-12-27: a
// quest's chalice destroyed as one of no use, and three characters' chalices
// sold with the day's loot for 98 tunar each, all four stuck until a GM put
// their quest back. NeedsItem refuses a merchant the No Trade ones outright.
func (q *QuestEngine) PartingAsks(p *entity.Player, pat *database.ItemPatternRecord, n int, how string) string {
	if q == nil || p == nil || pat == nil {
		return ""
	}
	q.mu.Lock()
	defer q.mu.Unlock()
	quest := q.needsLocked(p, pat, n, true)
	if quest == "" {
		return ""
	}
	now := time.Now()
	if a, ok := q.partAsked[p.CharServerID]; ok && a.pattern == pat.PatternID && a.how == how && now.Before(a.until) {
		a.until = now.Add(partSureAfter)
		q.partAsked[p.CharServerID] = a
		return ""
	}
	if q.partAsked == nil {
		q.partAsked = map[uint32]partAsked{}
	}
	q.partAsked[p.CharServerID] = partAsked{pattern: pat.PatternID, how: how, until: now.Add(partSureFor)}
	return fmt.Sprintf(questItemAsked, pat.ItemName, quest, how)
}

// followUpsLocked is the quests the player has yet to take that build on one
// they have finished or are doing, in id order: theirs by class, race and the
// level's end, not done, under way or given up, and not kept from them by a twin
// done. Such a quest takes items before it is offered: the three tablets' hand-in
// asks for all three, and a player sold two of them before its offer (Slagbreath
// petition 7255). Must be called with q.mu held.
func (q *QuestEngine) followUpsLocked(p *entity.Player, c *questChar) []int {
	started := func(id int) bool {
		cq := c.quests[id]
		return cq != nil && (cq.Done > 0 || cq.Active())
	}
	var out []int
	for id, qu := range q.cat.byID {
		if _, kept := c.resume[id]; kept || !qu.Enabled || started(id) ||
			(qu.MaxLevel > 0 && p.Level > qu.MaxLevel) ||
			(len(qu.Classes) > 0 && !containsInt(qu.Classes, p.Class)) ||
			(len(qu.Races) > 0 && !questRaceTakes(qu.Races, p.Race)) ||
			slices.ContainsFunc(qu.Excludes, started) {
			continue
		}
		for _, group := range qu.Required() {
			if slices.ContainsFunc(group, started) {
				out = append(out, id)
				break
			}
		}
	}
	slices.Sort(out)
	return out
}

// stepsNeed is how many of each item a quest's steps from step on want held:
// all its give steps take, or the most a show or loot step wants if that is more.
func stepsNeed(qu *database.Quest, step int) map[int]int {
	need, shown := map[int]int{}, map[int]int{}
	for i := range qu.Steps {
		st := &qu.Steps[i]
		if st.Step < step {
			continue
		}
		switch st.Kind {
		case database.StepGive:
			for _, it := range st.Items {
				need[it.PatternID] += it.Count
			}
		case database.StepShow:
			for _, it := range st.Items {
				shown[it.PatternID] = max(shown[it.PatternID], it.Count)
			}
		case database.StepLoot:
			if id, n, ok := st.LootItem(); ok {
				shown[id] = max(shown[id], n)
			}
		}
	}
	for id, n := range shown {
		need[id] = max(need[id], n)
	}
	return need
}

// lostHandoutsLocked is what a quest going on from st hands over again: the No
// Trade items the steps before st gave (their rewards and give events), less
// what give steps before st took, that a step from st on wants and the player's
// pack and bank lack. What the quest's accept events and st's own start events
// give is left to them. Must be called with q.mu held.
func (q *QuestEngine) lostHandoutsLocked(p *entity.Player, qu *database.Quest, st *database.QuestStep) []database.ItemCount {
	if p == nil || q.items == nil {
		return nil
	}
	out, order := map[int]int{}, []int{}
	for i := range qu.Steps {
		s := &qu.Steps[i]
		if s.Step >= st.Step {
			continue
		}
		gave := append([]database.ItemCount(nil), s.RewardFor(p.Class).Items...)
		for _, e := range s.Events {
			if e.Do == database.EventGive && (e.On == database.EventStart || e.On == database.EventDone) {
				gave = append(gave, database.ParseItemCounts(e.Items)...)
			}
		}
		if s.Kind == database.StepGive {
			for _, it := range s.Items {
				out[it.PatternID] = max(out[it.PatternID]-it.Count, 0) // taken before the step gives
			}
		}
		for _, it := range gave {
			if _, ok := out[it.PatternID]; !ok {
				order = append(order, it.PatternID)
			}
			out[it.PatternID] += it.Count
		}
	}
	for _, it := range startGains(qu, st) {
		delete(out, it.PatternID)
	}
	need := stepsNeed(qu, st.Step)
	var lost []database.ItemCount
	for _, id := range order {
		n := min(out[id], need[id])
		if n < 1 {
			continue
		}
		pat, err := q.items.GetItemPattern(id)
		if err != nil || pat == nil {
			log.Printf("Quests: item %d of %q: %v", id, qu.Name, err)
			continue
		}
		if pat.Trade != 0 {
			lost = append(lost, database.ItemCount{PatternID: id, Count: n})
		}
	}
	return q.lacksLocked(p, lost)
}

// lacksLocked is the items the player's pack, where an Ascended record stands
// for its own, and bank lack. Must be called with q.mu held.
func (q *QuestEngine) lacksLocked(p *entity.Player, items []database.ItemCount) []database.ItemCount {
	asc := q.ascendedMapLocked()
	var short []database.ItemCount
	for _, it := range items {
		for _, r := range q.heldItems(p) {
			if asc[r.Pattern.PatternID] == it.PatternID {
				it.Count -= r.StackLeft
			}
		}
		if it.Count > 0 {
			short = append(short, it)
		}
	}
	return q.notHeldLocked(p, short)
}

// handoutAgainLocked is the step a quest taken up again at st goes on from
// instead, and the item gone: the earliest step before st that handed out one
// that trades, which a step from st on wants and the player's pack and bank lack
// (nil: st it is). A No Trade one is handed over again (lostHandoutsLocked); one
// that trades is had again as it was had first. Live petition 8150: Grocer
// Peltham's silver glowing bar, 260 tunar, sold by mistake, and The Honor's Tunic,
// given up and taken again, went on at the step that wants the bar, with nobody
// to sell another.
//
// Giving a quest up must earn nothing, so only a step that asks tunar or items
// for what it hands out, or whose item a merchant pays nothing for, is gone back
// to, and never past a step that pays: experience, tunar, spells, standing, a
// choice, an event, or an item no later step wants. Must be called with q.mu
// held.
func (q *QuestEngine) handoutAgainLocked(p *entity.Player, qu *database.Quest, st *database.QuestStep) (back *database.QuestStep, gone string) {
	if p == nil || q.items == nil || st.AnyOrder {
		return nil, ""
	}
	need := stepsNeed(qu, st.Step)
	for i := len(qu.Steps) - 1; i >= 0; i-- {
		s := &qu.Steps[i]
		if s.Step >= st.Step {
			continue
		}
		rw := s.RewardFor(p.Class)
		if s.AnyOrder || rw.XP > 0 || rw.Tunar > 0 || len(rw.Spells) > 0 || len(s.Factions) > 0 ||
			len(s.Events) > 0 || len(s.Choices.Options) > 0 {
			break
		}
		handed, later := map[int]int{}, stepsNeed(qu, s.Step+1)
		for _, it := range rw.Items {
			if later[it.PatternID] < 1 {
				return back, gone // the player's to keep
			}
			handed[it.PatternID] += it.Count
		}
		asks := s.Kind == database.StepGive && (s.Tunar > 0 || len(s.Items) > 0)
		for id, n := range handed {
			lacks := q.lacksLocked(p, []database.ItemCount{{PatternID: id, Count: min(n, need[id])}})
			if len(lacks) == 0 {
				continue
			}
			pat, err := q.items.GetItemPattern(id)
			if err != nil || pat == nil {
				log.Printf("Quests: item %d of %q: %v", id, qu.Name, err)
				continue
			}
			if pat.Trade == 0 && (asks || sellPrice(pat.ItemCost, 1, 1) == 0) {
				back, gone = s, pat.ItemName
			}
		}
	}
	return back, gone
}

// lootAgainLocked is the step a quest taken up again at st goes on from instead
// when a piece a hunt gave is gone: the earliest loot step before st whose item
// a step from st on wants and the player's pack, bank and buy-back list lack,
// with nothing from it to st that pays or takes (nil: st it is). Doing the hunt
// again gives the piece again; a creature raised for the quest comes again to
// whoever stands where it rose (respawnLost). One still on the buy-back list is
// named in buyable instead: any merchant sells it back. Slagbreath ticket 9010:
// Khelmarak's horn, destroyed, and the quest given up and taken again went on
// at the step that wants it, with nobody to raise Khelmarak. Must be called
// with q.mu held.
func (q *QuestEngine) lootAgainLocked(p *entity.Player, qu *database.Quest, st *database.QuestStep) (back *database.QuestStep, gone, buyable string) {
	if p == nil || q.items == nil || q.inv == nil || st.AnyOrder {
		return nil, "", ""
	}
	need := stepsNeed(qu, st.Step)
	var sold []database.BuyBackEntry
	read := false
	for i := len(qu.Steps) - 1; i >= 0; i-- {
		s := &qu.Steps[i]
		if s.Step >= st.Step {
			continue
		}
		if s.AnyOrder || stepPays(s) || stepTakes(s) {
			break
		}
		id, n, ok := s.LootItem()
		if s.Kind != database.StepLoot || !ok || need[id] < 1 {
			continue
		}
		if len(q.lacksLocked(p, []database.ItemCount{{PatternID: id, Count: min(n, need[id])}})) == 0 {
			continue
		}
		pat, err := q.items.GetItemPattern(id)
		if err != nil || pat == nil {
			log.Printf("Quests: item %d of %q: %v", id, qu.Name, err)
			continue
		}
		if !read {
			if sold, err = q.inv.BuyBacks(p.CharServerID); err != nil {
				log.Printf("Quests: character %d's buy-back list: %v", p.CharServerID, err)
				return nil, "", ""
			}
			read = true
		}
		if slices.ContainsFunc(sold, func(e database.BuyBackEntry) bool { return e.Item.Pattern.PatternID == id }) {
			buyable = pat.ItemName
			continue
		}
		back, gone = s, pat.ItemName
	}
	return back, gone, buyable
}

// stepTakes reports whether doing st again would cost the character again: what
// it hands over, or a trial's time, poppers or wishes.
func stepTakes(st *database.QuestStep) bool {
	switch st.Kind {
	case database.StepGive, database.StepReach:
		if st.Tunar > 0 || len(st.Items) > 0 {
			return true
		}
	case database.StepSurvive, database.StepCheer, database.StepWish:
		return true
	}
	return slices.ContainsFunc(st.Events, func(e database.QuestEvent) bool { return e.Do == database.EventTake })
}

// questNotSold is the refusal's words.
func questNotSold(item, quest string) string { return fmt.Sprintf(questItemNotSold, item, quest) }
