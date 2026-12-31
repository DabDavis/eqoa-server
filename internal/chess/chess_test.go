package chess

import (
	"math/rand/v2"
	"strings"
	"testing"
)

// fromFEN reads a position as the literature writes one.
func fromFEN(t testing.TB, fen string) Position {
	f := strings.Fields(fen)
	p := Position{ep: -1}
	r, c := 7, 0
	for _, ch := range f[0] {
		switch {
		case ch == '/':
			r, c = r-1, 0
		case ch >= '1' && ch <= '8':
			c += int(ch - '0')
		default:
			i := strings.IndexRune(" PNBRQKpnbrqk", ch)
			if i < 1 {
				t.Fatal(fen)
			}
			p.Board[r*8+c] = uint8(i)
			c++
		}
	}
	if f[1] == "b" {
		p.Turn = Black
	}
	for i, ch := range "KQkq" {
		if strings.ContainsRune(f[2], ch) {
			p.castle |= 1 << i
		}
	}
	if f[3] != "-" {
		p.ep = int8((f[3][1]-'1')*8 + f[3][0] - 'a')
	}
	return p
}

func perft(p Position, depth int) int {
	ms := p.Moves()
	if depth == 1 {
		return len(ms)
	}
	n := 0
	for _, m := range ms {
		n += perft(p.Play(m), depth-1)
	}
	return n
}

// The counts every chess program is held to: castling, taking in passing,
// promotion, pins and discovered checks all have to be right for them.
func TestMoveCounts(t *testing.T) {
	for _, c := range []struct {
		fen  string
		want []int
	}{
		{"rnbqkbnr/pppppppp/8/8/8/8/PPPPPPPP/RNBQKBNR w KQkq -", []int{20, 400, 8902, 197281}},
		{"r3k2r/p1ppqpb1/bn2pnp1/3PN3/1p2P3/2N2Q1p/PPPBBPPP/R3K2R w KQkq -", []int{48, 2039, 97862}},
		{"8/2p5/3p4/KP5r/1R3p1k/8/4P1P1/8 w - -", []int{14, 191, 2812, 43238}},
		{"r3k2r/Pppp1ppp/1b3nbN/nP6/BBP1P3/q4N2/Pp1P2PP/R2Q1RK1 w kq -", []int{6, 264, 9467}},
		{"rnbq1k1r/pp1Pbppp/2p5/8/2B5/8/PPP1NnPP/RNBQK2R w KQ -", []int{44, 1486, 62379}},
	} {
		for i, want := range c.want {
			if got := perft(fromFEN(t, c.fen), i+1); got != want {
				t.Errorf("%s depth %d: %d, want %d", c.fen, i+1, got, want)
			}
		}
	}
	if Start() != fromFEN(t, "rnbqkbnr/pppppppp/8/8/8/8/PPPPPPPP/RNBQKBNR w KQkq -") {
		t.Error("Start is not the first position")
	}
}

func played(t *testing.T, moves string) *Game {
	t.Helper()
	g, err := Replay(moves)
	if err != nil {
		t.Fatal(err)
	}
	if g.Record() != strings.Join(strings.Fields(moves), " ") {
		t.Fatalf("recorded %q", g.Record())
	}
	return g
}

