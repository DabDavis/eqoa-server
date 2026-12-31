package handlers

import (
	"encoding/binary"
	"fmt"
	"math/rand/v2"
	"net"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"
	"unicode/utf16"

	"github.com/eqoa/server/internal/database"
	"github.com/eqoa/server/internal/entity"
	"github.com/eqoa/server/internal/poker"
	"github.com/eqoa/server/internal/protocol"
	"github.com/eqoa/server/internal/session"
)

type pokerPlayer struct {
	char     uint32
	name     string
	account  int
	ip       byte
	p        *entity.Player // nil out of the world
	s        *session.Session
	box      uint32
	answers  []string
	question string
	said     []string
}

type pokerFixture struct {
	t     *testing.T
	path  string
	db    *database.SQLiteDB
	inv   *database.InventoryStore
	store *database.SQLiteCharacterStore
	w     *entity.World
	mgr   *session.Manager
	k     *Poker
	npc   *entity.NPC
	ps    []*pokerPlayer
	due   []func()
	port  int
	deck  []poker.Card
}

func newPokerFixture(t *testing.T, purses ...int) *pokerFixture {
	t.Helper()
	f := &pokerFixture{t: t, path: filepath.Join(t.TempDir(), "poker.db"), port: 7100}
	f.open()
	f.exec(`INSERT INTO pokertables (npc) VALUES ('Dealer')`)
	for i, purse := range purses {
		rec := &database.CharacterRecord{CharName: "Player" + string(rune('a'+i)), AccountID: i + 1, Level: 30}
		if err := f.store.Create(rec); err != nil {
			t.Fatal(err)
		}
		f.exec(`UPDATE characters SET tunar = ? WHERE serverid = ?`, purse, rec.ServerID)
		f.ps = append(f.ps, &pokerPlayer{char: rec.ServerID, name: rec.CharName, account: i + 1, ip: byte(i + 1)})
	}
	f.start()
	for _, q := range f.ps {
		f.login(q)
	}
	return f
}

func (f *pokerFixture) open() {
	db, err := database.NewSQLite(f.path)
	if err != nil {
		f.t.Fatal(err)
	}
	f.db, f.inv, f.store = db, database.NewInventoryStore(db), database.NewSQLiteCharacterStore(db)
	f.t.Cleanup(func() { db.Close() })
}

// start is a server starting on the database as it lies.
func (f *pokerFixture) start() {
	f.due = nil
	f.w, f.mgr = entity.NewWorld(), session.NewManager()
	f.w.SessionManager = f.mgr
	f.npc = &entity.NPC{ServerID: 3401, Name: "Dealer", NPCType: 0x80, X: 100, Y: 54, Z: 100, SpawnX: 100, SpawnY: 54, SpawnZ: 100}
	f.w.NPCs[f.npc.ServerID] = f.npc
	f.k = NewPoker(f.db, f.inv, f.w)
	f.k.after = func(_ time.Duration, fn func()) { f.due = append(f.due, fn) }
	f.k.address = func(s *session.Session) string { return s.RemoteAddr().IP.String() }
	f.k.deck = func() ([]poker.Card, error) {
		if f.deck != nil {
			return f.deck, nil
		}
		return poker.Shuffled()
	}
}

func (f *pokerFixture) exec(q string, args ...any) {
	f.t.Helper()
	if _, err := f.db.Exec(q, args...); err != nil {
		f.t.Fatal(err)
	}
}

func (f *pokerFixture) one(q string, args ...any) (n int) {
	f.t.Helper()
	if err := f.db.QueryRow(q, args...).Scan(&n); err != nil {
		f.t.Fatal(err)
	}
	return
}

func (f *pokerFixture) row(q *pokerPlayer) int {
	return f.one(`SELECT tunar FROM characters WHERE serverid = ?`, q.char)
}
func (f *pokerFixture) chips(q *pokerPlayer) int {
	return f.one(`SELECT COALESCE(SUM(chips), 0) FROM pokerseats WHERE serverid = ?`, q.char)
}

