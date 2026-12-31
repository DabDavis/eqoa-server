package handlers

import (
	"encoding/binary"
	"errors"
	"math/rand/v2"
	"net"
	"strings"
	"testing"
	"time"

	"github.com/eqoa/server/internal/chess"
	"github.com/eqoa/server/internal/database"
	"github.com/eqoa/server/internal/economy"
	"github.com/eqoa/server/internal/entity"
	"github.com/eqoa/server/internal/protocol"
	"github.com/eqoa/server/internal/session"
)

type chessSeat struct {
	s *session.Session
	p *entity.Player
}

// chessFixture is two chess tables and four players beside them.
type chessFixture struct {
	t    *testing.T
	db   *database.SQLiteDB
	inv  *database.InventoryStore
	w    *entity.World
	mgr  *session.Manager
	c    *Chess
	now  time.Time
	npcs [2]*entity.NPC
	all  []*chessSeat
}

func newChessFixture(t *testing.T, purses ...int) *chessFixture {
	db, err := database.NewSQLite(t.TempDir() + "/chess.db")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	f := &chessFixture{t: t, db: db, inv: database.NewInventoryStore(db), w: entity.NewWorld(), mgr: session.NewManager(), now: time.Date(2026, 12, 31, 12, 0, 0, 0, time.UTC)}
	f.w.SessionManager = f.mgr
	for i, name := range []string{"Chess Table One", "Chess Table Two"} {
		f.npcs[i] = &entity.NPC{ServerID: entity.EntityID(3301 + i), Name: name, NPCType: 0x80, X: 23450, Y: 54, Z: 19640 + float32(i)*10, SpawnX: 23450, SpawnY: 54, SpawnZ: 19640 + float32(i)*10}
		f.w.NPCs[f.npcs[i].ServerID] = f.npcs[i]
		if _, err := db.Exec(`INSERT INTO chesstables (npc) VALUES (?)`, name); err != nil {
			t.Fatal(err)
		}
	}
	store := database.NewSQLiteCharacterStore(db)
	for i, purse := range purses {
		rec := &database.CharacterRecord{CharName: []string{"Ann", "Bob", "Cat", "Dov"}[i], AccountID: i + 1, Level: 20}
		if err := store.Create(rec); err != nil {
			t.Fatal(err)
		}
		if err := f.inv.SetPurse(rec.ServerID, purse); err != nil {
			t.Fatal(err)
		}
		n := byte(i + 1)
		s := f.mgr.CreateSession(&net.UDPAddr{IP: net.IPv4(10, 0, 0, n), Port: 7000 + i}, uint32(n), 1, 1, 2, true)
		p := &entity.Player{ServerID: entity.EntityID(1000 + i), CharServerID: rec.ServerID, Name: rec.CharName, X: 23451, Y: 54, Z: 19641, Level: 20, HP: 100}
		s.SetCharacterInWorld(true)
		s.SetChess(true)
		f.all = append(f.all, &chessSeat{s, p})
		f.enter(i)
	}
	f.restart()
	return f
}

// enter puts player i in the world as a login does.
func (f *chessFixture) enter(i int) {
	a := f.all[i]
	f.w.Players[a.p.ServerID] = a.p
	a.s.SetECSEntity(a.p)
	f.w.ReadPurse(a.p, f.row(i))
}

func (f *chessFixture) leave(i int) { delete(f.w.Players, f.all[i].p.ServerID) }

// restart is the tables of a server just started.
func (f *chessFixture) restart() {
	f.c = &Chess{}
	c := NewChess(f.db, f.inv, f.w)
	c.now = func() time.Time { return f.now }
	c.lot = func() int { return 0 } // who waited plays White
	for _, t := range c.tables {
		if t.game != nil {
			t.game.held = f.now.Add(chessHold)
		}
	}
	c.readAt = f.now
	f.c = c
}

func (f *chessFixture) row(i int) int {
	f.t.Helper()
	n, err := f.inv.PurseOf(f.all[i].p.CharServerID)
	if err != nil {
		f.t.Fatal(err)
	}
	return n
}

