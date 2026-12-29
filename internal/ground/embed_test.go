package ground

import "testing"

// A body in something placed (Embedded) and the nearest free place (Free):
// a block 6 a side whose top is 2.5 over the terrain (50), and a deck 3 over
// the terrain that faces up alone (a bridge's: nothing of it under a body
// beneath it).
func TestABodyInSomethingPlacedIsPutOut(t *testing.T) {
	dir := t.TempDir()
	// the terrain, wound to face up as the game's collision reads it
	ground := []Vertex{{1950, 50, 1950}, {2100, 50, 1950}, {1950, 50, 2100}, {2100, 50, 2100}}
	writeWorld(t, dir, 0, []Zone{{Strips: [][]Vertex{ground}}})
	deck := Buffer{Strips: [][]Vertex{face(Vertex{-5, 0, -5}, Vertex{-5, 0, 5}, Vertex{5, 0, -5}, Vertex{5, 0, 5}, Vertex{0, 1, 0})}}
	writeWalls(t, dir, 0, []Buffer{box(), deck}, []WallZone{{Placements: []Placement{
		placedAt(0, 3, 0, 2025, 49.5, 2025), // x and z 2022-2028, y 46.5-52.5
		placedAt(1, 1, 0, 2070, 53, 2070),
	}}})
	g, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer g.Close()
	const mid, r = 1.2, 0.45
	for _, c := range []struct {
		what    string
		x, y, z float32
		want    bool
	}{
		{"open ground", 2010, 50, 2010, false},
		{"beside the block, its ball clear", 2021.4, 50, 2025, false},
		{"against the block, its ball in the face", 2021.7, 50, 2025, true},
		{"in the block's middle", 2025, 50, 2025, true},
		{"just inside its side", 2022.2, 50, 2025, true},
		{"on its top", 2025, 52.5, 2025, false},
		{"under the deck", 2070, 50, 2070, false},
		{"on the deck", 2070, 53, 2070, false},
	} {
		if got := g.Embedded(0, c.x, c.y, c.z, mid, r); got != c.want {
			t.Errorf("%s: embedded %v, want %v", c.what, got, c.want)
		}
	}

	// from the middle: on top (2.5 up) rather than out (3.75 across)
	x, y, z, top, ok := g.Free(0, 2025, 50, 2025, mid, 0.75, 0)
	if !ok || !top || !near(x, 2025, 0) || !near(z, 2025, 0) || !near(y, 52.5, 0.01) {
		t.Errorf("from the middle: (%.2f, %.2f, %.2f) top %v %v, want on top at 52.5", x, y, z, top, ok)
	}
	// from just inside its side: out beside it, on the ground
	x, y, z, top, ok = g.Free(0, 2022.2, 50, 2025, mid, 0.75, 0)
	if !ok || top || x > 2022-0.75 || x < 2019 || !near(y, 50, 0.13) {
		t.Errorf("from inside its side: (%.2f, %.2f, %.2f) top %v %v, want beside it west, on the ground", x, y, z, top, ok)
	}
	if g.Embedded(0, x, y, z, mid, 0.75) {
		t.Errorf("the place beside it (%.2f, %.2f, %.2f) is in it", x, y, z)
	}
	// nothing placed in a world: never in anything
	if g.Embedded(1, 2025, 50, 2025, mid, r) {
		t.Error("a world with no walls file has a body in something")
	}
}

