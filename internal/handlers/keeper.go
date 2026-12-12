package handlers

import (
	"errors"
	"fmt"
	"log"
	"strings"
	"time"

	"github.com/eqoa/server/internal/database"
	"github.com/eqoa/server/internal/entity"
	"github.com/eqoa/server/internal/protocol"
	"github.com/eqoa/server/internal/session"
)

// keeper.go — the Heirloom Keeper (work board 1927 section 8): any NPC of the name, beside the
// Rehabilitators and Dabrish on the Heirloom Test Server, who takes Heirloom Marks (marks.go):
//
//   - a. the Ring of Guises: rank 1 gives the ring (record "Ring of Guises", NO TRADE) and its first
//     guise, each next rank unlocks the next guise of ringGuises, at 100 + 25 x (rank - 1) marks
//     (3,675 for all 14); "Change my guise" picks among those unlocked, free. Used, the ring lands
//     the guise's illusion on its user as that spell lands on its caster, for 30 minutes, whatever
//     the user's class or level, resting a minute between uses; factionless, the guise's look
//     alone: every standing stays the user's own (jibrish, 2026-12-07; entity/racefaction.go);
//   - b. an Heirloom Rank (heirloomrank.go): 150, 300, 600, 700, 900, 1000;
//   - c. a Mastery Tome, 100 marks: used by a level 60 not reliving, 49,117,200 experience (150
//     even-con level 60 kills) through World.AwardXP, so a boon and a reward multiply it and a debt
//     takes its half; refused below 60, while reliving, or at the mastery cap.
//
// The menu says a pick only looks (jibrish, 2026-12-08: "make it more clear that examining the items
// doesnt buy them"; "they need to feel safe clicking through, with an explicit confirmation on
// purchase"): a pick says in a box what it gives (keeperAbout), then asks "Buy ...?" (Yes / No, back to
// the list); No, or a pick that cannot be bought yet, goes back to the menu. Each purchase is done in one
// transaction (database.SpendMarks).

// HeirloomKeeperName is the Keeper's name.
const HeirloomKeeperName = "Heirloom Keeper"

// keeperQuestionMost is the most characters a 0x0034 question carries (buildQuestPopupMulti).
const keeperQuestionMost = 127

// keeperBoxMark marks the Keeper's questions.
const keeperBoxMark = 0x76000000

// The records (by name: the data tool makes them, 966020 and 966021 where free).
const (
	RingOfGuisesName = "Ring of Guises"
	MasteryTomeName  = "Mastery Tome"
)

// The figures (work 1927 8).
const (
	ringFirstPrice = 100
	ringPriceStep  = 25
	tomePrice      = 100
	tomeXP         = 49_117_200
	ringLasts      = 30 * time.Minute
	ringRest       = time.Minute
)

// heirloomRankPrices are the ranks' prices, rank 1 first.
var heirloomRankPrices = [HeirloomRankMost]int{150, 300, 600, 700, 900, 1000}

// ringGuises are the ring's guises by rank, the enchanter's illusions' spell ids.
var ringGuises = []int{700005, 700035, 700066, 700102, 700152, 700193, 545, 554, 565, 575, 584, 585, 700717, 700789}

// ringPrice is rank's price.
func ringPrice(rank int) int { return ringFirstPrice + ringPriceStep*(rank-1) }

// The Keeper's menu answers.
const (
	keeperRing = iota + 1
	keeperRingAgain
	keeperGuise
	keeperRank
	keeperTome
)

// The Keeper's questions.
const (
	keeperAskMenu = iota + 1
	keeperAskConfirm
	keeperAskGuise
)