// purses holds every purse, as the game has it and as its row does, to want.
func (f *chessFixture) purses(want ...int) {
	f.t.Helper()
	for i, n := range want {
		if f.row(i) != n || f.w.Players[f.all[i].p.ServerID] != nil && f.all[i].p.Tunar != n {
			f.t.Errorf("%s holds %d (its row %d), want %d", f.all[i].p.Name, f.all[i].p.Tunar, f.row(i), n)
		}
	}
}

func (f *chessFixture) talk(i, table int) {
	f.t.Helper()
	if !f.c.Talk(f.all[i].s, f.all[i].p, f.npcs[table]) {
		f.t.Fatal("not a table")
	}
}

func (f *chessFixture) ask(i int, body ...byte) {
	f.t.Helper()
	clear(f.c.asks) // a test's clock stands still
	m := protocol.NewMessage(protocol.MessageTypeReliable, protocol.OpcodeChessData)
	m.SetData(body)
	if err := f.c.HandleAsk(f.all[i].s, m); err != nil {
		f.t.Fatal(err)
	}
}

func (f *chessFixture) askNum(i int, ask byte, n int) {
	f.t.Helper()
	f.ask(i, binary.LittleEndian.AppendUint32([]byte{ask}, uint32(n))...)
}

// begin has White (player a) and Black (b) begin a game for bet at table one.
func (f *chessFixture) begin(a, b, bet int) *chessGame {
	f.t.Helper()
	f.talk(a, 0)
	f.talk(b, 0)
	f.askNum(a, chessAskSit, bet)
	t := f.table()
	if t.wait == nil {
		f.t.Fatalf("no one waits: %q", f.heard(a))
	}
	f.askNum(b, chessAskPlay, int(t.wait.id))
	if !t.playing() {
		f.t.Fatalf("no game: %q", f.heard(b))
	}
	return t.game
}

func (f *chessFixture) table() *chessTable { return f.c.tables["chess table one"] }

// play makes the moves, turn about, White's player first.
func (f *chessFixture) play(moves string) {
	f.t.Helper()
	for _, m := range strings.Fields(moves) {
		g := f.table().game
		mv, err := chess.ParseMove(m)
		if err != nil {
			f.t.Fatal(err)
		}
		made := len(g.g.Moved)
		f.move(f.who(g.sides[g.g.Turn].char), mv, made)
		if len(g.g.Moved) != made+1 {
			f.t.Fatalf("%s not made", m)
		}
	}
}

func (f *chessFixture) who(char uint32) int {
	for i, a := range f.all {
		if a.p.CharServerID == char {
			return i
		}
	}
	f.t.Fatal("no such player")
	return -1
}

func (f *chessFixture) move(i int, m chess.Move, made int) {
	f.t.Helper()
	f.ask(i, chessAskMove, m.From, m.To, m.Promo, byte(made), byte(made>>8))
}

func (f *chessFixture) heard(i int) []string {
	return append(chatLines(f.all[i].s, protocol.OpcodeErrorMessage), chatLines(f.all[i].s, protocol.OpcodeColoredChat)...)
}

func (f *chessFixture) rating(i int) database.ChessRating {
	f.t.Helper()
	r, err := f.db.ChessRatingOf(f.all[i].p.CharServerID, chess.RatingStart)
	if err != nil {
		f.t.Fatal(err)
	}
	return r
}

const foolsMate = "f2f3 e7e5 g2g4 d8h4"

