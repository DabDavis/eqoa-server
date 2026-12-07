package handlers

import (
	"errors"
	"fmt"
	"log"
	"sort"
	"strings"
	"sync/atomic"

	"github.com/eqoa/server/internal/database"
	"github.com/eqoa/server/internal/economy"
	"github.com/eqoa/server/internal/entity"
	"github.com/eqoa/server/internal/protocol"
	"github.com/eqoa/server/internal/session"
)

// rehabepic.go — a rehabilitator changes a level 60 epic's ability for
// another of its pick (world.epic_ability_swap; the owner, 2026-11-29: "2
// free swaps of the 60 epic ability, after that they need a rose of renewal
// or to pay 5 million tunar"). A class's level 60 epic reward quest
// (60/<group>/reward-<class>, dabrishepic.go's reEpic60Key) asks at one step
// which ability the character takes; its items are another step's, which
// Dabrish exchanges, and are never touched here.
//
// With the switch on, a character that took such an ability is asked at
// "Choose a path or epic ability again" which of the two it means (the first
// menu has no room for another answer on a PS2). Then which ability, when it
// has done two epics, then which of that pick's others. One the book holds
// already is not offered: the swap would only lose the old one. An ability
// the book no longer holds is refused, so a swap never teaches one to a
// character whose epic's is not there.
//
// Every character has free swaps (rehabsettings' free_epic, 2, and what a GM
// gives it in charresets.bonus, kind epic); then each costs a rose of renewal
// (item 1001, unworn in the pack) or tunar from the purse (price_epic,
// 5,000,000), whichever of those it has and picks. Both settings are read at
// each question, so a GM's change counts at once. How many free swaps are left
// is said at every step, none left too: on the answer that opens it, before
// the other abilities, on the last question and after the swap, however it was
// paid for (the owner, 2026-11-29: "make sure it tells the player how many
// remaining free swaps they have"). The other resets stay free.
//
// On the answer everything is planned again (asked again when the cost
// moved), refused while a cast is on its way, then the book, the kept pick,
// the count and the cost are written in one transaction
// (database.SwapEpicAbility): a failure takes nothing. Only then is the
// client told, and the World (bookchange.go: an old ability's lockout keeps
// running, so a swap and back makes none ready, and its effects the player
// put on itself end). The words are ours.

// epicSwapOn is world.epic_ability_swap.
var epicSwapOn atomic.Bool

// SetEpicAbilitySwap turns the swap of a level 60 epic's ability at the
// rehabilitators on or off.
func SetEpicAbilitySwap(on bool) { epicSwapOn.Store(on) }

// EpicAbilitySwapOn is whether the rehabilitators swap a level 60 epic's
// ability.
func EpicAbilitySwapOn() bool { return epicSwapOn.Load() }

// What a rehabilitator says of it. A question shows 127 characters and an
// answer 63.
const (
	rehabEpicMenuAnswer = "Choose a path or epic ability again"
	rehabEpicAskKind    = "Which will you choose again?"
	rehabEpicPathAnswer = "A path"
	rehabEpicAnswer     = "My level 60 epic ability"
	rehabEpicAnswerLeft = rehabEpicAnswer + " (%s left)"
	rehabEpicNone       = "You have taken no level 60 epic ability that I can change."
	rehabEpicAskWhich   = "Which ability will you change?"
	rehabEpicNothing    = "There is no other ability there that you do not know already."
	rehabEpicNotHeld    = "Your book does not hold %s, so I cannot change it. Ask a guide."
	rehabEpicFreeLeft   = "You have %s left for your epic ability. After that, each costs a rose of renewal or %s."
	rehabEpicCosts      = "You have 0 free swaps left for your epic ability. Each swap now costs a rose of renewal or %s."
	rehabEpicCannotPay  = "Carry one or the other, then ask me again."
	rehabEpicWill       = "%s will leave your book, and %s will enter it."
	rehabEpicWillStay   = "%s will enter your book."
	rehabEpicAskFree    = "Shall I make the change? It uses 1 free swap, and you have %s left."
	rehabEpicAskPay     = "How will you pay for the change? You have 0 free swaps left."
	rehabEpicPayRose    = "Give a rose of renewal"
	rehabEpicPayTunar   = "Pay %s"
	rehabEpicNoRose     = "You no longer carry a rose of renewal in your pack."
	rehabEpicPoor       = "That costs %s, and you carry %s."
	rehabEpicCasting    = "You are casting. Let your spell land, then ask me again."
	rehabEpicMoved      = "Something has changed since you asked, and I have taken nothing. Ask me again."
	rehabEpicDone       = "It is done. Your epic ability is %s now."
	rehabEpicTookFree   = "That used 1 free swap."
	rehabEpicLeftNow    = "You have %s left."
	rehabEpicTookRose   = "You gave up a rose of renewal."
	rehabEpicTookTunar  = "You paid %s."
	rehabEpicEnded      = "The old ability's effects on you have ended: %s."
)