// The Keeper's words (ours).
const (
	keeperQuestion  = "You hold %s Heirloom Marks. Pick one to see what it gives; nothing is spent until you say Yes."
	keeperYes       = "Yes, buy it."
	keeperNo        = "No, back to the list."
	keeperAskBuy    = "Buy %s for %s of your %s Heirloom Marks?"
	keeperShort     = "That costs %s Heirloom Marks, and you hold %s."
	keeperDone      = "It is yours."
	keeperTrouble   = "My ledger will not balance just now. Come back in a little while."
	keeperClosed    = "I keep nothing on this server."
	keeperRingFull  = "Your ring holds every guise I know."
	keeperRankFull  = "Your heirlooms have risen as far as they can."
	keeperNoRing    = "Buy the Ring of Guises first."
	keeperPackFull  = "Make room in your pack first."
	keeperAskGuises = "Which guise shall your ring wear?"
	keeperGuiseSet  = "Your ring now wears the guise of %s."
	ringNoGuise     = "The Ring of Guises holds no guise yet."
	ringRests       = "The Ring of Guises is not ready yet."
	tomeNot60       = "The tome's lessons are for one at the height of its strength, level 60."
	tomeReliving    = "Return to your full strength first."
	tomeCapped      = "You have nothing more to learn from it."
)

// IsHeirloomKeeper is whether an NPC is the Keeper.
func IsHeirloomKeeper(name string) bool {
	return strings.EqualFold(strings.TrimSpace(name), HeirloomKeeperName)
}

// keeperTalk is a talk to npc: the Keeper's menu when npc is the Keeper, else false.
func (m *HeirloomMarks) keeperTalk(sess *session.Session, p *entity.Player, npc *entity.NPC) bool {
	if npc == nil || npc.Dead || !IsHeirloomKeeper(npc.Name) {
		return false
	}
	if m == nil || !HeirloomMarksOn() {
		marksSay(sess, HeirloomKeeperName, keeperClosed)
		return true
	}
	m.keeperMenu(sess, p, npc.ServerID)
	return true
}

// keeperMenu asks what to buy, each answer its price.
func (m *HeirloomMarks) keeperMenu(sess *session.Session, p *entity.Player, npc entity.EntityID) {
	row, err := m.db.CharMarksOf(p.CharServerID)
	if err != nil {
		marksSay(sess, HeirloomKeeperName, keeperTrouble)
		return
	}
	var labels []string
	var opts []int
	if row.RingRank < len(ringGuises) {
		next := row.RingRank + 1
		labels = append(labels, fmt.Sprintf("Ring of Guises, rank %d (%s): %s marks", next, m.guiseName(ringGuises[next-1]), commas(ringPrice(next))))
		opts = append(opts, keeperRing)
	}
	if row.RingRank > 0 && !m.holds(p.CharServerID, m.recordNamed(RingOfGuisesName)) {
		labels = append(labels, "A new Ring of Guises: free")
		opts = append(opts, keeperRingAgain)
	}
	if row.RingRank > 1 {
		labels = append(labels, "Change my guise: free")
		opts = append(opts, keeperGuise)
	}
	if row.HeirloomRank < HeirloomRankMost {
		next := row.HeirloomRank + 1
		labels = append(labels, fmt.Sprintf("Heirloom Rank %d (heirlooms to %d): %s marks", next, heirloomTopLevel+next, commas(heirloomRankPrices[next-1])))
		opts = append(opts, keeperRank)
	}
	labels = append(labels, fmt.Sprintf("Mastery Tome: %d marks", tomePrice))
	opts = append(opts, keeperTome)
	m.ask(sess, p, keeperBoxMark, marksBox{kind: keeperAskMenu, npc: npc, opts: opts},
		fmt.Sprintf(keeperQuestion, commas(row.Marks)), labels)
}

