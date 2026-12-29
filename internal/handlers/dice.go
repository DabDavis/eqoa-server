package handlers

import (
	"fmt"
	"log"
	"math"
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

// dice.go — a game of dice an NPC runs at his table (the owner, 2026-12-29:
// "a small casino npc with a table that lets you roll and you have to guess
// what it will be and the less the odds the better ... the payout. like below
// 33, below 5, above 95 ... it can't be too easy, but should want players to
// come back. its a money sink").
//
// Talked to, he asks for a stake, then for a guess at a throw of 1 to 100, and
// the box that tells the throw asks for the next guess, the last one first: a
// press a throw. What a guess pays goes by how few throws win it, and every one
// pays back a little less than it costs over many throws. Of each stake a share
// goes into his pot; a throw of 100, whatever was guessed, is thrown again for
// the pot, and a second 100 wins it, up to so many times the stake: even the
// best guess at the fullest pot costs more than it pays (DiceTableProblem).
//
// The games, their stakes, guesses and pots are tables dicetables and dicepots
// (database/dicetables.go), read again within diceReadEvery, so a GM's change
// is played at once. An NPC with no row has no game. The lines he calls out are
// npcdialog's ambient ones (entity/ambient.go), "{pot}" in them his pot.
//
// Money (purse.go): under the purse's lock the stake is taken first, then the
// dice are thrown, then what they pay is added, and the purse is saved once. A
// purse that no longer holds the stake throws nothing. The client is told its
// purse with the throw, diceSuspense later, so it cannot see the end coming.
// His questions go under diceBoxMark and are answered only within diceReach of
// him. The words are ours.

const (
	diceBoxMark = 0x4F000000
	diceReach   = 30
	// diceSuspense is the time from a guess to its throw.
	diceSuspense = 1200 * time.Millisecond
	// diceReadEvery is how old the games' rows may be.
	diceReadEvery = 15 * time.Second
	// diceSaveEvery is how often the pots are kept.
	diceSaveEvery = 10 * time.Second
	// diceTellAgain is how long after his rules a player is told them again.
	diceTellAgain = 12 * time.Hour
	// a win he calls out to everyone near: this many times the stake, or this
	// much, and not more often than diceCryEvery
	diceCryTimes = 10
	diceCryWin   = 1000
	diceCryEvery = 20 * time.Second
	// diceAction is his movement at a throw: a body's throw (VICSprite slot 36,
	// an alchemist's potion); one without it stands still. Every client near is
	// sent it, so not more often than diceMoveEvery.
	diceAction    = 36
	diceMoveEvery = 3 * time.Second
)

var diceGold = [3]byte{255, 215, 90}

// IsDiceBox reports a box a game of dice asked.
func IsDiceBox(id uint32) bool { return id&0xFF000000 == diceBoxMark }

// What an answer of his is.
type dicePick struct {
	do   int
	n    int              // a stake, or a page
	bet  database.DiceBet // diceDoThrow
	text string
}

const (
	diceDoLeave = iota
	diceDoStake
	diceDoThrow
	diceDoStakes // back to the stakes
	diceDoRules
	diceDoPage
)

// diceAsk is a character's question from him.
type diceAsk struct {
	box   uint32
	sess  *session.Session
	npc   entity.EntityID
	game  string // its key in Dice.games
	stake int
	last  *database.DiceBet
	picks []dicePick
}

type dicePot struct {
	held   float64 // tunar
	saved  float64 // as the row was last written or read
	winner string  // who won it last, and what
	won    int
}

// Dice runs the games.
type Dice struct {
	db    *database.SQLiteDB
	inv   *database.InventoryStore
	gw    *entity.World
	now   func() time.Time
	throw func() int // 1 to database.DiceSides
	after func(time.Duration, func())

	rowsMu sync.Mutex // a read or a write of the rows, taken before mu

	mu      sync.Mutex
	seq     uint32
	asked   map[uint32]*diceAsk // by the character's serverid
	rolling map[uint32]bool     // a throw not told yet
	told    map[uint32]time.Time
	games   map[string]*database.DiceTable // by NPC name, lower case
	readAt  time.Time
	wrong   string
	pots    map[string]*dicePot
	criedAt map[string]time.Time
	movedAt map[string]time.Time
}

var diceGames atomic.Pointer[Dice]

// DiceGames is the running games, or nil.
func DiceGames() *Dice { return diceGames.Load() }

// NewDice reads the games.
func NewDice(db *database.SQLiteDB, inv *database.InventoryStore, gw *entity.World) *Dice {
	d := &Dice{db: db, inv: inv, gw: gw, now: time.Now,
		throw: func() int { return 1 + rand.IntN(database.DiceSides) },
		after: func(wait time.Duration, f func()) { time.AfterFunc(wait, f) },
		asked: map[uint32]*diceAsk{}, rolling: map[uint32]bool{}, told: map[uint32]time.Time{},
		games: map[string]*database.DiceTable{}, pots: map[string]*dicePot{}, criedAt: map[string]time.Time{}, movedAt: map[string]time.Time{}}
	d.Refresh()
	if gw != nil {
		gw.SetAmbientWords(d.words)
		gw.OnPlayerLeaving(func(p *entity.Player) {
			d.mu.Lock()
			delete(d.asked, p.CharServerID)
			d.mu.Unlock()
		})
	}
	return d
}

// Start makes them the running games and keeps their pots as they grow.
func (d *Dice) Start() {
	diceGames.Store(d)
	go func() {
		for range time.Tick(diceSaveEvery) {
			d.savePots()
		}
	}()
}

func diceKey(npc string) string { return strings.ToLower(strings.TrimSpace(npc)) }

// Refresh reads the games, and the pots a GM changed.
func (d *Dice) Refresh() {
	if d == nil {
		return
	}
	d.rowsMu.Lock()
	defer d.rowsMu.Unlock()
	games, wrong, err := d.db.DiceTables()
	pots, err2 := d.db.DicePots()
	if err != nil || err2 != nil {
		log.Printf("Dice: %v %v", err, err2)
		return
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	d.readAt = d.now()
	if w := strings.Join(wrong, "; "); w != d.wrong {
		d.wrong = w
		if w != "" {
			log.Printf("Dice: left out: %s", w)
		}
	}
	d.games = map[string]*database.DiceTable{}
	for i := range games {
		g := &games[i]
		key := diceKey(g.NPC)
		d.games[key] = g
		row, kept := pots[key]
		p := d.pots[key]
		switch {
		case p == nil && kept:
			d.pots[key] = &dicePot{held: row.Pot, saved: row.Pot, winner: row.Winner, won: row.Won}
		case p == nil:
			d.pots[key] = &dicePot{held: float64(g.PotSeed), saved: -1}
		case kept && math.Abs(row.Pot-p.saved) > 0.005: // a GM's change
			log.Printf("Dice: %s's pot is %.2f tunar now, a GM's (it held %.2f)", g.NPC, row.Pot, p.held)
			p.held, p.saved = row.Pot, row.Pot
		}
	}
}

// game is the game the NPC of a name runs, nil for none.
func (d *Dice) game(npc string) *database.DiceTable {
	d.mu.Lock()
	old := d.now().Sub(d.readAt) >= diceReadEvery
	d.mu.Unlock()
	if old {
		d.Refresh()
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.games[diceKey(npc)]
}

// savePots keeps every pot that changed.
func (d *Dice) savePots() {
	type one struct {
		key  string
		held float64
	}
	var todo []one
	d.mu.Lock()
	for k, p := range d.pots {
		if g := d.games[k]; g != nil && math.Abs(p.held-p.saved) > 0.005 {
			todo = append(todo, one{k, p.held})
		}
	}
	d.mu.Unlock()
	for _, t := range todo {
		d.savePot(t.key, database.DicePot{Pot: t.held})
	}
}

// savePot writes one: what it holds and, with a winner, who won it.
func (d *Dice) savePot(key string, row database.DicePot) {
	d.rowsMu.Lock()
	defer d.rowsMu.Unlock()
	row.Pot = math.Round(row.Pot*100) / 100
	if err := d.db.SaveDicePot(key, row); err != nil {
		log.Printf("Dice: keeping %s's pot %.2f: %v", key, row.Pot, err)
		return
	}
	d.mu.Lock()
	if p := d.pots[key]; p != nil {
		p.saved = row.Pot
	}
	d.mu.Unlock()
}

// potHolds is a pot's whole tunar, and who won it last and what ("" none yet).
func (d *Dice) potHolds(key string) (held int, winner string, won int) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if p := d.pots[key]; p != nil {
		return int(p.held), p.winner, p.won
	}
	return 0, "", 0
}

// words fills "{pot}" in a line an NPC calls out: his pot, or nothing said
// where he has none (entity/ambient.go; the World's lock is held).
func (d *Dice) words(speaker, line string) string {
	if !strings.Contains(line, "{pot}") {
		return line
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	g := d.games[diceKey(speaker)]
	if g == nil || !g.Open {
		return ""
	}
	p := d.pots[diceKey(g.NPC)]
	if p == nil || p.held < 1 {
		return ""
	}
	return strings.ReplaceAll(line, "{pot}", strings.TrimSuffix(tunarText(int(p.held)), " tunar"))
}

// --- talking and answering ---

// Talk is a talk to npc: his game when he runs one, else false.
func (d *Dice) Talk(sess *session.Session, p *entity.Player, npc *entity.NPC) bool {
	if d == nil || sess == nil || p == nil || npc == nil || npc.Dead {
		return false
	}
	g := d.game(npc.Name)
	if g == nil {
		return false
	}
	forgetDialogs(p)
	if !g.Open {
		d.say(sess, g, "No dice now. Come back later, come back rich!")
		return true
	}
	now := d.now()
	d.mu.Lock()
	rolling := d.rolling[p.CharServerID]
	t, known := d.told[p.CharServerID]
	known = known && now.Sub(t) < diceTellAgain
	if !rolling {
		d.told[p.CharServerID] = now
	}
	d.mu.Unlock()
	if rolling {
		return true // his dice are in the air: the box comes with the throw
	}
	a := &diceAsk{sess: sess, npc: npc.ServerID, game: diceKey(g.NPC)}
	if !known {
		d.rules(sess, g)
	}
	d.askStake(sess, p, g, a, "")
	return true
}

func (d *Dice) say(sess *session.Session, g *database.DiceTable, line string) {
	for _, part := range splitSay(g.NPC+": "+line, questBoxChars) {
		SendDialogueBox(sess, 0, part)
	}
}

// rules are what he tells a player who has not heard them.
func (d *Dice) rules(sess *session.Session, g *database.DiceTable) {
	d.say(sess, g, fmt.Sprintf("Come, come! I throw, one to %d. You guess where it lands. Guess wide, win small. Guess narrow, win big! Guess wrong, and I keep your stake.", database.DiceSides))
	if g.PotTimes > 0 {
		line := fmt.Sprintf("A little of every stake goes in my pot. When I throw %d, I throw again for the pot. Two in a row and you win it, up to %d times your stake!", database.DiceSides, g.PotTimes)
		if _, winner, won := d.potHolds(diceKey(g.NPC)); winner != "" {
			line += fmt.Sprintf(" The last to do it was %s: %s. I still weep.", winner, tunarText(won))
		}
		d.say(sess, g, line)
	}
}

// ask opens his next question. a is kept as the character's.
func (d *Dice) ask(sess *session.Session, p *entity.Player, a *diceAsk, question string) {
	labels := make([]string, len(a.picks))
	for i, k := range a.picks {
		labels[i] = clipRunes(k.text, questAnswerChars)
	}
	d.mu.Lock()
	d.seq++
	a.box = diceBoxMark | (d.seq & 0xFFFFFF)
	d.asked[p.CharServerID] = a
	d.mu.Unlock()
	SendQuestPopupMulti(sess, a.box, clipRunes(question, questAskChars), labels)
}

// num is an amount as "1,000".
func num(n int) string { return strings.TrimSuffix(tunarText(n), " tunar") }

// askStake asks what each throw is to cost: "Not today" first (a player
// pressing through boxes stakes nothing), then the stakes the purse holds.
func (d *Dice) askStake(sess *session.Session, p *entity.Player, g *database.DiceTable, a *diceAsk, before string) {
	purse := heldPurse(d.gw, p)
	a.stake, a.last = 0, nil
	a.picks = []dicePick{{do: diceDoLeave, text: "Not today."}}
	for _, s := range g.Stakes {
		if s <= purse {
			a.picks = append(a.picks, dicePick{do: diceDoStake, n: s, text: tunarText(s)})
		}
	}
	if len(a.picks) == 1 {
		d.say(sess, g, strings.TrimSpace(before+" ")+fmt.Sprintf(" Your purse does not hold even %s. Come back when it does!", tunarText(g.Stakes[0])))
		return
	}
	a.picks = fitRoom(a.picks, dialogRoom(sess))
	if len(a.picks) < dialogRoom(sess) {
		a.picks = append(a.picks, dicePick{do: diceDoRules, text: "How is it played?"})
	}
	q := fmt.Sprintf("Your stake for a throw? You carry %s.", tunarText(purse))
	if g.PotTimes > 0 {
		held, _, _ := d.potHolds(a.game)
		q += fmt.Sprintf(" My pot holds %s.", num(held))
	}
	if before != "" {
		q = before + " " + q
	}
	d.ask(sess, p, a, q)
}

// fitRoom leaves out the smallest stakes a box has no room for.
func fitRoom(picks []dicePick, room int) []dicePick {
	if len(picks) <= room {
		return picks
	}
	return append(picks[:1:1], picks[len(picks)-room+1:]...)
}

// guesses are the guesses a game offers at a stake: those it can pay.
func guesses(g *database.DiceTable, stake int) []database.DiceBet {
	var out []database.DiceBet
	for _, b := range g.Bets {
		if g.MostWin == 0 || b.Pays*stake <= g.MostWin {
			out = append(out, b)
		}
	}
	return out
}

func capital(s string) string { return strings.ToUpper(s[:1]) + s[1:] }

// askGuess asks where the next throw lands: the last guess again first, then
// every guess with how many throws win it and what it pays at the stake.
func (d *Dice) askGuess(sess *session.Session, p *entity.Player, g *database.DiceTable, a *diceAsk, before string, page int) {
	purse := heldPurse(d.gw, p)
	if purse < a.stake {
		d.askStake(sess, p, g, a, before)
		return
	}
	var all []dicePick
	bets := guesses(g, a.stake)
	if a.last != nil {
		all = append(all, dicePick{do: diceDoThrow, bet: *a.last, text: fmt.Sprintf("Again: %s, pays %s", *a.last, num(a.last.Pays*a.stake))})
	}
	for _, b := range bets {
		all = append(all, dicePick{do: diceDoThrow, bet: b,
			text: fmt.Sprintf("%s: %d in %d, pays %s", capital(b.String()), b.Of(), database.DiceSides, num(b.Pays*a.stake))})
	}
	all = append(all, dicePick{do: diceDoStakes, text: "Another stake."})
	room := dialogRoom(sess)
	if len(all) <= room {
		a.picks = all
	} else {
		from, to, more, back := navPage(len(all), page, room)
		a.picks = append([]dicePick(nil), all[from:to]...)
		if more {
			a.picks = append(a.picks, dicePick{do: diceDoPage, n: page + 1, text: "More..."})
		}
		if back {
			a.picks = append(a.picks, dicePick{do: diceDoPage, n: page - 1, text: "Back"})
		}
	}
	q := "Where will it land?"
	if before != "" {
		q = before + " Again?"
	}
	d.ask(sess, p, a, fmt.Sprintf("%s Stake %s, purse %s.", q, num(a.stake), num(purse)))
}

// near is whether p stands within diceReach of him, in his world.
func (d *Dice) near(p *entity.Player, id entity.EntityID) bool {
	world, x, _, z, ok := d.gw.NPCSpot(id)
	return ok && d.gw.NPCStands(id) && world == p.World && (x-p.X)*(x-p.X)+(z-p.Z)*(z-p.Z) <= diceReach*diceReach
}

// Answer is an answer to one of his boxes: true when the box was his.
func (d *Dice) Answer(sess *session.Session, p *entity.Player, box uint32, option byte) bool {
	if !IsDiceBox(box) {
		return false
	}
	if d == nil || p == nil || option == 255 {
		return true // a close is not the last word (interact.go)
	}
	d.mu.Lock()
	a := d.asked[p.CharServerID]
	if a == nil || a.box != box || a.sess != sess || int(option) >= len(a.picks) {
		d.mu.Unlock()
		return true
	}
	delete(d.asked, p.CharServerID) // one answer to one box
	d.mu.Unlock()
	g := d.game(a.game)
	if g == nil || !g.Open || p.IsDead() {
		return true
	}
	if !d.near(p, a.npc) {
		SendColoredChat(sess, talkOutOfReachLine, 255, 63, 63)
		return true
	}
	switch k := a.picks[option]; k.do {
	case diceDoStake:
		a.stake = k.n
		d.askGuess(sess, p, g, a, "", 0)
	case diceDoStakes:
		d.askStake(sess, p, g, a, "")
	case diceDoRules:
		d.rules(sess, g)
		d.askStake(sess, p, g, a, "")
	case diceDoPage:
		d.askGuess(sess, p, g, a, "", k.n)
	case diceDoThrow:
		d.play(sess, p, g, a, k.bet)
	}
	return true
}

// --- a throw ---

// diceThrow is one throw and what came of it.
type diceThrow struct {
	bet          database.DiceBet
	stake, throw int
	pays         int // the guess's
	again        int // the throw for the pot, 0 none
	pot          int // what of the pot it won
	purse        int
}

// settle takes the stake, throws, and pays: false with nothing changed when
// the purse does not hold the stake.
func (d *Dice) settle(p *entity.Player, g *database.DiceTable, key string, stake int, bet database.DiceBet) (diceThrow, bool) {
	defer lockPurse(p.CharServerID)()
	r := diceThrow{bet: bet, stake: stake}
	purse, ok := changePurse(d.gw, p, -stake)
	if !ok {
		return r, false
	}
	economy.Spent(economy.DiceStake, p.CharServerID, p.Name, stake)
	r.throw = d.throw()
	if bet.Wins(r.throw) {
		r.pays = stake * bet.Pays
	}
	if r.throw == database.DiceSides && g.PotTimes > 0 {
		r.again = d.throw()
	}
	d.mu.Lock()
	if pot := d.pots[key]; pot != nil {
		pot.held += float64(stake) * g.PotPct / 100
		if r.again == database.DiceSides {
			r.pot = min(int(pot.held), stake*g.PotTimes)
			pot.held = max(pot.held-float64(r.pot), float64(g.PotSeed))
			pot.winner, pot.won = p.Name, r.pot
		}
	}
	d.mu.Unlock()
	if won := r.pays + r.pot; won > 0 {
		if purse, ok = changePurse(d.gw, p, won); ok {
			economy.Made(economy.DiceWin, p.CharServerID, p.Name, won)
		}
	}
	savePurseLocked(d.inv, d.gw, p)
	r.purse = purse
	return r, true
}

// due is whether every has passed since the last time of a game's in at, and
// makes now that time when it has.
func (d *Dice) due(at map[string]time.Time, game string, every time.Duration) bool {
	d.mu.Lock()
	defer d.mu.Unlock()
	now := d.now()
	if t, ok := at[game]; ok && now.Sub(t) < every {
		return false
	}
	at[game] = now
	return true
}

// play is a guess made: the throw, and diceSuspense later what it was and the
// next question.
func (d *Dice) play(sess *session.Session, p *entity.Player, g *database.DiceTable, a *diceAsk, bet database.DiceBet) {
	char := p.CharServerID
	d.mu.Lock()
	if d.rolling[char] {
		d.mu.Unlock()
		return
	}
	d.rolling[char] = true
	d.mu.Unlock()
	r, ok := d.settle(p, g, a.game, a.stake, bet)
	if !ok {
		d.mu.Lock()
		delete(d.rolling, char)
		d.mu.Unlock()
		d.askStake(sess, p, g, a, "Your purse is too light for that.")
		return
	}
	log.Printf("Dice: %s stakes %d on %s at %s's: %d, paid %d (purse %d)", p.Name, r.stake, r.bet, g.NPC, r.throw, r.pays, r.purse)
	if r.pot > 0 {
		at := d.now().UTC().Format(time.RFC3339)
		log.Printf("Dice: %s wins %d of %s's pot", p.Name, r.pot, g.NPC)
		left, _, _ := d.potHolds(a.game)
		d.savePot(a.game, database.DicePot{Pot: float64(left), Winner: p.Name, Won: r.pot, WonAt: at})
	}
	if d.due(d.movedAt, a.game, diceMoveEvery) {
		d.gw.NPCGesture(a.npc, diceAction)
	}
	a.last = &bet
	d.after(diceSuspense, func() {
		d.mu.Lock()
		delete(d.rolling, char)
		d.mu.Unlock()
		d.tell(sess, p, g, a, r)
	})
}

// tell is a throw told: the purse, the pot's throw, the next question, and
// what everyone near him hears of it.
func (d *Dice) tell(sess *session.Session, p *entity.Player, g *database.DiceTable, a *diceAsk, r diceThrow) {
	if d.gw.SessionPlayer(sess) != p || !d.gw.IsLivePlayer(p) {
		return
	}
	sendPurse(sess, d.gw, p)
	if r.again > 0 {
		switch {
		case r.pot > 0:
			d.say(sess, g, fmt.Sprintf("%d! And again for the pot... %d! Two in a row! My pot, my beautiful pot! %s, take it, take it, before I weep!", r.throw, r.again, tunarText(r.pot)))
		default:
			d.say(sess, g, fmt.Sprintf("%d! Now I throw for the pot... %d. Not this time! So close, so close!", r.throw, r.again))
		}
	}
	var was string
	if r.pays > 0 {
		was = fmt.Sprintf("%d! %s wins %s!", r.throw, capital(r.bet.String()), num(r.pays))
	} else {
		was = fmt.Sprintf("%d. %s loses.", r.throw, capital(r.bet.String()))
	}
	d.askGuess(sess, p, g, a, was, 0)
	d.cry(p, g, a, r)
}

// cry is what he calls out of a big win, and what everyone in the world is
// told of a pot won.
func (d *Dice) cry(p *entity.Player, g *database.DiceTable, a *diceAsk, r diceThrow) {
	if r.pot > 0 {
		d.gw.AnnounceAll(fmt.Sprintf("%s has thrown two hundreds in a row at %s's table and wins the pot: %s!", p.Name, g.NPC, tunarText(r.pot)), diceGold)
		return
	}
	if r.pays == 0 || r.pays < diceCryWin && r.bet.Pays < diceCryTimes {
		return
	}
	if !d.due(d.criedAt, a.game, diceCryEvery) {
		return
	}
	d.gw.NPCSays(a.npc, fmt.Sprintf("%d! %s takes %s off me! Who is next?", r.throw, p.Name, tunarText(r.pays)))
}