func (f *pokerFixture) login(q *pokerPlayer) {
	f.port++
	q.s = f.mgr.CreateSession(&net.UDPAddr{IP: net.IPv4(10, 0, 0, q.ip), Port: f.port}, uint32(f.port), 1, 1, 2, true)
	q.s.SetAccountID(q.account)
	q.p = &entity.Player{ServerID: entity.EntityID(f.port), CharServerID: q.char, Name: q.name, X: 101, Y: 54, Z: 101, Level: 30, HP: 100, MaxHP: 100}
	f.w.Players[q.p.ServerID] = q.p
	q.s.SetECSEntity(q.p)
	q.s.SetCharacterInWorld(true)
	(&CharacterHandler{gameWorld: f.w, inventoryStore: f.inv}).readPurse(q.p, &database.CharacterRecord{})
	q.box, q.answers = 0, nil
}

func (f *pokerFixture) logout(q *pokerPlayer) {
	f.w.RemovePlayer(q.p.ServerID)
	// something keeps the purse of the Player that left, as anything on its way may
	savePurse(f.inv, f.w, q.p)
	q.p = nil
}

// msgs is what came since the last call: "ask#id:question|a|b", "box:text" and,
// the coloured chat, "line:text".
func (q *pokerPlayer) msgs() []string {
	var out []string
	for _, m := range q.s.Queue().GetPending() {
		d := m.Data()
		if len(d) < 6 {
			continue
		}
		op := protocol.GameOpcode(binary.LittleEndian.Uint16(d))
		d = d[2:]
		u32 := func() int {
			n := int(binary.LittleEndian.Uint32(d))
			d = d[4:]
			return n
		}
		wide := func() string {
			u := make([]uint16, u32())
			for i := range u {
				u[i], d = binary.LittleEndian.Uint16(d), d[2:]
			}
			return string(utf16.Decode(u))
		}
		switch op {
		case protocol.OpcodeColoredChat:
			out = append(out, "line:"+wide())
		case protocol.OpcodeDialogueBox:
			u32()
			out = append(out, "box:"+wide())
		case protocol.OpcodeQuestPopupMulti:
			id, text := u32(), wide()
			n := int(d[0])
			d = d[1:]
			for ; n > 0; n-- {
				text += "|" + wide()
			}
			out = append(out, fmt.Sprintf("ask#%d:%s", id, text))
		}
	}
	return out
}

func (f *pokerFixture) hear() {
	for _, q := range f.ps {
		if q.s == nil {
			continue
		}
		for _, m := range q.msgs() {
			if g := diceAskRe.FindStringSubmatch(m); g != nil {
				id, _ := strconv.ParseUint(g[1], 10, 32)
				q.box, q.question, q.answers = uint32(id), g[2], strings.Split(g[3], "|")
				if n := len([]rune(g[2])); n >= questAskChars {
					f.t.Errorf("question cut: %q", g[2])
				}
				if len(q.answers) > 6 {
					f.t.Errorf("%d answers, a PS2 shows six: %q", len(q.answers), q.answers)
				}
				continue
			}
			q.said = append(q.said, m)
		}
	}
}

func (f *pokerFixture) talk(q *pokerPlayer) {
	f.t.Helper()
	if !f.k.Talk(q.s, q.p, f.npc) {
		f.t.Fatal("no table")
	}
	f.hear()
}

func (f *pokerFixture) pick(q *pokerPlayer, label string) {
	f.t.Helper()
	for i, a := range q.answers {
		if strings.HasPrefix(a, label) {
			f.k.Answer(q.s, q.p, q.box, byte(i))
			f.hear()
			return
		}
	}
	f.t.Fatalf("%s: no answer %q in %q (%s)", q.name, label, q.answers, q.question)
}