func TestChessBetAndMate(t *testing.T) {
	f := newChessFixture(t, 150000, 100000, 5)
	g := f.begin(0, 1, 100000)
	f.purses(50000, 0, 5) // both bets stand in the game
	held := func() int64 { // what the ledger counts as on its way
		w, err := database.MeasureTunarWealth(f.db, 0, 0)
		if err != nil {
			t.Fatal(err)
		}
		return int64(w.Escrow)
	}
	if n := held(); n != 200000 {
		t.Errorf("the ledger sees %d held", n)
	}
	if !g.rated {
		t.Error("two houses play rated")
	}
	f.play(foolsMate)
	f.purses(50000, 200000, 5)
	if n := held(); n != 0 {
		t.Errorf("the ledger sees %d held after the end", n)
	}
	a, b := f.rating(0), f.rating(1)
	if a.Rating != 1180 || a.Losses != 1 || a.Games != 1 || b.Rating != 1220 || b.Wins != 1 || a.Rank != 0 {
		t.Errorf("ratings %+v %+v", a, b)
	}
	if f.table().playing() || g.result != "Checkmate. Bob wins 200,000 tunar." {
		t.Errorf("result %q", g.result)
	}
	// the last game is shown a while, then the table is as new
	f.now = f.now.Add(chessLast - time.Second)
	f.c.tend()
	if f.table().game != g {
		t.Error("the last game was taken off at once")
	}
	f.now = f.now.Add(time.Second)
	f.c.tend()
	if f.table().game != nil {
		t.Error("the last game stands for ever")
	}
	// a second end pays nothing
	if _, ok, err := f.db.ChessFinish(g.id, database.ChessEnd{Result: "white", Purses: []database.ChessPurse{{ServerID: f.all[0].p.CharServerID, Add: 200000}}}, f.now); ok || err != nil {
		t.Errorf("ended twice: %v %v", ok, err)
	}
	f.ask(0, chessAskResign)
	f.purses(50000, 200000, 5)
	// and the table is free for the next
	f.begin(1, 2, 5)
	f.purses(50000, 199995, 0)
}

func TestChessRefusals(t *testing.T) {
	f := newChessFixture(t, 500000, 1000, 1000)
	f.talk(0, 0)
	f.talk(1, 0)
	for _, bet := range []int{100001, 1 << 31, 0xFFFFFFFF} {
		f.askNum(0, chessAskSit, bet)
	}
	if f.table().wait != nil {
		t.Fatal("a bet past the most was taken")
	}
	f.askNum(1, chessAskSit, 1001)
	if f.table().wait != nil {
		t.Fatal("a bet past the purse was taken")
	}
	f.askNum(0, chessAskSit, 5000)
	w := f.table().wait
	f.askNum(0, chessAskPlay, int(w.id)) // against itself
	f.askNum(1, chessAskPlay, int(w.id)) // cannot pay
	f.askNum(1, chessAskSit, 0)          // the seat is taken
	if f.table().game != nil || f.table().wait != w {
		t.Fatal("a game out of nothing")
	}
	// an old offer's number: the bet was changed under the click
	f.ask(0, chessAskRise)
	f.askNum(0, chessAskSit, 1000)
	f.askNum(1, chessAskPlay, int(w.id))
	if f.table().game != nil {
		t.Fatal("played for a bet not seen")
	}
	// at one table at a time
	f.talk(0, 1)
	f.askNum(0, chessAskSit, 0)
	if f.c.tables["chess table two"].wait != nil {
		t.Error("waits at two tables")
	}
	// one who spent the bet no longer waits
	movePurse(f.inv, f.w, f.all[0].p, -499500)
	f.c.tend()
	if f.table().wait != nil {
		t.Error("waits with nothing to bet")
	}
	f.purses(500, 1000, 1000)
	// far off
	f.talk(0, 0)
	f.all[0].p.X += 40
	f.askNum(0, chessAskSit, 0)
	if f.table().wait != nil {
		t.Error("sat down from afar")
	}
	f.all[0].p.X -= 40
	// shut by a GM
	f.db.Exec(`UPDATE chesstables SET open = 0`)
	f.c.Refresh()
	f.askNum(0, chessAskSit, 0)
	if f.table().wait != nil {
		t.Error("sat at a shut table")
	}
	// a client without the window
	f.all[2].s.SetChess(false)
	f.talk(2, 0)
	if h := f.heard(2); len(h) != 1 || h[0] != chessNoWindowLine {
		t.Errorf("%q", h)
	}
	// cut short, and unknown
	for _, b := range [][]byte{{}, {2}, {2, 1, 2}, {4}, {5, 1}, {99, 1, 2, 3, 4, 5}, {0}} {
		f.ask(0, b...)
	}
}

