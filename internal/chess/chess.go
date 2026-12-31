// Package chess is the game of chess: a position, its legal moves, how a game
// ends, and players' ratings (the tables in Muniel's Tea Garden,
// handlers/chess.go; jibrish, 2026-12-31).
//
// Squares run 0 to 63: a1 is 0, b1 1, a2 8. A piece is 1 to 6 (pawn, knight,
// bishop, rook, queen, king) for White, 7 to 12 for Black, 0 none.
package chess

import (
	"fmt"
	"strings"
)

const (
	Pawn = iota + 1
	Knight
	Bishop
	Rook
	Queen
	King
)

const (
	White = 0
	Black = 1
)

// castling rights
const (
	whiteKingside = 1 << iota
	whiteQueenside
	blackKingside
	blackQueenside
)

// Move is a move: its squares and, for a pawn that reaches the last rank, the
// kind of piece it becomes (0 none).
type Move struct{ From, To, Promo uint8 }

// String is the move as "e2e4", "e7e8q".
func (m Move) String() string {
	s := squareName(int(m.From)) + squareName(int(m.To))
	if m.Promo >= Knight && m.Promo <= Queen {
		s += string("  nbrq"[m.Promo])
	}
	return s
}

// ParseMove reads String's form.
func ParseMove(s string) (Move, error) {
	at := func(f, r byte) (uint8, bool) {
		return (r-'1')*8 + (f - 'a'), f >= 'a' && f <= 'h' && r >= '1' && r <= '8'
	}
	if len(s) == 4 || len(s) == 5 {
		from, ok1 := at(s[0], s[1])
		to, ok2 := at(s[2], s[3])
		promo := 0
		if len(s) == 5 {
			promo = strings.IndexByte("  nbrq", s[4])
		}
		if ok1 && ok2 && (promo == 0 || promo >= Knight) {
			return Move{from, to, uint8(promo)}, nil
		}
	}
	return Move{}, fmt.Errorf("%q is no move", s)
}

func squareName(sq int) string { return string([]byte{byte('a' + sq%8), byte('1' + sq/8)}) }

func sideOf(p uint8) int {
	if p > 6 {
		return Black
	}
	return White
}

func kindOf(p uint8) uint8 {
	if p > 6 {
		return p - 6
	}
	return p
}

func piece(side int, kind uint8) uint8 { return kind + uint8(side)*6 }

// Position is a board with all that decides what may be played on it.
type Position struct {
	Board  [64]uint8
	Turn   int
	castle uint8
	ep     int8 // the square a pawn that just went two passed over, -1 none
	quiet  int  // half-moves since a capture or a pawn's move
}

// Start is a game's first position.
func Start() Position {
	p := Position{ep: -1, castle: 15}
	for f, k := range [8]uint8{Rook, Knight, Bishop, Queen, King, Bishop, Knight, Rook} {
		p.Board[f], p.Board[56+f] = piece(White, k), piece(Black, k)
		p.Board[8+f], p.Board[48+f] = piece(White, Pawn), piece(Black, Pawn)
	}
	return p
}

var (
	knightSteps = [][2]int{{1, 2}, {2, 1}, {2, -1}, {1, -2}, {-1, -2}, {-2, -1}, {-2, 1}, {-1, 2}}
	rookSteps   = [][2]int{{1, 0}, {-1, 0}, {0, 1}, {0, -1}}
	bishopSteps = [][2]int{{1, 1}, {1, -1}, {-1, 1}, {-1, -1}}
	royalSteps  = append(append([][2]int{}, rookSteps...), bishopSteps...)
)

// step is the square df files and dr ranks from sq, false off the board.
func step(sq, df, dr int) (int, bool) {
	f, r := sq%8+df, sq/8+dr
	return r*8 + f, f >= 0 && f < 8 && r >= 0 && r < 8
}