// answerKeeper is HandleDialogueOption's question for the Keeper's box. It reports whether the box
// was his.
func (m *HeirloomMarks) answerKeeper(sess *session.Session, p *entity.Player, box uint32, option byte) bool {
	if box&0xFF000000 != keeperBoxMark {
		return false
	}
	if m == nil || option == 255 {
		return true
	}
	b, ok := m.answered(p, box)
	if !ok {
		return true
	}
	if !HeirloomMarksOn() {
		marksSay(sess, HeirloomKeeperName, keeperClosed)
		return true
	}
	i := int(option)
	switch b.kind {
	case keeperAskMenu:
		if i >= len(b.opts) {
			return true
		}
		switch what := b.opts[i]; what {
		case keeperGuise:
			m.askGuise(sess, p, b.npc, 0)
		case keeperRingAgain:
			m.giveRing(sess, p)
		default:
			m.askBuy(sess, p, b.npc, what)
		}
	case keeperAskConfirm:
		switch {
		case i == 0 && len(b.opts) == 1:
			m.buy(sess, p, b.opts[0])
		case i == 1:
			m.keeperMenu(sess, p, b.npc) // no: back to the list
		}
	case keeperAskGuise:
		if i >= len(b.opts) {
			return true
		}
		switch o := b.opts[i]; o {
		case guiseMore:
			m.askGuise(sess, p, b.npc, b.page+1)
		case guiseBack:
			m.askGuise(sess, p, b.npc, max(b.page-1, 0))
		default:
			m.setGuise(sess, p, o)
		}
	}
	return true
}

// askBuy is a menu pick: what it gives said, then asked again before a purchase; a pick that cannot
// be bought yet says why and goes back to the menu.
func (m *HeirloomMarks) askBuy(sess *session.Session, p *entity.Player, npc entity.EntityID, what int) {
	row, err := m.db.CharMarksOf(p.CharServerID)
	if err != nil {
		marksSay(sess, HeirloomKeeperName, keeperTrouble)
		return
	}
	label, price, why := m.offer(row, what)
	if why != "" {
		marksSay(sess, HeirloomKeeperName, why)
		m.keeperMenu(sess, p, npc)
		return
	}
	gain := 0
	if what == keeperRank {
		gain, _ = m.rankACGain(int(p.Class), row.HeirloomRank+1)
	}
	marksSay(sess, HeirloomKeeperName, m.keeperAbout(row, what, gain))
	if price > row.Marks {
		marksSay(sess, HeirloomKeeperName, fmt.Sprintf(keeperShort, commas(price), commas(row.Marks)))
		m.keeperMenu(sess, p, npc)
		return
	}
	question := fmt.Sprintf(keeperAskBuy, keeperLower(label), commas(price), commas(row.Marks))
	if what == keeperRank {
		question = keeperRankQuestion(row.HeirloomRank+1, gain, price, row.Marks)
	}
	m.ask(sess, p, keeperBoxMark, marksBox{kind: keeperAskConfirm, npc: npc, opts: []int{what}},
		clipRunes(question, keeperQuestionMost), []string{keeperYes, keeperNo})
}

// keeperLower is a label as the middle of a question: "A Mastery Tome" is "a Mastery Tome", "The
// Ring ..." "the Ring ...".
func keeperLower(label string) string {
	for _, art := range []string{"A ", "The "} {
		if rest, ok := strings.CutPrefix(label, art); ok {
			return strings.ToLower(art) + rest
		}
	}
	return label
}

// keeperAbout is what a menu pick gives, said before it is asked to be bought: the ring's guise and
// how the ring is used, a rank's level, AC (gain, over the rank before), stats and resists, a tome's
// experience and who may read it.
func (m *HeirloomMarks) keeperAbout(row database.CharMarks, what, gain int) string {
	use := fmt.Sprintf("Used, the ring gives you its guise's look for %d minutes, whatever your class or level, once a minute; your factions stay your own. Changing its guise here is free.",
		int(ringLasts/time.Minute))
	switch what {
	case keeperRing:
		next := row.RingRank + 1
		if next == 1 {
			return fmt.Sprintf("The Ring of Guises (NO TRADE) comes with its first guise, %s; each rank after it unlocks another, %d in all. %s",
				m.guiseName(ringGuises[0]), len(ringGuises), use)
		}
		return fmt.Sprintf("Ring of Guises rank %d unlocks the guise of %s (%d of %d). %s", next, m.guiseName(ringGuises[next-1]), next, len(ringGuises), use)
	case keeperRank:
		next := row.HeirloomRank + 1
		ac := ""
		if gain > 0 {
			ac = fmt.Sprintf(" each piece of your heirloom armour gains %d AC,", gain)
		}
		return fmt.Sprintf("Heirloom Rank %d: your heirlooms grow with you up to level %d,%s each heirloom's stats go up to %d, and heirloom rings, bracelets, necklaces and belts give %d of each resist. Every character on your account shares the rank.",
			next, heirloomTopLevel+next, ac, heirloomStatRanks[next], heirloomResistRanks[next])
	case keeperTome:
		return fmt.Sprintf("A Mastery Tome: read at level 60, not while reliving, it gives %s experience, about 150 even-con level 60 kills. A boon or reward multiplies it and a debt takes its half; it is refused at the mastery cap.",
			commas(tomeXP))
	}
	return ""
}