func TestChessHardcoreBets(t *testing.T) {
	f := newChessFixture(t, 1000, 1000)
	entity.SetHardcoreOn(true)
	t.Cleanup(func() { entity.SetHardcoreOn(false) })
	f.all[1].p.Hardcore = true
	f.talk(0, 0)
	f.talk(1, 0)
	f.askNum(0, chessAskSit, 100)
	f.askNum(1, chessAskPlay, int(f.table().wait.id))
	if f.table().game != nil {
		t.Fatal("a Hardcore character bet")
	}
	f.ask(0, chessAskRise)
	f.begin(0, 1, 0)
}

func TestChessMovesAreHeld(t *testing.T) {
	f := newChessFixture(t, 0, 0, 0)
	g := f.begin(0, 1, 0)
	e4 := chess.Move{From: 12, To: 28}
	f.move(1, e4, 0)                           // not its turn
	f.move(2, e4, 0)                           // a watcher
	f.move(0, e4, 1)                           // for another position
	f.move(0, chess.Move{From: 12, To: 36}, 0) // no such move
	f.move(0, chess.Move{From: 200, To: 255, Promo: 9}, 0)
	if len(g.g.Moved) != 0 {
		t.Fatalf("made %v", g.g.Moved)
	}
	f.all[0].p.Z += 60
	f.move(0, e4, 0)
	if len(g.g.Moved) != 0 {
		t.Fatal("moved from afar")
	}
	f.all[0].p.Z -= 60
	f.move(0, e4, 0)
	if len(g.g.Moved) != 1 {
		t.Fatal("the control: not made")
	}
}

func TestChessClocks(t *testing.T) {
	f := newChessFixture(t, 1000, 1000)
	g := f.begin(0, 1, 1000)
	f.now = f.now.Add(4 * time.Minute)
	f.play("e2e4")
	f.now = f.now.Add(time.Minute)
	f.play("e7e5")
	if g.sides[0].left != 6*time.Minute || g.sides[1].left != 9*time.Minute {
		t.Fatalf("clocks %v %v", g.sides[0].left, g.sides[1].left)
	}
	f.now = f.now.Add(6*time.Minute - time.Second)
	f.c.tend()
	if !f.table().playing() {
		t.Fatal("ended early")
	}
	f.now = f.now.Add(time.Second)
	f.move(0, chess.Move{From: 6, To: 21}, 2) // too late, before the tick has seen it
	if f.table().playing() || len(g.g.Moved) != 2 || g.sides[0].left != 0 {
		t.Fatal("a move after the time was out")
	}
	f.purses(0, 2000)

	// White never moves: called off, no rating
	r := f.rating(0)
	f.askNum(1, chessAskSit, 500)
	f.askNum(0, chessAskPlay, 0)
	f.ask(1, chessAskRise)
	g = f.begin(1, 0, 0)
	f.now = f.now.Add(chessClock)
	f.c.tend()
	if f.table().playing() || f.rating(0) != r || !strings.Contains(g.result, "called off") {
		t.Errorf("%q", g.result)
	}
}

func TestChessTimeAgainstABareKing(t *testing.T) {
	f := newChessFixture(t, 100, 100)
	g := f.begin(0, 1, 100)
	f.play("e2e4 e7e5")
	for sq, q := range g.g.Board { // Black is left its king
		if q > 6 && q != 12 {
			g.g.Board[sq] = 0
		}
	}
	f.now = f.now.Add(chessClock)
	f.c.tend()
	if g.end == nil || g.end.winner != -1 {
		t.Fatalf("%+v", g.end)
	}
	f.purses(100, 100)
}

func TestChessCallOffResignDraw(t *testing.T) {
	f := newChessFixture(t, 1000, 1000)
	f.begin(0, 1, 300)
	f.play("e2e4")
	f.ask(1, chessAskResign)
	f.purses(1000, 1000)
	if f.rating(0).Games+f.rating(1).Games != 0 {
		t.Error("a game called off was rated")
	}
	f.begin(0, 1, 300)
	f.play("e2e4 e7e5")
	f.ask(0, chessAskResign)
	f.purses(700, 1300)
	g := f.begin(0, 1, 300)
	f.play("e2e4 e7e5")
	f.ask(0, chessAskDraw)
	f.ask(0, chessAskDraw) // its own again: no agreement
	if g.end != nil || g.draw != 0 {
		t.Fatal("one agreed with itself")
	}
	f.play("g1f3")
	if g.draw != 0 {
		t.Fatal("its own move took the offer back")
	}
	f.ask(1, chessAskNoDraw)
	f.ask(0, chessAskDraw)
	if g.draw != -1 {
		t.Fatal("offered again at once")
	}
	f.ask(1, chessAskDraw)
	f.ask(0, chessAskDraw)
	f.purses(700, 1300)
	if f.rating(0).Draws != 1 || f.rating(1).Draws != 1 || !strings.HasSuffix(g.result, "Both bets went back.") {
		t.Errorf("%+v %q", f.rating(0), g.result)
	}
}