// attacked is whether a piece of side by could take on sq.
func (p *Position) attacked(sq, by int) bool {
	up := 1 // from sq to a pawn that attacks it
	if by == White {
		up = -1
	}
	for _, df := range [2]int{-1, 1} {
		if t, ok := step(sq, df, up); ok && p.Board[t] == piece(by, Pawn) {
			return true
		}
	}
	for _, d := range knightSteps {
		if t, ok := step(sq, d[0], d[1]); ok && p.Board[t] == piece(by, Knight) {
			return true
		}
	}
	for i, d := range royalSteps {
		slider := uint8(Rook)
		if i >= len(rookSteps) {
			slider = Bishop
		}
		for t, ok, n := sq, true, 1; ; n++ {
			if t, ok = step(t, d[0], d[1]); !ok {
				break
			}
			if q := p.Board[t]; q != 0 {
				if q == piece(by, slider) || q == piece(by, Queen) || n == 1 && q == piece(by, King) {
					return true
				}
				break
			}
		}
	}
	return false
}

// Check is whether the side to move is in check.
func (p *Position) Check() bool { return p.checked(p.Turn) }

func (p *Position) checked(side int) bool {
	for sq, q := range p.Board {
		if q == piece(side, King) {
			return p.attacked(sq, 1-side)
		}
	}
	return false
}

// Moves are the legal moves.
func (p *Position) Moves() []Move {
	var out []Move
	add := func(from, to int, promo uint8) {
		m := Move{uint8(from), uint8(to), promo}
		if next := p.Play(m); !next.checked(p.Turn) {
			out = append(out, m)
		}
	}
	for sq, q := range p.Board {
		if q == 0 || sideOf(q) != p.Turn {
			continue
		}
		free := func(t int) bool { return p.Board[t] == 0 }
		theirs := func(t int) bool { return p.Board[t] != 0 && sideOf(p.Board[t]) != p.Turn }
		slide := func(steps [][2]int, far bool) {
			for _, d := range steps {
				for t, ok := step(sq, d[0], d[1]); ok; t, ok = step(t, d[0], d[1]) {
					if free(t) || theirs(t) {
						add(sq, t, 0)
					}
					if !far || !free(t) {
						break
					}
				}
			}
		}
		switch kindOf(q) {
		case Pawn:
			up, home, last := 1, 1, 7
			if p.Turn == Black {
				up, home, last = -1, 6, 0
			}
			push := func(t int) {
				if t/8 != last {
					add(sq, t, 0)
					return
				}
				for k := uint8(Queen); k >= Knight; k-- {
					add(sq, t, k)
				}
			}
			if t, ok := step(sq, 0, up); ok && free(t) {
				push(t)
				if t2, ok := step(t, 0, up); ok && sq/8 == home && free(t2) {
					add(sq, t2, 0)
				}
			}
			for _, df := range [2]int{-1, 1} {
				if t, ok := step(sq, df, up); ok && (theirs(t) || t == int(p.ep)) {
					push(t)
				}
			}
		case Knight:
			slide(knightSteps, false)
		case Bishop:
			slide(bishopSteps, true)
		case Rook:
			slide(rookSteps, true)
		case Queen:
			slide(royalSteps, true)
		case King:
			slide(royalSteps, false)
			if p.attacked(sq, 1-p.Turn) {
				continue
			}
			kingside, queenside := uint8(whiteKingside), uint8(whiteQueenside)
			if p.Turn == Black {
				kingside, queenside = blackKingside, blackQueenside
			}
			if p.castle&kingside != 0 && free(sq+1) && free(sq+2) && !p.attacked(sq+1, 1-p.Turn) {
				add(sq, sq+2, 0)
			}
			if p.castle&queenside != 0 && free(sq-1) && free(sq-2) && free(sq-3) && !p.attacked(sq-1, 1-p.Turn) {
				add(sq, sq-2, 0)
			}
		}
	}
	return out
}

// Legal is whether m may be played.
func (p *Position) Legal(m Move) bool {
	for _, l := range p.Moves() {
		if l == m {
			return true
		}
	}
	return false
}

