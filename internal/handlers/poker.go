package handlers

import (
	"errors"
	"fmt"
	"log"
	"net"
	"runtime/debug"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/eqoa/server/internal/database"
	"github.com/eqoa/server/internal/economy"
	"github.com/eqoa/server/internal/entity"
	"github.com/eqoa/server/internal/poker"
	"github.com/eqoa/server/internal/session"
)

// poker.go — Texas hold 'em at an NPC's table (the owner, 2026-12-31:
// "create a poker table players can play in muniels tea garden where the
// house has an edge, players can bet vs. each other. They should deposit
// tunar first for the buy in, do texas hold 'em, make sure the house pulls a
// slight amount out of the economy and make sure the max payouts arent crazy
// unless its players putting the money in, be careful to not allow dupes").
//
// Players play each other, never the house: a pot holds what its players put
// in and nothing else, so nobody can win tunar that was not another player's.
// The house takes its rake of every pot that sees a flop, and that is gone.
// The rules are package poker's; the tables, their blinds, buy-ins and rake are
// table pokertables (database/pokertables.go), read again before each hand.
//
// Everything is asked in the ordinary boxes and told in the chat, so a PS2
// plays too. A player's cards go to that player alone.
//
// Money. The chips of a seat are its row in pokerseats, not its purse: bought
// with a transaction that takes them from the purse, cashed with one that gives
// them back. A hand is played in memory alone and written once, at its end;
// refused, it is called off and every seat holds what it held before it. A
// player who logs out folds when the turn comes and is paid once the hand is
// over; a server that stops pays everyone at its next start.
//
// p.mu is held through all of it, the writes too: taken before a purse's lock
// (purse.go) and never under one, nor under the World's.
//
// A character sits once. An account, and an address where the table says so,
// has one seat at a table: two hands seen by one player rob the rest. A
// Hardcore character, who trades with no one, does not play.

const (
	pokerBoxMark = 0x4D000000
	pokerReach   = 30
	// pokerPause is the time from two being ready, or a hand's end, to the deal.
	pokerPause = 8 * time.Second
	// pokerSweepEvery is how often a table with no hand looks who has gone.
	pokerSweepEvery = 10 * time.Second
	// pokerMissed is the turns running a player lets pass before losing the seat.
	pokerMissed = 2
	// pokerLast is how long a restart told of may be in coming, and
	// pokerLastTurn the most a turn takes until then.
	pokerLast     = 3 * time.Minute
	pokerLastTurn = 8 * time.Second
	// a pot the dealer calls out to everyone near: this many big blinds
	pokerCryPot = 100
)

var (
	pokerTold  = [3]byte{190, 220, 190}
	pokerCards = [3]byte{255, 215, 90}
)

// IsPokerBox reports a box a poker table asked.
func IsPokerBox(id uint32) bool { return id&0xFF000000 == pokerBoxMark }

const (
	pokerDoNothing = iota
	pokerDoBuy     // sits down, or adds chips
	pokerDoAct
	pokerDoStay
	pokerDoLeave
	pokerDoAdd
	pokerDoRules
)

type pokerPick struct {
	do   int
	n    int // chips
	act  poker.Act
	text string
}

// pokerAsk is a character's question from a table: one answer to one box.
type pokerAsk struct {
	box   uint32
	sess  *session.Session
	game  *pokerGame
	turn  uint64 // the turn it asks about, 0 none
	picks []pokerPick
}

// pokerSeat is a character at a table. chips is its row in pokerseats, which
// a hand under way has not touched.
type pokerSeat struct {
	id      uint32
	p       *entity.Player
	sess    *session.Session
	account int
	addr    string
	chips   int
	leaving bool // stands up when the hand is over, folding till then
	missed  int
}

// pokerGame is one table.
type pokerGame struct {
	row   database.PokerTable
	npc   entity.EntityID
	world uint8
	x, z  float32

	seats  []*pokerSeat // by place, nil empty
	button int          // a place
	hand   *poker.Hand
	in     []*pokerSeat // the hand's, by its own index
	told   int          // of the board
	number int
	// wait counts what the table waits for: a turn, a deal. What was to happen
	// when an older one ran out does not.
	wait  uint64
	dealt bool // a deal is waited for
}

// pokerBank is where the chips are kept (database/pokertables.go).
type pokerBank interface {
	PokerTables() ([]database.PokerTable, []string, error)
	PokerHeld(serverID uint32) (int, error)
	PokerSeated(serverID uint32) (bool, error)
	PokerBuyIn(npc string, serverID uint32, had, add, purseNow int) error
	PokerCashOut(serverID uint32, chips, held int) (int, error)
	PokerSettle(changes []database.PokerChange, taken int) error
}

// Poker runs the tables.
type Poker struct {
	db    pokerBank
	inv   *database.InventoryStore
	gw    *entity.World
	after func(time.Duration, func())
	now   func() time.Time
	deck  func() ([]poker.Card, error)
	// address is a session's player's own, "" unknown. Compared, never told or logged.
	address func(*session.Session) string

	mu    sync.Mutex
	seq   uint32
	asked map[uint32]*pokerAsk
	games map[string]*pokerGame // by NPC name, lower case
	wrong string
	last  time.Time // until then no hand is dealt: a restart is near (LastHands)
	held  bool      // the database is not to be written (Hold)
}

