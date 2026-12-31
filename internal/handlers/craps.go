package handlers

import (
	"fmt"
	"log"
	"math/rand/v2"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/eqoa/server/internal/database"
	"github.com/eqoa/server/internal/economy"
	"github.com/eqoa/server/internal/entity"
	"github.com/eqoa/server/internal/session"
)

// craps.go — a craps table an NPC runs, at which the player rolls the dice
// (jibrish, 2026-12-31: "create a craps game in Muniels tea garden, players
// need to roll the dice, the house has an edge and it should be a slight net
// draw out of the economy without crazy insane payouts").
//
// Talked to, the dealer asks for a stake, then for a bet, and hands over the
// dice: every roll is the player's own press of "Roll the dice!", and those
// near see the throw. A line bet's first roll wins, loses or sets a point; the
// player then rolls until the point or a seven. The other bets are for the
// next roll alone. Each player rolls for himself, any number at one table.
//
// The bets and what they pay are the real game's (crapsBets), every one a
// little short of its odds: the house keeps 1.4% of a line bet and 5.6 to 16.7%
// of the others. The one bet of the real game that keeps the house nothing,
// the odds behind a line bet, is not taken. There is no pot. No roll pays more
// than the table's most_win, nor any table's more than database.CrapsMostWin.
//
// The house plays from a bank (table crapsbanks): stakes go in, payments come
// out, and a bet whose most it could not pay is not taken. However the dice
// fall, a table never gives out more than its bank over what it takes.
//
// Money (purse.go): under the purse's lock the stake is taken, the dice are
// thrown and what they pay is added; the purse and the bet still waiting are
// kept in one transaction (SaveCrapsRoll), and a roll that cannot be kept is
// no roll. A waiting bet is read from its row at every roll, so it outlives a
// logout and a restart and is never given back for walking off: a point set is
// the house's better half of a pass bet.
//
// The tables are table crapstables, read again within diceReadEvery. The
// dealer's questions go under crapsBoxMark. The words are ours.

const (
	crapsBoxMark = 0x4E000000
	// crapsAction is the shooter's movement at a roll: a body's throw.
	crapsAction = diceAction
)

// CrapsBet is a bet: what a roll does to it.
type CrapsBet struct {
	Key  string // as crapsrounds keeps it
	Name string
	Line bool // waits on a point; Pays is 2
	Odds string
	pays func(sum int) int // the next roll's, times the stake, the stake in it; not a Line's
}

func paysOn(times int, sums ...int) func(int) int {
	return func(sum int) int {
		for _, s := range sums {
			if s == sum {
				return times
			}
		}
		return 0
	}
}

// crapsBets are the bets, as they are offered. The figures in Odds are to one,
// the table's way; pays has the stake in it.
var crapsBets = []CrapsBet{
	{Key: "pass", Name: "Pass line", Line: true, Odds: "even money"},
	{Key: "dontpass", Name: "Don't pass", Line: true, Odds: "even money"},
	{Key: "field", Name: "Field", Odds: "2 or 12 double", pays: func(sum int) int {
		switch sum {
		case 2, 12:
			return 3
		case 3, 4, 9, 10, 11:
			return 2
		}
		return 0
	}},
	{Key: "seven", Name: "Any seven", Odds: "4 to 1", pays: paysOn(5, 7)},
	{Key: "craps", Name: "Any craps (2, 3, 12)", Odds: "7 to 1", pays: paysOn(8, 2, 3, 12)},
	{Key: "eleven", Name: "Eleven", Odds: "15 to 1", pays: paysOn(16, 11)},
	{Key: "two", Name: "Snake eyes (2)", Odds: "30 to 1", pays: paysOn(31, 2)},
	{Key: "twelve", Name: "Boxcars (12)", Odds: "30 to 1", pays: paysOn(31, 12)},
}

func crapsBetOf(key string) *CrapsBet {
	for i := range crapsBets {
		if crapsBets[i].Key == key {
			return &crapsBets[i]
		}
	}
	return nil
}

// Most is the most the bet pays, times the stake, the stake in it.
func (b *CrapsBet) Most() int {
	if b.Line {
		return 2
	}
	most := 0
	for sum := 2; sum <= 12; sum++ {
		most = max(most, b.pays(sum))
	}
	return most
}