// rankACGain is the AC rank adds to each heirloom armour piece of class over the rank before it, and
// the AC the rank gives in all (heirloomrankac's rows are totals, not steps).
func (m *HeirloomMarks) rankACGain(class, rank int) (gain, total int) {
	if m.heir == nil || rank <= 0 {
		return 0, 0
	}
	total = m.heir.rankACFor(class, rank)
	if rank == 1 {
		return total, total
	}
	return total - m.heir.rankACFor(class, rank-1), total
}

// keeperRankQuestion asks before a rank is bought, with what it gives: the heirlooms' top level, the AC
// it adds to each armour piece, the top of each stat and the resists (heirloomResistRoles). CLIENT's
// question holds keeperQuestionMost characters, held by a test.
func keeperRankQuestion(rank, gain, price, marks int) string {
	ac := ""
	if gain > 0 {
		ac = fmt.Sprintf("armour +%d AC each, ", gain)
	}
	return fmt.Sprintf("Heirloom Rank %d, to level %d: %sstats to %d, ring/wrist/neck/belt resists to %d. Spend %s of %s marks?",
		rank, heirloomTopLevel+rank, ac, heirloomStatRanks[rank], heirloomResistRanks[rank], commas(price), commas(marks))
}

// offer is what a menu answer buys for row now: its words, its price, or why not.
func (m *HeirloomMarks) offer(row database.CharMarks, what int) (string, int, string) {
	switch what {
	case keeperRing:
		if row.RingRank >= len(ringGuises) {
			return "", 0, keeperRingFull
		}
		next := row.RingRank + 1
		if next == 1 {
			return fmt.Sprintf("The Ring of Guises with the guise of %s", m.guiseName(ringGuises[0])), ringPrice(1), ""
		}
		return fmt.Sprintf("Rank %d of the Ring of Guises, the guise of %s", next, m.guiseName(ringGuises[next-1])), ringPrice(next), ""
	case keeperRank:
		if row.HeirloomRank >= HeirloomRankMost {
			return "", 0, keeperRankFull
		}
		next := row.HeirloomRank + 1
		return fmt.Sprintf("Heirloom Rank %d, your heirlooms to level %d", next, heirloomTopLevel+next), heirloomRankPrices[next-1], ""
	case keeperTome:
		return "A Mastery Tome", tomePrice, ""
	}
	return "", 0, keeperTrouble
}