// A winner who has left the world is paid onto its row, and holds it at its next login.
func TestChessPaysOneAway(t *testing.T) {
	f := newChessFixture(t, 1000, 1000)
	f.begin(0, 1, 1000)
	f.play("e2e4 e7e5")
	f.leave(1)
	f.now = f.now.Add(chessClock)
	f.c.tend()
	f.purses(0, 2000)
	f.enter(1)
	f.purses(0, 2000)
}

// A payment that fails changes nothing and is made later, once.
func TestChessPaymentTriedAgain(t *testing.T) {
	f := newChessFixture(t, 1000, 1000)
	f.begin(0, 1, 1000)
	f.play("e2e4 e7e5")
	f.c.finished = func(database.ChessEnd) error { return errors.New("the disk is full") }
	f.ask(0, chessAskResign)
	f.purses(0, 0)
	f.ask(1, chessAskResign) // it has ended: no other end
	f.askNum(1, chessAskSit, 0)
	f.c.finished = nil
	f.c.tend()
	f.purses(0, 0) // not before its time
	f.now = f.now.Add(chessPayAgain)
	f.c.tend()
	f.c.tend()
	f.purses(0, 2000)
}

func TestChessRestart(t *testing.T) {
	f := newChessFixture(t, 1000, 1000)
	f.begin(0, 1, 1000)
	f.now = f.now.Add(2 * time.Minute)
	f.play("e2e4 e7e5")
	f.leave(0)
	f.leave(1)
	f.restart()
	g := f.table().game
	if g == nil || len(g.g.Moved) != 2 || g.sides[0].left != 8*time.Minute || g.bet != 1000 {
		t.Fatalf("read back %+v", g)
	}
	f.now = f.now.Add(2 * time.Minute)
	f.c.tend()
	if g.held.IsZero() {
		t.Fatal("the clocks run with no one there")
	}
	f.enter(0)
	f.enter(1)
	f.c.tend()
	if !g.held.IsZero() || g.sides[0].left != 8*time.Minute {
		t.Fatal("the clocks stand with both there")
	}
	f.talk(0, 0)
	f.talk(1, 0)
	f.play("f2f3 d8h4 g2g3 h4g3")
	// neither comes back: called off
	f.leave(0)
	f.leave(1)
	f.restart()
	f.now = f.now.Add(chessHold)
	f.c.tend()
	f.purses(1000, 1000)
	if n, _ := f.db.ChessRunning(); len(n) != 0 {
		t.Error("it still runs")
	}
	// stopped between the mate and its payment
	f.enter(0)
	f.enter(1)
	f.begin(0, 1, 1000)
	f.play("f2f3 e7e5 g2g4")
	f.c.finished = func(database.ChessEnd) error { return errors.New("stopped") }
	f.play("d8h4")
	f.purses(0, 0)
	f.restart()
	f.purses(0, 2000)
}

func TestChessOneHouse(t *testing.T) {
	f := newChessFixture(t, 100, 100)
	f.c.SetPlayerIP(func(a *net.UDPAddr) net.IP { return net.IPv4(1, 2, 3, 4) })
	f.begin(0, 1, 100)
	f.play(foolsMate)
	f.purses(0, 200)
	if f.rating(1).Games != 0 {
		t.Error("rated")
	}
}

