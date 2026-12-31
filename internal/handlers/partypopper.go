package handlers

import (
	"encoding/binary"
	"fmt"
	"log"
	"math"
	"math/rand"
	"strings"
	"sync"
	"time"

	"github.com/eqoa/server/internal/database"
	"github.com/eqoa/server/internal/entity"
	"github.com/eqoa/server/internal/protocol"
	"github.com/eqoa/server/internal/session"
)

// The Party Popper and the New Year's quest it is for (jibrish, 2026-12-28: "a
// fun new years eve quest ... centered around MTG and setting up for the party.
// It should not impact any progression", "people should get something from
// receiving something, like a party popper use from another player and also get
// something for using it on unique players", "5 people, 10 people, then 20
// people. It cant be the same person. If you get popped on it also counts for
// your quest credit to").
//
// A popper is used on another player near. Both are told, and each pair shares
// one Cheer, whoever popped whom: what counts is the other's account, so
// nobody's alts are a crowd, and one's own account is confetti alone. The one
// popped also gets, once from each account, a New Year's Wish it lacks, of
// eight, and a party favor. Table newyearpops keeps it; the quests' cheer and
// wish steps (database.StepCheer, StepWish) read it.
//
// Nothing here is worth anything: the favors are NO RENT, merchants take none
// of it, and no quest of it pays experience, tunar or standing.
//
// The burst is the bards' Celebration (SPELLFX.CSF), from the popper onto the
// one popped, so a PS2 shows it; a client that draws the show throws confetti too.

// PopperName is the quest's popper's record's name, one spent a use;
// MunielPopperName the one kept for good, which after the season is confetti alone.
const (
	PopperName       = "Party Popper"
	MunielPopperName = "Muniel's Party Popper"
	costumePrefix    = "Costume Draught: "
	munielName       = "Muniel"
)

const (
	popperFX           uint32  = 0x0290C733
	popperReach        float32 = 30
	popperCooldown             = 10 * time.Second // jibrish, 2026-12-28: "make sure this party popper isnt spammable, 10 second cool down
	popperKeptCooldown         = 30 * time.Second // and the permanent one should be 30 second cool down": after either, neither goes off
	popperRest                 = 3 * time.Second  // between two over one player
	partyOverAfter             = 10 * time.Minute // the season off this long, its quests under way are taken off the journals
	popperRefill               = 10
)

// newYearQuestSource marks the quests that are open only while the show is on.
const newYearQuestSource = "new-year-2027"

// popGoals is how many different people earn a reward.
var popGoals = []int{5, 10, 20}

// newYearWishes is the wishes, 1 to 8.
var newYearWishes = [...]string{
	"May your corpse runs be short.",
	"May your camp never be contested.",
	"May the rare spawn on your first pull.",
	"May your healer never run out of power.",
	"May your invisibility hold until the very end.",
	"May the coach always be waiting for you.",
	"May every train run past you.",
	"May your roots never break early.",
}

const popWishesHeld = len(newYearWishes) + 1

// partyFavors is what being popped may give: a draught or two for each rocket.
var partyFavors = []string{"Dragonfire Rocket", "Frostbreath Rocket", "Venombreath Rocket", ChampagneName, ChampagneName,
	costumePrefix + "Owl", costumePrefix + "Brownie", costumePrefix + "Marionette", costumePrefix + "Gelatinous Cube"}

const (
	popperTargetLine = "Target another player nearby, then use your Party Popper."
	partyOverLine    = "The New Year's party is over: \"%s\" has left your journal."
	popperOverLine   = "The party is over. The popper only fizzles."
	partyNotSold     = "Merchants don't buy party goods. Enjoy them, or give them away!"
	popperFightLine  = "Not in the middle of a fight!"
	popperIgnoreLine = "%s doesn't want to be popped."
	popperRestLine   = "%s is still covered in confetti. Give it a moment."

	// a pop that counts for nothing says why (players' reports, 2026-12-30: popped,
	// and no credit). "This player", since another character of an account met is
	// the same one: no name is given away as whose alt it is.
	popOwnLine      = "That is your own account, so it doesn't count. Find someone new!"
	popAgainLine    = "You have popped this player before, so it doesn't count again. Find someone new!"
	popNoCheerLine  = "You already share a Cheer with this player, so your count stays at %d."
	poppedAgainLine = "You already have this player's New Year's Wish, so this doesn't count again. You hold %d of %d: find someone new!"
	poppedAllLine   = "You already hold all %d New Year's Wishes."
)