// Roll is what a roll of sum does to the bet at a point (0: none set): what it
// pays times the stake, the stake in it (1: the stake back), and the point it
// waits on after, 0 when it is over.
func (b *CrapsBet) Roll(point, sum int) (pays, next int) {
	if !b.Line {
		return b.pays(sum), 0
	}
	pass := b.Key == "pass"
	win := func(shooter bool) (int, int) {
		if shooter == pass {
			return 2, 0
		}
		return 0, 0
	}
	if point == 0 {
		switch sum {
		case 7, 11:
			return win(true)
		case 2, 3:
			return win(false)
		case 12: // the bar: a don't pass bet wins nothing on it
			if pass {
				return 0, 0
			}
			return 1, 0
		}
		return 0, sum
	}
	switch sum {
	case point:
		return win(true)
	case 7:
		return win(false)
	}
	return 0, point
}

// IsCrapsBox reports a box a craps table asked.
func IsCrapsBox(id uint32) bool { return id&0xFF000000 == crapsBoxMark }

const (
	crapsDoLeave = iota
	crapsDoStake
	crapsDoStakes // back to the stakes
	crapsDoBet    // a bet chosen: the dice are handed over
	crapsDoBets   // back to the bets
	crapsDoRoll
	crapsDoRules
	crapsDoPage
)

type crapsPick struct {
	do   int
	n    int // a stake, or a page
	bet  *CrapsBet
	text string
}

// crapsAsk is a character's question from a dealer.
type crapsAsk struct {
	box   uint32
	sess  *session.Session
	npc   entity.EntityID
	table string // its key in Craps.tables
	stake int
	bet   *CrapsBet
	picks []crapsPick
}

// Craps runs the tables.
type Craps struct {
	db    *database.SQLiteDB
	gw    *entity.World
	now   func() time.Time
	die   func() int // 1 to 6
	after func(time.Duration, func())

	bankMu sync.Mutex // a roll and its table's bank, taken after the purse's lock
	rowsMu sync.Mutex // a read of the rows, taken before mu: an older one never lands on a newer

	mu      sync.Mutex
	seq     uint32
	asked   map[uint32]*crapsAsk // by the character's serverid
	rolling map[uint32]bool      // a roll not told yet
	told    map[uint32]time.Time
	tables  map[string]*database.CrapsTable // by NPC name, lower case
	readAt  time.Time
	wrong   string
	criedAt map[string]time.Time
	movedAt map[uint32]time.Time
	shown   string // the tables as the clients that draw the dice were last told
}

var crapsGames atomic.Pointer[Craps]

// CrapsGames is the running tables, or nil.
func CrapsGames() *Craps { return crapsGames.Load() }

// NewCraps reads the tables.
func NewCraps(db *database.SQLiteDB, gw *entity.World) *Craps {
	c := &Craps{db: db, gw: gw, now: time.Now,
		die:   func() int { return 1 + rand.IntN(6) },
		after: func(wait time.Duration, f func()) { time.AfterFunc(wait, f) },
		asked: map[uint32]*crapsAsk{}, rolling: map[uint32]bool{}, told: map[uint32]time.Time{},
		tables: map[string]*database.CrapsTable{}, criedAt: map[string]time.Time{}, movedAt: map[uint32]time.Time{}}
	c.Refresh()
	if gw != nil {
		gw.OnPlayerLeaving(func(p *entity.Player) {
			c.mu.Lock()
			delete(c.asked, p.CharServerID)
			delete(c.movedAt, p.CharServerID)
			c.mu.Unlock()
		})
	}
	return c
}

// Start makes them the running tables.
func (c *Craps) Start() { crapsGames.Store(c) }

// Refresh reads the tables.
func (c *Craps) Refresh() {
	if c == nil {
		return
	}
	c.rowsMu.Lock()
	defer c.rowsMu.Unlock()
	defer c.tellTables()
	tables, wrong, err := c.db.CrapsTables()
	c.mu.Lock()
	defer c.mu.Unlock()
	c.readAt = c.now()
	if err != nil {
		log.Printf("Craps: %v", err)
		return
	}
	if w := strings.Join(wrong, "; "); w != c.wrong {
		c.wrong = w
		if w != "" {
			log.Printf("Craps: left out: %s", w)
		}
	}
	c.tables = map[string]*database.CrapsTable{}
	for i := range tables {
		c.tables[diceKey(tables[i].NPC)] = &tables[i]
	}
}