func (f *pokerFixture) sit(q *pokerPlayer, n string) {
	f.t.Helper()
	f.talk(q)
	f.pick(q, n)
}

// ring lets what is waited for run out.
func (f *pokerFixture) ring() {
	due := f.due
	f.due = nil
	for _, fn := range due {
		fn()
	}
	f.hear()
}

func (f *pokerFixture) turn() *pokerPlayer {
	for _, g := range f.k.games {
		if g.hand != nil {
			for _, q := range f.ps {
				if q.char == g.in[g.hand.Turn].id {
					return q
				}
			}
		}
	}
	return nil
}

func (f *pokerFixture) heard(q *pokerPlayer, part string) bool {
	return strings.Contains(strings.Join(q.said, "\n"), part)
}

func (f *pokerFixture) want(q *pokerPlayer, purse, chips int) {
	f.t.Helper()
	held := purse
	if q.p != nil {
		held = f.w.PurseHeld(q.p)
	}
	if f.row(q) != purse || held != purse || f.chips(q) != chips {
		f.t.Errorf("%s: row %d, held %d, chips %d; want %d and %d", q.name, f.row(q), held, f.chips(q), purse, chips)
	}
}

func TestPokerHandAndRake(t *testing.T) {
	f := newPokerFixture(t, 5000, 900)
	a, b := f.ps[0], f.ps[1]
	f.talk(a)
	if want := "Not today.|200 tunar|500 tunar|1,000 tunar|How is it played?"; strings.Join(a.answers, "|") != want {
		t.Errorf("%q", a.answers)
	}
	f.pick(a, "1,000")
	f.want(a, 4000, 1000)
	f.talk(b)
	if want := "Not today.|200 tunar|500 tunar|How is it played?"; strings.Join(b.answers, "|") != want {
		t.Errorf("more than the purse holds: %q", b.answers)
	}
	f.pick(b, "500")
	f.want(b, 400, 500)
	// b has the button, a the aces: hole cards go from the button's left
	f.deck = pokerDeck("Ac Kc Ad Kd 2c 7d 9h Jc 3s")
	f.ring()
	if f.turn() != b || !f.heard(a, "Your cards: Ace of Clubs and Ace of Diamonds.") || f.heard(b, "Ace of Clubs") {
		t.Fatalf("a: %q\nb: %q", a.said, b.said)
	}
	if b.answers[0] != "Fold" || b.answers[1] != "Call 5 (pot 15)" || b.question != "You: King Clubs, King Diamonds." || b.answers[len(b.answers)-1] != "All in, 495" {
		t.Errorf("%q %q", b.question, b.answers)
	}
	f.pick(b, "All in")
	f.want(a, 4000, 1000) // nothing is written till the hand is over
	f.pick(a, "Call")
	// 1,000 in the pot, 5% would be 50: the cap is 30
	f.want(a, 4000, 1470)
	f.want(b, 400, 0)
	if !f.heard(b, "Playera shows Ace of Clubs, Ace of Diamonds: a pair of Aces.") || !f.heard(b, "The house keeps 30.") || !f.heard(b, "The flop: 2 of Clubs, 7 of Diamonds, 9 of Hearts.") ||
		!f.heard(b, "The river: 3 of Spades.") || !f.heard(b, "Playera wins 970.") || f.heard(b, "The same hand") {
		t.Errorf("%q", b.said)
	}
	// b is broke: stood up, and buys in again
	if f.one(`SELECT COUNT(*) FROM pokerseats`) != 1 {
		t.Error("a broke player keeps the seat")
	}
	f.sit(b, "200")
	f.want(b, 200, 200)
	f.talk(a)
	f.pick(a, "I leave")
	f.want(a, 5470, 0)
}

