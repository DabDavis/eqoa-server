// Package poker is the rules of Texas hold 'em and nothing else: cards, which
// hand beats which, and one hand of no-limit play from the blinds to the pots
// (hand.go). It knows no player, table or tunar: handlers/poker.go does.
package poker

import (
	"crypto/rand"
	"math/big"
	"sort"
	"strings"
)

// Card is a card: its rank 2 to 14 (an ace) times 4, plus its suit 0 to 3.
type Card uint8

// NewCard is the card of a rank (2 to 14) and a suit (0 to 3).
func NewCard(rank, suit int) Card { return Card(rank*4 + suit) }

// Rank is 2 to 14, Suit 0 to 3.
func (c Card) Rank() int { return int(c) / 4 }
func (c Card) Suit() int { return int(c) % 4 }

var (
	rankShort = [15]string{2: "2", 3: "3", 4: "4", 5: "5", 6: "6", 7: "7", 8: "8", 9: "9", 10: "10", 11: "J", 12: "Q", 13: "K", 14: "A"}
	rankLong  = [15]string{2: "Two", 3: "Three", 4: "Four", 5: "Five", 6: "Six", 7: "Seven", 8: "Eight", 9: "Nine", 10: "Ten", 11: "Jack", 12: "Queen", 13: "King", 14: "Ace"}
	// a card's number as a number: read quicker than a word
	rankName  = [15]string{2: "2", 3: "3", 4: "4", 5: "5", 6: "6", 7: "7", 8: "8", 9: "9", 10: "10", 11: "Jack", 12: "Queen", 13: "King", 14: "Ace"}
	suitShort = [4]string{"c", "d", "h", "s"}
	suitLong  = [4]string{"Clubs", "Diamonds", "Hearts", "Spades"}
)

// String is the card as "Kh", for a log; Long as "King of Hearts", "10 of
// Hearts"; Name, where there is little room, as "King Hearts".
func (c Card) String() string { return rankShort[c.Rank()] + suitShort[c.Suit()] }
func (c Card) Long() string   { return rankName[c.Rank()] + " of " + suitLong[c.Suit()] }
func (c Card) Name() string   { return rankName[c.Rank()] + " " + suitLong[c.Suit()] }

// Cards is several as "Kh 10s 2d".
func Cards(cs []Card) string {
	out := make([]string, len(cs))
	for i, c := range cs {
		out[i] = c.String()
	}
	return strings.Join(out, " ")
}

// List is several, each as say says it: "King of Hearts, 2 of Clubs".
func List(cs []Card, say func(Card) string) string {
	out := make([]string, len(cs))
	for i, c := range cs {
		out[i] = say(c)
	}
	return strings.Join(out, ", ")
}

// NewDeck is the 52 cards in order.
func NewDeck() []Card {
	d := make([]Card, 0, 52)
	for r := 2; r <= 14; r++ {
		for s := 0; s < 4; s++ {
			d = append(d, NewCard(r, s))
		}
	}
	return d
}

// Shuffled is a deck shuffled by the system's own secure random source, every
// order as likely as another: no player can work out what comes from what came.
func Shuffled() ([]Card, error) {
	d := NewDeck()
	for i := len(d) - 1; i > 0; i-- {
		n, err := rand.Int(rand.Reader, big.NewInt(int64(i+1)))
		if err != nil {
			return nil, err
		}
		j := int(n.Int64())
		d[i], d[j] = d[j], d[i]
	}
	return d, nil
}

// Score is a hand's worth: the higher wins, equal ones share.
type Score uint32

// The kinds of hand, the lowest first.
const (
	highCard = iota
	onePair
	twoPair
	trips
	straight
	flush
	fullHouse
	quads
	straightFlush
)

// Best is the worth of the best five of up to seven cards.
func Best(cs []Card) Score {
	if len(cs) <= 5 {
		return five(cs)
	}
	var best Score
	rest := make([]Card, 0, len(cs)-1)
	for i := range cs {
		rest = append(append(rest[:0], cs[:i]...), cs[i+1:]...)
		best = max(best, Best(rest))
	}
	return best
}

func five(cs []Card) Score {
	var count [15]int
	suited := len(cs) == 5
	for _, c := range cs {
		count[c.Rank()]++
		suited = suited && c.Suit() == cs[0].Suit()
	}
	// ranks, the most of a kind first, then the highest
	var ranks []int
	for r := 14; r >= 2; r-- {
		if count[r] > 0 {
			ranks = append(ranks, r)
		}
	}
	sort.SliceStable(ranks, func(i, j int) bool { return count[ranks[i]] > count[ranks[j]] })
	run := 0
	if len(ranks) == 5 {
		switch {
		case ranks[0]-ranks[4] == 4:
			run = ranks[0]
		case ranks[0] == 14 && ranks[1] == 5: // ace to five
			run = 5
		}
	}
	kind := highCard
	most, next := count[ranks[0]], 0
	if len(ranks) > 1 {
		next = count[ranks[1]]
	}
	switch {
	case run > 0 && suited:
		kind = straightFlush
	case most == 4:
		kind = quads
	case most == 3 && next == 2:
		kind = fullHouse
	case suited:
		kind = flush
	case run > 0:
		kind = straight
	case most == 3:
		kind = trips
	case most == 2 && next == 2:
		kind = twoPair
	case most == 2:
		kind = onePair
	}
	if run > 0 {
		ranks = []int{run}
	}
	s := Score(kind)
	for i := 0; i < 5; i++ {
		s <<= 4
		if i < len(ranks) {
			s |= Score(ranks[i])
		}
	}
	return s
}

func many(rank int) string {
	if rank == 6 {
		return "Sixes"
	}
	return rankLong[rank] + "s"
}

// Beside is what decides between two hands said in the same words, the
// better's card and the worse's: "7", "6". False when the words tell them
// apart, or they are equal.
func Beside(better, worse Score) (string, string, bool) {
	if better <= worse || better.String() != worse.String() {
		return "", "", false
	}
	for at := 16; at >= 0; at -= 4 {
		if a, b := int(better>>at)&15, int(worse>>at)&15; a != b {
			return rankName[a], rankName[b], true
		}
	}
	return "", "", false
}

// String is the hand in words: "a pair of Kings".
func (s Score) String() string {
	a, b := int(s>>16)&15, int(s>>12)&15
	switch int(s >> 20) {
	case straightFlush:
		if a == 14 {
			return "a royal flush"
		}
		return "a straight flush to the " + rankLong[a]
	case quads:
		return "four " + many(a)
	case fullHouse:
		return "a full house, " + many(a) + " over " + many(b)
	case flush:
		return "a flush, " + rankLong[a] + " high"
	case straight:
		return "a straight to the " + rankLong[a]
	case trips:
		return "three " + many(a)
	case twoPair:
		return "two pair, " + many(a) + " and " + many(b)
	case onePair:
		return "a pair of " + many(a)
	}
	return rankLong[a] + " high"
}
