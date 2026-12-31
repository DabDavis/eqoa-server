package handlers

import (
	"encoding/binary"
	"fmt"
	"log"
	"math/rand/v2"
	"net"
	"runtime/debug"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/eqoa/pkg/pkg/buffer"
	"github.com/eqoa/server/internal/chess"
	"github.com/eqoa/server/internal/database"
	"github.com/eqoa/server/internal/economy"
	"github.com/eqoa/server/internal/entity"
	"github.com/eqoa/server/internal/protocol"
	"github.com/eqoa/server/internal/session"
)

// chess.go: the chess tables of Muniel's Tea Garden (jibrish, 2026-12-31: "create a
// chess game in muniels tea garden, players should play against each other, put 4
// tables. They can bet each other up to 100k for a game. Put an ELO rating system in
// the game with a leaderboard", "make it timed chess, not blitz but 10 minutes per
// side"). internal/chess has the rules and the ratings, database/chess.go the tables,
// protocol/opcodes_chess.go the messages.
//
// A table is an NPC row whose name is in chesstables. Talked to, it opens the client's
// window on it: the first player sits down with a bet, or none; the next sees that bet
// and plays for it, or leaves it. Colours are drawn by lot. The server keeps the board,
// the clocks and the bets; the client is told which moves it may make. Anyone else
// who talks to the table watches.
//
// Each side has chessClock for all its moves. A clock runs whether its player is there or
// not: one who walks off or loses the connection may come back to the table until it is
// out. Until both have moved, either may call the game off, which moves no tunar and
// no rating.
//
// Tunar: both bets leave the purses as the game begins and stand in its row; the end
// pays them out in one transaction with the ratings, onto the row of a player who has
// left the world. A payment that fails is tried again until it is made, the table kept.
// The house takes nothing.
//
// A restart carries the games: Hold keeps their clocks as they stand and stops them, each
// is read back from its row, and its clocks stand still until both players are in the
// world, at most chessHold. When neither came back, the game is called off. A server
// that ends with no warning has kept the clocks within chessKeep.
//
// A player with a game to play is always at its table: one who comes in again is told of
// it, and its client is sent it, wherever the player stands (attendLocked).
//
// A Hardcore character trades with no one, so it bets with no one (hcrules.go). Two
// players of one house (one account or one address) play unrated: a rating would be anyone's who has
// two windows.

const (
	chessClock = 10 * time.Minute
	chessHold  = 3 * time.Minute
	chessTick  = 500 * time.Millisecond
	// chessReadEvery is how old the tables' rows and places may be.
	chessReadEvery = 15 * time.Second
	// chessPayAgain is how long after a payment that failed it is tried again.
	chessPayAgain = 5 * time.Second
	// chessKeep is how often a running clock is kept in its game's row.
	chessKeep = 10 * time.Second
	// chessAsks is how many asks a character may make in chessAsksIn; more are dropped.
	chessAsks   = 15
	chessAsksIn = time.Second
	// chessCall is how often one player's wish for a game is called out to everyone near.
	chessCall = 30 * time.Second
	// chessLeadersFor is how old the leaderboard shown may be.
	chessLeadersFor = 3 * time.Second
	// chessLast is how long a table shows the last game played there.
	chessLast = 2 * time.Minute
	// chessReach is how far from the table a player may play or wait.
	chessReach = 30
	// chessShown is how many of the last moves the client is sent.
	chessShown = 24
	// chessLeaders is how many players the leaderboard shows.
	chessLeaders = 50
	// chessDrawAgain is how many moves (both sides') a side waits to offer a draw again.
	chessDrawAgain = 6

	chessNoWindowLine = "Your game can't show the chess board. Update it, or play on PC, Android or in the browser."
	chessFarLine      = "You are too far from the chess table."
)

// What a client asks (protocol.OpcodeChessData).
const (
	chessAskClose = iota + 1
	chessAskSit
	chessAskRise
	chessAskPlay
	chessAskMove
	chessAskResign
	chessAskDraw
	chessAskNoDraw
	chessAskLeaders
	chessAskCallOff
	chessAskAccept
)

// A table's phases, as the client is told them.
const (
	chessFree = iota
	chessWaiting
	chessPlaying
	chessOver
	chessShut
)

type chessSide struct {
	char          uint32
	name          string
	rating, moved int
	left          time.Duration
	offered       int // the moves made when it last offered a draw, -1 never
}

type chessGame struct {
	id     int64
	g      *chess.Game
	sides  [2]chessSide
	bet    int
	rated  bool
	turnAt time.Time // since when the clock of the side to move runs
	held   time.Time // the clocks stand still until then; zero: they run
	draw   int       // the side that offers a draw, -1 neither
	end    *chessEnd // how it ended, its payment still to be made; nil while it is played
	payAt  time.Time
	result string // what the window says of the end, once paid
	paidAt time.Time
	keptAt time.Time // when its clocks were last kept
}

type chessEnd struct {
	winner int // -1 a draw
	void   bool
	why    string
	text   string
}

type chessWait struct {
	id     uint32
	p      *entity.Player
	bet    int
	rating int
}

type chessTable struct {
	npc     string
	key     string
	open    bool
	most    int
	id      entity.EntityID // 0: it stands nowhere now
	placed  bool            // it stood at x, z, where a game being played still is
	world   uint8
	x, z    float32
	version uint32 // of what the client is shown
	wait    *chessWait
	game    *chessGame // played, or the last one played
}