func pokerDeck(s string) []poker.Card {
	var out []poker.Card
	used := map[poker.Card]bool{}
	for _, w := range strings.Fields(s) {
		for _, c := range poker.NewDeck() {
			if c.String() == w {
				out, used[c] = append(out, c), true
			}
		}
	}
	for _, c := range poker.NewDeck() {
		if !used[c] {
			out = append(out, c)
		}
	}
	return out
}

// An answer counts once, to its own box, from its own session, in its own turn.
func TestPokerOldAnswers(t *testing.T) {
	f := newPokerFixture(t, 5000, 5000)
	a, b := f.ps[0], f.ps[1]
	f.talk(a)
	box := a.box
	for i := 0; i < 5; i++ {
		f.k.Answer(a.s, a.p, box, 1)
	}
	f.want(a, 4800, 200)
	f.hear()
	f.k.Answer(b.s, b.p, box, 1) // another's box
	f.want(b, 5000, 0)
	f.sit(b, "200")
	f.ring()
	q := f.turn()
	other := a
	if q == a {
		other = b
	}
	box = q.box
	f.k.Answer(other.s, other.p, box, 0)
	if f.turn() != q {
		t.Error("another answered the turn")
	}
	f.k.Answer(q.s, q.p, box, 99)
	f.k.Answer(q.s, q.p, box, 255)
	f.k.Answer(q.s, q.p, box, 1) // calls
	pot := f.k.games["dealer"].hand.Pot()
	f.k.Answer(q.s, q.p, box, 1)
	if f.k.games["dealer"].hand.Pot() != pot {
		t.Error("one box answered twice")
	}
	// from too far off: refused, the box still good once back
	q = f.turn()
	f.hear()
	q.p.X = 500
	f.k.Answer(q.s, q.p, q.box, 0)
	if f.turn() != q {
		t.Error("answered from afar")
	}
	q.p.X = 101
	f.pick(q, "Check")
	if f.k.games["dealer"].hand.Street != poker.Flop {
		t.Error("the check was lost")
	}
}

func TestPokerWhoMaySit(t *testing.T) {
	f := newPokerFixture(t, 5000, 5000, 5000, 100)
	a, b, c, poor := f.ps[0], f.ps[1], f.ps[2], f.ps[3]
	f.sit(a, "200")
	b.s.SetAccountID(a.account)
	f.sit(b, "200")
	f.want(b, 5000, 0)
	if !f.heard(b, "One seat to a house") {
		t.Errorf("%q", b.said)
	}
	f.logout(c)
	c.ip = a.ip
	f.login(c)
	f.sit(c, "200")
	f.want(c, 5000, 0)
	f.exec(`UPDATE pokertables SET one_house = 0`)
	f.k.Refresh()
	f.sit(c, "200")
	f.want(c, 4800, 200)
	f.talk(poor)
	f.want(poor, 100, 0)
	// the purse emptied after the question
	f.talk(b)
	b.s.SetAccountID(b.account)
	movePurse(f.inv, f.w, b.p, -4900)
	f.pick(b, "1,000")
	f.want(b, 100, 0)
	f.exec(`UPDATE pokertables SET open = 0`)
	f.k.Refresh()
	f.talk(poor)
	if !f.heard(poor, "The table is shut.") {
		t.Errorf("%q", poor.said)
	}
	f.ring() // the deal finds it shut: everyone is paid
	f.want(a, 5000, 0)
	f.want(c, 5000, 0)
}

// Two turns let pass running lose the seat, the chips are paid.
func TestPokerSilent(t *testing.T) {
	f := newPokerFixture(t, 5000, 5000)
	f.sit(f.ps[0], "200")
	f.sit(f.ps[1], "200")
	for i := 0; i < 12 && f.one(`SELECT COUNT(*) FROM pokerseats`) > 1; i++ {
		f.ring()
	}
	f.ring()
	f.k.sweep()
	total := 0
	for _, q := range f.ps {
		total += f.row(q) + f.chips(q)
	}
	if total != 10000 || f.one(`SELECT COUNT(*) FROM pokerseats`) > 1 {
		t.Errorf("%d tunar, %d seats", total, f.one(`SELECT COUNT(*) FROM pokerseats`))
	}
	// one alone walks off
	for _, q := range f.ps {
		q.p.X = 900
	}
	f.k.sweep()
	f.want(f.ps[0], f.row(f.ps[0]), 0)
	f.want(f.ps[1], 10000-f.row(f.ps[0]), 0)
}