var pokerTables atomic.Pointer[Poker]

// PokerTables is the running tables, or nil.
func PokerTables() *Poker { return pokerTables.Load() }

// NewPoker gives back what a stopped server left on its tables (before anyone
// is in the world) and reads them.
func NewPoker(db *database.SQLiteDB, inv *database.InventoryStore, gw *entity.World) *Poker {
	k := &Poker{db: db, inv: inv, gw: gw,
		after:   func(d time.Duration, f func()) { time.AfterFunc(d, f) },
		now:     time.Now,
		deck:    poker.Shuffled,
		address: func(*session.Session) string { return "" },
		asked:   map[uint32]*pokerAsk{}, games: map[string]*pokerGame{}}
	if n, tunar, err := db.PokerRefundHeld(); err != nil {
		log.Printf("Poker: giving back the chips left on the tables: %v", err)
	} else if n > 0 {
		log.Printf("Poker: %d seats' chips, %d tunar, went back to their owners", n, tunar)
	}
	k.Refresh()
	gw.OnPlayerLeaving(k.left)
	gw.OnPlayerEntered(func(_ *session.Session, p *entity.Player) { k.back(p) })
	return k
}

// Start makes them the running tables.
func (k *Poker) Start() {
	pokerTables.Store(k)
	go func() {
		for range time.Tick(pokerSweepEvery) {
			k.sweep()
		}
	}()
}

// SetPlayerIP gives the tables the address of the player behind a game source.
func (k *Poker) SetPlayerIP(of func(*net.UDPAddr) net.IP) {
	if k == nil {
		return
	}
	k.mu.Lock()
	defer k.mu.Unlock()
	k.address = func(s *session.Session) string {
		if s == nil || s.RemoteAddr() == nil {
			return ""
		}
		if ip := of(s.RemoteAddr()); ip != nil {
			return ip.String()
		}
		return ""
	}
}

// LastHands is everyone told of a restart soon: no hand is dealt any more and
// turns are short, so that those under way end before it.
func (k *Poker) LastHands() {
	if k == nil {
		return
	}
	k.mu.Lock()
	defer k.mu.Unlock()
	k.last = k.now().Add(pokerLast)
	for _, g := range k.games {
		k.tellAll(g, "The server restarts soon. This hand is the last, and turns are short.")
		if g.hand != nil && !k.held {
			func() {
				defer k.guard(g)
				k.next(g)
			}()
		}
	}
}

// Hold stops the tables while the database is not this process's to write (a
// restart that keeps the sessions: cmd/gameserver) or everyone has been saved
// for a stop. A hand under way is played out first, each turn let pass: called
// off, it would let a player who is losing wait for the restart. The next
// process pays every seat from the rows; if there is none after all, the
// tables go on.
func (k *Poker) Hold(on bool) {
	if k == nil {
		return
	}
	k.mu.Lock()
	defer k.mu.Unlock()
	if on && !k.held {
		for _, g := range k.games {
			func() {
				defer k.guard(g)
				for g.hand != nil {
					k.pass(g)
					k.next(g)
				}
			}()
		}
	}
	if !on {
		k.last = time.Time{}
	}
	k.held = on
}

// Refresh reads the tables' rows. A hand under way keeps what it began with.
func (k *Poker) Refresh() {
	if k == nil {
		return
	}
	k.mu.Lock()
	defer k.mu.Unlock()
	k.refresh()
}

func (k *Poker) refresh() {
	rows, wrong, err := k.db.PokerTables()
	if err != nil {
		log.Printf("Poker: %v", err)
		return
	}
	if w := strings.Join(wrong, "; "); w != k.wrong {
		k.wrong = w
		if w != "" {
			log.Printf("Poker: left out: %s", w)
		}
	}
	for _, g := range k.games {
		g.row.Open = false // a row gone, or wrong, is a table shut
	}
	for _, r := range rows {
		g := k.games[diceKey(r.NPC)]
		if g == nil {
			g = &pokerGame{}
			k.games[diceKey(r.NPC)] = g
		}
		g.row = r
		for len(g.seats) < r.Seats { // never fewer: someone may sit there
			g.seats = append(g.seats, nil)
		}
	}
}

// --- telling ---

func (k *Poker) say(sess *session.Session, g *pokerGame, line string) {
	for _, part := range splitSay(g.row.NPC+": "+line, questBoxChars) {
		SendDialogueBox(sess, 0, part)
	}
}

// here is whether the seat's player is in the world, its session made the one
// that has it now: a login while it is still there takes it over (entity/takeover.go).
func (k *Poker) here(s *pokerSeat) bool {
	if !k.gw.IsLivePlayer(s.p) {
		return false
	}
	if s.sess == nil || k.gw.SessionPlayer(s.sess) != s.p {
		s.sess = k.gw.FindSessionByEntityID(s.p.ServerID)
	}
	return s.sess != nil && k.gw.SessionPlayer(s.sess) == s.p
}

func (k *Poker) tell(s *pokerSeat, line string, c [3]byte) {
	if k.here(s) {
		SendColoredChat(s.sess, line, c[0], c[1], c[2])
	}
}