// buy is a purchase confirmed: the marks taken and the thing given, or nothing.
func (m *HeirloomMarks) buy(sess *session.Session, p *entity.Player, what int) {
	row, err := m.db.CharMarksOf(p.CharServerID)
	if err != nil {
		marksSay(sess, HeirloomKeeperName, keeperTrouble)
		return
	}
	label, price, why := m.offer(row, what)
	if why != "" {
		marksSay(sess, HeirloomKeeperName, why)
		return
	}
	// an item first finds room: the ring at rank 1, a tome
	var item *database.ItemPatternRecord
	if what == keeperTome || (what == keeperRing && row.RingRank == 0) {
		name := MasteryTomeName
		if what == keeperRing {
			name = RingOfGuisesName
		}
		id := m.recordNamed(name)
		if id == 0 {
			log.Printf("Marks: no record named %q", name)
			marksSay(sess, HeirloomKeeperName, keeperTrouble)
			return
		}
		rec, err := m.items.GetItemPattern(id)
		if err != nil || rec == nil {
			marksSay(sess, HeirloomKeeperName, keeperTrouble)
			return
		}
		item = rec
	}
	after, err := m.db.SpendMarks(p.CharServerID, price, label, func(c *database.CharMarks) error {
		switch what {
		case keeperRing:
			c.RingRank++
			if c.RingGuise == 0 || c.RingRank == 1 {
				c.RingGuise = ringGuises[0]
			}
		case keeperRank:
			c.HeirloomRank++
		}
		return nil
	}, m.now())
	if errors.Is(err, database.ErrNotEnoughMarks) {
		marksSay(sess, HeirloomKeeperName, fmt.Sprintf(keeperShort, commas(price), commas(after.Marks)))
		return
	}
	if err != nil {
		log.Printf("Marks: %s's purchase %q: %v", p.Name, label, err)
		marksSay(sess, HeirloomKeeperName, keeperTrouble)
		return
	}
	log.Printf("Marks: %s -%d source=spend ref=%q (%d left)", p.Name, price, label, after.Marks)
	if item != nil {
		if n, err := GiveItemNow(sess, m.gw, m.inv, *item, 1); err != nil || n < 1 {
			// the marks are spent: the ring is given again for nothing ("A new Ring of Guises"), a
			// tome is handed back as its marks
			log.Printf("Marks: %s's %q not given (%v): its pack", p.Name, item.ItemName, err)
			if what == keeperTome {
				m.db.SpendMarks(p.CharServerID, -tomePrice, "a tome not given: its marks back", nil, m.now())
			}
			marksSay(sess, HeirloomKeeperName, keeperPackFull)
			return
		}
	}
	if what == keeperRank {
		m.heir.ForgetRanks() // the account's other characters have it too
		m.heir.SetRank(p.CharServerID, after.HeirloomRank)
		if m.refresh != nil {
			go m.refresh(p) // the worn heirlooms' figures at once, as at a level up
		}
	}
	marksSay(sess, HeirloomKeeperName, keeperDone)
	SendClientMessage(sess, fmt.Sprintf("You spend %s Heirloom Marks: %s. %s left.", commas(price), label, commas(after.Marks)))
	if what == keeperRank {
		// what the rank did, said: two players read their heirlooms' "Level 1" (the level to wear
		// them) as the rank not taken (Heirloom petitions 2910/2911)
		gain, total := m.rankACGain(int(p.Class), after.HeirloomRank)
		SendClientMessage(sess, keeperRankWords(p.Level, after.HeirloomRank, gain, total))
	}
}

// keeperRankWords is what a rank just bought does for a character of level: the AC each armour piece
// gains over the rank before (gain) and has from the rank in all (total), the top of each stat, the
// resists, the level its heirlooms may grow to, that the rank is its account's, and when the item
// windows show it (the records are sent at a login: heirloom.go).
func keeperRankWords(level, rank, gain, total int) string {
	top := heirloomTopLevel + rank
	grow := fmt.Sprintf("Your heirlooms are now of level %d.", min(level, top))
	if level < top {
		grow = fmt.Sprintf("Your heirlooms grow with you up to level %d.", top)
	}
	words := fmt.Sprintf("Each heirloom's stats go up to %d, and heirloom rings, bracelets, necklaces and belts give %d of each resist. %s "+
		"Every character on your account has this rank.", heirloomStatRanks[rank], heirloomResistRanks[rank], grow)
	if gain > 0 {
		ac := fmt.Sprintf("Each piece of your heirloom armour gains %d AC now", gain)
		if total != gain {
			ac += fmt.Sprintf(" (%d from your rank in all)", total)
		}
		words = ac + ". " + words
	}
	return words + " Your item windows show it from your next login; the Level 1 on an heirloom is the level to wear it."
}