func TestChessLeaders(t *testing.T) {
	f := newChessFixture(t, 0, 0, 0)
	for i := range 5 {
		if i == 4 {
			if r := f.rating(1); r.Rank != 0 {
				t.Errorf("ranked after four: %+v", r)
			}
		}
		f.begin(0, 1, 0)
		f.play(foolsMate)
	}
	top, err := f.db.ChessLeaders(10)
	if err != nil || len(top) != 2 || top[0].Name != "Bob" || top[1].Name != "Ann" || top[0].Wins != 5 || f.rating(1).Rank != 1 || f.rating(0).Rank != 2 {
		t.Errorf("%+v %v", top, err)
	}
	f.db.Exec(`DELETE FROM characters WHERE charName = 'Bob'`)
	if f.rating(0).Rank != 1 {
		t.Error("a character deleted holds its place")
	}
}

// Whatever is asked, by anyone, in any order, no tunar is made or lost.
func TestChessCrowd(t *testing.T) {
	f := newChessFixture(t, 40000, 40000, 40000, 40000)
	r := rand.New(rand.NewPCG(7, 7))
	f.c.lot = func() int { return r.IntN(2) }
	games := 0
	for n := range 6000 {
		i := r.IntN(4)
		at := f.c.busy(f.all[i].p.CharServerID)
		switch k := r.IntN(40); {
		case f.w.Players[f.all[i].p.ServerID] == nil:
			f.enter(i)
		case k == 0:
			f.leave(i)
		case k == 1:
			f.now = f.now.Add(time.Duration(r.IntN(300)) * time.Second)
			f.c.tend()
		case k == 2 && r.IntN(5) == 0:
			f.restart()
			f.c.lot = func() int { return r.IntN(2) }
		case k < 5 || at == nil:
			f.talk(i, r.IntN(2))
			f.askNum(i, chessAskSit, r.IntN(20000))
			for _, x := range f.c.tables {
				if x.wait != nil {
					f.askNum(i, chessAskPlay, int(x.wait.id))
				}
			}
		case k < 36 && at.playing() && len(at.game.g.Legal()) > 0:
			f.all[i].s.SetChessAt(at.key)
			ms := at.game.g.Legal()
			f.move(i, ms[r.IntN(len(ms))], len(at.game.g.Moved))
		default:
			f.ask(i, byte(k%12), byte(r.IntN(9)), 0, 0, 0, 0)
		}
		if n%50 == 0 {
			sum := 0
			for j := range f.all {
				sum += f.row(j)
			}
			run, err := f.db.ChessRunning()
			if err != nil {
				t.Fatal(err)
			}
			for _, g := range run {
				sum += 2 * g.Bet
			}
			if sum != 160000 {
				t.Fatalf("step %d: %d tunar of 160000", n, sum)
			}
		}
	}
	f.db.QueryRow(`SELECT COUNT(*) FROM chessgames WHERE result != ''`).Scan(&games)
	if games < 20 {
		t.Errorf("only %d games", games)
	}
	t.Log(games, "games")
}

// chessBody is the last table message a client was sent.
func chessBody(s *session.Session) []byte {
	var last []byte
	for _, m := range s.Queue().PeekPending() {
		if m.Opcode == protocol.OpcodeChessData && len(m.Data()) > 4 && m.Data()[3] == 1 {
			last = m.Data()[2:]
		}
	}
	return last
}

// The board goes to both players and a watcher, the moves only to whose turn it is.
func TestChessWire(t *testing.T) {
	f := newChessFixture(t, 0, 0, 0)
	f.talk(2, 0)
	f.begin(0, 1, 0)
	f.c.tend()
	legal := func(i int) byte { b := chessBody(f.all[i].s); return b[len(b)-1-0] }
	b := chessBody(f.all[0].s)
	if b == nil || len(b) < 60 || b[len(b)-3*20-1] != 20 {
		t.Fatalf("White's: % x", b)
	}
	for _, i := range []int{1, 2} {
		if chessBody(f.all[i].s) == nil || legal(i) != 0 {
			t.Errorf("player %d: % x", i, chessBody(f.all[i].s))
		}
	}
	t.Logf("%x", b)
}