func (k *Poker) tellAll(g *pokerGame, line string) {
	for _, s := range g.seats {
		if s != nil {
			k.tell(s, line, pokerTold)
		}
	}
}

func (k *Poker) ask(sess *session.Session, char uint32, a *pokerAsk, question string) {
	labels := make([]string, len(a.picks))
	for i, p := range a.picks {
		labels[i] = clipRunes(p.text, questAnswerChars)
	}
	k.seq++
	a.sess, a.box = sess, pokerBoxMark|(k.seq&0xFFFFFF)
	k.asked[char] = a
	SendQuestPopupMulti(sess, a.box, clipRunes(question, questAskChars), labels)
}

func (k *Poker) rules(sess *session.Session, g *pokerGame) {
	r := g.row
	k.say(sess, g, "Texas hold 'em. Two cards of your own, five on the table for everyone, and the best five of the seven take the pot. Bet, call, raise or fold after the deal, the third card, the fourth and the fifth.")
	k.say(sess, g, fmt.Sprintf("You play each other, not the house. Blinds %s and %s. Buy in for %s to %s, a tunar a chip. The house keeps %g%% of a pot that sees three cards on the table, %s at most.",
		num(r.Small), num(r.Big), num(r.MinBuy), num(r.MaxBuy), r.RakePct, num(r.RakeCap)))
	k.say(sess, g, fmt.Sprintf("Take over %d seconds and I check for you, or fold. Miss %d turns running, or walk off, and you lose the seat, never your chips: they go back to your purse. A closed box? Talk to me.", r.TurnSecs, pokerMissed))
}

// --- talking and answering ---

// Talk is a talk to npc: its table when it runs one, else false.
func (k *Poker) Talk(sess *session.Session, p *entity.Player, npc *entity.NPC) bool {
	if k == nil || sess == nil || p == nil || npc == nil || npc.Dead {
		return false
	}
	k.mu.Lock()
	defer k.mu.Unlock()
	g := k.games[diceKey(npc.Name)]
	if g == nil {
		return false
	}
	defer k.guard(g)
	if k.held {
		return true
	}
	world, x, _, z, ok := k.gw.NPCSpot(npc.ServerID)
	if !ok {
		return false
	}
	forgetDialogs(p)
	if g.hand == nil {
		k.refresh()
	}
	if g.empty() {
		g.npc, g.world, g.x, g.z = npc.ServerID, world, x, z
	}
	if at, s := k.seatOf(p.CharServerID); s != nil {
		if at != g {
			k.say(sess, g, "You have a seat at another table. One is enough.")
			return true
		}
		if s.p != p { // it logged in again before its last hand was over
			k.say(sess, g, "Your last hand is not over yet. Your chips go to your purse when it is.")
			return true
		}
		s.sess = sess
		if g.hand != nil && g.in[g.hand.Turn] == s && !s.leaving {
			k.askTurn(g)
			return true
		}
		k.askSeated(sess, g, s)
		return true
	}
	if !k.payHeld(p) {
		k.say(sess, g, "I still hold chips of yours that I could not pay. Tell a GM; they are safe.")
		return true
	}
	switch {
	case !g.row.Open:
		k.say(sess, g, "The table is shut. Come back another time.")
	case p.HardcoreBound():
		k.say(sess, g, "You live by harder rules than mine: no trades, and no cards.")
	default:
		k.askBuy(sess, p, g, nil)
	}
	return true
}

func (g *pokerGame) empty() bool {
	for _, s := range g.seats {
		if s != nil {
			return false
		}
	}
	return true
}

func (k *Poker) seatOf(char uint32) (*pokerGame, *pokerSeat) {
	for _, g := range k.games {
		for _, s := range g.seats {
			if s != nil && s.id == char {
				return g, s
			}
		}
	}
	return nil, nil
}

func (g *pokerGame) playing(s *pokerSeat) (int, bool) {
	if g.hand != nil {
		for i, o := range g.in {
			if o == s {
				return i, true
			}
		}
	}
	return 0, false
}

// askBuy asks what to buy in for, "Not today" first: a player pressing
// through boxes buys nothing. s is who adds chips, nil who sits down.
func (k *Poker) askBuy(sess *session.Session, p *entity.Player, g *pokerGame, s *pokerSeat) {
	r, purse := g.row, heldPurse(k.gw, p)
	a := &pokerAsk{game: g, picks: []pokerPick{{do: pokerDoNothing, text: "Not today."}}}
	least, most := r.MinBuy, r.MaxBuy
	if s != nil {
		least, most = max(r.MinBuy-s.chips, r.Big), r.MaxBuy-s.chips
	}
	for _, n := range []int{least, r.MaxBuy / 2, most} {
		if last := a.picks[len(a.picks)-1].n; n >= least && n <= most && n <= purse && n > last {
			a.picks = append(a.picks, pokerPick{do: pokerDoBuy, n: n, text: tunarText(n)})
		}
	}
	if len(a.picks) == 1 {
		k.say(sess, g, fmt.Sprintf("The least you can buy in for is %s, and you carry %s. Come back with more!", tunarText(max(least, 0)), num(purse)))
		return
	}
	a.picks = append(a.picks, pokerPick{do: pokerDoRules, text: "How is it played?"})
	k.ask(sess, p.CharServerID, a, fmt.Sprintf("Hold 'em, blinds %s and %s. Buy in for how much? You carry %s.", num(r.Small), num(r.Big), num(purse)))
}