// All in and logged out: the hand is played, the winnings are paid on the row
// though the character has been back, spent some and gone again meanwhile.
func TestPokerAllInAndGone(t *testing.T) {
	f := newPokerFixture(t, 5000, 5000, 5000)
	for _, q := range f.ps {
		f.sit(q, "1,000")
	}
	f.deck = pokerDeck("Ac Kc Qc Ad Kd Qd 2c 7d 9h Jc 3s")
	f.ring()
	first := f.turn()
	f.pick(first, "All in")
	f.logout(first)
	f.login(first)
	f.talk(first)
	if !f.heard(first, "Your last hand is not over yet") || f.chips(first) != 1000 {
		t.Errorf("%q", first.said)
	}
	movePurse(f.inv, f.w, first.p, -3000)
	f.logout(first)
	for f.turn() != nil {
		f.pick(f.turn(), "Call")
	}
	total := 0
	for _, q := range f.ps {
		total += f.row(q) + f.chips(q)
	}
	if total != 15000-3000-30 || f.chips(first) != 0 {
		t.Errorf("%d tunar, %d chips held", total, f.chips(first))
	}
	if won := f.row(first); won != 1000 && won != 1000+2970 {
		t.Errorf("row %d", won)
	}
}

// A stop in the middle of a hand: it never happened, and everyone is paid once.
func TestPokerRestart(t *testing.T) {
	f := newPokerFixture(t, 5000, 5000)
	f.sit(f.ps[0], "1,000")
	f.sit(f.ps[1], "500")
	f.ring()
	f.pick(f.turn(), "All in")
	for i := 0; i < 3; i++ {
		f.start()
		for _, q := range f.ps {
			f.login(q)
			f.want(q, 5000, 0)
		}
	}
}

// A write that fails changes nothing: not the purse, not the chips.
func TestPokerWriteFails(t *testing.T) {
	f := newPokerFixture(t, 5000, 5000)
	a, b := f.ps[0], f.ps[1]
	fail := func(on string) {
		f.exec(`CREATE TRIGGER broken BEFORE ` + on + ` ON pokerseats BEGIN SELECT RAISE(ABORT, 'broken'); END`)
	}
	mend := func() { f.exec(`DROP TRIGGER broken`) }
	fail("INSERT")
	f.sit(a, "1,000")
	f.want(a, 5000, 0)
	mend()
	f.sit(a, "1,000")
	f.sit(b, "1,000")
	f.ring()
	fail("UPDATE")
	f.pick(f.turn(), "All in")
	f.pick(f.turn(), "Call")
	f.want(a, 4000, 1000)
	f.want(b, 4000, 1000)
	if !f.heard(a, "The house calls this hand off.") {
		t.Errorf("%q", a.said)
	}
	mend()
	fail("DELETE")
	f.talk(a)
	f.pick(a, "I leave")
	f.want(a, 4000, 1000) // held
	f.talk(a)
	if !f.heard(a, "I still hold chips of yours") {
		t.Errorf("%q", a.said)
	}
	mend()
	f.talk(a)
	f.want(a, 5000, 0)
}

