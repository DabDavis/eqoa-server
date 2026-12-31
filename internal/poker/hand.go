package poker

import (
	"errors"
	"slices"
)

// hand.go: one hand of no-limit hold 'em. The chips in it are those its seats
// brought: what the seats hold at its end and what the house takes add up to
// what they held at its start, always (Check).

// Street is how far a hand is.
type Street int

const (
	Preflop Street = iota
	Flop
	Turn
	River
	Over
)

// Act is what a seat does at its turn.
type Act int

const (
	Fold  Act = iota
	Check     // nothing to call
	Call      // what is owed, or all it has
	Raise     // to a sum for the street (a bet too): all it has when that is less
)

// Rake is what the house takes: Pct percent of each pot, rounded down, at most
// Cap of a hand, and nothing of a hand that ends before the flop.
type Rake struct {
	Pct float64
	Cap int
}

// Seat is one player's part in a hand.
type Seat struct {
	ID    uint32
	Stack int // not bet yet
	Bet   int // put in this street
	Total int // put in this hand
	Hole  [2]Card

	Folded bool
	Won    int // its share of the pots at the end, a bet nobody called not in it

	start int
	acted bool // since the street began
	faced int  // the bet it last acted on
}

// AllIn is a seat still in with nothing left to bet.
func (s *Seat) AllIn() bool { return !s.Folded && s.Stack == 0 }

// Hand is one hand. Seats are in table order.
type Hand struct {
	Seats  []Seat
	Button int
	Board  []Card
	Street Street
	Turn   int // whose turn, an index of Seats; -1 once over
	Bet    int // the street's highest
	// Taken is the house's, set at the end. Shown is whether hands were
	// compared: a pot won because everyone else folded shows none.
	Taken int
	Shown bool

	raise int // the least a raise adds
	big   int
	deck  []Card
	rake  Rake
}

var (
	ErrOver = errors.New("poker: the hand is over")
	ErrAct  = errors.New("poker: not allowed now")
)

// New deals a hand to two seats or more (their IDs and Stacks read), the
// button at an index, and posts the blinds. deck is used from its start.
func New(seats []Seat, button, small, big int, rake Rake, deck []Card) (*Hand, error) {
	n := len(seats)
	if n < 2 || button < 0 || button >= n || small < 1 || big < small || len(deck) < 2*n+5 {
		return nil, errors.New("poker: a hand needs two seats, blinds and a deck")
	}
	h := &Hand{Seats: make([]Seat, n), Button: button, Bet: big, raise: big, big: big, deck: slices.Clone(deck), rake: rake}
	for i, s := range seats {
		if s.Stack < 1 {
			return nil, errors.New("poker: a seat with no chips")
		}
		h.Seats[i] = Seat{ID: s.ID, Stack: s.Stack, start: s.Stack}
	}
	for round := 0; round < 2; round++ {
		for i := 1; i <= n; i++ {
			h.Seats[(button+i)%n].Hole[round] = h.draw()
		}
	}
	first := (button + 1) % n
	if n == 2 { // two play: the button is the small blind and acts first
		first = button
	}
	h.put(first, small)
	h.put((first+1)%n, big)
	h.advance((first + 1) % n)
	return h, nil
}

func (h *Hand) draw() Card {
	c := h.deck[0]
	h.deck = h.deck[1:]
	return c
}

func (h *Hand) put(i, n int) {
	s := &h.Seats[i]
	n = min(n, s.Stack)
	s.Stack -= n
	s.Bet += n
	s.Total += n
}

// match is the most seat i can be asked for: the street's bet, or less when
// nobody else in the hand can put in as much.
func (h *Hand) match(i int) int {
	most := 0
	for j := range h.Seats {
		if s := &h.Seats[j]; j != i && !s.Folded {
			most = max(most, s.Bet+s.Stack)
		}
	}
	return min(h.Bet, most)
}

// Owed is what seat i must put in to stay in the hand.
func (h *Hand) Owed(i int) int {
	return min(max(h.match(i)-h.Seats[i].Bet, 0), h.Seats[i].Stack)
}

// rival is whether another seat in the hand still has chips to bet.
func (h *Hand) rival(i int) bool {
	for j := range h.Seats {
		if s := &h.Seats[j]; j != i && !s.Folded && s.Stack > 0 {
			return true
		}
	}
	return false
}

func (h *Hand) waits(i int) bool {
	s := &h.Seats[i]
	if s.Folded || s.Stack == 0 {
		return false
	}
	return h.Owed(i) > 0 || !s.acted && h.rival(i)
}

// Raises is the least and the most seat i may raise to, false when it may not:
// it lacks more than a call, nobody is left to call, or since it last acted no
// whole raise was made (an all-in for less does not open the betting again).
func (h *Hand) Raises(i int) (least, most int, ok bool) {
	s := &h.Seats[i]
	most = s.Bet + s.Stack
	if h.Street == Over || s.Folded || most <= h.Bet || !h.rival(i) || s.acted && h.Bet-s.faced < h.raise {
		return 0, 0, false
	}
	return min(h.Bet+h.raise, most), most, true
}