func (k *Poker) askSeated(sess *session.Session, g *pokerGame, s *pokerSeat) {
	a := &pokerAsk{game: g, picks: []pokerPick{{do: pokerDoStay, text: "I stay."}, {do: pokerDoLeave, text: "I leave the table."}}}
	q := fmt.Sprintf("You have %s chips.", num(s.chips))
	if i, ok := g.playing(s); ok {
		q = fmt.Sprintf("You have %s chips left in this hand.", num(g.hand.Seats[i].Stack))
	} else if s.chips < g.row.MaxBuy {
		a.picks = append(a.picks, pokerPick{do: pokerDoAdd, text: "More chips."})
	}
	a.picks = append(a.picks, pokerPick{do: pokerDoRules, text: "How is it played?"})
	k.ask(sess, s.id, a, q)
}

func (k *Poker) near(p *entity.Player, g *pokerGame) bool {
	return !p.IsDead() && p.World == g.world && (g.x-p.X)*(g.x-p.X)+(g.z-p.Z)*(g.z-p.Z) <= pokerReach*pokerReach
}

// Answer is an answer to one of a table's boxes: true when the box was one's.
func (k *Poker) Answer(sess *session.Session, p *entity.Player, box uint32, option byte) bool {
	if !IsPokerBox(box) {
		return false
	}
	if k == nil || p == nil || option == 255 {
		return true // a close is not the last word (interact.go)
	}
	k.mu.Lock()
	defer k.mu.Unlock()
	a := k.asked[p.CharServerID]
	if k.held || a == nil || a.box != box || a.sess != sess || int(option) >= len(a.picks) {
		return true
	}
	g := a.game
	defer k.guard(g)
	if !k.near(p, g) {
		SendColoredChat(sess, talkOutOfReachLine, 255, 63, 63)
		return true
	}
	delete(k.asked, p.CharServerID) // one answer to one box
	at, s := k.seatOf(p.CharServerID)
	if s != nil && (at != g || s.p != p) {
		return true
	}
	switch pick := a.picks[option]; pick.do {
	case pokerDoBuy:
		k.buy(sess, p, g, s, pick.n)
	case pokerDoRules:
		k.rules(sess, g)
		if s != nil {
			k.askSeated(sess, g, s)
		} else {
			k.askBuy(sess, p, g, nil)
		}
	case pokerDoAdd:
		if _, in := g.playing(s); s != nil && !in {
			k.askBuy(sess, p, g, s)
		}
	case pokerDoStay:
		if s != nil {
			s.leaving, s.missed = false, 0
		}
	case pokerDoLeave:
		if s == nil {
			return true
		}
		if _, in := g.playing(s); !in {
			k.stand(g, s, "")
			return true
		}
		s.leaving = true
		k.tell(s, "You leave the table when this hand is over.", pokerTold)
		if g.in[g.hand.Turn] == s {
			k.next(g)
		}
	case pokerDoAct:
		if s == nil || g.hand == nil || a.turn != g.wait || g.in[g.hand.Turn] != s {
			return true // that turn is over
		}
		s.missed = 0
		k.act(g, pick.act, pick.n)
		k.next(g)
	}
	return true
}

// --- chips and purses ---

// buy moves n tunar from the purse to the table: s adds to its chips, or with
// none p sits down.
func (k *Poker) buy(sess *session.Session, p *entity.Player, g *pokerGame, s *pokerSeat, n int) {
	place, had := -1, 0
	if s != nil {
		if _, in := g.playing(s); in || s.leaving {
			k.say(sess, g, "Not in the middle of a hand.")
			return
		}
		had = s.chips
	}
	switch {
	case !g.row.Open:
		k.say(sess, g, "The table is shut. Come back another time.")
		return
	case n < 1 || had+n < g.row.MinBuy || had+n > g.row.MaxBuy: // the row changed since it was asked
		k.askBuy(sess, p, g, s)
		return
	}
	if s == nil {
		addr := k.address(sess)
		for i, o := range g.seats {
			switch {
			case o == nil:
				if place < 0 && i < g.row.Seats {
					place = i
				}
			case o.account == sess.AccountID() && o.account != 0, g.row.OneHouse && addr != "" && o.addr == addr:
				k.say(sess, g, "Someone from your house sits here already. One seat to a house: it keeps the game honest.")
				return
			}
		}
		if place < 0 {
			k.say(sess, g, "Every seat is taken. Someone will go broke soon enough!")
			return
		}
		s = &pokerSeat{id: p.CharServerID, p: p, sess: sess, account: sess.AccountID(), addr: addr}
	}
	err := k.takeBuyIn(p, g, had, n)
	if err == errPurse {
		k.say(sess, g, "Your purse is too light for that.")
		return
	}
	if err != nil {
		log.Printf("Poker: %s buying in for %d: %v", p.Name, n, err)
		k.say(sess, g, "I cannot take your tunar just now.")
		return
	}
	sendPurse(sess, k.gw, p)
	s.chips = had + n
	log.Printf("Poker: %s buys %d chips at %s's (%d now)", p.Name, n, g.row.NPC, s.chips)
	if place >= 0 {
		g.seats[place] = s
		k.tellAll(g, fmt.Sprintf("%s sits down with %s chips.", p.Name, num(s.chips)))
	} else {
		k.tellAll(g, fmt.Sprintf("%s has %s chips now.", p.Name, num(s.chips)))
	}
	if g.hand == nil && !g.dealt {
		k.waitDeal(g)
	} else if g.hand != nil {
		k.tell(s, "You are dealt in with the next hand.", pokerTold)
	}
}