// The answers (beside rehab.go's and relive.go's).
const (
	rehabEpicPathPick = iota + 200 // a path, as ever
	rehabEpicPick                  // a level 60 epic's ability
)

// The questions (beside rehab.go's).
const (
	rehabStageEpicWhich = iota + 100 // which epic's ability
	rehabStageEpicNew                // which other ability
	rehabStageEpicPay                // yes or no, or how to pay
)

// epicTerms is what a swap costs a character now: a free swap, else a rose or
// price in tunar.
type epicTerms struct {
	free  int // what every character has (database.EpicSwap.Free)
	left  int // the free swaps it has left
	price int
}

// epicPlan is an ability changed for option to of its step, as the character
// stands.
type epicPlan struct {
	pick    pathPick
	to      int
	out, in []entity.CMAbility
	outRows []database.CharSpellEntry
	stays   []database.CharSpellEntry
}

// epicAbilityStep is the step of a class's level 60 epic reward quest that
// asks the ability: its options teach spells and give no item. Nil for any
// other quest.
func epicAbilityStep(qu *database.Quest, class int) *database.QuestStep {
	if qu == nil || class < 0 || class >= len(database.TransferClassSlugs) {
		return nil
	}
	if m := reEpic60Key.FindStringSubmatch(importKey(qu.Source)); m == nil || m[1] != database.TransferClassSlugs[class] {
		return nil
	}
	for i := range qu.Steps {
		spells, items := 0, 0
		for _, o := range qu.Steps[i].Choices.Options {
			if !o.Stay {
				spells += len(o.Reward.Spells)
				items += len(o.Reward.Items)
			}
		}
		if spells > 0 && items == 0 {
			return &qu.Steps[i]
		}
	}
	return nil
}

// epicQuests is every level 60 epic reward quest of the class the character
// took the ability of, in id order.
func (q *QuestEngine) epicQuests(serverID uint32, class int) []pathQuest {
	if q == nil {
		return nil
	}
	q.mu.Lock()
	defer q.mu.Unlock()
	var out []pathQuest
	for id, cq := range q.charLocked(serverID).quests {
		qu := q.cat.byID[id]
		if st := epicAbilityStep(qu, class); st != nil && passed(*cq, st.Step) {
			out = append(out, pathQuest{level: 60, quest: qu, row: *cq})
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].quest.ID < out[j].quest.ID })
	return out
}

// changePick keeps another pick at a quest's step when commit, given the
// row's picks before and after, has written it: nothing else writes the row
// meanwhile. ErrEpicSwapMoved when the row's picks are not was any more.
func (q *QuestEngine) changePick(serverID uint32, questID int, was, picks string, commit func() error) error {
	q.mu.Lock()
	defer q.mu.Unlock()
	cq := q.charLocked(serverID).quests[questID]
	if cq == nil || cq.Picks != was {
		return database.ErrEpicSwapMoved
	}
	if err := commit(); err != nil {
		return err
	}
	cq.Picks = picks
	q.nudge()
	return nil
}

// epicPicks is the abilities the character's level 60 epics gave it: the pick
// kept, else the one the book names (inferPick).
func (r *Rehab) epicPicks(p *entity.Player) []pathPick {
	if !EpicAbilitySwapOn() || r.spells == nil {
		return nil
	}
	qe := r.quests()
	var out []pathPick
	for _, pq := range qe.epicQuests(p.CharServerID, p.Class) {
		st := epicAbilityStep(pq.quest, p.Class)
		opts := st.Choices.Options
		if k, ok := database.ParsePicks(pq.row.Picks)[st.Step]; ok {
			if k < len(opts) && !opts[k].Stay {
				out = append(out, pathPick{pq: pq, step: st.Step, option: k})
			}
			continue
		}
		book, owned := r.bookAndOwned(p)
		kept := qe.spellsKeptBut(p.CharServerID, p.Class, pq.quest.ID, st.Step)
		if k := r.inferPick(opts, book, owned, kept, nil); k >= 0 {
			out = append(out, pathPick{pq: pq, step: st.Step, option: k, inferred: true})
		}
	}
	return out
}