func (t *chessTable) playing() bool { return t.game != nil && t.game.result == "" }

// Chess runs the tables.
type Chess struct {
	db       *database.SQLiteDB
	inv      *database.InventoryStore
	gw       *entity.World
	now      func() time.Time
	lot      func() int                    // the side of the one who waited
	addr     func(*net.UDPAddr) net.IP     // a session's player's address
	finished func(database.ChessEnd) error // tests: a payment that fails

	mu      sync.Mutex
	tables  map[string]*chessTable
	readAt  time.Time
	version uint32
	offers  uint32
	halted  bool // the server is about to go: nothing is done or written
	called  map[uint32]time.Time
	asks    map[uint32]chessAsking
	top     []database.ChessRating
	topAt   time.Time
}

// chessAsking is how many asks a character made since at.
type chessAsking struct {
	at time.Time
	n  int
}

var chessTables atomic.Pointer[Chess]

// ChessTables is the running tables, or nil.
func ChessTables() *Chess { return chessTables.Load() }

// NewChess reads the tables and the games a stopped server was playing.
func NewChess(db *database.SQLiteDB, inv *database.InventoryStore, gw *entity.World) *Chess {
	c := &Chess{db: db, inv: inv, gw: gw, now: time.Now, lot: func() int { return rand.IntN(2) }, tables: map[string]*chessTable{},
		called: map[uint32]time.Time{}, asks: map[uint32]chessAsking{},
		version: uint32(time.Now().Unix()) << 8} // a session kept through a restart has seen none of these
	c.mu.Lock()
	defer c.mu.Unlock()
	c.readLocked()
	c.resumeLocked()
	return c
}

// Start makes them the running tables and tends them.
func (c *Chess) Start() {
	chessTables.Store(c)
	go func() {
		for range time.Tick(chessTick) {
			c.tend()
		}
	}()
}