// Calling a game off that the other's move has just begun is no resignation.
func TestChessCallOffTooLate(t *testing.T) {
	f := newChessFixture(t, 1000, 1000)
	g := f.begin(0, 1, 1000)
	f.play("e2e4 e7e5")
	f.heard(0)
	f.ask(0, chessAskCallOff)
	if g.end != nil || g.result != "" {
		t.Fatalf("it ended: %q", g.result)
	}
	if h := f.heard(0); len(h) != 1 || !strings.Contains(h[0], "can't be called off") {
		t.Errorf("told %q", h)
	}
	f.purses(0, 0)
	f.ask(0, chessAskResign) // the control
	f.purses(0, 2000)
	f.begin(0, 1, 0)
	f.play("e2e4")
	f.ask(0, chessAskCallOff)
	if f.table().playing() {
		t.Error("not called off")
	}
}

// Taking a draw that is no longer offered offers none.
func TestChessDrawGone(t *testing.T) {
	f := newChessFixture(t, 0, 0)
	g := f.begin(0, 1, 0)
	f.play("e2e4 e7e5")
	f.ask(1, chessAskAccept)
	if g.draw != -1 || g.end != nil {
		t.Fatal("an answer to nothing is an offer")
	}
	f.ask(0, chessAskDraw)
	f.ask(1, chessAskAccept)
	if f.table().playing() {
		t.Error("the draw was not taken")
	}
}

// A table's row, or its NPC, taken away by a GM as a game is played there: it is played on.
func TestChessTableTakenAway(t *testing.T) {
	f := newChessFixture(t, 500, 500)
	f.begin(0, 1, 500)
	f.play("e2e4")
	f.db.Exec(`DELETE FROM chesstables WHERE npc = 'Chess Table One'`)
	f.c.Refresh()
	f.play("e7e5")
	delete(f.w.NPCs, f.npcs[0].ServerID)
	f.c.Refresh()
	f.play("g1f3 b8c6")
	f.restart()
	f.c.tend()
	f.play("f1b5")
	f.ask(0, chessAskResign)
	f.purses(0, 1000)
	f.askNum(0, chessAskSit, 0)
	if f.table().wait != nil {
		t.Error("sat at a table that is gone")
	}
}

// A restart takes no time from anyone and gives none back.
func TestChessHoldKeepsTheClocks(t *testing.T) {
	f := newChessFixture(t, 0, 0)
	g := f.begin(0, 1, 0)
	f.play("e2e4 e7e5")
	f.now = f.now.Add(9 * time.Minute)
	f.c.Hold(true)
	f.now = f.now.Add(5 * time.Minute)
	f.c.tend()
	f.move(0, chess.Move{From: 6, To: 21}, 2)
	if g.end != nil || len(g.g.Moved) != 2 {
		t.Fatal("played or ended while held")
	}
	c := f.c
	f.restart() // the new process
	if left := f.table().game.sides[0].left; left != time.Minute {
		t.Errorf("White has %v after the restart, want 1m", left)
	}
	f.c = c // or it did not happen
	f.c.Hold(false)
	f.c.tend()
	if g.end != nil {
		t.Fatal("the hold counted")
	}
	f.now = f.now.Add(time.Minute)
	f.c.tend()
	if g.end == nil {
		t.Error("the clock did not go on")
	}
}

// A server that ends with no word has kept the running clock lately.
func TestChessClockIsKeptAsItRuns(t *testing.T) {
	f := newChessFixture(t, 0, 0)
	g := f.begin(0, 1, 0)
	f.play("e2e4 e7e5")
	for range 30 {
		f.now = f.now.Add(6 * time.Second)
		f.c.tend()
	}
	if g.sides[0].left != chessClock {
		t.Fatalf("keeping the clock ran it: %v", g.sides[0].left)
	}
	f.restart()
	if left := f.table().game.sides[0].left; left < 7*time.Minute || left > 7*time.Minute+chessKeep {
		t.Errorf("White has %v after 3 minutes", left)
	}
}

// One who comes back into the world is told of its game and sent it.
func TestChessPlayerComesBack(t *testing.T) {
	f := newChessFixture(t, 0, 0)
	f.begin(0, 1, 0)
	f.play("e2e4 e7e5")
	f.leave(1)
	f.c.tend()
	f.enter(1)
	f.all[1].s.SetChess(true) // a new session's: at no table
	f.heard(1)
	f.c.tend()
	f.c.tend()
	h := f.heard(1)
	if _, at := f.all[1].s.Chess(); at != "chess table one" || len(h) != 1 || !strings.Contains(h[0], "against Ann is still going, with 10:00 left") {
		t.Errorf("at %q, told %q", at, h)
	}
	// and another table does not take it from its own
	f.talk(1, 1)
	if _, at := f.all[1].s.Chess(); at != "chess table one" {
		t.Errorf("at %q", at)
	}
}