// epicTermsOf is what a swap costs the character now; false when it cannot be
// read, so that nothing is charged by a default.
func (r *Rehab) epicTermsOf(p *entity.Player) (epicTerms, bool) {
	set, err := r.rows.RehabSettings()
	if err != nil {
		log.Printf("Rehab: the settings: %v", err)
		return epicTerms{}, false
	}
	counts, err := r.rows.CharResets(p.CharServerID)
	if err != nil {
		log.Printf("Rehab: %s's resets: %v", p.Name, err)
		return epicTerms{}, false
	}
	return epicTerms{free: set.FreeEpic, left: counts[database.ResetEpic].Left(set.FreeEpic), price: set.PriceEpic}, true
}

// roseOfRenewal is the row of a rose of renewal carried unworn in the pack,
// 0 for none.
func (r *Rehab) roseOfRenewal(p *entity.Player) int {
	rows, err := r.inv.GetCharacterItems(p.CharServerID)
	if err != nil {
		log.Printf("Rehab: %s's items: %v", p.Name, err)
		return 0
	}
	for _, row := range rows {
		if row.Pattern.PatternID == database.RoseOfRenewal && row.Location == database.LocPack && row.EquipLoc < 0 && row.StackLeft > 0 {
			return row.ItemID
		}
	}
	return 0
}

// swapsText is "1 free swap", "2 free swaps".
func swapsText(n int) string {
	return fmt.Sprintf("%d free %s", n, plural(n, "swap", "swaps"))
}

// askEpicKind asks which is to be chosen again, a path or the level 60 epic's
// ability; a character with no such ability is asked its paths, as ever.
func (r *Rehab) askEpicKind(sess *session.Session, p *entity.Player, speaker string) {
	if len(r.epicPicks(p)) == 0 {
		r.askPaths(sess, p, speaker)
		return
	}
	epic := rehabEpicAnswer
	if t, ok := r.epicTermsOf(p); ok {
		epic = fmt.Sprintf(rehabEpicAnswerLeft, swapsText(t.left))
	}
	r.ask(sess, p, &rehabBox{speaker: speaker, stage: rehabStageMenu, options: []int{rehabEpicPathPick, rehabEpicPick}},
		rehabEpicAskKind, []string{rehabEpicPathAnswer, epic})
}

// askEpic says what a swap costs and asks which ability to change, or at once
// what to take instead of the only one. One who can pay neither way is told
// so and asked nothing.
func (r *Rehab) askEpic(sess *session.Session, p *entity.Player, speaker string) {
	picks := r.epicPicks(p)
	if len(picks) == 0 {
		r.say(sess, speaker, rehabEpicNone)
		return
	}
	t, ok := r.epicTermsOf(p)
	if !ok {
		r.say(sess, speaker, rehabTrouble)
		return
	}
	if t.left > 0 {
		r.say(sess, speaker, fmt.Sprintf(rehabEpicFreeLeft, swapsText(t.left), tunarText(t.price)))
	} else {
		line := fmt.Sprintf(rehabEpicCosts, tunarText(t.price))
		if r.roseOfRenewal(p) == 0 && p.Tunar < t.price {
			r.say(sess, speaker, line+" "+rehabEpicCannotPay)
			return
		}
		r.say(sess, speaker, line)
	}
	if len(picks) == 1 {
		r.askEpicNew(sess, p, speaker, picks[0])
		return
	}
	picks = picks[:min(len(picks), dialogRoom(sess))]
	labels := make([]string, len(picks))
	for i, pk := range picks {
		labels[i] = pk.options()[pk.option].Answer
	}
	r.ask(sess, p, &rehabBox{speaker: speaker, stage: rehabStageEpicWhich, picks: picks}, rehabEpicAskWhich, labels)
}