func TestEndings(t *testing.T) {
	mate := played(t, "f2f3 e7e5 g2g4 d8h4")
	if mate.Over() != Checkmate || mate.Turn != White || mate.SAN[3] != "Qh4#" || mate.Move(Move{8, 16, 0}) {
		t.Errorf("fool's mate: %v %v", mate.Over(), mate.SAN)
	}
	// Loyd's stalemate in ten
	if g := played(t, "e2e3 a7a5 d1h5 a8a6 h5a5 h7h5 h2h4 a6h6 a5c7 f7f6 c7d7 e8f7 d7b7 d8d3 b7b8 d3h7 b8c8 f7g6 c8e6"); g.Over() != Stalemate {
		t.Errorf("Loyd's: %v", g.Over())
	}
	back := "g1f3 g8f6 f3g1 f6g8 "
	if g := played(t, back); g.Over() != Running {
		t.Error("twice is no draw")
	}
	if g := played(t, back+back); g.Over() != Repetition {
		t.Errorf("three times: %v", g.Over())
	}
	for fen, want := range map[string]bool{
		"8/8/4k3/8/8/3K4/8/8 w - -":    true,
		"8/8/4k3/8/8/3KN3/8/8 w - -":   true,
		"8/8/4k3/8/8/3KB3/8/8 w - -":   true,
		"8/8/3bk3/8/8/3KB3/8/8 w - -":  true, // d6 and e3 are both dark
		"8/8/4kb2/8/8/3KB3/8/8 w - -":  true,
		"8/8/4k3/8/8/3KNN2/8/8 w - -":  false,
		"8/8/4k3/8/8/3KP3/8/8 w - -":   false,
		"8/8/4k3/8/8/3KR3/8/8 w - -":   false,
		"8/8/3nk3/8/8/3KB3/8/8 w - -":  false,
		"8/8/4k3/8/8/2BKB3/8/8 w - -":  true,
		"8/8/4k3/8/8/3KB3/4B3/8 w - -": false,
	} {
		p := fromFEN(t, fen)
		if p.dead() != want {
			t.Errorf("%s: dead %v", fen, !want)
		}
	}
	g := NewGame()
	g.quiet = 99
	if g.Move(Move{6, 21, 0}); g.Over() != FiftyMoves {
		t.Error("fifty moves each")
	}
}

func TestSAN(t *testing.T) {
	for _, c := range [][3]string{
		{"4k3/8/8/8/8/8/8/R3K2R w KQ -", "e1c1", "O-O-O"},
		{"4k3/8/8/8/8/8/8/4K2R w K -", "e1g1", "O-O"},
		{"4k3/8/8/8/8/4K3/8/R6R w - -", "a1d1", "Rad1"},
		{"4k3/8/8/R7/8/8/4K3/R7 w - -", "a1a3", "R1a3"},
		{"1k6/8/8/8/4Q2Q/8/K7/7Q w - -", "h4e1", "Qh4e1"},
		{"4k3/P7/8/8/8/8/8/4K3 w - -", "a7a8q", "a8=Q+"},
		{"4k3/8/8/3pP3/8/8/8/4K3 w - d6", "e5d6", "exd6"},
	} {
		p := fromFEN(t, c[0])
		m, err := ParseMove(c[1])
		if err != nil || !p.Legal(m) {
			t.Fatalf("%v: %v", c, err)
		}
		if got := p.san(m); got != c[2] {
			t.Errorf("%s: %s, want %s", c[1], got, c[2])
		}
	}
	for _, s := range []string{"", "e2", "e2e9", "i1a1", "e7e8k", "e7e8x", "e2e4qq"} {
		if m, err := ParseMove(s); err == nil {
			t.Errorf("%q read as %v", s, m)
		}
	}
}

// Whole games of random moves end, stay legal and read back the same.
func TestRandomGames(t *testing.T) {
	r := rand.New(rand.NewPCG(1, 2))
	ends := map[Over]int{}
	for range 60 {
		g := NewGame()
		for g.Over() == Running {
			if len(g.Legal()) > 255 || len(g.Moved) > 6000 {
				t.Fatal("no end")
			}
			g.Move(g.Legal()[r.IntN(len(g.Legal()))])
		}
		again, err := Replay(g.Record())
		if err != nil || again.Position != g.Position || again.Over() != g.Over() || strings.Join(again.SAN, " ") != strings.Join(g.SAN, " ") {
			t.Fatalf("read back: %v", err)
		}
		ends[g.Over()]++
	}
	t.Log(ends)
}

func TestRate(t *testing.T) {
	for _, c := range []struct {
		a, b, ga, gb int
		score        float64
		wa, wb       int
	}{
		{1200, 1200, 0, 0, 1, 1220, 1180},
		{1200, 1200, 30, 30, 1, 1210, 1190},
		{1200, 1200, 0, 0, 0.5, 1200, 1200},
		{1600, 1200, 50, 50, 1, 1602, 1198},
		{1600, 1200, 50, 50, 0, 1582, 1218},
		{2400, 2400, 90, 90, 0, 2395, 2405},
		{100, 100, 0, 0, 0, 100, 120},
	} {
		if a, b := Rate(c.a, c.b, c.ga, c.gb, c.score); a != c.wa || b != c.wb {
			t.Errorf("%+v: %d %d", c, a, b)
		}
	}
}
