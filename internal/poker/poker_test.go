package poker

import (
	"math/rand/v2"
	"strings"
	"testing"
)

func cards(t testing.TB, s string) []Card {
	t.Helper()
	var out []Card
	for _, f := range strings.Fields(s) {
		found := false
		for _, c := range NewDeck() {
			if c.String() == f {
				out, found = append(out, c), true
			}
		}
		if !found {
			t.Fatalf("no card %q", f)
		}
	}
	return out
}

func TestHandsInOrder(t *testing.T) {
	order := []struct{ cs, words string }{
		{"2c 4d 7h 9s Jc Qd Ks", "King high"},
		{"2c 2d 7h 9s Jc Qd Ks", "a pair of Twos"},
		{"6c 6d 7h 9s Jc Qd 3s", "a pair of Sixes"},
		{"Ac Ad 7h 9s Jc 3d 2s", "a pair of Aces"},
		{"Ac Ad 7h 9s Jc Qd 2s", "a pair of Aces"}, // the better kicker
		{"3c 3d 2h 2s Jc 9d Ks", "two pair, Threes and Twos"},
		{"3c 3d 2h 2s Jc Jd Ks", "two pair, Jacks and Threes"},
		{"3c 3d 3h 2s Jc 9d Ks", "three Threes"},
		{"Ac 2d 3h 4s 5c 9d Ks", "a straight to the Five"},
		{"2c 3d 4h 5s 6c 9d Ks", "a straight to the Six"},
		{"10c Jd Qh Ks Ac 9d 2s", "a straight to the Ace"},
		{"2c 4c 7c 9c Jc Qd Ks", "a flush, Jack high"},
		{"2c 2d 2h 3s 3c Qd Ks", "a full house, Twos over Threes"},
		{"2c 2d 2h 3s 3c 3d Ks", "a full house, Threes over Twos"},
		{"2c 2d 2h 2s 3c 3d Ks", "four Twos"},
		{"Ac 2c 3c 4c 5c 6d Ks", "a straight flush to the Five"},
		{"10c Jc Qc Kc Ac Ad As", "a royal flush"},
	}
	var last Score
	for _, o := range order {
		s := Best(cards(t, o.cs))
		if s.String() != o.words {
			t.Errorf("%s: %q, want %q", o.cs, s, o.words)
		}
		if s <= last {
			t.Errorf("%s (%s) is not above the one before", o.cs, s)
		}
		last = s
	}
	if Best(cards(t, "Ac Kd 9h 9s 5c 3d 2s")) != Best(cards(t, "Ad Kc 9h 9s 5c 3h 2h")) {
		t.Error("suits decide a tie")
	}
}

// The number of each kind among every five-card hand is known: 2,598,960 in all.
func TestEveryFiveCardHand(t *testing.T) {
	d := NewDeck()
	var got [9]int
	h := make([]Card, 5)
	for a := 0; a < 48; a++ {
		for b := a + 1; b < 49; b++ {
			for c := b + 1; c < 50; c++ {
				for e := c + 1; e < 51; e++ {
					for f := e + 1; f < 52; f++ {
						h[0], h[1], h[2], h[3], h[4] = d[a], d[b], d[c], d[e], d[f]
						got[five(h)>>20]++
					}
				}
			}
		}
	}
	if want := [9]int{1302540, 1098240, 123552, 54912, 10200, 5108, 3744, 624, 40}; got != want {
		t.Errorf("%v, want %v", got, want)
	}
}

// stacked is a deck that deals the hole cards given (in seat order from the
// button's left) and then the board.
func stacked(t testing.TB, board string, holes ...string) []Card {
	var first, second, out []Card
	used := map[Card]bool{}
	for _, h := range holes {
		c := cards(t, h)
		first, second = append(first, c[0]), append(second, c[1])
	}
	out = append(append(append(out, first...), second...), cards(t, board)...)
	for _, c := range out {
		used[c] = true
	}
	for _, c := range NewDeck() {
		if !used[c] {
			out = append(out, c)
		}
	}
	return out
}

func deal(t *testing.T, stacks []int, button int, rake Rake, deck []Card) *Hand {
	t.Helper()
	seats := make([]Seat, len(stacks))
	for i, s := range stacks {
		seats[i] = Seat{ID: uint32(i + 1), Stack: s}
	}
	h, err := New(seats, button, 5, 10, rake, deck)
	if err != nil {
		t.Fatal(err)
	}
	return h
}