// giveRing gives a character of rank 1 or more that holds no ring a new one.
func (m *HeirloomMarks) giveRing(sess *session.Session, p *entity.Player) {
	id := m.recordNamed(RingOfGuisesName)
	if id == 0 || m.holds(p.CharServerID, id) {
		return
	}
	rec, err := m.items.GetItemPattern(id)
	if err != nil || rec == nil {
		marksSay(sess, HeirloomKeeperName, keeperTrouble)
		return
	}
	if n, err := GiveItemNow(sess, m.gw, m.inv, *rec, 1); err != nil || n < 1 {
		marksSay(sess, HeirloomKeeperName, keeperPackFull)
		return
	}
	marksSay(sess, HeirloomKeeperName, keeperDone)
}

// holds is whether a character carries a record anywhere it keeps items.
func (m *HeirloomMarks) holds(serverID uint32, id int) bool {
	if id == 0 || m.inv == nil {
		return false
	}
	items, err := m.inv.GetCharacterItems(serverID)
	if err != nil {
		return true // not known: offer nothing free
	}
	for _, it := range items {
		if it.Pattern.PatternID == id {
			return true
		}
	}
	return false
}

// askGuise asks which unlocked guise the ring wears.
func (m *HeirloomMarks) askGuise(sess *session.Session, p *entity.Player, npc entity.EntityID, page int) {
	row, err := m.db.CharMarksOf(p.CharServerID)
	if err != nil || row.RingRank == 0 {
		marksSay(sess, HeirloomKeeperName, keeperNoRing)
		return
	}
	unlocked := ringGuises[:min(row.RingRank, len(ringGuises))]
	// the newest guise first; a list longer than the client's box is paged with "More..." and
	// "Back" (navPage), so every unlocked guise can be picked (Heirloom petition 4479: past six,
	// the oldest were left off)
	newest := make([]int, 0, len(unlocked))
	for i := len(unlocked) - 1; i >= 0; i-- {
		newest = append(newest, unlocked[i])
	}
	from, to, more, back := navPage(len(newest), page, dialogRoom(sess))
	var opts []int
	var labels []string
	for _, id := range newest[from:to] {
		opts = append(opts, id)
		labels = append(labels, m.guiseName(id))
	}
	if more {
		opts, labels = append(opts, guiseMore), append(labels, "More...")
	}
	if back {
		opts, labels = append(opts, guiseBack), append(labels, "Back")
	}
	m.ask(sess, p, keeperBoxMark, marksBox{kind: keeperAskGuise, npc: npc, opts: opts, page: page}, keeperAskGuises, labels)
}

// guiseMore and guiseBack are the guise box's "More..." and "Back" (a guise is a spell id, never
// below 1).
const (
	guiseMore = -1
	guiseBack = -2
)

// setGuise sets the ring's guise, when unlocked.
func (m *HeirloomMarks) setGuise(sess *session.Session, p *entity.Player, spell int) {
	if !m.guiseUnlocked(p.CharServerID, spell) {
		return
	}
	if _, err := m.db.SpendMarks(p.CharServerID, 0, "", func(c *database.CharMarks) error {
		c.RingGuise = spell
		return nil
	}, m.now()); err != nil {
		marksSay(sess, HeirloomKeeperName, keeperTrouble)
		return
	}
	marksSay(sess, HeirloomKeeperName, fmt.Sprintf(keeperGuiseSet, m.guiseName(spell)))
}

// guiseUnlocked is whether a character's ring rank has unlocked a guise.
func (m *HeirloomMarks) guiseUnlocked(serverID uint32, spell int) bool {
	row, err := m.db.CharMarksOf(serverID)
	if err != nil {
		return false
	}
	for i := 0; i < min(row.RingRank, len(ringGuises)); i++ {
		if ringGuises[i] == spell {
			return true
		}
	}
	return false
}

// IsRingOfGuises and IsMasteryTome are the two records' items.
func IsRingOfGuises(p *database.ItemPatternRecord) bool {
	return p != nil && strings.EqualFold(strings.TrimSpace(p.ItemName), RingOfGuisesName)
}

func IsMasteryTome(p *database.ItemPatternRecord) bool {
	return p != nil && strings.EqualFold(strings.TrimSpace(p.ItemName), MasteryTomeName)
}