// Sitting and rising is called out once, and what is asked past the most is dropped.
func TestChessSpam(t *testing.T) {
	f := newChessFixture(t, 0, 0)
	f.talk(0, 0)
	f.heard(1)
	said := 0
	for range 20 {
		f.askNum(0, chessAskSit, 0)
		f.ask(0, chessAskRise)
	}
	if said = len(f.c.called); said != 1 {
		t.Errorf("%d callers", said)
	}
	n := len(f.all[0].s.Queue().PeekPending())
	m := protocol.NewMessage(protocol.MessageTypeReliable, protocol.OpcodeChessData)
	m.SetData([]byte{chessAskLeaders})
	clear(f.c.asks)
	for range 200 {
		f.c.HandleAsk(f.all[0].s, m)
	}
	m.SetData([]byte{77})
	f.c.HandleAsk(f.all[0].s, m)
	if got := len(f.all[0].s.Queue().PeekPending()) - n; got != chessAsks {
		t.Errorf("%d answers to 201 asks, want %d", got, chessAsks)
	}
}

// A close that comes late, of a table left, does not shut the one opened since.
func TestChessLateClose(t *testing.T) {
	f := newChessFixture(t, 0)
	body := func(name string) []byte {
		b := binary.LittleEndian.AppendUint32([]byte{chessAskClose}, uint32(len(name)))
		for _, c := range name {
			b = append(b, byte(c), 0)
		}
		return b
	}
	f.talk(0, 0)
	f.talk(0, 1)
	f.ask(0, body("Chess Table One")...)
	if _, at := f.all[0].s.Chess(); at != "chess table two" {
		t.Errorf("at %q", at)
	}
	f.ask(0, body("Chess Table Two")...)
	if _, at := f.all[0].s.Chess(); at != "" {
		t.Errorf("at %q after its own close", at)
	}
}

// Two characters of one account play unrated, wherever they connect from.
func TestChessBetweenOneAccountsCharactersIsUnrated(t *testing.T) {
	f := newChessFixture(t, 500, 500)
	f.all[0].s.SetAccountID(7)
	f.all[1].s.SetAccountID(7)
	if g := f.begin(0, 1, 100); g.rated {
		t.Error("one account plays rated")
	}
}

// Who waits as the server restarts is told that it waits no more, and one who waits is
// not told that it plays.
func TestChessWaitOverARestart(t *testing.T) {
	f := newChessFixture(t, 0, 0)
	f.talk(0, 0)
	f.askNum(0, chessAskSit, 0)
	f.talk(0, 1)
	f.heard(0)
	f.askNum(0, chessAskSit, 0)
	if h := f.heard(0); len(h) != 1 || h[0] != "You are already waiting at Chess Table One." {
		t.Errorf("told %q", h)
	}
	f.c.Hold(true)
	if h := f.heard(0); f.table().wait != nil || len(h) == 0 || !strings.Contains(h[len(h)-1], "no longer waiting") {
		t.Errorf("told %q", h)
	}
}

// A lost bet is in the ledger once, a draw's is not.
func TestChessBetInTheLedger(t *testing.T) {
	f := newChessFixture(t, 1000, 1000)
	type move struct {
		from, to uint32
		n        int
	}
	var got []move
	was := chessMoved
	defer func() { chessMoved = was }()
	chessMoved = func(_ economy.Source, from uint32, _ string, to uint32, _ string, n int) { got = append(got, move{from, to, n}) }
	f.begin(0, 1, 300)
	f.play(foolsMate)
	f.begin(0, 1, 300)
	f.play("e2e4 e7e5")
	f.ask(0, chessAskDraw)
	f.ask(1, chessAskAccept)
	if len(got) != 1 || got[0] != (move{f.all[0].p.CharServerID, f.all[1].p.CharServerID, 300}) {
		t.Errorf("the ledger: %+v", got)
	}
}