// popBook is every character's pops, read as each is first asked for.
type popBook struct {
	mu    sync.Mutex
	db    *database.SQLiteDB
	chars map[uint32]map[int]int
}

func newPopBook(db *database.SQLiteDB) *popBook {
	return &popBook{db: db, chars: map[uint32]map[int]int{}}
}

// ofLocked is a character's: the accounts met and the wish of each.
func (b *popBook) ofLocked(char uint32) (map[int]int, error) {
	if m, ok := b.chars[char]; ok {
		return m, nil
	}
	m, err := b.db.NewYearPops(char)
	if err != nil {
		return nil, err
	}
	b.chars[char] = m
	return m, nil
}

// counts is how many different people the character shared the party with, and
// how many of the wishes it holds.
func (b *popBook) counts(char uint32) (people, wishes int) {
	b.mu.Lock()
	defer b.mu.Unlock()
	m, err := b.ofLocked(char)
	if err != nil {
		log.Printf("Popper: %v", err)
		return 0, 0
	}
	return len(m), wishesOf(m)
}

func wishesOf(m map[int]int) (n int) {
	for _, w := range m {
		if w > 0 && w < popWishesHeld {
			n++
		}
	}
	return n
}

// popResult is what a pop was worth: whether each has a new Cheer, and what
// being popped gave: a wish (0 none new) and whether a favor.
type popResult struct {
	from, to bool
	wish     int
	favor    bool
}