// takeBuyIn takes n from the purse, then writes purse and chips together. A
// write refused gives the purse back.
func (k *Poker) takeBuyIn(p *entity.Player, g *pokerGame, had, n int) error {
	defer lockPurse(p.CharServerID)()
	purse, ok := changePurse(k.gw, p, -n)
	if !ok {
		return errPurse
	}
	if err := k.db.PokerBuyIn(g.row.NPC, p.CharServerID, had, n, purse); err != nil {
		if errors.Is(err, database.ErrPokerUnsure) {
			switch held, unread := k.db.PokerHeld(p.CharServerID); {
			case unread != nil: // given back, it could be in both places
				log.Printf("Poker: %s's BUY-IN OF %d IS NOT KNOWN TO BE KEPT, the purse stays without it: %v", p.Name, n, unread)
				return err
			case held == had+n:
				return nil
			}
		}
		changePurse(k.gw, p, n)
		return err
	}
	return nil
}

// cashOut pays a character's chips, and is the Player paid (nil: not in the
// world). The rows are written before the purse the game holds is raised, so a
// stop between the two cannot pay twice. now is p leaving the world this
// moment: its purse is still the character's, whether or not it was kept. One
// gone longer is paid on its row, whatever purse its last Player held; that
// Player's, when it is the row's, is raised with it, as something may yet write it.
func (k *Poker) cashOut(p *entity.Player, chips int, now bool) (*entity.Player, error) {
	defer lockPurse(p.CharServerID)()
	on := k.gw.PurseHolder(p)
	from := on
	if on == nil && now {
		from = p
	}
	held := -1
	if from != nil {
		held = heldPurse(k.gw, from)
	}
	purse, err := k.db.PokerCashOut(p.CharServerID, chips, held)
	if err != nil {
		if !errors.Is(err, database.ErrPokerUnsure) {
			return nil, err
		}
		// the row was there when it was taken away: gone now, it was made
		if seated, unread := k.db.PokerSeated(p.CharServerID); unread != nil || seated {
			return nil, err
		}
	}
	if from != nil {
		if _, ok := changePurse(k.gw, from, chips); ok {
			savePurseLocked(k.inv, k.gw, from) // a purse changed between the two, too
		}
		return on, nil
	}
	if heldPurse(k.gw, p) == purse-chips {
		changePurse(k.gw, p, chips)
	}
	return nil, nil
}

// payHeld pays chips a table could not pay before; false when it still cannot.
func (k *Poker) payHeld(p *entity.Player) bool {
	n, err := k.db.PokerHeld(p.CharServerID)
	if err == nil && n == 0 {
		return true
	}
	if err == nil {
		_, err = k.cashOut(p, n, false)
	}
	if err != nil {
		log.Printf("Poker: %s's %d chips held: %v", p.Name, n, err)
		return false
	}
	log.Printf("Poker: %s is paid %d chips held", p.Name, n)
	sendPurse(k.gw.FindSessionByEntityID(p.ServerID), k.gw, p)
	return true
}

// stand takes a seat not in a hand off the table and pays it.
func (k *Poker) stand(g *pokerGame, s *pokerSeat, why string) { k.standUp(g, s, why, false) }

func (k *Poker) standUp(g *pokerGame, s *pokerSeat, why string, now bool) {
	for i, o := range g.seats {
		if o == s {
			g.seats[i] = nil
		}
	}
	if a := k.asked[s.id]; a != nil && a.game == g {
		delete(k.asked, s.id)
	}
	on, err := k.cashOut(s.p, s.chips, now)
	if err != nil {
		// its row stays: paid at its next talk, or at the next start
		log.Printf("Poker: PAYING %s's %d CHIPS FAILED, they are held: %v", s.p.Name, s.chips, err)
		k.tell(s, "Your chips could not be paid. They are safe: talk to the dealer again.", [3]byte{255, 63, 63})
		return
	}
	log.Printf("Poker: %s leaves %s's with %d", s.p.Name, g.row.NPC, s.chips)
	if on != nil && on != s.p { // it logged in again meanwhile
		sendPurse(k.gw.FindSessionByEntityID(on.ServerID), k.gw, on)
	}
	if k.here(s) {
		sendPurse(s.sess, k.gw, s.p)
		k.tell(s, strings.TrimSpace(fmt.Sprintf("%s You leave the table with %s.", why, tunarText(s.chips))), pokerTold)
	}
	k.tellAll(g, fmt.Sprintf("%s leaves the table.", s.p.Name))
}

