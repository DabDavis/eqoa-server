package handlers

import (
	"fmt"
	"net"
	"testing"
	"time"

	"github.com/eqoa/server/internal/database"
)

// relogin is the client dropped and signed in again: the same Player goes to
// the new session (entity/takeover.go), and nobody leaves the world.
func (f *pokerFixture) relogin(q *pokerPlayer) {
	f.t.Helper()
	f.port++
	s := f.mgr.CreateSession(&net.UDPAddr{IP: net.IPv4(10, 0, 0, q.ip), Port: f.port}, uint32(f.port), 1, 1, 2, true)
	s.SetAccountID(q.account)
	if p, _ := f.w.TakeOverPlayer(s, q.char); p != q.p {
		f.t.Fatal("not taken over")
	}
	s.SetCharacterInWorld(true)
	q.s, q.box, q.answers, q.said = s, 0, nil, nil
}

// A client that crashed in the middle of a hand and came straight back plays on.
func TestPokerTakenOver(t *testing.T) {
	f := newPokerFixture(t, 5000, 5000)
	a, b := f.ps[0], f.ps[1]
	f.sit(a, "1,000")
	f.sit(b, "1,000")
	f.deck = pokerDeck("Ac Kc Ad Kd 2c 7d 9h Jc 3s")
	f.ring()
	f.relogin(a)
	f.relogin(b)
	f.talk(b)
	f.pick(b, "All in")
	if len(a.answers) == 0 {
		t.Fatalf("the turn was not asked on the new session: %q", a.said)
	}
	f.pick(a, "Call")
	f.want(a, 4000, 1970)
	f.ring()
	f.want(a, 4000, 1970) // still seated
}

// lyingBank makes a write and then says it failed, as a commit can.
type lyingBank struct {
	pokerBank
	lies   bool
	unread bool
}

var errLie = fmt.Errorf("%w: the disk went away", database.ErrPokerUnsure)

func (b *lyingBank) lie(err error) error {
	if err == nil && b.lies {
		return errLie
	}
	return err
}
func (b *lyingBank) PokerHeld(id uint32) (int, error) {
	if b.unread {
		return 0, errLie
	}
	return b.pokerBank.PokerHeld(id)
}
func (b *lyingBank) PokerSeated(id uint32) (bool, error) {
	if b.unread {
		return false, errLie
	}
	return b.pokerBank.PokerSeated(id)
}
func (b *lyingBank) PokerBuyIn(npc string, id uint32, had, add, purse int) error {
	return b.lie(b.pokerBank.PokerBuyIn(npc, id, had, add, purse))
}
func (b *lyingBank) PokerCashOut(id uint32, chips, held int) (int, error) {
	n, err := b.pokerBank.PokerCashOut(id, chips, held)
	return n, b.lie(err)
}
func (b *lyingBank) PokerSettle(c []database.PokerChange, taken int) error {
	return b.lie(b.pokerBank.PokerSettle(c, taken))
}

// A write that was made and reported as failed pays nobody twice, and the
// purse held stays the row's.
func TestPokerWriteMadeButReportedFailed(t *testing.T) {
	f := newPokerFixture(t, 5000, 5000)
	a, b := f.ps[0], f.ps[1]
	bank := &lyingBank{pokerBank: f.db, lies: true}
	f.k.db = bank
	f.sit(a, "1,000")
	f.want(a, 4000, 1000)
	f.sit(b, "1,000")
	f.want(b, 4000, 1000)
	f.deck = pokerDeck("Ac Kc Ad Kd 2c 7d 9h Jc 3s")
	f.ring()
	f.pick(b, "All in")
	f.pick(a, "Call")
	f.want(a, 4000, 1970)
	if f.heard(a, "calls this hand off") {
		t.Error("a hand that was kept was called off")
	}
	f.want(b, 4000, 0)
	f.talk(a)
	f.pick(a, "I leave")
	f.want(a, 5970, 0)
	// not even known whether: the purse is not given back, whatever is there
	bank.unread = true
	f.k.asked[b.char] = &pokerAsk{box: pokerBoxMark | 7, sess: b.s, game: f.k.games["dealer"], picks: []pokerPick{{do: pokerDoBuy, n: 200}}}
	f.k.Answer(b.s, b.p, pokerBoxMark|7, 0)
	f.want(b, 3800, 200)
}

// Chips whose row is gone, or says otherwise, are not paid out of nothing.
func TestPokerRowChangedUnderIt(t *testing.T) {
	for _, change := range []string{`DELETE FROM pokerseats`, `UPDATE pokerseats SET chips = 0`, `UPDATE pokerseats SET chips = 40`} {
		f := newPokerFixture(t, 5000)
		a := f.ps[0]
		f.sit(a, "1,000")
		f.exec(change)
		left := f.chips(a)
		f.talk(a)
		f.pick(a, "I leave")
		f.want(a, 4000, left)
		f.talk(a) // paid what the row says, and no more
		f.want(a, 4000+left, 0)
		f.logout(a)
		f.want(a, 4000+left, 0)
	}
}