// The world's own talk and answer reach the table.
func TestPokerThroughTheWorld(t *testing.T) {
	f := newRehabFixture(t)
	f.purse(1000)
	f.exec(`INSERT INTO pokertables (npc) VALUES ('Dealer')`)
	id := f.tw.add(3, &entity.NPC{ServerID: 3401, Name: "Dealer", NPCType: 0x80, SpawnX: 23433, SpawnY: 54, SpawnZ: 19603})
	pokerTables.Store(NewPoker(f.db, f.inv, f.tw.w))
	t.Cleanup(func() { pokerTables.Store(nil) })
	f.tw.talk(id)
	var box uint64
	for _, m := range questMsgs(f.tw.s) {
		if g := diceAskRe.FindStringSubmatch(m); g != nil {
			box, _ = strconv.ParseUint(g[1], 10, 32)
		}
	}
	f.tw.pick(uint32(box), 1)
	if f.purseNow() != 800 {
		t.Errorf("purse %d", f.purseNow())
	}
}

// Anything at all, in any order: after every step what the rows hold and the
// house took is what there was, each purse held is its row, and nobody is paid
// but by a table.
func TestPokerNothingIsMade(t *testing.T) {
	for seed := uint64(1); seed <= 12; seed++ {
		t.Run(fmt.Sprint(seed), func(t *testing.T) {
			t.Parallel()
			r := rand.New(rand.NewPCG(seed, 99))
			f := newPokerFixture(t, 3000, 3000, 3000, 3000, 700, 250)
			total, taken, hands, broken := 3000*4+950, 0, 0, false
			f.exec(`UPDATE pokertables SET rake_pct = 10, rake_cap = 100`)
			f.k.Refresh()
			bank := &lyingBank{pokerBank: f.db}
			f.k.db = bank
			for step := 0; step < 1500; step++ {
				q := f.ps[r.IntN(len(f.ps))]
				did := ""
				switch n := r.IntN(106); {
				case n < 55: // the turn is played
					if q = f.turn(); q == nil || q.p == nil || len(q.answers) == 0 {
						f.ring()
						did = "ring"
						break
					}
					f.k.Answer(q.s, q.p, q.box, byte(r.IntN(len(q.answers))))
					did = "turn"
				case n < 65:
					f.ring()
					did = "ring"
				case n < 82:
					did = "talk"
					if q.p == nil {
						f.login(q)
					}
					f.talk(q)
					if len(q.answers) > 0 {
						f.k.Answer(q.s, q.p, q.box, byte(r.IntN(len(q.answers))))
					}
				case n < 88:
					did = "out"
					if q.p != nil {
						f.logout(q)
					}
				case n < 91:
					did = "walk"
					if q.p != nil {
						q.p.X = []float32{101, 101, 400}[r.IntN(3)]
					}
				case n < 94:
					did = "sweep"
					f.k.sweep()
				case n < 96:
					did = "spend"
					if q.p != nil {
						if _, ok := movePurse(f.inv, f.w, q.p, -7); ok {
							total -= 7
						}
					}
				case n < 98:
					did = "break"
					if broken {
						f.exec(`DROP TRIGGER broken`)
					} else {
						f.exec(`CREATE TRIGGER broken BEFORE ` + []string{"INSERT", "UPDATE", "DELETE"}[r.IntN(3)] +
							` ON pokerseats BEGIN SELECT RAISE(ABORT, 'broken'); END`)
					}
					broken = !broken
				case n < 99:
					did = "restart"
					if broken {
						f.exec(`DROP TRIGGER broken`)
						broken = false
					}
					f.start()
					for _, o := range f.ps {
						o.p = nil
						f.login(o)
					}
					bank = &lyingBank{pokerBank: f.db}
					f.k.db = bank
				case n >= 104:
					did = "lie"
					bank.lies = !bank.lies
				case n >= 102:
					did = "hold"
					f.k.Hold(true)
					f.ring()
					f.k.sweep()
					f.k.Hold(false)
				case n >= 100:
					did = "relogin"
					if q.p != nil {
						f.relogin(q)
					}
				}
				f.hear()
				told, kept := false, 0
				for _, o := range f.ps { // the house's, as each hand's end told it
					for _, m := range o.said {
						if x, ok := strings.CutPrefix(m, "line:The house keeps "); ok {
							kept, _ = strconv.Atoi(strings.TrimSuffix(x, "."))
						}
						told = told || strings.Contains(m, "wins ")
						if strings.Contains(m, "wins ") {
							hands++
						}
					}
					o.said = nil
				}
				now := f.one(`SELECT SUM(tunar) FROM characters`) + f.one(`SELECT COALESCE(SUM(chips), 0) FROM pokerseats`)
				if now > total-taken {
					t.Fatalf("step %d (%s by %s): %d tunar MADE", step, did, q.name, now-(total-taken))
				}
				if lost := total - taken - now; lost > 100 {
					t.Fatalf("step %d (%s by %s): %d tunar lost at once", step, did, q.name, lost)
				} else if told && lost != kept {
					t.Fatalf("step %d (%s by %s): %d tunar gone, the house said %d", step, did, q.name, lost, kept)
				} else {
					taken += lost
				}
				for _, o := range f.ps {
					if o.p != nil && f.w.PurseHeld(o.p) != f.row(o) {
						t.Fatalf("step %d (%s by %s): %s holds %d, its row %d", step, did, q.name, o.name, f.w.PurseHeld(o.p), f.row(o))
					}
				}
			}
			if hands < 20 || taken == 0 {
				t.Errorf("%d wins told, %d taken: too little was played", hands, taken)
			}
		})
	}
}