// left is a player leaving the world.
func (k *Poker) left(p *entity.Player) {
	k.mu.Lock()
	defer k.mu.Unlock()
	if a := k.asked[p.CharServerID]; a != nil && k.gw.SessionPlayer(a.sess) == p {
		delete(k.asked, p.CharServerID)
	}
	g, s := k.seatOf(p.CharServerID)
	if s == nil || s.p != p {
		return
	}
	s.leaving = true
	defer k.guard(g)
	if k.held {
		return
	}
	if _, in := g.playing(s); !in {
		k.standUp(g, s, "", true)
	} else if g.in[g.hand.Turn] == s {
		k.next(g)
	}
}

// back is a player entering the world: one a table waits for is asked again,
// its last client gone with the box.
func (k *Poker) back(p *entity.Player) {
	k.mu.Lock()
	defer k.mu.Unlock()
	g, s := k.seatOf(p.CharServerID)
	if s == nil || s.p != p || k.held {
		return
	}
	defer k.guard(g)
	if g.hand != nil && g.in[g.hand.Turn] == s && !s.leaving {
		k.askTurn(g)
	}
}

// --- a hand ---

// guard, deferred, keeps a fault at a table from stopping the server: the hand
// is called off, as nothing of it is written before its end.
func (k *Poker) guard(g *pokerGame) {
	if r := recover(); r != nil {
		log.Printf("Poker: A FAULT AT %s's: %v\n%s", g.row.NPC, r, debug.Stack())
		g.dealt = false
		k.callOff(g)
	}
}

// callOff ends a hand as if it had not been: the seats hold what their rows
// do. Where one cannot be read nobody plays on: all stand up, their rows left
// to be paid as they are at their next talk, or the next start.
func (k *Poker) callOff(g *pokerGame) {
	g.hand = nil
	g.wait++
	k.tellAll(g, "The house calls this hand off. Everyone has back what they bet.")
	for _, s := range g.seats {
		if s == nil {
			continue
		}
		n, err := k.db.PokerHeld(s.id)
		if err != nil {
			log.Printf("Poker: %s's CHIPS CANNOT BE READ, all of %s's stand up unpaid, their chips held: %v", s.p.Name, g.row.NPC, err)
			k.tellAll(g, "The table is shut. Your chips are safe: talk to the dealer again.")
			clear(g.seats)
			return
		}
		s.chips = n
	}
	k.waitDeal(g)
}

// sweep looks who has gone from the tables with no hand.
func (k *Poker) sweep() {
	k.mu.Lock()
	defer k.mu.Unlock()
	if k.held {
		return
	}
	for _, g := range k.games {
		if g.hand == nil && !g.dealt && !g.empty() {
			func() {
				defer k.guard(g)
				k.refresh()
				k.clear(g)
			}()
		}
	}
}

// clear stands up who is not to be dealt in, and is how many are.
func (k *Poker) clear(g *pokerGame) int {
	n := 0
	stands := k.gw.NPCStands(g.npc)
	for _, s := range g.seats {
		switch {
		case s == nil:
		case !g.row.Open || !stands:
			k.stand(g, s, "The table is shut.")
		case s.chips == 0:
			k.stand(g, s, "You are out of chips. Talk to the dealer to buy in again.")
		case s.leaving:
			k.stand(g, s, "")
		case !k.here(s) || !k.near(s.p, g):
			k.stand(g, s, "You walked off.")
		default:
			n++
		}
	}
	return n
}

// in d what is waited for has run out, unless it came.
func (k *Poker) in(g *pokerGame, d time.Duration, f func()) {
	g.wait++
	k.ring(g, g.wait, d, f)
}

func (k *Poker) ring(g *pokerGame, mine uint64, d time.Duration, f func()) {
	k.after(d, func() {
		k.mu.Lock()
		defer k.mu.Unlock()
		defer k.guard(g)
		switch {
		case g.wait != mine:
		case k.held: // until it is let go
			k.ring(g, mine, time.Second, f)
		default:
			f()
		}
	})
}

func (k *Poker) waitDeal(g *pokerGame) {
	n := 0
	for _, s := range g.seats {
		if s != nil {
			n++
		}
	}
	if n < 2 {
		k.tellAll(g, "Waiting for another player to sit down.")
		return
	}
	g.dealt = true
	k.tellAll(g, fmt.Sprintf("The next hand is dealt in %d seconds.", pokerPause/time.Second))
	k.in(g, pokerPause, func() { k.deal(g) })
}