// askEpicNew asks what to take instead of an ability: its step's other
// options that teach something the book lacks.
func (r *Rehab) askEpicNew(sess *session.Session, p *entity.Player, speaker string, pk pathPick) {
	var idx []int
	var labels []string
	why := ""
	for i, o := range pk.options() {
		if i == pk.option || o.Stay || len(o.Reward.Spells) == 0 {
			continue
		}
		if _, no := r.planEpic(p, pk, i); no != "" {
			if no != rehabEpicNothing {
				why = no // the old ability is not held, the book is full, ...
			}
			continue
		}
		idx, labels = append(idx, i), append(labels, o.Answer)
	}
	if len(idx) == 0 {
		if why == "" {
			why = rehabEpicNothing
		}
		r.say(sess, speaker, why)
		return
	}
	if room := dialogRoom(sess); len(idx) > room {
		idx, labels = idx[:room], labels[:room]
	}
	r.ask(sess, p, &rehabBox{speaker: speaker, stage: rehabStageEpicNew, pick: &pk, options: idx},
		fmt.Sprintf(rehabAskInstead, pk.options()[pk.option].Answer), labels)
}

// planEpic is an ability changed for option to of its step, as the character
// stands now, the pick read again; why it cannot be, when it cannot. The old
// option's spells leave the book but one the new option teaches too and one
// another of its quests gave (a second epic's same pick).
func (r *Rehab) planEpic(p *entity.Player, pk pathPick, to int) (*epicPlan, string) {
	var cur *pathPick
	picked, offered := map[int]bool{}, map[int]bool{} // by its other epics
	for _, x := range r.epicPicks(p) {
		if x.pq.quest.ID == pk.pq.quest.ID && x.step == pk.step {
			x := x
			cur = &x
			continue
		}
		for _, id := range x.options()[x.option].Reward.Spells {
			picked[id] = true
		}
	}
	if cur == nil {
		return nil, rehabEpicNone
	}
	for _, pq := range r.quests().epicQuests(p.CharServerID, p.Class) {
		if pq.quest.ID == cur.pq.quest.ID {
			continue
		}
		for _, o := range epicAbilityStep(pq.quest, p.Class).Choices.Options {
			for _, id := range o.Reward.Spells {
				offered[id] = true
			}
		}
	}
	opts := cur.options()
	if to < 0 || to >= len(opts) || to == cur.option || opts[to].Stay || len(opts[to].Reward.Spells) == 0 {
		return nil, rehabEpicNothing
	}
	if shown := r.quests().offeredOptions(p.CharServerID, cur.pq.quest.ID, cur.step); shown != nil && !shown[to] {
		return nil, rehabEpicNothing // not one the epic asks the character (questpathoptions.go)
	}
	book, err := r.spells.GetCharacterSpells(p.CharServerID)
	if err != nil {
		log.Printf("Rehab: %s's book: %v", p.Name, err)
		return nil, rehabTrouble
	}
	known := map[int]string{}
	for _, e := range book {
		known[e.Pattern.SpellID] = e.Pattern.SpellName
	}
	old, next := map[int]bool{}, map[int]bool{}
	for _, id := range opts[cur.option].Reward.Spells {
		if _, ok := known[id]; !ok {
			return nil, fmt.Sprintf(rehabEpicNotHeld, opts[cur.option].Answer)
		}
		old[id] = true
	}
	u := &epicPlan{pick: *cur, to: to}
	for _, id := range opts[to].Reward.Spells {
		if _, ok := known[id]; ok || next[id] {
			next[id] = true
			continue
		}
		next[id] = true
		pat, err := r.spells.SpellPattern(id)
		if err != nil || pat == nil {
			// a spell the server has no record of would be paid for and
			// never shown
			log.Printf("Rehab: %q's spell %d has no record: %v", opts[to].Answer, id, err)
			return nil, rehabTrouble
		}
		u.in = append(u.in, entity.CMAbility{Name: pat.SpellName, SpellID: id})
	}
	if len(u.in) == 0 {
		return nil, rehabEpicNothing
	}
	kept := r.quests().spellsKeptBut(p.CharServerID, p.Class, cur.pq.quest.ID, cur.step)
	outSeen := map[int]bool{}
	for _, e := range book {
		id := e.Pattern.SpellID
		// another epic keeps only what was picked there: spellsKeptBut counts
		// every option of one whose pick was not kept, and the swap would
		// then add an ability and take none
		if !old[id] || next[id] || picked[id] || (kept[id] && !offered[id]) {
			u.stays = append(u.stays, e)
			continue
		}
		u.outRows = append(u.outRows, e)
		if !outSeen[id] {
			outSeen[id] = true
			u.out = append(u.out, entity.CMAbility{Name: e.Pattern.SpellName, SpellID: id})
		}
	}
	if displayRun(u.stays, len(u.in))+len(u.in) > 252 { // the book's display indices end at 252
		return nil, fmt.Sprintf(rehabBookFull, joinAnd(spellNames(u.in)))
	}
	return u, ""
}