func do(t *testing.T, h *Hand, seat int, a Act, to int) {
	t.Helper()
	if h.Turn != seat {
		t.Fatalf("seat %d's turn, want %d", h.Turn, seat)
	}
	if err := h.Do(a, to); err != nil {
		t.Fatalf("seat %d: %v", seat, err)
	}
}

func stacks(h *Hand) (out []int) {
	for _, s := range h.Seats {
		out = append(out, s.Stack)
	}
	return
}

func want(t *testing.T, h *Hand, taken int, ws ...int) {
	t.Helper()
	got := stacks(h)
	for i := range ws {
		if got[i] != ws[i] {
			t.Fatalf("stacks %v, want %v", got, ws)
		}
	}
	if h.Taken != taken || !h.Check() {
		t.Fatalf("the house took %d, want %d (adds up: %v)", h.Taken, taken, h.Check())
	}
}

var five30 = Rake{Pct: 5, Cap: 30}

func TestFoldBeforeTheFlopPaysNoRake(t *testing.T) {
	h := deal(t, []int{1000, 1000, 1000}, 0, five30, NewDeck())
	do(t, h, 0, Fold, 0)
	do(t, h, 1, Fold, 0)
	want(t, h, 0, 1000, 995, 1005)
	if h.Shown {
		t.Error("cards shown with nobody left")
	}
}

func TestHeadsUpBlindsAndOrder(t *testing.T) {
	// the button has the small blind: first before the flop, last after it
	h := deal(t, []int{1000, 1000}, 0, five30, stacked(t, "2c 7d 9h Jc 3s", "Ac Ad", "Kc Kd"))
	do(t, h, 0, Call, 0)
	do(t, h, 1, Check, 0) // the big blind's own say
	if h.Street != Flop {
		t.Fatal("no flop")
	}
	do(t, h, 1, Raise, 100)
	do(t, h, 0, Call, 0)
	do(t, h, 1, Check, 0)
	do(t, h, 0, Check, 0)
	do(t, h, 1, Check, 0)
	do(t, h, 0, Check, 0)
	want(t, h, 11, 890, 1099) // seat 1 holds the aces: 220, 5% of it the house's
}

func TestRakeCap(t *testing.T) {
	h := deal(t, []int{1000, 1000}, 0, five30, stacked(t, "2c 7d 9h Jc 3s", "Ac Ad", "Kc Kd"))
	do(t, h, 0, Raise, 1000)
	do(t, h, 1, Call, 0)
	want(t, h, 30, 0, 1970)
}

func TestSidePotsAndUncalled(t *testing.T) {
	// seat 1 (100, best hand), seat 2 (300, second), seat 0 (1000, worst):
	// the main pot is 300, the side pot 400, and 700 nobody called goes back
	h := deal(t, []int{1000, 100, 300}, 0, Rake{}, stacked(t, "2c 7d 9h Jc 3s", "Ac Ad", "Kc Kd", "Qc Qd"))
	do(t, h, 0, Raise, 1000)
	do(t, h, 1, Call, 0)
	do(t, h, 2, Call, 0)
	want(t, h, 0, 700, 300, 400)
}

func TestSplitOddChip(t *testing.T) {
	// the small blind folds 5 in; the two others share 25 with the board's straight
	h := deal(t, []int{500, 500, 500}, 0, Rake{}, stacked(t, "10c Jd Qh Ks Ac", "2c 3d", "4c 5d", "4d 5c"))
	do(t, h, 0, Call, 0)
	do(t, h, 1, Fold, 0)
	do(t, h, 2, Check, 0)
	for h.Street != Over {
		if err := h.Do(Check, 0); err != nil {
			t.Fatal(err)
		}
	}
	want(t, h, 0, 502, 495, 503) // the odd one to the button's left first
}

func TestShortAllInDoesNotReopen(t *testing.T) {
	h := deal(t, []int{1000, 1000, 130}, 0, Rake{}, NewDeck())
	do(t, h, 0, Raise, 100)
	do(t, h, 1, Call, 0)
	do(t, h, 2, Raise, 130) // 30 more: less than the 90 of the last raise
	if h.Owed(0) != 30 {
		t.Fatalf("owes %d", h.Owed(0))
	}
	if _, _, ok := h.Raises(0); ok {
		t.Error("a short all-in opened the betting again")
	}
	if h.Do(Raise, 1000) == nil {
		t.Error("and a raise was taken")
	}
	do(t, h, 0, Call, 0)
	do(t, h, 1, Call, 0)
	if h.Street != Flop {
		t.Error("no flop")
	}
}