// table is the table the NPC of a name runs, nil for none.
func (c *Craps) table(npc string) *database.CrapsTable {
	c.mu.Lock()
	old := c.now().Sub(c.readAt) >= diceReadEvery
	c.mu.Unlock()
	if old {
		c.Refresh()
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.tables[diceKey(npc)]
}

// --- talking and answering ---

// Talk is a talk to npc: his table when he runs one, else false.
func (c *Craps) Talk(sess *session.Session, p *entity.Player, npc *entity.NPC) bool {
	if c == nil || sess == nil || p == nil || npc == nil || npc.Dead {
		return false
	}
	t := c.table(npc.Name)
	if t == nil {
		return false
	}
	forgetDialogs(p)
	now := c.now()
	c.mu.Lock()
	rolling := c.rolling[p.CharServerID]
	c.mu.Unlock()
	if rolling {
		return true // the dice are in the air: the box comes with the roll
	}
	a := &crapsAsk{sess: sess, npc: npc.ServerID, table: diceKey(t.NPC)}
	round, err := c.db.CrapsRoundOf(p.CharServerID)
	if err != nil {
		log.Printf("Craps: %s: %v", p.Name, err)
		c.say(sess, t, "The dice have gone missing. Give me a moment.")
		return true
	}
	if round != nil {
		if why := database.CrapsRoundProblem(round.Bet, round.Stake, round.Point); why != "" {
			log.Printf("Craps: %s's bet on the table is none of ours: %s", p.Name, why)
			c.say(sess, t, "Something is wrong with the bet you left here. Please ask a GM to look at it.")
			return true
		}
		// a bet left on the table is played out, the table shut or not
		c.askPoint(sess, p, a, round, "Your bet is still on the table.")
		return true
	}
	if !t.Open {
		c.say(sess, t, "The table is closed. Have some tea, and come back later.")
		return true
	}
	c.mu.Lock()
	at, known := c.told[p.CharServerID]
	known = known && now.Sub(at) < diceTellAgain
	c.told[p.CharServerID] = now
	c.mu.Unlock()
	if !known {
		c.rules(sess, t)
	}
	c.askStake(sess, p, t, a, "")
	return true
}

func (c *Craps) say(sess *session.Session, t *database.CrapsTable, line string) {
	for _, part := range splitSay(t.NPC+": "+line, questBoxChars) {
		SendDialogueBox(sess, 0, part)
	}
}

// rules are what a player who has not heard them is told.
func (c *Craps) rules(sess *session.Session, t *database.CrapsTable) {
	c.say(sess, t, "Welcome to the craps table! You roll, two dice. Pass line: 7 or 11 on the first roll wins, 2, 3 or 12 loses. Any other number is your point.")
	c.say(sess, t, "Then roll on. Hit your point before a 7 and you win. Roll a 7 first and you lose. Don't pass is the other way round, and a first roll of 12 gives you your stake back.")
	c.say(sess, t, "The other bets are for one roll only. A line bet stays on the table until it is settled, even if you leave.")
}

// ask opens the next question. a is kept as the character's.
func (c *Craps) ask(sess *session.Session, p *entity.Player, a *crapsAsk, question string) {
	labels := make([]string, len(a.picks))
	for i, k := range a.picks {
		labels[i] = clipRunes(k.text, questAnswerChars)
	}
	c.mu.Lock()
	c.seq++
	a.box = crapsBoxMark | (c.seq & 0xFFFFFF)
	c.asked[p.CharServerID] = a
	c.mu.Unlock()
	SendQuestPopupMulti(sess, a.box, clipRunes(question, questAskChars), labels)
}

// askStake asks for the stake: "Not today" first (a player pressing through
// boxes stakes nothing), then the stakes the purse holds.
func (c *Craps) askStake(sess *session.Session, p *entity.Player, t *database.CrapsTable, a *crapsAsk, before string) {
	purse, bank := heldPurse(c.gw, p), c.bank(t)
	a.stake, a.bet = 0, nil
	if bank < t.Stakes[0] {
		c.say(sess, t, strings.TrimSpace(before+" The house has no tunar left to play with. The table is closed until its bank is filled again."))
		return
	}
	picks := []crapsPick{{do: crapsDoLeave, text: "Not today."}}
	for _, s := range t.Stakes {
		if s <= purse && s <= bank { // the bank covers an even bet on it
			picks = append(picks, crapsPick{do: crapsDoStake, n: s, text: tunarText(s)})
		}
	}
	if len(picks) == 1 {
		c.say(sess, t, strings.TrimSpace(before+fmt.Sprintf(" Your purse does not hold %s, the smallest stake here.", tunarText(t.Stakes[0]))))
		return
	}
	room := dialogRoom(sess)
	if len(picks) > room { // the smallest stakes are left out
		picks = append(picks[:1:1], picks[len(picks)-room+1:]...)
	}
	if len(picks) < room {
		picks = append(picks, crapsPick{do: crapsDoRules, text: "How is it played?"})
	}
	a.picks = picks
	c.ask(sess, p, a, strings.TrimSpace(before+fmt.Sprintf(" Your stake? You carry %s.", tunarText(purse))))
}

// bank is what t's house has left to lose.
func (c *Craps) bank(t *database.CrapsTable) int {
	n, err := c.db.CrapsBank(diceKey(t.NPC), t.Bank)
	if err != nil {
		log.Printf("Craps: %v", err)
	}
	return n
}

// covers is whether a bank pays the bet's most at a stake, the stake itself in
// the bank by then.
func (b *CrapsBet) covers(bank, stake int) bool { return (b.Most()-1)*stake <= bank }

// crapsOffers is whether t takes the bet at a stake: one of its stakes, and no more
// paid than its most.
func crapsOffers(t *database.CrapsTable, b *CrapsBet, stake int) bool {
	for _, s := range t.Stakes {
		if s == stake {
			return b.Most()*stake <= t.MostWin
		}
	}
	return false
}

// askBet asks for the bet at the stake chosen.
func (c *Craps) askBet(sess *session.Session, p *entity.Player, t *database.CrapsTable, a *crapsAsk, page int) {
	var all []crapsPick
	bank := c.bank(t)
	for i := range crapsBets {
		b := &crapsBets[i]
		if crapsOffers(t, b, a.stake) && b.covers(bank, a.stake) {
			all = append(all, crapsPick{do: crapsDoBet, bet: b, text: fmt.Sprintf("%s: %s, pays %s", b.Name, b.Odds, num(b.Most()*a.stake))})
		}
	}
	if len(all) == 0 {
		c.askStake(sess, p, t, a, "The house cannot cover that stake now.")
		return
	}
	all = append(all, crapsPick{do: crapsDoStakes, text: "Another stake."})
	if room := dialogRoom(sess); len(all) <= room {
		a.picks = all
	} else {
		from, to, more, back := navPage(len(all), page, room)
		a.picks = append([]crapsPick(nil), all[from:to]...)
		if more {
			a.picks = append(a.picks, crapsPick{do: crapsDoPage, n: page + 1, text: "More..."})
		}
		if back {
			a.picks = append(a.picks, crapsPick{do: crapsDoPage, n: page - 1, text: "Back"})
		}
	}
	c.ask(sess, p, a, fmt.Sprintf("Place your bet. Stake %s, purse %s. Pays count your stake.", num(a.stake), num(heldPurse(c.gw, p))))
}

// askRoll hands the dice over for a.bet at a.stake, or asks for another stake
// where the table no longer takes it or the purse no longer holds it.
func (c *Craps) askRoll(sess *session.Session, p *entity.Player, t *database.CrapsTable, a *crapsAsk, before string) {
	purse := heldPurse(c.gw, p)
	if !t.Open {
		c.say(sess, t, strings.TrimSpace(before+" The table is closing. Thank you for playing!"))
		return
	}
	if a.bet == nil || !crapsOffers(t, a.bet, a.stake) || purse < a.stake {
		c.askStake(sess, p, t, a, before)
		return
	}
	if !a.bet.covers(c.bank(t), a.stake) {
		c.askStake(sess, p, t, a, strings.TrimSpace(before+" The house cannot cover that bet now."))
		return
	}
	a.picks = []crapsPick{
		{do: crapsDoRoll, bet: a.bet, text: "Roll the dice!"},
		{do: crapsDoBets, text: "Another bet."},
		{do: crapsDoStakes, text: "Another stake."},
		{do: crapsDoLeave, text: "I am done."},
	}
	c.ask(sess, p, a, strings.TrimSpace(before+fmt.Sprintf(" %s, stake %s. Purse %s.", a.bet.Name, num(a.stake), num(purse))))
}

// askPoint hands the dice over for a bet waiting on its point.
func (c *Craps) askPoint(sess *session.Session, p *entity.Player, a *crapsAsk, r *database.CrapsRound, before string) {
	a.bet, a.stake = crapsBetOf(r.Bet), r.Stake
	a.picks = []crapsPick{
		{do: crapsDoRoll, bet: a.bet, text: "Roll the dice!"},
		{do: crapsDoLeave, text: "Leave my bet, I will be back."},
	}
	name, wants := r.Bet, ""
	if a.bet != nil {
		name = a.bet.Name
		wants = fmt.Sprintf("%d wins, 7 loses", r.Point)
		if a.bet.Key == "dontpass" {
			wants = fmt.Sprintf("7 wins, %d loses", r.Point)
		}
	}
	c.ask(sess, p, a, fmt.Sprintf("%s The point is %d: %s. %s, stake %s.", before, r.Point, wants, name, num(r.Stake)))
}

// near is whether p stands within diceReach of the dealer, in his world.
func (c *Craps) near(p *entity.Player, id entity.EntityID) bool {
	world, x, _, z, ok := c.gw.NPCSpot(id)
	return ok && c.gw.NPCStands(id) && world == p.World && (x-p.X)*(x-p.X)+(z-p.Z)*(z-p.Z) <= diceReach*diceReach
}

// closedLine is what a player hears whose dealer was sent away.
func (c *Craps) closedLine(p *entity.Player) string {
	line := "The craps table has closed."
	if r, err := c.db.CrapsRoundOf(p.CharServerID); err == nil && r != nil {
		line += fmt.Sprintf(" Your bet of %s is kept until it opens again.", tunarText(r.Stake))
	}
	return line
}

// Answer is an answer to a dealer's box: true when the box was one.
func (c *Craps) Answer(sess *session.Session, p *entity.Player, box uint32, option byte) bool {
	if !IsCrapsBox(box) {
		return false
	}
	if c == nil || p == nil || option == 255 {
		return true // a close is not the last word (interact.go)
	}
	c.mu.Lock()
	a := c.asked[p.CharServerID]
	if a == nil || a.box != box || a.sess != sess || int(option) >= len(a.picks) {
		c.mu.Unlock()
		return true
	}
	delete(c.asked, p.CharServerID) // one answer to one box
	c.mu.Unlock()
	t := c.table(a.table)
	if t == nil || p.IsDead() {
		return true
	}
	if !c.gw.NPCStands(a.npc) { // sent away (his season turned off) with the box up
		SendColoredChat(sess, c.closedLine(p), 255, 63, 63)
		return true
	}
	if !c.near(p, a.npc) {
		SendColoredChat(sess, talkOutOfReachLine, 255, 63, 63)
		return true
	}
	k := a.picks[option]
	if !t.Open && k.do != crapsDoRoll && k.do != crapsDoLeave {
		c.say(sess, t, "The table is closing. Thank you for playing!")
		return true
	}
	switch k.do {
	case crapsDoStake:
		a.stake = k.n
		c.askBet(sess, p, t, a, 0)
	case crapsDoStakes:
		c.askStake(sess, p, t, a, "")
	case crapsDoRules:
		c.rules(sess, t)
		c.askStake(sess, p, t, a, "")
	case crapsDoBets:
		c.askBet(sess, p, t, a, 0)
	case crapsDoPage:
		c.askBet(sess, p, t, a, k.n)
	case crapsDoBet:
		a.bet = k.bet
		c.askRoll(sess, p, t, a, "The dice are yours.")
	case crapsDoRoll:
		c.play(sess, p, t, a)
	}
	return true
}

// --- a roll ---

// crapsRoll is one roll and what came of it.
type crapsRoll struct {
	bet      *CrapsBet
	stake    int
	point    int // before it, 0 none
	d1, d2   int
	pays     int                  // tunar, the stake in it
	waits    *database.CrapsRound // the bet after it, nil when it is over
	purse    int
	broke    bool // a new bet the bank does not cover
	shutDown bool // a new bet the table does not take
}

func (r *crapsRoll) sum() int { return r.d1 + r.d2 }

// roll takes the stake of a new bet, or none for a bet that waits on its
// point, throws, pays and keeps it all: false with nothing changed when the
// purse does not hold the stake, the table does not take the bet, or it could
// not be kept.
func (c *Craps) roll(p *entity.Player, t *database.CrapsTable, bet *CrapsBet, stake int) (crapsRoll, bool) {
	defer lockPurse(p.CharServerID)()
	c.bankMu.Lock()
	defer c.bankMu.Unlock()
	r := crapsRoll{bet: bet, stake: stake}
	if c.gw != nil && !c.gw.IsLivePlayer(p) {
		return r, false // gone from the world: its row may be another's to write by now
	}
	round, err := c.db.CrapsRoundOf(p.CharServerID)
	if err != nil {
		log.Printf("Craps: %s: %v", p.Name, err)
		return r, false
	}
	house, full, takes := diceKey(t.NPC), t.Bank, 0
	if round != nil && diceKey(round.NPC) != house { // a bet left on another's table is that one's to pay
		house = diceKey(round.NPC)
		if other := c.table(house); other != nil {
			full = other.Bank
		}
	}
	bank, err := c.db.CrapsBank(house, full)
	if err != nil {
		log.Printf("Craps: %v", err)
		return r, false
	}
	if round != nil { // the bet on the table, whatever was asked
		r.bet, r.stake, r.point = crapsBetOf(round.Bet), round.Stake, round.Point
		if why := database.CrapsRoundProblem(round.Bet, round.Stake, round.Point); why != "" {
			log.Printf("Craps: %s's bet on the table is none of ours: %s", p.Name, why)
			return r, false
		}
	} else {
		if bet == nil || !t.Open || !crapsOffers(t, bet, stake) {
			r.shutDown = true
			return r, false
		}
		if !bet.covers(bank, stake) {
			r.broke = true
			return r, false
		}
		takes = stake
	}
	purse, ok := changePurse(c.gw, p, -takes) // false too for a character come back as another Player
	if !ok {
		return r, false
	}
	r.d1, r.d2 = c.die(), c.die()
	times, next := r.bet.Roll(r.point, r.sum())
	r.pays = times * r.stake
	if next != 0 {
		r.waits = &database.CrapsRound{NPC: house, Bet: r.bet.Key, Stake: r.stake, Point: next}
	}
	bank += takes - r.pays
	if round != nil {
		bank += r.bet.Most() * r.stake // what was set aside for it
	}
	if r.waits != nil {
		bank -= r.bet.Most() * r.stake
	}
	bank = min(bank, full)
	if r.pays > 0 {
		if purse, ok = changePurse(c.gw, p, r.pays); !ok {
			return r, false // come back as another Player since: nothing was kept
		}
	}
	if round == nil || r.waits == nil { // a roll that decides nothing changes nothing
		if err := c.db.SaveCrapsRoll(p.CharServerID, purse, house, bank, r.waits, c.now()); err != nil {
			log.Printf("Craps: keeping %s's roll: %v", p.Name, err)
			changePurse(c.gw, p, takes-r.pays)
			return r, false
		}
	}
	if takes > 0 {
		economy.Spent(economy.CrapsStake, p.CharServerID, p.Name, takes)
	}
	if r.pays > 0 {
		economy.Made(economy.CrapsWin, p.CharServerID, p.Name, r.pays)
	}
	r.purse = purse
	return r, true
}

// play is "Roll the dice!": the roll, and diceSuspense later what it was and
// the next question.
func (c *Craps) play(sess *session.Session, p *entity.Player, t *database.CrapsTable, a *crapsAsk) {
	char := p.CharServerID
	c.mu.Lock()
	if c.rolling[char] {
		c.mu.Unlock()
		return
	}
	c.rolling[char] = true
	c.mu.Unlock()
	r, ok := c.roll(p, t, a.bet, a.stake)
	if !ok {
		c.mu.Lock()
		delete(c.rolling, char)
		c.mu.Unlock()
		switch {
		case r.broke:
			c.askStake(sess, p, t, a, "The house cannot cover that bet now.")
		case r.shutDown && t.Open:
			c.askStake(sess, p, t, a, "That bet is no longer taken.")
		case r.shutDown:
			c.say(sess, t, "The table is closing. Thank you for playing!")
		case r.point == 0 && heldPurse(c.gw, p) < a.stake:
			c.askStake(sess, p, t, a, "Your purse is too light for that.")
		default:
			c.say(sess, t, "No roll! The dice left the table. Your bet stands as it was. Speak to me again.")
		}
		return
	}
	log.Printf("Craps: %s rolls %d+%d at %s's: %s, stake %d, point %d, paid %d (purse %d)", p.Name, r.d1, r.d2, t.NPC, r.bet.Key, r.stake, r.point, r.pays, r.purse)
	c.mu.Lock()
	now := c.now()
	move := now.Sub(c.movedAt[char]) >= diceMoveEvery
	if move {
		c.movedAt[char] = now
	}
	c.mu.Unlock()
	if move {
		c.gw.ShowEmote(sess, crapsAction)
	}
	c.show(p, t, a.npc, &r)
	c.after(crapsSuspense(sess, t), func() {
		c.mu.Lock()
		delete(c.rolling, char)
		c.mu.Unlock()
		c.tell(sess, p, a, r)
	})
}

// crapsCall is what a dealer calls a roll.
func crapsCall(r *crapsRoll) string {
	s := fmt.Sprintf("%d and %d: %d", r.d1, r.d2, r.sum())
	switch {
	case r.sum() == 2:
		return s + ", snake eyes!"
	case r.sum() == 12:
		return s + ", boxcars!"
	case r.sum() == 11:
		return s + ", yo-leven!"
	case r.sum() == 7 && r.point != 0:
		return s + ", seven out!"
	case r.d1 == r.d2:
		return s + ", the hard way!"
	}
	return s + "!"
}

// tell is a roll told: the purse, what it did, the next question, and what
// everyone near hears of it.
func (c *Craps) tell(sess *session.Session, p *entity.Player, a *crapsAsk, r crapsRoll) {
	if c.gw.SessionPlayer(sess) != p || !c.gw.IsLivePlayer(p) {
		return
	}
	sendPurse(sess, c.gw, p)
	t := c.table(a.table)
	if t == nil {
		return // the table is gone; a waiting bet waits for it
	}
	call := crapsCall(&r)
	a.bet, a.stake = r.bet, r.stake
	switch {
	case r.waits != nil:
		c.askPoint(sess, p, a, r.waits, call)
	case r.pays > r.stake:
		c.askRoll(sess, p, t, a, fmt.Sprintf("%s You win %s!", call, num(r.pays-r.stake)))
	case r.pays == r.stake:
		c.askRoll(sess, p, t, a, call+" Your stake comes back.")
	default:
		c.askRoll(sess, p, t, a, call+" You lose.")
	}
	c.cry(p, a, r)
}

// cry is what the dealer calls out of a big win.
func (c *Craps) cry(p *entity.Player, a *crapsAsk, r crapsRoll) {
	won := r.pays - r.stake
	if won <= 0 || won < diceCryWin && r.pays < diceCryTimes*r.stake {
		return
	}
	c.mu.Lock()
	now := c.now()
	if at, ok := c.criedAt[a.table]; ok && now.Sub(at) < diceCryEvery {
		c.mu.Unlock()
		return
	}
	c.criedAt[a.table] = now
	c.mu.Unlock()
	c.gw.NPCSays(a.npc, fmt.Sprintf("%s %s wins %s! Who rolls next?", crapsCall(&r), p.Name, tunarText(won)))
}
