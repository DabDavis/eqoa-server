package chess

import (
	"math"
	"strings"
)

// Over is how the moves of a game ended it.
type Over int

const (
	Running Over = iota
	Checkmate
	Stalemate
	Repetition // the same position a third time
	FiftyMoves // fifty moves by each side without a capture or a pawn's move
	DeadDraw   // neither side can mate with what is left
)

// Game is a game played from the first position.
type Game struct {
	Position
	Moved []Move
	SAN   []string
	seen  map[string]int
	over  Over
	legal []Move
}

// NewGame is a game before its first move.
func NewGame() *Game {
	g := &Game{Position: Start(), seen: map[string]int{}}
	g.seen[g.key()]++
	g.legal = g.Position.Moves()
	return g
}

// Replay is the game of the moves Record wrote.
func Replay(record string) (*Game, error) {
	g := NewGame()
	for _, s := range strings.Fields(record) {
		m, err := ParseMove(s)
		if err != nil {
			return nil, err
		}
		if !g.Move(m) {
			return nil, &illegal{s}
		}
	}
	return g, nil
}

type illegal struct{ move string }

func (e *illegal) Error() string { return e.move + " cannot be played there" }

// Record is the game's moves, "e2e4 e7e5".
func (g *Game) Record() string {
	out := make([]string, len(g.Moved))
	for i, m := range g.Moved {
		out[i] = m.String()
	}
	return strings.Join(out, " ")
}

// Legal are the moves that may be played, none once the game is over.
func (g *Game) Legal() []Move { return g.legal }

// Over is how the game ended, Running while it goes on.
func (g *Game) Over() Over { return g.over }

// Move plays m: false with nothing changed when it is not legal.
func (g *Game) Move(m Move) bool {
	ok := false
	for _, l := range g.legal {
		ok = ok || l == m
	}
	if !ok {
		return false
	}
	g.SAN = append(g.SAN, g.san(m))
	g.Moved = append(g.Moved, m)
	g.Position = g.Play(m)
	k := g.key()
	g.seen[k]++
	g.legal = g.Position.Moves()
	switch {
	case len(g.legal) == 0 && g.Check():
		g.over = Checkmate
	case len(g.legal) == 0:
		g.over = Stalemate
	case g.dead():
		g.over = DeadDraw
	case g.seen[k] >= 3:
		g.over = Repetition
	case g.quiet >= 100:
		g.over = FiftyMoves
	}
	if g.over != Running {
		g.legal = nil
	}
	return true
}

// Ratings (Elo's): everyone begins at RatingStart; a game moves a rating by
// how far its result was from what the two ratings foretold, times a factor
// that falls as a player's rating settles (FIDE's: 40 for the first 30 games,
// 20 after them, 10 from 2400 on).
const (
	RatingStart = 1200
	RatingLeast = 100
)

// Rate is both ratings after a game: score is the first's, 1 a win, 0.5 a
// draw, 0 a loss; games are those each had played before it.
func Rate(a, b, gamesA, gamesB int, score float64) (int, int) {
	expect := 1 / (1 + math.Pow(10, float64(b-a)/400))
	next := func(r, games int, d float64) int {
		k := 20.0
		if games < 30 {
			k = 40
		} else if r >= 2400 {
			k = 10
		}
		return max(RatingLeast, r+int(math.Round(k*d)))
	}
	return next(a, gamesA, score-expect), next(b, gamesB, expect-score)
}