// Hold stops the tables as the server is about to go (on), their clocks kept as they
// stand; off, a restart did not happen and they go on from there.
func (c *Chess) Hold(on bool) {
	if c == nil {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if on == c.halted {
		return
	}
	now := c.now()
	for _, t := range c.tables {
		if on && t.wait != nil { // no one waits over a restart, and is told so
			c.stopWaiting(t)
		}
		if !t.playing() || t.game.end != nil {
			continue
		}
		g := t.game
		if on && g.held.IsZero() && !c.flagLocked(t, now) {
			s := &g.sides[g.g.Turn]
			s.left -= now.Sub(g.turnAt)
			g.turnAt = now
			c.keepLocked(g, 0)
		}
		g.turnAt = now
	}
	c.halted = on
	if !on { // what was asked meanwhile was not heard
		for _, t := range c.tables {
			c.changed(t)
		}
	}
}

// chessMoved writes a lost bet in the ledger (a test's look).
var chessMoved = economy.Moved

// stopWaiting takes who waits at t off it, and tells them.
func (c *Chess) stopWaiting(t *chessTable) {
	if s := c.gw.FindSessionByEntityID(t.wait.p.ServerID); s != nil {
		SendColoredChat(s, "You are no longer waiting for a chess game at "+t.npc+".", 255, 215, 90)
	}
	t.wait = nil
	c.changed(t)
}

// keepLocked keeps a game's moves and clocks, the running one spent less.
func (c *Chess) keepLocked(g *chessGame, spent time.Duration) {
	left := [2]time.Duration{g.sides[0].left, g.sides[1].left}
	left[g.g.Turn] = max(left[g.g.Turn]-spent, 0)
	g.keptAt = c.now()
	if err := c.db.ChessMoved(g.id, g.g.Record(), left[0].Milliseconds(), left[1].Milliseconds()); err != nil {
		log.Printf("Chess: keeping game %d: %v", g.id, err)
	}
}

// SetPlayerIP gives the tables what tells two players of one house.
func (c *Chess) SetPlayerIP(addr func(*net.UDPAddr) net.IP) {
	if c != nil {
		c.mu.Lock()
		c.addr = addr
		c.mu.Unlock()
	}
}

// Refresh reads the tables again: a GM's change.
func (c *Chess) Refresh() {
	if c != nil {
		c.mu.Lock()
		c.readLocked()
		c.mu.Unlock()
	}
}

func chessKey(npc string) string { return strings.ToLower(strings.TrimSpace(npc)) }

// readLocked reads the rows and where each table stands. A table whose row is gone is
// shut; one with a game goes on until its end.
func (c *Chess) readLocked() {
	c.readAt = c.now()
	rows, err := c.db.ChessTables()
	if err != nil {
		log.Printf("Chess: %v", err)
		return
	}
	names, seen := map[string]bool{}, map[string]bool{}
	for _, r := range rows {
		key := chessKey(r.NPC)
		names[key], seen[key] = true, true
		t := c.tables[key]
		if t == nil {
			t = &chessTable{key: key}
			c.tables[key] = t
		}
		if t.npc != r.NPC || t.open != r.Open || t.most != r.MostBet {
			t.npc, t.open, t.most = r.NPC, r.Open, r.MostBet
			c.changed(t)
		}
	}
	for key, t := range c.tables {
		if !seen[key] && t.open {
			t.open = false
			c.changed(t)
		}
	}
	for key, t := range c.tables {
		if t.playing() {
			names[key] = true // its row gone, its game goes on
		}
	}
	if c.gw == nil || len(names) == 0 {
		return
	}
	spots := c.gw.NPCSpotsNamed(names)
	for key, t := range c.tables {
		t.id = 0
		if s := spots[key]; len(s) > 0 {
			t.id, t.placed, t.world, t.x, t.z = s[0].ID, true, s[0].World, s[0].X, s[0].Z
		}
	}
}

func (c *Chess) resumeLocked() {
	games, err := c.db.ChessRunning()
	if err != nil {
		log.Printf("Chess: reading the games being played: %v", err)
		return
	}
	for _, row := range games {
		key := chessKey(row.NPC)
		t := c.tables[key]
		if t == nil {
			t = &chessTable{key: key, npc: row.NPC}
			c.tables[key] = t
		}
		g := &chessGame{id: row.ID, bet: row.Bet, rated: row.Rated, draw: -1, held: c.now().Add(chessHold)}
		for i, s := range row.Sides {
			g.sides[i] = chessSide{char: s.ServerID, name: s.Name, left: time.Duration(s.MS) * time.Millisecond, offered: -1, rating: c.rating(s.ServerID)}
		}
		if g.g, err = chess.Replay(row.Moves); err != nil || t.playing() {
			log.Printf("Chess: game %d cannot go on (%v): called off", row.ID, err)
			g.g = chess.NewGame()
			g.end = &chessEnd{winner: -1, void: true, why: "restart", text: "The game was called off."}
			if t.playing() {
				c.payLocked(t, g)
				continue
			}
		} else {
			log.Printf("Chess: game %d at %s goes on: %s and %s, %d moves", row.ID, t.npc, g.sides[0].name, g.sides[1].name, len(g.g.Moved))
		}
		t.game = g
		c.changed(t)
		c.overLocked(t) // it had ended as the server stopped
	}
}

func (c *Chess) rating(char uint32) int {
	r, err := c.db.ChessRatingOf(char, chess.RatingStart)
	if err != nil {
		log.Printf("Chess: the rating of %d: %v", char, err)
		return chess.RatingStart
	}
	return r.Rating
}

// changed has everyone at t told how it stands.
func (c *Chess) changed(t *chessTable) {
	c.version++
	t.version = c.version
}

// --- who may play ---

// near is whether p stands at t. A table that is nowhere is far from everyone, but not
// for those who play at it: a GM who takes it away ends no game.
func (c *Chess) near(t *chessTable, p *entity.Player) bool {
	if t.playing() && t.side(p.CharServerID) >= 0 {
		return !t.placed || c.gw.StandsNear(p, t.world, t.x, t.z, chessReach)
	}
	return t.id != 0 && c.gw.StandsNear(p, t.world, t.x, t.z, chessReach)
}

// busy is the table a character plays or waits at.
func (c *Chess) busy(char uint32) *chessTable {
	for _, t := range c.tables {
		if t.wait != nil && t.wait.p.CharServerID == char || t.playing() && t.side(char) >= 0 {
			return t
		}
	}
	return nil
}

// busyLine is what one who waits or plays at t is told elsewhere.
func (t *chessTable) busyLine() string {
	if t.playing() {
		return fmt.Sprintf("You are already playing at %s.", t.npc)
	}
	return fmt.Sprintf("You are already waiting at %s.", t.npc)
}

// side is the side a character plays at t, -1 neither.
func (t *chessTable) side(char uint32) int {
	if t.game != nil {
		for i := range t.game.sides {
			if t.game.sides[i].char == char {
				return i
			}
		}
	}
	return -1
}

// sameHouse is whether two players are one account's or come from one address.
func (c *Chess) sameHouse(a, b *entity.Player) bool {
	sa, sb := c.gw.FindSessionByEntityID(a.ServerID), c.gw.FindSessionByEntityID(b.ServerID)
	if sa == nil || sb == nil {
		return false
	}
	if id := sa.AccountID(); id != 0 && id == sb.AccountID() {
		return true
	}
	if c.addr == nil || sa.RemoteAddr() == nil || sb.RemoteAddr() == nil {
		return false
	}
	ip := c.addr(sa.RemoteAddr())
	return ip != nil && ip.Equal(c.addr(sb.RemoteAddr()))
}

// --- talking and asking ---

// SendChessOffer offers the session's client the chess window.
func SendChessOffer(sess *session.Session) {
	queueReliable(sess, protocol.OpcodeChess, build(protocol.OpcodeChess, 6, func(w *buffer.Writer) { w.WriteUint32(1) }))
}

// Talk is a talk to npc: a chess table's window when it is one, else false.
func (c *Chess) Talk(sess *session.Session, p *entity.Player, npc *entity.NPC) bool {
	if c == nil || sess == nil || p == nil || npc == nil {
		return false
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	t := c.tables[chessKey(npc.Name)]
	if t == nil {
		return false
	}
	forgetDialogs(p)
	if has, _ := sess.Chess(); !has {
		SendErrorMessage(sess, chessNoWindowLine)
		return true
	}
	if at := c.busy(p.CharServerID); at != nil && at != t && at.playing() {
		SendErrorMessage(sess, fmt.Sprintf("Your game at %s is still going.", at.npc))
		return true
	}
	if t.id == 0 {
		t.placed = true
		t.id, t.world, t.x, t.z = npc.ServerID, npc.World, npc.X, npc.Z
	}
	sess.SetChessAt(t.key)
	c.tell(sess, p, t, true)
	return true
}

// RegisterHandlers registers the answer to the offer and the window's asks.
func (c *Chess) RegisterHandlers(r *Registry) {
	r.Register(protocol.OpcodeChess, func(sess *session.Session, msg *protocol.Message) error {
		if data := msg.Data(); len(data) >= 4 {
			sess.SetChess(binary.LittleEndian.Uint32(data) != 0)
		}
		return nil
	})
	r.Register(protocol.OpcodeChessData, c.HandleAsk)
}

// HandleAsk is the window's asks; one cut short, or that no longer fits how the table
// stands, only has the client told how it does.
func (c *Chess) HandleAsk(sess *session.Session, msg *protocol.Message) error {
	defer func() { // a fault of the tables' own is no reason to end the server
		if err := recover(); err != nil {
			log.Printf("Chess: FAULT in an ask (%x): %v\n%s", msg.Data(), err, debug.Stack())
		}
	}()
	data := msg.Data()
	has, at := sess.Chess()
	if !has || len(data) < 1 {
		return nil
	}
	p := c.gw.LivePlayerOf(sess)
	if p == nil {
		return nil
	}
	ask, body := data[0], data[1:]
	switch ask {
	case chessAskClose:
		// of the table it names: one that comes late, of a table left, shuts no other
		if name, ok := readWide(buffer.NewReader(body)); ok && chessKey(name) == at {
			sess.SetChessAt("")
		}
		return nil
	case chessAskSit, chessAskRise, chessAskPlay, chessAskMove, chessAskResign, chessAskDraw, chessAskNoDraw, chessAskLeaders, chessAskCallOff, chessAskAccept:
	default:
		return nil
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.halted {
		return nil
	}
	now := c.now()
	a := c.asks[p.CharServerID]
	if now.Sub(a.at) >= chessAsksIn {
		a = chessAsking{at: now}
	}
	a.n++
	c.asks[p.CharServerID] = a
	if a.n > chessAsks {
		return nil
	}
	if ask == chessAskLeaders {
		c.leadersLocked(sess, p)
		return nil
	}
	t := c.tables[at]
	if t == nil {
		return nil
	}
	if why := c.askLocked(t, p, ask, body); why != "" {
		SendErrorMessage(sess, why)
	}
	c.tell(sess, p, t, false) // refused or not, how it stands
	c.pushLocked()
	return nil
}

// askLocked does what is asked; what it says is why not.
func (c *Chess) askLocked(t *chessTable, p *entity.Player, ask byte, body []byte) string {
	char := p.CharServerID
	switch ask {
	case chessAskRise:
		if t.wait != nil && t.wait.p.CharServerID == char {
			t.wait = nil
			c.changed(t)
		}
		return ""
	case chessAskSit, chessAskPlay:
		if len(body) < 4 {
			return ""
		}
		n := binary.LittleEndian.Uint32(body)
		if ask == chessAskSit {
			return c.sitLocked(t, p, n)
		}
		return c.playLocked(t, p, n)
	}
	side := t.side(char)
	if side < 0 || !t.playing() || t.game.end != nil {
		return ""
	}
	g := t.game
	if ask != chessAskResign && ask != chessAskCallOff && !c.near(t, p) {
		return chessFarLine
	}
	switch ask {
	case chessAskMove:
		if len(body) < 5 || g.g.Turn != side || int(binary.LittleEndian.Uint16(body[3:])) != len(g.g.Moved) {
			return ""
		}
		now := c.now()
		if c.flagLocked(t, now) {
			return ""
		}
		spent := time.Duration(0)
		if g.held.IsZero() {
			spent = now.Sub(g.turnAt)
		}
		if !g.g.Move(chess.Move{From: body[0], To: body[1], Promo: body[2]}) {
			return "That move isn't allowed."
		}
		g.sides[side].left -= spent
		g.turnAt = now
		if g.draw == 1-side { // moving on turns the other's offer down
			g.draw = -1
		}
		c.changed(t)
		c.keepLocked(g, 0)
		c.overLocked(t)
	case chessAskCallOff, chessAskResign:
		if g.mayCallOff() {
			c.endLocked(t, chessEnd{winner: -1, void: true, why: "called off", text: fmt.Sprintf("%s called the game off.", g.sides[side].name)})
			return ""
		}
		if ask == chessAskCallOff { // the other moved first: never a resignation
			return "You have both moved, so the game can't be called off now."
		}
		c.endLocked(t, chessEnd{winner: 1 - side, why: "resigned", text: fmt.Sprintf("%s resigned.", g.sides[side].name)})
	case chessAskDraw, chessAskAccept:
		switch {
		case ask == chessAskAccept && g.draw != 1-side:
			return "The draw offer is gone."
		case g.draw == 1-side:
			c.endLocked(t, chessEnd{winner: -1, why: "agreed", text: "A draw was agreed."})
		case g.draw == side:
		case g.sides[side].offered >= 0 && len(g.g.Moved)-g.sides[side].offered < chessDrawAgain:
			return "You offered a draw a moment ago. Play on a little first."
		default:
			g.draw, g.sides[side].offered = side, len(g.g.Moved)
			c.changed(t)
		}
	case chessAskNoDraw:
		if g.draw == 1-side {
			g.draw = -1
			c.changed(t)
		}
	}
	return ""
}

// mayCallOff is whether the game has not begun in earnest: not both have moved.
func (g *chessGame) mayCallOff() bool { return len(g.g.Moved) < 2 }

// mayBet is why p may not bet, "" when it may.
func (c *Chess) mayBet(p *entity.Player, bet int) string {
	switch {
	case bet == 0:
		return ""
	case p.HardcoreBound():
		return "A Hardcore character can't bet. You can play for no bet."
	case heldPurse(c.gw, p) < bet:
		return fmt.Sprintf("You don't carry %s.", tunarText(bet))
	}
	return ""
}

func (c *Chess) sitLocked(t *chessTable, p *entity.Player, bet uint32) string {
	switch at := c.busy(p.CharServerID); {
	case t.playing() || t.wait != nil:
		return "Someone else sat down first."
	case at != nil:
		return at.busyLine()
	case !t.open:
		return "This table is closed."
	case p.IsDead():
		return ""
	case !c.near(t, p):
		return chessFarLine
	case bet > uint32(t.most):
		return fmt.Sprintf("The most you can bet here is %s.", tunarText(t.most))
	}
	if why := c.mayBet(p, int(bet)); why != "" {
		return why
	}
	c.offers++
	t.wait = &chessWait{id: c.offers, p: p, bet: int(bet), rating: c.rating(p.CharServerID)}
	t.game = nil
	c.changed(t)
	if now := c.now(); now.Sub(c.called[p.CharServerID]) >= chessCall { // sitting and rising is no way to shout
		c.called[p.CharServerID] = now
		c.say(t, fmt.Sprintf("%s (%d) is looking for a game of chess%s. Who will play?", p.Name, t.wait.rating, forBet(int(bet))))
	}
	return ""
}

func forBet(bet int) string {
	if bet == 0 {
		return ""
	}
	return " for " + tunarText(bet)
}

// playLocked is p taking the offer: both bets into the game, and it begins.
func (c *Chess) playLocked(t *chessTable, p *entity.Player, offer uint32) string {
	w := t.wait
	if w == nil || w.id != offer { // gone, or another's with another bet
		return "That offer is gone."
	}
	switch at := c.busy(p.CharServerID); {
	case w.p.CharServerID == p.CharServerID:
		return ""
	case at != nil:
		return at.busyLine()
	case p.IsDead():
		return ""
	case !c.near(t, p):
		return chessFarLine
	case !c.waitsStill(t):
		t.wait = nil
		c.changed(t)
		return "That offer is gone."
	}
	if why := c.mayBet(p, w.bet); why != "" {
		return why
	}
	g := &chessGame{g: chess.NewGame(), bet: w.bet, rated: !c.sameHouse(w.p, p), draw: -1, turnAt: c.now()}
	first := c.lot()
	players := [2]*entity.Player{}
	players[first], players[1-first] = w.p, p
	for i, q := range players {
		g.sides[i] = chessSide{char: q.CharServerID, name: q.Name, rating: c.rating(q.CharServerID), left: chessClock, offered: -1}
	}
	if why := c.beginLocked(t, g, players); why != "" {
		return why
	}
	t.wait, t.game = nil, g
	c.changed(t)
	rated := ""
	if !g.rated {
		rated = " (unrated)"
	}
	log.Printf("Chess: game %d at %s: %s (white) and %s bet %d each%s", g.id, t.npc, g.sides[0].name, g.sides[1].name, g.bet, rated)
	if now := c.now(); now.Sub(c.called[p.CharServerID]) >= chessCall {
		c.called[p.CharServerID] = now
		c.say(t, fmt.Sprintf("%s plays White against %s%s.", g.sides[0].name, g.sides[1].name, forBet(g.bet)))
	}
	for _, q := range players {
		if s := c.gw.FindSessionByEntityID(q.ServerID); s != nil {
			if g.bet > 0 {
				sendPurse(s, c.gw, q)
			}
			if has, _ := s.Chess(); has { // the one who waited may have shut the window
				s.SetChessAt(t.key)
				c.tell(s, q, t, true)
			}
			if !g.rated {
				SendColoredChat(s, "This game is unrated: two players in one house don't change their ratings.", 255, 215, 90)
			}
		}
	}
	return ""
}

// beginLocked takes both bets and keeps the game's row.
func (c *Chess) beginLocked(t *chessTable, g *chessGame, players [2]*entity.Player) string {
	defer lockPurses(players[0].CharServerID, players[1].CharServerID)()
	var purses []database.ChessPurse
	back := func() {
		for i := range purses {
			changePurse(c.gw, players[i], g.bet)
		}
	}
	if g.bet > 0 {
		for _, q := range players {
			purse, ok := changePurse(c.gw, q, -g.bet)
			if !ok {
				back()
				return fmt.Sprintf("%s doesn't carry %s now.", q.Name, tunarText(g.bet))
			}
			purses = append(purses, database.ChessPurse{ServerID: q.CharServerID, Held: true, Now: purse})
		}
	}
	row := database.ChessGame{NPC: t.npc, Bet: g.bet, Rated: g.rated}
	for i, s := range g.sides {
		row.Sides[i] = database.ChessPlayer{ServerID: s.char, Name: s.name, MS: s.left.Milliseconds()}
	}
	id, err := c.db.ChessBegin(row, purses, c.now())
	if err != nil {
		log.Printf("Chess: beginning a game at %s: %v", t.npc, err)
		back()
		return "The game couldn't be started. Try again."
	}
	g.id = id
	return ""
}

// --- the end ---

// overLocked ends a game its moves have ended.
func (c *Chess) overLocked(t *chessTable) {
	g := t.game
	if g == nil || g.end != nil || g.result != "" {
		return
	}
	draw := func(why, text string) { c.endLocked(t, chessEnd{winner: -1, why: why, text: text}) }
	switch g.g.Over() {
	case chess.Checkmate:
		winner := 1 - g.g.Turn
		c.endLocked(t, chessEnd{winner: winner, why: "checkmate", text: "Checkmate."})
	case chess.Stalemate:
		draw("stalemate", "Stalemate: a draw.")
	case chess.Repetition:
		draw("repetition", "A draw: the same position came three times.")
	case chess.FiftyMoves:
		draw("fifty moves", "A draw: fifty moves without a capture or a pawn move.")
	case chess.DeadDraw:
		draw("dead", "A draw: neither side can checkmate.")
	}
}

// flagLocked ends a game whose side to move is out of time, and is whether it did.
func (c *Chess) flagLocked(t *chessTable, now time.Time) bool {
	g := t.game
	if !g.held.IsZero() || g.end != nil {
		return false
	}
	side := g.g.Turn
	if now.Sub(g.turnAt) < g.sides[side].left {
		return false
	}
	g.sides[side].left = 0
	name := g.sides[side].name
	switch {
	case g.mayCallOff():
		c.endLocked(t, chessEnd{winner: -1, void: true, why: "never begun", text: fmt.Sprintf("%s never moved. The game was called off.", name)})
	case g.g.Bare(1 - side):
		c.endLocked(t, chessEnd{winner: -1, why: "time, bare king", text: fmt.Sprintf("%s ran out of time, but a lone king can't checkmate: a draw.", name)})
	default:
		c.endLocked(t, chessEnd{winner: 1 - side, why: "time", text: fmt.Sprintf("%s ran out of time.", name)})
	}
	return true
}

func (c *Chess) endLocked(t *chessTable, e chessEnd) {
	g := t.game
	if g.end != nil || g.result != "" {
		return
	}
	if s := &g.sides[g.g.Turn]; g.held.IsZero() && s.left > 0 {
		s.left = max(s.left-c.now().Sub(g.turnAt), 0)
	}
	g.end = &e
	c.changed(t)
	c.payLocked(t, g)
}

// payLocked pays an ended game's bets and moves the ratings. On a failure nothing is
// changed, and it is tried again (tend).
func (c *Chess) payLocked(t *chessTable, g *chessGame) {
	e := g.end
	g.payAt = c.now().Add(chessPayAgain)
	end := database.ChessEnd{Result: "draw", Reason: e.why, Moves: g.g.Record(), New: chess.RatingStart,
		MS: [2]int64{g.sides[0].left.Milliseconds(), g.sides[1].left.Milliseconds()}}
	score, pays := 0.5, [2]int{g.bet, g.bet}
	switch {
	case e.void:
		end.Result = "void"
	case e.winner == 0:
		end.Result, score, pays = "white", 1, [2]int{2 * g.bet, 0}
	case e.winner == 1:
		end.Result, score, pays = "black", 0, [2]int{0, 2 * g.bet}
	}
	if g.rated && !e.void {
		end.Rate = func(a, b, gamesA, gamesB int) (int, int) { return chess.Rate(a, b, gamesA, gamesB, score) }
	}
	moved, ok, err := c.settle(g, end, pays)
	if err != nil {
		log.Printf("Chess: game %d ended (%s) and is not paid yet: %v", g.id, e.why, err)
		return
	}
	if !ok {
		log.Printf("Chess: game %d had been paid already", g.id)
	} else if e.winner >= 0 && g.bet > 0 {
		w, l := g.sides[e.winner], g.sides[1-e.winner]
		chessMoved(economy.ChessBet, l.char, l.name, w.char, w.name, g.bet)
	}
	for i := range g.sides {
		g.sides[i].moved = moved[i]
		g.sides[i].rating += moved[i]
	}
	g.result, g.paidAt = e.text, c.now()
	switch {
	case e.winner >= 0 && g.bet > 0:
		g.result += fmt.Sprintf(" %s wins %s.", g.sides[e.winner].name, tunarText(2*g.bet))
	case e.winner >= 0:
		g.result += fmt.Sprintf(" %s wins.", g.sides[e.winner].name)
	case g.bet > 0:
		g.result += " Both bets went back."
	}
	log.Printf("Chess: game %d at %s: %s, %s (%d moves), %s %+d, %s %+d, bet %d each", g.id, t.npc, end.Result, e.why, len(g.g.Moved),
		g.sides[0].name, moved[0], g.sides[1].name, moved[1], g.bet)
	c.changed(t)
	if !e.void {
		c.say(t, g.result)
	}
	for _, s := range g.sides {
		p := c.gw.PlayerOfCharacter(s.char)
		if p == nil {
			continue
		}
		if sess := c.gw.FindSessionByEntityID(p.ServerID); sess != nil {
			if g.bet > 0 {
				sendPurse(sess, c.gw, p)
			}
			if _, at := sess.Chess(); at != t.key { // its window is shut: told in chat
				SendColoredChat(sess, "Chess: "+g.result, 255, 215, 90)
			}
		}
	}
}

// settle is the end's one transaction, with the purses the game holds changed and, when
// it fails, changed back.
func (c *Chess) settle(g *chessGame, end database.ChessEnd, pays [2]int) (moved [2]int, ok bool, err error) {
	defer lockPurses(g.sides[0].char, g.sides[1].char)()
	var held [2]*entity.Player
	undo := func() {
		for i, p := range held {
			if p != nil {
				changePurse(c.gw, p, -pays[i])
			}
		}
	}
	for i, s := range g.sides {
		if pays[i] == 0 {
			continue
		}
		x := database.ChessPurse{ServerID: s.char, Add: pays[i]}
		// one who is out of the world, or still coming in, is paid onto its row
		if p := c.gw.CharacterPurse(s.char); p != nil {
			if purse, took := changePurse(c.gw, p, pays[i]); took {
				held[i], x.Held, x.Now = p, true, purse
			}
		}
		end.Purses = append(end.Purses, x)
	}
	if c.finished != nil {
		err = c.finished(end)
	}
	if err == nil {
		moved, ok, err = c.db.ChessFinish(g.id, end, c.now())
	}
	if err != nil || !ok {
		undo()
	}
	return moved, ok, err
}

// --- tending ---

// waitsStill is whether the one who waits at t still can: there, alive, and good for
// the bet.
func (c *Chess) waitsStill(t *chessTable) bool {
	w := t.wait
	return t.open && c.gw.IsLivePlayer(w.p) && !w.p.IsDead() && c.near(t, w.p) && c.mayBet(w.p, w.bet) == ""
}

// tend is a tick: the waits that ended, the clocks that ran out, the games a restart
// held, the payments still to be made, and everyone at a table told what changed.
func (c *Chess) tend() {
	defer func() {
		if err := recover(); err != nil {
			log.Printf("Chess: FAULT tending the tables: %v\n%s", err, debug.Stack())
		}
	}()
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.halted {
		return
	}
	now := c.now()
	if now.Sub(c.readAt) >= chessReadEvery {
		c.readLocked()
		for char, a := range c.asks {
			if now.Sub(a.at) >= chessAsksIn {
				delete(c.asks, char)
			}
		}
		for char, at := range c.called {
			if now.Sub(at) >= chessCall {
				delete(c.called, char)
			}
		}
	}
	for _, t := range c.tables {
		if t.wait != nil && !c.waitsStill(t) {
			c.stopWaiting(t)
		}
		if !t.playing() {
			if t.game != nil && now.Sub(t.game.paidAt) >= chessLast {
				t.game = nil
				c.changed(t)
			}
			continue
		}
		g := t.game
		switch {
		case g.end != nil:
			if !now.Before(g.payAt) {
				c.payLocked(t, g)
			}
		case !g.held.IsZero():
			there := 0
			for _, s := range g.sides {
				if p := c.gw.PlayerOfCharacter(s.char); p != nil && c.gw.IsLivePlayer(p) {
					there++
				}
			}
			switch {
			case there == 2 || there == 1 && !now.Before(g.held):
				g.held, g.turnAt = time.Time{}, now
				c.changed(t)
				for _, s := range g.sides {
					if sess := c.sessionOf(s.char); sess != nil {
						SendColoredChat(sess, fmt.Sprintf("Your chess game at %s goes on. It is %s's move.", t.npc, g.sides[g.g.Turn].name), 255, 215, 90)
					}
				}
			case !now.Before(g.held):
				c.endLocked(t, chessEnd{winner: -1, void: true, why: "restart", text: "Neither player came back. The game was called off."})
			}
		default:
			if !c.flagLocked(t, now) && now.Sub(g.keptAt) >= chessKeep {
				c.keepLocked(g, now.Sub(g.turnAt))
			}
		}
		c.attendLocked(t)
	}
	c.pushLocked()
}

// sessionOf is the session of a character in the world, or nil.
func (c *Chess) sessionOf(char uint32) *session.Session {
	p := c.gw.PlayerOfCharacter(char)
	if p == nil || !c.gw.IsLivePlayer(p) {
		return nil
	}
	return c.gw.FindSessionByEntityID(p.ServerID)
}

// attendLocked has those who play at t at its table: one who came into the world again
// is told that its game goes on, and its client is sent it from now on.
func (c *Chess) attendLocked(t *chessTable) {
	g := t.game
	if !t.playing() || g.end != nil {
		return
	}
	for i, s := range g.sides {
		sess := c.sessionOf(s.char)
		if sess == nil || !sess.CharacterInWorld() {
			continue
		}
		if has, at := sess.Chess(); has && at != t.key {
			sess.SetChessAt(t.key)
			left := s.left
			if g.held.IsZero() && g.g.Turn == i {
				left -= c.now().Sub(g.turnAt)
			}
			left = max(left, 0).Round(time.Second)
			SendColoredChat(sess, fmt.Sprintf("Your chess game against %s is still going, with %d:%02d left on your clock. Talk to %s to play on.",
				g.sides[1-i].name, int(left.Minutes()), int(left.Seconds())%60, t.npc), 255, 215, 90)
		}
	}
}

// say is said by the table to everyone near it.
func (c *Chess) say(t *chessTable, line string) {
	if t.id != 0 {
		c.gw.NPCSays(t.id, line)
	}
}

// pushLocked tells every client at a table what changed there since it was told.
func (c *Chess) pushLocked() {
	if c.gw.SessionManager == nil {
		return
	}
	c.gw.SessionManager.ForEach(func(s *session.Session) bool {
		_, at := s.Chess()
		if at == "" || !s.CharacterInWorld() {
			return true
		}
		if t := c.tables[at]; t != nil && s.TakeChess(t.version) {
			if p := c.gw.SessionPlayer(s); p != nil {
				c.send(s, p, t, false)
			}
		}
		return true
	})
}

// tell sends the table's standing, told before or not.
func (c *Chess) tell(s *session.Session, p *entity.Player, t *chessTable, open bool) {
	s.TakeChess(t.version)
	c.send(s, p, t, open)
}

func chessString(w *buffer.Writer, s string) { writeString8(w, s, 512) }

func chessShort(n int) uint16 { return uint16(min(max(n, 0), 0xFFFF)) }

func (c *Chess) send(s *session.Session, p *entity.Player, t *chessTable, open bool) {
	queueReliable(s, protocol.OpcodeChessData, build(protocol.OpcodeChessData, 4096, func(w *buffer.Writer) {
		g := t.game
		var flags, phase, you, turn, draw byte
		bet, offer, made := 0, uint32(0), 0
		var sides [2]chessSide
		board := chess.Start().Board
		last := [2]byte{255, 255}
		var moves, result string
		var legal []chess.Move
		if open {
			flags |= 1
		}
		switch {
		case g != nil:
			sides, bet = g.sides, g.bet
			board, turn, made = g.g.Board, byte(g.g.Turn), len(g.g.Moved)
			phase, draw, you = chessPlaying, byte(g.draw+1), byte(t.side(p.CharServerID)+1)
			result = g.result
			if g.result != "" {
				phase = chessOver
			} else if g.end != nil {
				result = g.end.text
			} else {
				if g.held.IsZero() {
					sides[turn].left = max(sides[turn].left-c.now().Sub(g.turnAt), 0)
				} else {
					flags |= 16
				}
				if you == turn+1 {
					legal = g.g.Legal()
				}
				if g.mayCallOff() {
					flags |= 8
				}
			}
			if g.end != nil {
				flags |= 16
			}
			if g.rated {
				flags |= 2
			}
			if g.g.Check() {
				flags |= 4
			}
			if made > 0 {
				m := g.g.Moved[made-1]
				last = [2]byte{m.From, m.To}
			}
			moves = strings.Join(g.g.SAN[max(0, made-chessShown):], " ")
		case t.wait != nil:
			phase, bet, offer = chessWaiting, t.wait.bet, t.wait.id
			sides[0] = chessSide{name: t.wait.p.Name, rating: t.wait.rating, left: chessClock}
			if t.wait.p.CharServerID == p.CharServerID {
				you = 3
			}
		case !t.open:
			phase = chessShut
		}
		w.WriteByte(1)
		w.WriteByte(1)
		w.WriteByte(flags)
		chessString(w, t.npc)
		w.WriteByte(phase)
		w.WriteByte(you)
		w.WriteUint32(uint32(t.most))
		w.WriteUint32(uint32(bet))
		w.WriteUint32(offer)
		for _, d := range sides {
			chessString(w, d.name)
			w.WriteUint16(chessShort(d.rating))
			w.WriteInt16(int16(d.moved))
			w.WriteUint32(uint32(d.left.Milliseconds()))
		}
		w.WriteByte(turn)
		w.WriteByte(draw)
		w.WriteBytes(board[:])
		w.WriteBytes(last[:])
		w.WriteUint16(chessShort(made))
		chessString(w, moves)
		chessString(w, result)
		w.WriteByte(byte(len(legal))) // a position has 218 at most
		for _, m := range legal {
			w.WriteBytes([]byte{m.From, m.To, m.Promo})
		}
	}))
}

// leadersLocked sends the leaderboard, and the player's own place.
func (c *Chess) leadersLocked(sess *session.Session, p *entity.Player) {
	top, err := c.top, error(nil)
	if now := c.now(); c.topAt.IsZero() || now.Sub(c.topAt) >= chessLeadersFor {
		if top, err = c.db.ChessLeaders(chessLeaders); err == nil {
			c.top, c.topAt = top, now
		}
	}
	mine, err2 := c.db.ChessRatingOf(p.CharServerID, chess.RatingStart)
	if err != nil || err2 != nil {
		log.Printf("Chess: the leaderboard: %v %v", err, err2)
		return
	}
	queueReliable(sess, protocol.OpcodeChessData, build(protocol.OpcodeChessData, 4096, func(w *buffer.Writer) {
		w.WriteByte(1)
		w.WriteByte(2)
		w.WriteByte(database.ChessRanked)
		w.WriteByte(byte(len(top)))
		record := func(r database.ChessRating) {
			for _, n := range []int{r.Rating, r.Wins, r.Losses, r.Draws} {
				w.WriteUint16(chessShort(n))
			}
		}
		for _, r := range top {
			chessString(w, r.Name)
			record(r)
		}
		w.WriteUint16(chessShort(mine.Rank))
		record(mine)
	}))
}