// ringCast is the ring's use: the guise picked as a cast of its spell, an item's (no power, no
// lockout, any class and level), lasting ringLasts, factionless (entity's CastSpell.Factionless:
// no standing reads it, jibrish, 2026-12-07: "inform them they are factionless on the ring of
// guises"); ok false with the line to say.
func (m *HeirloomMarks) ringCast(p *entity.Player) (entity.CastSpell, string) {
	if m == nil || !HeirloomMarksOn() {
		return entity.CastSpell{}, marksOffLine
	}
	row, err := m.db.CharMarksOf(p.CharServerID)
	if err == nil && row.RingRank > 0 && row.RingGuise == 0 {
		// a rank its account's (database.accountRingRank) and no guise of its own picked yet:
		// the first, as a first purchase gives
		row.RingGuise = ringGuises[0]
	}
	if err != nil || row.RingRank == 0 || row.RingGuise == 0 || !m.guiseUnlocked(p.CharServerID, row.RingGuise) {
		return entity.CastSpell{}, ringNoGuise
	}
	m.mu.Lock()
	last, used := m.ringAt[p.CharServerID]
	m.mu.Unlock()
	if used && m.now().Before(last.Add(ringRest)) {
		return entity.CastSpell{}, ringRests
	}
	sp, err := m.spells.SpellPattern(row.RingGuise)
	if err != nil || sp == nil {
		return entity.CastSpell{}, ringNoGuise
	}
	fx, _, err := m.spells.SpellEffectRow(row.RingGuise)
	if err != nil {
		return entity.CastSpell{}, ringNoGuise
	}
	spell := castSpellRow(&database.CharSpellEntry{Pattern: *sp}, fx)
	spell.PowerCost, spell.ItemCast = 0, true
	spell.Def.Duration = ringLasts
	return spell.Factionless(), ""
}

// ringUsed notes a use, for its rest.
func (m *HeirloomMarks) ringUsed(serverID uint32) {
	m.mu.Lock()
	m.ringAt[serverID] = m.now()
	m.mu.Unlock()
}

// tomeRefusal is why p may not read a tome, "" when it may.
func tomeRefusal(p *entity.Player, mastery entity.Mastery) string {
	switch {
	case p.Reliving():
		return tomeReliving
	case p.Level < entity.MaxLevel:
		return tomeNot60
	case mastery.Points+mastery.Spent >= entity.MasteryCap:
		return tomeCapped
	}
	return ""
}

// useRing is the Ring of Guises' Use (equip.go).
func (h *EquipHandler) useRing(sess *session.Session, player *entity.Player, target uint32) {
	spell, why := h.marks.ringCast(player)
	if why != "" {
		SendErrorMessage(sess, why)
		return
	}
	if h.gameWorld != nil && h.gameWorld.StartCast(sess, spell, target, time.Now()) {
		h.marks.ringUsed(player.CharServerID)
		log.Printf("Marks: %s uses the Ring of Guises: %q", player.Name, spell.Name)
	}
}

// useTome is a Mastery Tome's Use (equip.go): its experience, one off the stack.
func (h *EquipHandler) useTome(sess *session.Session, player *entity.Player, idx int, row *database.CharInventoryEntry) {
	if h.marks == nil || !HeirloomMarksOn() || h.gameWorld == nil {
		SendErrorMessage(sess, marksOffLine)
		return
	}
	m, _ := h.gameWorld.MasteryOf(player.ServerID)
	if why := tomeRefusal(player, m); why != "" {
		SendErrorMessage(sess, why)
		return
	}
	if err := h.takeOne(sess, player, idx, row); err != nil {
		log.Printf("Marks: %s's tome: %v", player.Name, err)
		return
	}
	queueReliable(sess, protocol.OpcodeRemoveInvItem, removeInvItemPayload(idx, 0, 1))
	log.Printf("Marks: %s reads a Mastery Tome: %d experience", player.Name, tomeXP)
	h.gameWorld.AwardXP(sess, player, tomeXP)
}