// askEpicPay says what a swap changes and asks for it: yes or no to a free
// one, else how to pay, of the ways the character can.
func (r *Rehab) askEpicPay(sess *session.Session, p *entity.Player, speaker string, pk pathPick, to int) {
	u, no := r.planEpic(p, pk, to)
	if no != "" {
		r.say(sess, speaker, no)
		return
	}
	t, ok := r.epicTermsOf(p)
	if !ok {
		r.say(sess, speaker, rehabTrouble)
		return
	}
	var ways []int
	var labels []string
	question := rehabEpicAskPay
	if t.left > 0 {
		question = fmt.Sprintf(rehabEpicAskFree, swapsText(t.left))
		ways, labels = []int{int(database.EpicPayFree)}, []string{rehabChangeYes}
	} else {
		if r.roseOfRenewal(p) != 0 {
			ways, labels = append(ways, int(database.EpicPayRose)), append(labels, rehabEpicPayRose)
		}
		if p.Tunar >= t.price {
			ways, labels = append(ways, int(database.EpicPayTunar)), append(labels, fmt.Sprintf(rehabEpicPayTunar, tunarText(t.price)))
		}
		if len(ways) == 0 {
			r.say(sess, speaker, fmt.Sprintf(rehabEpicCosts, tunarText(t.price))+" "+rehabEpicCannotPay)
			return
		}
	}
	if len(u.out) > 0 {
		r.say(sess, speaker, fmt.Sprintf(rehabEpicWill, joinAnd(spellNames(u.out)), joinAnd(spellNames(u.in))))
	} else {
		r.say(sess, speaker, fmt.Sprintf(rehabEpicWillStay, joinAnd(spellNames(u.in))))
	}
	r.ask(sess, p, &rehabBox{speaker: speaker, stage: rehabStageEpicPay, epic: u, epicTerms: t, options: ways},
		question, append(labels, rehabNotNow))
}