// pop keeps a pop by one character over another, each with its account.
func (b *popBook) pop(from uint32, fromAccount int, to uint32, toAccount int) (r popResult, err error) {
	if fromAccount == toAccount || fromAccount == 0 || toAccount == 0 {
		return r, nil
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	mine, err := b.ofLocked(from)
	if err != nil {
		return r, err
	}
	theirs, err := b.ofLocked(to)
	if err != nil {
		return r, err
	}
	if _, met := mine[toAccount]; !met {
		if err := b.db.SetNewYearPop(from, toAccount, 0); err != nil {
			return r, err
		}
		mine[toAccount], r.from = 0, true
	}
	if was, met := theirs[fromAccount]; was == 0 {
		wish := popWishesHeld
		held := map[int]bool{}
		for _, w := range theirs {
			held[w] = true
		}
		for _, i := range rand.Perm(len(newYearWishes)) {
			if !held[i+1] {
				wish, r.wish = i+1, i+1
				break
			}
		}
		if err := b.db.SetNewYearPop(to, fromAccount, wish); err != nil {
			r.wish = 0
			return r, err
		}
		theirs[fromAccount], r.to, r.favor = wish, !met, true
	}
	return r, nil
}

// cheerLine is the count told at each new person.
func cheerLine(people int) string {
	for _, g := range popGoals {
		if people <= g {
			return fmt.Sprintf("Cheer %d of %d!", people, g)
		}
	}
	return fmt.Sprintf("Cheer %d!", people)
}

// popLines is what a pop's two are told of its worth: what is new, or why
// nothing is. people and wishes are each one's counts after it; own is a pop
// over one's own account.
func popLines(r popResult, own bool, fromPeople, toPeople, toWishes int) (from, to []string) {
	if own {
		return []string{popOwnLine}, []string{popOwnLine}
	}
	last := popGoals[len(popGoals)-1]
	switch {
	case r.from:
		from = append(from, cheerLine(fromPeople))
	case !r.favor:
		from = append(from, popAgainLine)
	case fromPeople < last:
		from = append(from, fmt.Sprintf(popNoCheerLine, fromPeople))
	}
	switch {
	case r.wish > 0:
		to = append(to, fmt.Sprintf("New Year's Wish %d of %d: \"%s\"", toWishes, len(newYearWishes), newYearWishes[r.wish-1]))
	case toWishes >= len(newYearWishes):
		to = append(to, fmt.Sprintf(poppedAllLine, len(newYearWishes)))
	case !r.favor:
		to = append(to, fmt.Sprintf(poppedAgainLine, toWishes, len(newYearWishes)))
	}
	switch {
	case r.to:
		to = append(to, cheerLine(toPeople))
	case r.favor && toPeople < last:
		to = append(to, fmt.Sprintf(popNoCheerLine, toPeople))
	}
	return from, to
}

// popperOf is whether an item record is a popper, and whether the one kept.
func popperOf(p *database.ItemPatternRecord) (is, kept bool) {
	if p == nil || p.EquipSlot != -1 {
		return false, false
	}
	name := strings.TrimSpace(p.ItemName)
	kept = strings.EqualFold(name, MunielPopperName)
	return kept || strings.EqualFold(name, PopperName), kept
}

// isPartyGood is whether an item is the New Year's own, which no merchant buys:
// it is given away.
func isPartyGood(p *database.ItemPatternRecord) bool {
	is, _ := popperOf(p)
	return is || partyItemOf(p) != partyNone || p != nil && p.EquipSlot == -1 && strings.HasPrefix(p.ItemName, costumePrefix)
}

// Open is whether the party is on: its season's. A GM's rehearsal opens none of
// it, or everyone in the game would be offered a quest whose NPCs are not there.
func (n *NewYear) Open() bool {
	if n == nil {
		return false
	}
	n.mu.Lock()
	defer n.mu.Unlock()
	return n.open
}

// Over is whether the season has been off so long that it is no slip of a switch.
func (n *NewYear) Over(now time.Time) bool {
	n.mu.Lock()
	defer n.mu.Unlock()
	return !n.open && !n.shut.IsZero() && now.Sub(n.shut) >= partyOverAfter
}

// popReady is whether a popper of from's may go off over to now, and begins its
// rests when it may: the kept one's is the longer, and holds the other back too.
func (s *partyState) popReady(from, to uint32, name string, kept bool, now time.Time) string {
	s.mu.Lock()
	defer s.mu.Unlock()
	f, t := s.userLocked(from, now), s.userLocked(to, now)
	switch {
	case f.pop.After(now):
		return fmt.Sprintf(partyWaitLine, int((f.pop.Sub(now)+time.Second-1)/time.Second))
	case t.popped.After(now):
		return fmt.Sprintf(popperRestLine, name)
	case !s.shown.take(now):
		return partyCrowdLine
	}
	f.pop, t.popped = now.Add(popperCooldown), now.Add(popperRest)
	if kept {
		f.pop = now.Add(popperKeptCooldown)
	}
	return ""
}

// usePopper is a popper's Use at the player targeted (equip.go).
func (h *EquipHandler) usePopper(sess *session.Session, player *entity.Player, idx int, row *database.CharInventoryEntry, target uint32, kept bool) {
	n := newYear.Load()
	refuse := func(text string) {
		SendColoredChat(sess, text, scribeRefusalRGB[0], scribeRefusalRGB[1], scribeRefusalRGB[2])
	}
	open := n.Open()
	switch {
	case h.gameWorld == nil:
		return
	case player.IsDead():
		refuse(partyDeadLine)
		return
	case h.gameWorld.InDungeonWorld(player.World):
		refuse(partyInsideLine)
		return
	case !open && !kept:
		refuse(popperOverLine)
		return
	}
	other, ts, fighting := h.gameWorld.PlayerTargeted(sess, target, popperReach)
	switch {
	case other == nil || ts == nil:
		refuse(popperTargetLine)
		return
	case fighting:
		refuse(popperFightLine)
		return
	case !player.GM && h.gameWorld.Ignores(other.CharServerID, player.Name):
		refuse(fmt.Sprintf(popperIgnoreLine, other.Name))
		return
	}
	if text := party.popReady(player.CharServerID, other.CharServerID, other.Name, kept, time.Now()); text != "" {
		refuse(text)
		return
	}
	if !kept {
		if err := h.takeOne(sess, player, idx, row); err != nil {
			log.Printf("Popper: %s: taking one: %v", player.Name, err)
			return
		}
		queueReliable(sess, protocol.OpcodeRemoveInvItem, removeInvItemPayload(idx, 0, 1))
	}
	if a, b, ok := h.gameWorld.VisualAt(player.ServerID, other.ServerID, popperFX); ok {
		h.sendPopper(player, a, b)
	}
	gold := func(s *session.Session, text string) {
		SendColoredChat(s, text, newYearGold[0], newYearGold[1], newYearGold[2])
	}
	gold(sess, fmt.Sprintf("You pop a Party Popper over %s!", other.Name))
	gold(ts, fmt.Sprintf("%s pops a Party Popper over you! Happy New Year!", player.Name))
	if !open || n.pops == nil {
		return
	}
	mine, theirs := sess.AccountID(), ts.AccountID()
	r, err := n.pops.pop(player.CharServerID, mine, other.CharServerID, theirs)
	if err != nil {
		// not kept: nothing true can be said of what it was worth
		log.Printf("Popper: %s over %s: %v", player.Name, other.Name, err)
		return
	}
	if mine == 0 || theirs == 0 {
		return
	}
	fromPeople, _ := n.pops.counts(player.CharServerID)
	toPeople, toWishes := n.pops.counts(other.CharServerID)
	from, to := popLines(r, mine == theirs, fromPeople, toPeople, toWishes)
	for _, line := range from {
		gold(sess, line)
	}
	for _, line := range to {
		gold(ts, line)
	}
	if r.favor {
		// off this message's own hold of the popper's items: two who pop each
		// other at once must not wait on one another's
		go h.giveFavor(ts, other.Name)
	}
}

// giveFavor puts a party favor in the pack of one just popped; with no room it
// is told so, and its wish and Cheer stand.
func (h *EquipHandler) giveFavor(ts *session.Session, name string) {
	withItems(ts, func() {
		want := partyFavors[rand.Intn(len(partyFavors))]
		pat, err := h.partyRecord(want)
		if err != nil || pat == nil {
			log.Printf("Popper: no record %q: %v", want, err)
			return
		}
		n, err := GiveItemNow(ts, h.gameWorld, h.inventoryStore, *pat, 1)
		if err != nil {
			log.Printf("Popper: giving %s %q: %v", name, want, err)
		}
		if n > 0 {
			SendClientMessage(ts, "You have received "+pat.ItemName+".")
		} else {
			SendClientMessage(ts, "Your inventory is full: you missed a party favor.")
		}
	})
}

// partyRecord is the item record of that name.
func (h *EquipHandler) partyRecord(name string) (*database.ItemPatternRecord, error) {
	n := newYear.Load()
	if n == nil || n.db == nil {
		return nil, nil
	}
	return n.record(name)
}

func (n *NewYear) record(name string) (*database.ItemPatternRecord, error) {
	var id int
	if err := n.db.QueryRow(`SELECT patternid FROM itempattern WHERE itemname = ? ORDER BY patternid LIMIT 1`, name).Scan(&id); err != nil {
		return nil, err
	}
	return database.NewItemPatternStore(n.db).GetItemPattern(id)
}

// sendPopper tells the clients near that draw the show of a popper going off
// (OpcodePartyData's kind 4).
func (h *EquipHandler) sendPopper(from *entity.Player, a, to [3]float32) {
	b := binary.LittleEndian.AppendUint16(nil, uint16(protocol.OpcodePartyData))
	b = append(b, 4, from.World)
	for _, v := range []float32{a[0], a[1], a[2], to[0], to[1], to[2]} {
		b = binary.LittleEndian.AppendUint32(b, math.Float32bits(v))
	}
	b = binary.LittleEndian.AppendUint32(b, rand.Uint32())
	var near []*session.Session
	h.gameWorld.EachSessionPlayer(func(s *session.Session, p *entity.Player) {
		if s.PartyLayout() != 0 && p.World == from.World && p.Instance == from.Instance &&
			math.Hypot(float64(p.X-a[0]), float64(p.Z-a[2])) <= partySees {
			near = append(near, s)
		}
	})
	for _, s := range near {
		queueReliable(s, protocol.OpcodePartyData, b)
	}
}

// refillPoppers is a talk to Muniel by one on the quest's popping, or past it,
// with no popper left: ten more. The talk goes on to its quests after.
func (n *NewYear) refillPoppers(sess *session.Session, p *entity.Player, gw *entity.World) {
	q := Quests()
	if q == nil || q.inv == nil || !n.Open() || !q.pops(p.CharServerID) {
		return
	}
	inv := q.inv
	pat, err := n.record(PopperName)
	if err != nil || pat == nil {
		log.Printf("Popper: no record %q: %v", PopperName, err)
		return
	}
	rows, err := inv.GetCharacterItems(p.CharServerID)
	if err != nil {
		log.Printf("Popper: %v", err)
		return
	}
	for _, r := range rows {
		if r.Pattern.PatternID == pat.PatternID {
			return
		}
	}
	if got, err := GiveItemNow(sess, gw, inv, *pat, popperRefill); err != nil {
		log.Printf("Popper: refilling %s: %v", p.Name, err)
	} else if got > 0 {
		SendClientMessage(sess, fmt.Sprintf("%s hands you %d more Party Poppers.", munielName, got))
	}
}

// pops is whether the character has a step that counts people under way, or
// has done the first of them.
func (q *QuestEngine) pops(serverID uint32) bool {
	if q == nil {
		return false
	}
	q.mu.Lock()
	defer q.mu.Unlock()
	for _, cq := range q.charLocked(serverID).quests {
		qu := q.cat.byID[cq.QuestID]
		if qu == nil || qu.Source != newYearQuestSource {
			continue
		}
		if cq.Done > 0 {
			return true
		}
		if st := qu.Step(cq.Step); st != nil && st.Kind == database.StepCheer {
			return true
		}
	}
	return false
}

// checkParty counts the cheer and wish steps of the characters in the world and
// does those that are full (once a second). With the season over it takes its
// quests under way off their journals, which hold eight: half their NPCs have
// gone home and nothing can finish them.
func (q *QuestEngine) checkParty() {
	n := newYear.Load()
	if n == nil || n.pops == nil || q.sessionOf == nil || q.playerOf == nil {
		return
	}
	over := n.Over(time.Now())
	q.mu.Lock()
	defer q.mu.Unlock()
	for id, c := range q.chars {
		for _, cq := range c.active() {
			qu := q.cat.byID[cq.QuestID]
			if qu == nil {
				continue
			}
			if over && qu.Source == newYearQuestSource {
				if sess := q.sessionOf(id); sess != nil && q.playerOf(sess) != nil {
					idx := c.index(cq.QuestID)
					q.giveUpLocked(cq)
					q.dropLineLocked(sess, c, idx)
					q.tellLocked(c, sess, "", fmt.Sprintf(partyOverLine, qu.Name))
				}
				continue
			}
			st := qu.Step(cq.Step)
			if st == nil || st.Kind != database.StepCheer && st.Kind != database.StepWish {
				continue
			}
			sess := q.sessionOf(id)
			if sess == nil {
				break
			}
			p := q.playerOf(sess)
			if p == nil {
				break
			}
			have, wishes := n.pops.counts(id)
			if st.Kind == database.StepWish {
				have = wishes
			}
			need := max(st.Count, 1)
			if have = min(have, need); have != cq.Count {
				cq.Count = have
				q.saveLocked(cq)
			}
			if have < need || q.waitsForRoomLocked(sess, p, c, qu, cq, st) {
				continue
			}
			q.completeStepLocked(sess, p, c, qu, cq, st, nil, nil)
			if st.Kind == database.StepCheer && need == popGoals[len(popGoals)-1] {
				n.announce(fmt.Sprintf("%s: \"Everyone, raise a cup to %s, the Life of the Party!\"", munielName, p.Name))
			}
		}
	}
}

// announce tells those at the show a line.
func (n *NewYear) announce(text string) {
	n.mu.Lock()
	at := n.show
	n.mu.Unlock()
	if at == nil {
		return
	}
	for _, s := range n.near(at) {
		SendColoredChat(s, text, newYearGold[0], newYearGold[1], newYearGold[2])
	}
}