func TestShortBlindAsksForNoMore(t *testing.T) {
	// two play, the big blind has 3: the small blind's 5 covers it already
	h := deal(t, []int{500, 3}, 0, Rake{}, stacked(t, "2c 7d 9h Jc 3s", "Ac Ad", "Kc Kd"))
	want(t, h, 0, 497, 6)
}

func TestBadActsChangeNothing(t *testing.T) {
	h := deal(t, []int{1000, 1000}, 0, Rake{}, NewDeck())
	before := h.Pot()
	for _, b := range []struct {
		a  Act
		to int
	}{{Check, 0}, {Raise, 15}, {Raise, -50}, {Raise, 0}, {Raise, 1001}, {Raise, 1 << 62}, {Act(9), 0}} {
		if h.Do(b.a, b.to) == nil {
			t.Errorf("%v %d was taken", b.a, b.to)
		}
	}
	if h.Pot() != before || h.Turn != 0 {
		t.Error("a refused act changed the hand")
	}
	do(t, h, 0, Fold, 0)
	if h.Do(Check, 0) != ErrOver {
		t.Error("a hand that is over was played on")
	}
}

// Any play at all: no chip is made or lost, no seat wins more of another than
// it put in itself, the house keeps to its share, and the hand ends.
func TestEveryPlayAddsUp(t *testing.T) {
	r := rand.New(rand.NewPCG(7, 11))
	for n := 0; n < 150000; n++ {
		seats := make([]Seat, 2+r.IntN(5))
		total := 0
		for i := range seats {
			seats[i] = Seat{ID: uint32(i), Stack: 1 + r.IntN([]int{12, 200, 3000}[r.IntN(3)])}
			total += seats[i].Stack
		}
		deck := NewDeck()
		r.Shuffle(len(deck), func(i, j int) { deck[i], deck[j] = deck[j], deck[i] })
		rake := Rake{Pct: float64(r.IntN(11)), Cap: r.IntN(50)}
		h, err := New(seats, r.IntN(len(seats)), 5, 10, rake, deck)
		if err != nil {
			t.Fatal(err)
		}
		for acts := 0; h.Street != Over; acts++ {
			if acts > 500 {
				t.Fatal("a hand that does not end")
			}
			in := h.Pot()
			for i := range h.Seats {
				in += h.Seats[i].Stack
			}
			if in != total {
				t.Fatalf("hand %d: %d chips of %d", n, in, total)
			}
			i := h.Turn
			least, most, ok := h.Raises(i)
			switch owed := h.Owed(i); {
			case ok && r.IntN(4) == 0:
				err = h.Do(Raise, least+r.IntN(most-least+1))
			case owed == 0:
				err = h.Do(Check, 0)
			case r.IntN(3) == 0:
				err = h.Do(Fold, 0)
			default:
				err = h.Do(Call, 0)
			}
			if err != nil {
				t.Fatalf("hand %d: %v", n, err)
			}
		}
		if !h.Check() || h.Taken > rake.Cap || len(h.Board) == 0 && h.Taken > 0 {
			t.Fatalf("hand %d does not add up: %+v", n, h)
		}
		for i := range h.Seats {
			most := 0
			for j := range h.Seats {
				if j != i {
					most += min(h.Seats[j].start, h.Seats[i].start)
				}
			}
			if h.Net(i) > most {
				t.Fatalf("hand %d: seat %d won %d, the others' part is %d", n, i, h.Net(i), most)
			}
		}
	}
}

func TestShuffled(t *testing.T) {
	var first [60]int
	for n := 0; n < 5200; n++ {
		d, err := Shuffled()
		if err != nil {
			t.Fatal(err)
		}
		seen := map[Card]bool{}
		for _, c := range d {
			seen[c] = true
		}
		if len(seen) != 52 {
			t.Fatal("not 52 cards")
		}
		first[d[0]]++
	}
	for _, c := range NewDeck() { // 100 each, give or take
		if first[c] < 50 || first[c] > 160 {
			t.Errorf("%s first %d times of 5200", c, first[c])
		}
	}
}