func (k *Poker) deal(g *pokerGame) {
	if wait := k.last.Sub(k.now()); wait > 0 {
		k.in(g, wait, func() { k.deal(g) })
		return
	}
	g.dealt = false
	k.refresh()
	if k.clear(g) < 2 {
		k.tellAll(g, "Waiting for another player to sit down.")
		return
	}
	for i := 1; i <= len(g.seats); i++ { // the button to the next seat taken
		if at := (g.button + i) % len(g.seats); g.seats[at] != nil {
			g.button = at
			break
		}
	}
	var seats []poker.Seat
	button := 0
	g.in = g.in[:0]
	for i, s := range g.seats {
		if s == nil {
			continue
		}
		if i == g.button {
			button = len(seats)
		}
		seats = append(seats, poker.Seat{ID: s.id, Stack: s.chips})
		g.in = append(g.in, s)
	}
	deck, err := k.deck()
	if err == nil {
		g.hand, err = poker.New(seats, button, g.row.Small, g.row.Big, poker.Rake{Pct: g.row.RakePct, Cap: g.row.RakeCap}, deck)
	}
	if err != nil {
		log.Printf("Poker: dealing at %s's: %v", g.row.NPC, err)
		g.hand = nil
		k.waitDeal(g)
		return
	}
	g.told = 0
	g.number++
	k.tellAll(g, fmt.Sprintf("--- A new hand. %s deals. Blinds %s and %s. ---", g.in[button].p.Name, num(g.row.Small), num(g.row.Big)))
	for i, s := range g.in {
		c := g.hand.Seats[i].Hole
		k.tell(s, fmt.Sprintf("Your cards: %s and %s.", c[0].Long(), c[1].Long()), pokerCards)
	}
	k.next(g)
}

// act is the seat whose turn it is acting, told to the table.
func (k *Poker) act(g *pokerGame, a poker.Act, to int) {
	h, i := g.hand, g.hand.Turn
	owed, bet := h.Owed(i), h.Bet
	if err := h.Do(a, to); err != nil { // not one of those asked: it cannot be
		log.Printf("Poker: %s at %s's: %v", g.in[i].p.Name, g.row.NPC, err)
		return
	}
	var did string
	switch a {
	case poker.Fold:
		did = "folds"
	case poker.Check:
		did = "checks"
	case poker.Call:
		did = "calls " + num(owed)
	case poker.Raise:
		did = "raises to " + num(to)
		if bet == 0 {
			did = "bets " + num(to)
		}
	}
	if a != poker.Fold && h.Street != poker.Over && h.Seats[i].AllIn() {
		did += ", all in"
	}
	k.tellAll(g, g.in[i].p.Name+" "+did+".")
}

// pass is the turn's seat not answering: a check, or with a bet to it a fold.
func (k *Poker) pass(g *pokerGame) {
	if g.hand.Owed(g.hand.Turn) > 0 {
		k.act(g, poker.Fold, 0)
		return
	}
	k.act(g, poker.Check, 0)
}

// next goes on with the hand: the new cards told, who has gone passed over,
// the next player asked, or the hand ended.
func (k *Poker) next(g *pokerGame) {
	for {
		k.tellBoard(g)
		if g.hand.Street == poker.Over {
			k.finish(g)
			return
		}
		if !g.in[g.hand.Turn].leaving {
			break
		}
		k.pass(g)
	}
	s := g.in[g.hand.Turn]
	turn := time.Duration(g.row.TurnSecs) * time.Second
	if k.now().Before(k.last) {
		turn = pokerLastTurn
	}
	k.in(g, turn, func() {
		delete(k.asked, s.id)
		s.missed++
		if s.missed >= pokerMissed {
			s.leaving = true
			k.tell(s, "You let too many turns pass and give up your seat.", pokerTold)
		} else {
			k.tell(s, "You took too long.", pokerTold)
		}
		k.pass(g)
		k.next(g)
	})
	k.askTurn(g)
}

func (k *Poker) tellBoard(g *pokerGame) {
	b := g.hand.Board
	for _, st := range []struct {
		n    int
		name string
	}{{3, "The flop"}, {4, "The turn"}, {5, "The river"}} {
		if len(b) >= st.n && g.told < st.n {
			k.tellAll(g, fmt.Sprintf("%s: %s.", st.name, poker.List(b[g.told:st.n], poker.Card.Long)))
			g.told = st.n
		}
	}
}

// askTurn asks the player whose turn it is. What costs nothing is first.
func (k *Poker) askTurn(g *pokerGame) {
	h, i := g.hand, g.hand.Turn
	s, seat := g.in[i], h.Seats[i]
	if !k.here(s) {
		return
	}
	a := &pokerAsk{game: g, turn: g.wait}
	owed := h.Owed(i)
	// the cards fill the question; the pot is told with the answer it goes with,
	// the player's chips with "All in"
	q := "You: " + poker.List(seat.Hole[:], poker.Card.Name) + "."
	if len(h.Board) > 0 {
		q += " Table: " + poker.List(h.Board, poker.Card.Name) + "."
	}
	least, most, raises := h.Raises(i)
	pot := fmt.Sprintf(" (pot %s)", num(h.Pot()))
	if !raises { // no "All in" to tell the player's chips
		pot = fmt.Sprintf(" (pot %s, your chips %s)", num(h.Pot()), num(seat.Stack))
	}
	if owed > 0 {
		call := "Call " + num(owed)
		if owed == seat.Stack {
			call += ", all in"
		}
		a.picks = append(a.picks, pokerPick{do: pokerDoAct, act: poker.Fold, text: "Fold"}, pokerPick{do: pokerDoAct, act: poker.Call, text: call + pot})
	} else {
		a.picks = append(a.picks, pokerPick{do: pokerDoAct, act: poker.Check, text: "Check" + pot})
	}
	if raises {
		word := "Raise to "
		if h.Bet == 0 {
			word = "Bet "
		}
		last := 0
		for _, to := range []int{least, h.Bet + (h.Pot()+owed)/2, h.Bet + h.Pot() + owed} {
			if to >= least && to < most && to > last {
				a.picks = append(a.picks, pokerPick{do: pokerDoAct, act: poker.Raise, n: to, text: word + num(to)})
				last = to
			}
		}
		a.picks = append(a.picks, pokerPick{do: pokerDoAct, act: poker.Raise, n: most, text: "All in, " + num(seat.Stack)})
	}
	k.ask(s.sess, s.id, a, q)
}