// A hand kept but reported failed, and nothing to be read either: nobody plays
// or is paid on what it held before it. Each is paid what its row says.
func TestPokerHandNotKnown(t *testing.T) {
	f := newPokerFixture(t, 5000, 5000)
	a, b := f.ps[0], f.ps[1]
	f.sit(a, "1,000")
	f.sit(b, "1,000")
	bank := &lyingBank{pokerBank: f.db}
	f.k.db = bank
	f.deck = pokerDeck("Ac Kc Ad Kd 2c 7d 9h Jc 3s")
	f.ring()
	f.pick(b, "All in")
	bank.lies, bank.unread = true, true
	f.pick(a, "Call")
	bank.lies, bank.unread = false, false
	for _, q := range f.ps {
		f.talk(q)
	}
	f.want(a, 5970, 0)
	f.want(b, 4000, 0)
}

// Broke, a player may buy in again at once.
func TestPokerBuysInAgain(t *testing.T) {
	f := newPokerFixture(t, 5000, 5000)
	a, b := f.ps[0], f.ps[1]
	f.sit(a, "1,000")
	f.sit(b, "1,000")
	f.deck = pokerDeck("Ac Kc Ad Kd 2c 7d 9h Jc 3s")
	f.ring()
	f.pick(b, "All in")
	f.pick(a, "Call")
	f.sit(b, "500")
	f.want(b, 3500, 500)
	f.ring()
	if f.turn() == nil {
		t.Error("no hand after it")
	}
}

// Waiting for the restart does not save a losing player: the hand is played
// out before the database is held, a bet not answered folded to.
func TestPokerNoEscapeByRestart(t *testing.T) {
	f := newPokerFixture(t, 5000, 5000)
	a, b := f.ps[0], f.ps[1]
	f.sit(a, "1,000")
	f.sit(b, "1,000")
	f.ring()
	f.k.LastHands()
	f.hear()
	first := f.turn()
	f.pick(first, "Raise to 20")
	other := a
	if first == a {
		other = b
	}
	f.k.Hold(true)
	f.want(first, 4000, 1010)
	f.want(other, 4000, 990)
	f.start()
	for _, q := range f.ps {
		f.login(q)
	}
	f.want(first, 5010, 0)
	f.want(other, 4990, 0)
	// told of, no hand is dealt; the restart not come, they are again
	now := time.Now()
	f.k.now = func() time.Time { return now }
	f.k.LastHands()
	f.sit(a, "200")
	f.sit(b, "200")
	f.ring()
	if f.turn() != nil {
		t.Error("a hand dealt just before a restart")
	}
	now = now.Add(pokerLast)
	f.ring()
	if f.turn() == nil {
		t.Error("no hand though it never came")
	}
}

// While the database is held for a restart nothing is written, whoever clicks,
// leaves or runs out of time; let go again, the table goes on.
func TestPokerHeld(t *testing.T) {
	f := newPokerFixture(t, 5000, 5000, 5000)
	a, b, c := f.ps[0], f.ps[1], f.ps[2]
	f.sit(a, "1,000")
	f.sit(b, "1,000")
	f.ring()
	f.talk(c)
	f.k.Hold(true)
	version := func() int { return f.one(`SELECT total_changes()`) }
	v := version()
	f.pick(c, "1,000")
	for i := 0; i < 5; i++ {
		f.ring()
		f.k.sweep()
	}
	f.w.RemovePlayer(a.p.ServerID)
	if version() != v {
		t.Error("the database was written while held")
	}
	f.k.Hold(false)
	for i := 0; i < 5; i++ {
		f.ring()
		f.k.sweep()
	}
	if n := f.row(a) + f.chips(a) + f.row(b) + f.chips(b); n != 10000 || f.chips(a) != 0 {
		t.Errorf("%d tunar, a holds %d chips", n, f.chips(a))
	}
}

// A fault in a hand calls it off; the server and the table go on.
func TestPokerFault(t *testing.T) {
	f := newPokerFixture(t, 5000, 5000)
	f.sit(f.ps[0], "1,000")
	f.sit(f.ps[1], "1,000")
	f.ring()
	g := f.k.games["dealer"]
	f.pick(f.turn(), "Call")
	g.hand.Turn = 99
	f.ring()
	f.want(f.ps[0], 4000, 1000)
	f.want(f.ps[1], 4000, 1000)
	f.ring()
	if g.hand == nil {
		t.Error("no hand after it")
	}
}

// A character deleted with its hand still played: its chips go with it, and
// another made under its number finds none.
func TestPokerDeleted(t *testing.T) {
	f := newPokerFixture(t, 5000, 5000)
	a, b := f.ps[0], f.ps[1]
	f.sit(a, "1,000")
	f.sit(b, "1,000")
	f.ring()
	f.logout(a)
	if err := f.store.Delete(a.char); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 4; i++ {
		f.ring()
	}
	if f.chips(a) != 0 {
		t.Errorf("%d chips of nobody", f.chips(a))
	}
	if n := f.row(b) + f.chips(b); n < 4980 || n > 5010 {
		t.Errorf("the other has %d", n)
	}
}