// A house: a body in its room is in nothing, however its floors are made. One of
// one piece, its floor and its roof each a sheet drawn from both sides (two faces
// at one height), and one of several, a closed shell with the room's floor and
// ceiling placed in it. The controls: the shell without the room is solid, and
// so is a sheet's other side of a body between two sheets' solids.
func TestABodyInAHousesRoomIsInNothing(t *testing.T) {
	dir := t.TempDir()
	ground := []Vertex{{1950, 50, 1950}, {2100, 50, 1950}, {1950, 50, 2100}, {2100, 50, 2100}}
	writeWorld(t, dir, 0, []Zone{{Strips: [][]Vertex{ground}}})
	quad := func(y float32, up float32) []Vertex {
		return face(Vertex{-5, y, -5}, Vertex{-5, y, 5}, Vertex{5, y, -5}, Vertex{5, y, 5}, Vertex{0, up, 0})
	}
	both := func(y float32) [][]Vertex { return [][]Vertex{quad(y, 1), quad(y, -1)} }
	sheets := Buffer{Strips: append(both(0.3), both(17)...)}                                          // a floor and a roof of two sides
	floor, ceiling := Buffer{Strips: [][]Vertex{quad(0, 1)}}, Buffer{Strips: [][]Vertex{quad(0, -1)}} // one side each
	shell := box()                                                                                    // closed: x, z +-1, y -1 to 1
	writeWalls(t, dir, 0, []Buffer{sheets, floor, ceiling, shell}, []WallZone{{Placements: []Placement{
		placedAt(0, 1, 0, 1970, 50, 1970),   // the sheets' house: floor 50.3, roof 67
		placedAt(3, 5, 0, 2010, 54.5, 2010), // a shell, y 49.5-59.5
		placedAt(1, 1, 0, 2010, 50.2, 2010), // its room's floor
		placedAt(2, 1, 0, 2010, 54.2, 2010), // and ceiling
		placedAt(3, 5, 0, 2050, 54.5, 2050), // the same shell with no room in it
	}}})
	g, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer g.Close()
	const mid, r = 1.2, 0.45
	for _, c := range []struct {
		what    string
		x, y, z float32
		want    bool
	}{
		{"the sheets' room", 1970, 50.3, 1970, false},
		{"off its middle", 1967.3, 50.3, 1972.1, false},
		{"the shell's room", 2010, 50.2, 2010, false},
		{"off its middle", 2008.1, 50.2, 2011.7, false},
		{"the shell with no room", 2050, 50.2, 2050, true},
	} {
		// the heights a client says it stands at: up to 0.2 under the floor
		for d := float32(0); d <= 0.25; d += 0.01 {
			if got := g.Embedded(0, c.x, c.y-d, c.z, mid, r); got != c.want {
				t.Errorf("%s, %.2f under the floor: embedded %v, want %v", c.what, d, got, c.want)
				break
			}
		}
	}
}

// Where Free sends a body, its client lands: a client sent to a place stands on
// the first thing within 3 over it, so the ground under a ledge that high is no
// place to send one (it stood on the ledge, in what it was put out of). And a
// body put out before is looked for farther off, never on top.
func TestFreeIsWhereTheClientLands(t *testing.T) {
	dir := t.TempDir()
	ground := []Vertex{{1950, 50, 1950}, {2100, 50, 1950}, {1950, 50, 2100}, {2100, 50, 2100}}
	writeWorld(t, dir, 0, []Zone{{Strips: [][]Vertex{ground}}})
	// a ledge 2.6 over the ground, 1.5 wide all round the block's top: up alone
	ledge := Buffer{Strips: [][]Vertex{face(Vertex{-4.5, 0, -4.5}, Vertex{-4.5, 0, 4.5}, Vertex{4.5, 0, -4.5}, Vertex{4.5, 0, 4.5}, Vertex{0, 1, 0})}}
	writeWalls(t, dir, 0, []Buffer{box(), ledge}, []WallZone{{Placements: []Placement{
		placedAt(0, 3, 0, 2025, 55, 2025),   // y 52-58: over the ground
		placedAt(1, 1, 0, 2025, 52.6, 2025), // the ledge out to 4.5
	}}})
	g, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer g.Close()
	const mid, r = 1.2, 0.75
	x, y, z, top, ok := g.Free(0, 2027.9, 50.3, 2025, mid, r, 0)
	if !ok || top || !near(y, 50, 0.13) {
		t.Fatalf("(%.2f, %.2f, %.2f) top %v %v, want beside it on the ground", x, y, z, top, ok)
	}
	if x <= 2029.5 && x >= 2020.5 && z <= 2029.5 && z >= 2020.5 {
		t.Errorf("sent to (%.2f, %.2f, %.2f), under the ledge: its client lands on that", x, y, z)
	}
	for _, least := range []float32{2, 4, 6} {
		x, y, z, top, ok := g.Free(0, 2027.9, 50.3, 2025, mid, r, least)
		if !ok || top {
			t.Fatalf("least %.0f: top %v %v", least, top, ok)
		}
		if d := (x-2027.9)*(x-2027.9) + (z-2025)*(z-2025); d < least*least-0.01 {
			t.Errorf("least %.0f: (%.2f, %.2f, %.2f) is nearer", least, x, y, z)
		}
	}
}