// doEpic carries out a swap agreed to (the notes at the top).
func (r *Rehab) doEpic(sess *session.Session, p *entity.Player, b *rehabBox, pay database.EpicPay) {
	if b.epic == nil {
		return
	}
	u, no := r.planEpic(p, b.epic.pick, b.epic.to)
	if no != "" {
		r.say(sess, b.speaker, no)
		return
	}
	t, ok := r.epicTermsOf(p)
	if !ok {
		r.say(sess, b.speaker, rehabTrouble)
		return
	}
	if t != b.epicTerms || u.pick.option != b.epic.pick.option {
		r.askEpicPay(sess, p, b.speaker, u.pick, u.to) // the cost or the pick moved: asked again
		return
	}
	if r.gw.Casting(sess) {
		r.say(sess, b.speaker, rehabEpicCasting)
		return
	}
	out, in := abilityIDs(u.out), abilityIDs(u.in)
	was := u.pick.pq.row.Picks
	x := database.EpicSwap{Out: out, In: in, Order: displayRun(u.stays, len(u.in)), QuestID: u.pick.pq.quest.ID,
		PicksWas: was, Picks: database.WithPick(was, u.pick.step, u.to), Pay: pay, Free: t.free}
	switch pay {
	case database.EpicPayRose:
		if x.RoseID = r.roseOfRenewal(p); x.RoseID == 0 {
			r.say(sess, b.speaker, rehabEpicNoRose)
			return
		}
	case database.EpicPayTunar:
		// out of the purse first, under the World's lock, so nothing else
		// spends it; given back when the swap is refused
		if x.Purse, ok = r.gw.TakeTunar(p.CharServerID, t.price); !ok {
			r.say(sess, b.speaker, fmt.Sprintf(rehabEpicPoor, tunarText(t.price), tunarText(p.Tunar)))
			return
		}
	}
	err := r.quests().changePick(p.CharServerID, x.QuestID, x.PicksWas, x.Picks, func() error {
		defer lockBook(p.CharServerID)() // booklock.go
		// the display indices the plan read, under the lock
		book, err := r.spells.GetCharacterSpells(p.CharServerID)
		if err != nil {
			return err
		}
		if !sameBook(book, u) {
			return database.ErrEpicSwapMoved
		}
		return r.rows.SwapEpicAbility(p.CharServerID, x, r.now())
	})
	if err != nil {
		log.Printf("Rehab: %s's epic ability not swapped, nothing taken: %v", p.Name, err)
		if pay == database.EpicPayTunar {
			if purse, ok := r.gw.TakeTunar(p.CharServerID, -t.price); ok {
				r.keepPurse(sess, p, purse)
			} else {
				log.Printf("Rehab: %s left before %d tunar was given back", p.Name, t.price)
			}
		}
		if errors.Is(err, database.ErrEpicSwapMoved) {
			r.say(sess, b.speaker, rehabEpicMoved)
		} else {
			r.say(sess, b.speaker, rehabTrouble)
		}
		return
	}

	// done: the client and the World told
	stayAt := map[int]bool{}
	for _, e := range u.stays {
		stayAt[e.AddedOrder] = true
	}
	later := takeRows(sess, u.outRows, stayAt)
	came := map[int]int{}
	if book, err := r.spells.GetCharacterSpells(p.CharServerID); err != nil {
		log.Printf("Rehab: %s's book after the swap: %v (shown at the next login)", p.Name, err)
	} else {
		for _, id := range in {
			for i := range book {
				if book[i].Pattern.SpellID == id {
					SendAbilityAdd(sess, 0, true, &book[i])
					came[id] = book[i].AddedOrder
					break
				}
			}
		}
	}
	ended, _ := r.gw.BookChanged(sess, out, came, r.now())
	opts := u.pick.options()
	lines := []string{fmt.Sprintf(rehabEpicDone, opts[u.to].Answer)}
	paid, left := "", t.left
	switch pay {
	case database.EpicPayFree:
		paid = "free"
		left--
		lines = append(lines, rehabEpicTookFree)
	case database.EpicPayRose:
		paid = "a rose of renewal"
		if l := sessionInvList(sess); l != nil {
			if i := l.indexOfItem(x.RoseID); i >= 0 && l.took(i, 1) {
				queueReliable(sess, protocol.OpcodeRemoveInvItem, removeInvItemPayload(i, 0, 1))
			}
		}
		lines = append(lines, rehabEpicTookRose)
	case database.EpicPayTunar:
		paid = tunarText(t.price)
		economy.Spent(economy.EpicAbility, p.CharServerID, p.Name, t.price)
		if sess != nil {
			queueReliable(sess, protocol.OpcodePlayerTunar, tunarPayload(x.Purse))
		}
		lines = append(lines, fmt.Sprintf(rehabEpicTookTunar, paid))
	}
	lines = append(lines, fmt.Sprintf(rehabEpicLeftNow, swapsText(left)))
	r.say(sess, b.speaker, strings.Join(lines, " "))
	if len(ended) > 0 {
		r.say(sess, b.speaker, fmt.Sprintf(rehabEpicEnded, joinAnd(ended)))
	}
	if len(later) > 0 {
		SendColoredChat(sess, strings.Join(later, ", ")+" will be gone from your book at your next login.", 255, 255, 0)
	}
	log.Printf("Rehab: %s swapped %q's ability from %q to %q (out %v, in %v, effects ended %v, inferred %v), paid: %s, free swaps left: %d",
		p.Name, u.pick.pq.quest.Name, opts[u.pick.option].Answer, opts[u.to].Answer, out, in, ended, u.pick.inferred, paid, left)
}

// sameBook is whether the book still holds the rows a swap was planned on,
// each at its display index, and no other.
func sameBook(book []database.CharSpellEntry, u *epicPlan) bool {
	type at struct{ spell, order int }
	left := map[at]int{}
	for _, rows := range [][]database.CharSpellEntry{u.outRows, u.stays} {
		for _, e := range rows {
			left[at{e.Pattern.SpellID, e.AddedOrder}]++
		}
	}
	if len(book) != len(u.outRows)+len(u.stays) {
		return false
	}
	for _, e := range book {
		k := at{e.Pattern.SpellID, e.AddedOrder}
		if left[k] == 0 {
			return false
		}
		left[k]--
	}
	return true
}

// keepPurse writes a purse and sends it.
func (r *Rehab) keepPurse(sess *session.Session, p *entity.Player, purse int) {
	if err := r.inv.SetPurse(p.CharServerID, purse); err != nil {
		log.Printf("Rehab: %s's purse %d: %v", p.Name, purse, err)
	}
	if sess != nil {
		queueReliable(sess, protocol.OpcodePlayerTunar, tunarPayload(purse))
	}
}

// abilityIDs is the abilities' spells, in order.
func abilityIDs(v []entity.CMAbility) []int {
	out := make([]int, len(v))
	for i, a := range v {
		out[i] = a.SpellID
	}
	return out
}