// finish writes what the hand came to, and tells it. Refused, the hand is
// called off: the seats hold what their rows do.
func (k *Poker) finish(g *pokerGame) {
	h := g.hand
	g.hand = nil
	g.wait++ // no turn of it is waited for
	changes := make([]database.PokerChange, len(g.in))
	for i, s := range g.in {
		changes[i] = database.PokerChange{ServerID: s.id, Before: s.chips, After: h.Seats[i].Stack}
	}
	err := fmt.Errorf("it does not add up: %+v", h.Seats)
	if h.Check() {
		err = k.db.PokerSettle(changes, h.Taken)
	}
	if err != nil && !(errors.Is(err, database.ErrPokerUnsure) && k.settled(changes)) {
		log.Printf("Poker: HAND %d AT %s's CALLED OFF: %v", g.number, g.row.NPC, err)
		k.callOff(g)
		return
	}
	for i, s := range g.in { // first: what follows only tells of it
		s.chips = h.Seats[i].Stack
	}
	k.tellEnd(g, h)
	k.count(g, h)
	for _, s := range g.in { // who leaves, or is broke, need not wait for the next deal
		switch {
		case s.leaving:
			k.stand(g, s, "")
		case s.chips == 0:
			k.stand(g, s, "You are out of chips. Talk to the dealer to buy in again.")
		}
	}
	k.waitDeal(g)
}

// settled is whether a hand's write that reported a failure was made after all.
func (k *Poker) settled(changes []database.PokerChange) bool {
	moved := false
	for _, c := range changes {
		if n, err := k.db.PokerHeld(c.ServerID); err != nil || n != c.After {
			return false
		}
		moved = moved || c.After != c.Before
	}
	return moved
}

// pokerWhy says why seat i won where the hands' words do not: the card that
// decided it, or that they are equal. "" where they do.
func pokerWhy(h *poker.Hand, i int) string {
	if !h.Shown {
		return ""
	}
	mine := h.Score(i)
	var next poker.Score // the best hand below it
	for j := range h.Seats {
		if j == i || h.Seats[j].Folded {
			continue
		}
		switch s := h.Score(j); {
		case s == mine:
			return " Equal hands share the pot."
		case s < mine:
			next = max(next, s)
		}
	}
	if a, b, ok := poker.Beside(mine, next); ok {
		return fmt.Sprintf(" The same hand, but %s beats %s.", a, b)
	}
	return ""
}

func (k *Poker) tellEnd(g *pokerGame, h *poker.Hand) {
	pot := h.Pot()
	var words []string
	for i, s := range g.in {
		seat := h.Seats[i]
		words = append(words, fmt.Sprintf("%s %s %+d", s.p.Name, poker.Cards(seat.Hole[:]), h.Net(i)))
		if h.Shown && !seat.Folded {
			k.tellAll(g, fmt.Sprintf("%s shows %s: %s.", s.p.Name, poker.List(seat.Hole[:], poker.Card.Long), h.Score(i)))
		}
	}
	for i, s := range g.in {
		if won := h.Seats[i].Won; won > 0 {
			k.tellAll(g, fmt.Sprintf("%s wins %s.%s", s.p.Name, num(won), pokerWhy(h, i)))
			if h.Shown && pot >= pokerCryPot*g.row.Big && won > pot/2 {
				k.gw.NPCSays(g.npc, fmt.Sprintf("%s takes a pot of %s with %s!", s.p.Name, tunarText(won), h.Score(i)))
			}
		}
	}
	if h.Taken > 0 {
		k.tellAll(g, fmt.Sprintf("The house keeps %s.", num(h.Taken)))
	}
	log.Printf("Poker: hand %d at %s's: board %s; %s; pot %d, house %d", g.number, g.row.NPC, poker.Cards(h.Board), strings.Join(words, ", "), pot, h.Taken)
}

// count tells the economy's ledger what went from whom to whom, and what the
// house took: what the losers are down is what the winners are up and that.
func (k *Poker) count(g *pokerGame, h *poker.Hand) {
	to, up := 0, 0
	for i, s := range g.in {
		down := -h.Net(i)
		for down > 0 {
			for up == 0 && to < len(g.in) {
				if n := h.Net(to); n > 0 {
					up = n
				} else {
					to++
				}
			}
			if to == len(g.in) {
				economy.Spent(economy.PokerRake, s.id, s.p.Name, down)
				break
			}
			n := min(down, up)
			economy.Moved(economy.PokerPot, s.id, s.p.Name, g.in[to].id, g.in[to].p.Name, n)
			down, up = down-n, up-n
			if up == 0 {
				to++
			}
		}
	}
}