// Play is the position after m, a move of Moves.
func (p Position) Play(m Move) Position {
	from, to := int(m.From), int(m.To)
	q := p.Board[from]
	kind := kindOf(q)
	took := p.Board[to] != 0
	p.Board[from], p.Board[to] = 0, q
	passed := int(p.ep)
	p.ep = -1
	switch kind {
	case Pawn:
		if to == passed && from%8 != to%8 {
			p.Board[from/8*8+to%8] = 0 // taken in passing
		}
		if to-from == 16 || from-to == 16 {
			p.ep = int8((from + to) / 2)
		}
		if m.Promo != 0 {
			p.Board[to] = piece(p.Turn, m.Promo)
		}
	case King:
		if to-from == 2 {
			p.Board[to-1], p.Board[to+1] = p.Board[to+1], 0
		} else if from-to == 2 {
			p.Board[to+1], p.Board[to-2] = p.Board[to-2], 0
		}
	}
	for _, c := range [6]struct {
		sq   int
		lost uint8
	}{{4, whiteKingside | whiteQueenside}, {7, whiteKingside}, {0, whiteQueenside}, {60, blackKingside | blackQueenside}, {63, blackKingside}, {56, blackQueenside}} {
		if from == c.sq || to == c.sq {
			p.castle &^= c.lost
		}
	}
	p.quiet++
	if kind == Pawn || took {
		p.quiet = 0
	}
	p.Turn = 1 - p.Turn
	return p
}

// key is what two positions share when they are the same for a repetition: a
// pawn that may be taken in passing counts only where one can take it.
func (p *Position) key() string {
	b := append(make([]byte, 0, 67), p.Board[:]...)
	ep := byte(255)
	if p.ep >= 0 {
		for _, m := range p.Moves() {
			if int(m.To) == int(p.ep) && kindOf(p.Board[m.From]) == Pawn {
				ep = byte(p.ep)
				break
			}
		}
	}
	return string(append(b, byte(p.Turn), p.castle, ep))
}

// Bare is whether side has nothing but its king.
func (p *Position) Bare(side int) bool {
	for _, q := range p.Board {
		if q != 0 && sideOf(q) == side && kindOf(q) != King {
			return false
		}
	}
	return true
}

// dead is whether no mate can come of what is left: kings, with one knight, or
// with bishops all on squares of one colour.
func (p *Position) dead() bool {
	knights, shades := 0, [2]int{}
	for sq, q := range p.Board {
		switch kindOf(q) {
		case 0, King:
		case Knight:
			knights++
		case Bishop:
			shades[(sq+sq/8)%2]++
		default:
			return false
		}
	}
	bishops := shades[0] + shades[1]
	return knights == 0 && (shades[0] == 0 || shades[1] == 0) || knights == 1 && bishops == 0
}

// san is m, a legal move, as players write it: "Nf3", "exd5", "O-O", "e8=Q+".
func (p *Position) san(m Move) string {
	kind := kindOf(p.Board[m.From])
	took := p.Board[m.To] != 0 || kind == Pawn && m.From%8 != m.To%8
	var b strings.Builder
	switch {
	case kind == King && int(m.To)-int(m.From) == 2:
		b.WriteString("O-O")
	case kind == King && int(m.From)-int(m.To) == 2:
		b.WriteString("O-O-O")
	case kind == Pawn:
		if took {
			b.WriteByte('a' + m.From%8)
			b.WriteByte('x')
		}
		b.WriteString(squareName(int(m.To)))
		if m.Promo != 0 {
			b.WriteByte('=')
			b.WriteByte(" PNBRQK"[m.Promo])
		}
	default:
		b.WriteByte(" PNBRQK"[kind])
		other, file, rank := false, false, false
		for _, o := range p.Moves() {
			if o.To == m.To && o.From != m.From && p.Board[o.From] == p.Board[m.From] {
				other = true
				file = file || o.From%8 == m.From%8
				rank = rank || o.From/8 == m.From/8
			}
		}
		if other && (!file || rank) {
			b.WriteByte('a' + m.From%8)
		}
		if other && file {
			b.WriteByte('1' + m.From/8)
		}
		if took {
			b.WriteByte('x')
		}
		b.WriteString(squareName(int(m.To)))
	}
	if next := p.Play(m); next.Check() {
		if len(next.Moves()) == 0 {
			b.WriteByte('#')
		} else {
			b.WriteByte('+')
		}
	}
	return b.String()
}