// Pot is every chip put in.
func (h *Hand) Pot() int {
	n := 0
	for i := range h.Seats {
		n += h.Seats[i].Total
	}
	return n
}

// Do is the seat whose turn it is acting; to is what a raise raises to.
func (h *Hand) Do(a Act, to int) error {
	if h.Street == Over {
		return ErrOver
	}
	i := h.Turn
	s := &h.Seats[i]
	owed := h.Owed(i)
	switch a {
	case Fold:
		s.Folded = true
	case Check:
		if owed > 0 {
			return ErrAct
		}
	case Call:
		if owed == 0 {
			return ErrAct
		}
		h.put(i, owed)
	case Raise:
		least, most, ok := h.Raises(i)
		if !ok || to < least || to > most {
			return ErrAct
		}
		h.put(i, to-s.Bet)
		h.raise = max(h.raise, to-h.Bet)
		h.Bet = to
	default:
		return ErrAct
	}
	s.acted, s.faced = true, h.Bet
	h.advance(i)
	return nil
}

// advance finds who acts after seat i, dealing streets until someone does or
// the hand is over.
func (h *Hand) advance(i int) {
	for {
		in := 0
		for j := range h.Seats {
			if !h.Seats[j].Folded {
				in++
			}
		}
		if in == 1 {
			h.finish()
			return
		}
		for k := 1; k <= len(h.Seats); k++ {
			if j := (i + k) % len(h.Seats); h.waits(j) {
				h.Turn = j
				return
			}
		}
		if h.Street == River {
			h.Shown = true
			h.finish()
			return
		}
		h.Street++
		deal := 1
		if h.Street == Flop {
			deal = 3
		}
		for ; deal > 0; deal-- {
			h.Board = append(h.Board, h.draw())
		}
		for j := range h.Seats {
			s := &h.Seats[j]
			s.Bet, s.acted, s.faced = 0, false, 0
		}
		h.Bet, h.raise = 0, h.big
		i = h.Button
	}
}

// Score is the worth of seat i's hand with the board.
func (h *Hand) Score(i int) Score {
	return Best(append(slices.Clone(h.Seats[i].Hole[:]), h.Board...))
}

// finish gives back a bet nobody called, takes the house's and pays the pots.
func (h *Hand) finish() {
	// a bet nobody called was never at stake: no pot, no rake
	top, second := -1, 0
	for i := range h.Seats {
		if t := h.Seats[i].Total; top < 0 || t > h.Seats[top].Total {
			if top >= 0 {
				second = h.Seats[top].Total
			}
			top = i
		} else {
			second = max(second, t)
		}
	}
	if over := h.Seats[top].Total - second; over > 0 {
		h.Seats[top].Total -= over
		h.Seats[top].Stack += over
	}
	// the pots, one for each sum a seat still in put in
	var levels []int
	for i := range h.Seats {
		if s := &h.Seats[i]; !s.Folded {
			levels = append(levels, s.Total)
		}
	}
	slices.Sort(levels)
	levels = slices.Compact(levels)
	from, left := 0, h.Pot()
	for li, level := range levels {
		pot := 0
		var in []int
		for k := 1; k <= len(h.Seats); k++ { // from the button's left: an odd chip goes there
			i := (h.Button + k) % len(h.Seats)
			s := &h.Seats[i]
			pot += max(min(s.Total, level)-from, 0)
			if !s.Folded && s.Total >= level {
				in = append(in, i)
			}
		}
		from = level
		if li == len(levels)-1 {
			pot = left // with what seats that folded put in past it
		}
		left -= pot
		if len(h.Board) > 0 {
			take := max(min(int(float64(pot)*h.rake.Pct/100+1e-9), h.rake.Cap-h.Taken, pot), 0)
			h.Taken += take
			pot -= take
		}
		h.pay(pot, in)
	}
	h.Street, h.Turn = Over, -1
}

func (h *Hand) pay(pot int, in []int) {
	won := in
	if len(in) > 1 {
		var best Score
		for _, i := range in {
			switch s := h.Score(i); {
			case s > best:
				best, won = s, []int{i}
			case s == best:
				won = append(won, i)
			}
		}
	}
	each, odd := pot/len(won), pot%len(won)
	for k, i := range won {
		n := each
		if k < odd {
			n++
		}
		h.Seats[i].Stack += n
		h.Seats[i].Won += n
	}
}

// Net is what seat i is up (or down) by, once the hand is over.
func (h *Hand) Net(i int) int { return h.Seats[i].Stack - h.Seats[i].start }

// Check is whether a hand that is over holds what it began with: no seat below
// nothing, none and the house together above or under what was brought.
func (h *Hand) Check() bool {
	n := h.Taken
	for i := range h.Seats {
		if h.Seats[i].Stack < 0 {
			return false
		}
		n += h.Net(i)
	}
	return h.Street == Over && n == 0 && h.Taken >= 0
}