// Two hands said in the same words: what decided is told, or that nothing did.
func TestPokerSaysWhyItWasClose(t *testing.T) {
	for _, c := range []struct{ deck, want string }{
		{"2c 4d 7d 3c 8h 8d 10c Qh 6s", "Playera wins 1,970. The same hand, but 7 beats 6."},
		{"Ac Kc 7d 7h 8h 8d 10c Qh 6s", "Playera wins 1,970. The same hand, but Ace beats King."},
		{"2c 3d 4d 5c 8h 8d 10c Qh As", "Playera wins 985. Equal hands share the pot."},
	} {
		f := newPokerFixture(t, 5000, 5000)
		a, b := f.ps[0], f.ps[1]
		f.sit(a, "1,000")
		f.sit(b, "1,000")
		f.deck = pokerDeck(c.deck)
		f.ring()
		f.pick(b, "All in")
		f.pick(a, "Call")
		if !f.heard(b, "line:"+c.want) {
			t.Errorf("%s: %q", c.deck, b.said)
		}
	}
}

// The longest seven cards a hand can hold fit the question.
func TestPokerLongestQuestionFits(t *testing.T) {
	cs := poker.NewDeck()
	slices.SortStableFunc(cs, func(a, b poker.Card) int { return len(b.Name()) - len(a.Name()) })
	q := "You: " + poker.List(cs[:2], poker.Card.Name) + ". Table: " + poker.List(cs[2:7], poker.Card.Name) + "."
	if len(q) >= questAskChars {
		t.Errorf("%d characters: %s", len(q), q)
	}
}

// A player who may not raise has no "All in" to read its chips from: they are
// told with the pot, and the answer still fits its box.
func TestPokerTellsChipsWhenNoRaise(t *testing.T) {
	f := newPokerFixture(t, 5000, 5000)
	a, b := f.ps[0], f.ps[1]
	f.sit(a, "1,000")
	f.sit(b, "500")
	f.ring()
	f.pick(b, "All in")
	if want := "Fold|Call 490 (pot 510, your chips 990)"; strings.Join(a.answers, "|") != want {
		t.Errorf("%q, want %q", a.answers, want)
	}
	if n := len(fmt.Sprintf("Call %s, all in (pot %s, your chips %s)", num(799999), num(799999), num(799999))); n > questAnswerChars {
		t.Errorf("%d characters, a box shows %d", n, questAnswerChars)
	}
}
