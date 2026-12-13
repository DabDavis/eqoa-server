package worlds

import (
	"encoding/binary"
	"math"
)

// Private to the combined Heirloom Guk combat recipe. Leave room between
// bodies for each card's palette, vertex buffer and texture.
const (
	GukFork int64 = 0x53470D00 + 16*iota
	GukCloud
	GukMask
	GukHand
	GukCovered
	GukBite
	GukBlood
	GukSteel
	GukVial
	GukCure
	GukLock
	GukSkull
	GukShield
	GukTether
	GukVerdict
	GukFeet
)

// Each symbol has its own silhouette, including the two possible answers
// to Terms of Passage. Zero elevation means a mark on the walking surface.
type gukSign struct {
	id         int64
	rgb        [3]byte
	x, z, lift float32
	glyph      [9]string
}

var gukSigns = []gukSign{
	{GukFork, [3]byte{255, 205, 53}, .65, 1, 1.1, [9]string{
		"#...#...#", "#...#...#", "#...#...#", ".#..#..#.", "..#####..",
		"....#....", "....#....", "....#....", "..#####.."}},
	{GukCloud, [3]byte{164, 162, 255}, .9, .72, 2.65, [9]string{
		"...###...", "..#####..", ".#######.", "#########", ".#######.",
		"....##...", "...###...", "....#....", "...#....."}},
	{GukMask, [3]byte{236, 247, 255}, .75, .9, 2.35, [9]string{
		".#######.", "#########", "#..###..#", "##..#..##", "#########",
		".###.###.", ".##...##.", "..#...#..", "...###..."}},
	{GukHand, [3]byte{255, 82, 40}, .8, .8, 0, [9]string{
		"....#....", "..#.#.#..", "..#.#.#.#", "..#.#.#.#", "#.#######",
		".########", "..######.", "...####..", "...####.."}},
	{GukCovered, [3]byte{56, 252, 121}, .8, .8, 0, [9]string{
		".........", "..######.", ".##.#.#.#", ".##.#.#.#", "#########",
		"##..####.", ".#######.", "..#####..", "...####.."}},
	{GukBite, [3]byte{255, 84, 37}, 2, 2, 0, [9]string{}},
	{GukBlood, [3]byte{255, 47, 70}, .95, 1, 1.15, [9]string{
		"....#....", "...###...", "...###...", "..#####..", ".#######.",
		"###.#####", "##.######", ".#######.", "..#####.."}},
	{GukSteel, [3]byte{98, 188, 255}, .95, 1, 1.15, [9]string{
		"....#....", "...###...", "...###...", "...###...", "...###...",
		".#######.", "....#....", "....#....", "...###..."}},
	{GukVial, [3]byte{202, 90, 252}, .6, .72, 2.45, [9]string{
		"..#####..", "...#.#...", "...#.#...", "..#...#..", ".#...#.#.",
		".###.###.", "###.#####", "####.####", ".#######."}},
	{GukCure, [3]byte{69, 255, 159}, 1, 1, 0, [9]string{
		"...###...", "...###...", "...###...", "#########", "#########",
		"#########", "...###...", "...###...", "...###..."}},
	{GukLock, [3]byte{255, 179, 64}, .8, .9, 1.1, [9]string{
		"...###...", "..#...#..", "..#...#..", "..#...#..", ".#######.",
		".##...##.", ".###.###.", ".###.###.", ".#######."}},
	{GukSkull, [3]byte{255, 110, 82}, .55, .55, 2.5, [9]string{
		"..#####..", ".#######.", "#########", "#..###..#", "#..###..#",
		".###.###.", "..#####..", "..#.#.#..", "..#.#.#.."}},
	{GukShield, [3]byte{96, 184, 255}, .9, .95, 1.25, [9]string{
		"....#....", ".#######.", "#########", "#...#...#", "#...#...#",
		".#..#..#.", "..#.#.#..", "...###...", "....#...."}},
	{GukTether, [3]byte{255, 222, 83}, .045, .5, 0, [9]string{}},
	{GukVerdict, [3]byte{255, 103, 43}, .7, .8, 2.55, [9]string{
		".#######.", "..#####..", "...#.#...", "....#....", "...#.#...",
		"..#...#..", "..#.#.#..", ".#######.", "........."}},
	{GukFeet, [3]byte{255, 196, 36}, 1, 1, 0, [9]string{
		"..##.....", ".###.....", ".###..##.", ".##..###.", "..#..###.",
		"..##..##.", "......#..", ".....##..", "........."}},
}

func gukSignPixel(id int64, u, v float64) byte {
	switch id {
	case GukBite:
		// This four-unit card is centered two units ahead of the jaw.
		// The near edge (v=1) is the tip of the 60-degree sector.
		x, z := math.Abs(2*u), 2*(1-v)
		d, side := math.Hypot(x, z), z*math.Tan(math.Pi/6)-x
		switch {
		case d > 4 || side < 0:
			return 0
		case side < .16 || d > 3.80:
			return 3
		case d > 3.3 && math.Cos(15*x) > .1:
			return 2
		default:
			return 1
		}
	case GukTether:
		if math.Abs(u) < .45 {
			return 3
		}
		return 2
	}
	g := &gukSigns[(id-GukFork)/16]
	if g.glyph[min(8, int((1+v)*4.5))][min(8, int((1+u)*4.5))] == '#' {
		if v < -.5 {
			return 3
		}
		return 2
	}
	return 0
}

func gukMiniArt(card *node) ([]*node, error) {
	var out []*node
	for _, s := range gukSigns {
		n, err := gukCombatFloorSprite(card, uint32(s.id), s.x, s.z, s.rgb, floorPattern(s.id))
		if err != nil {
			return nil, err
		}
		if s.lift != 0 {
			// Rotate the two-sided strip upright and move the geometry up.
			// The client settles the actor itself to the ground.
			h, p := n.child(0x2001).tail, n.child(0x1200).tail
			for i, v := range [...]float32{-s.x, s.lift - s.z, 0, s.x, s.lift + s.z, 0} {
				binary.LittleEndian.PutUint32(h[4+i*4:], math.Float32bits(v))
			}
			for side := 0; side < 2; side++ {
				for j := 0; j < 4; j++ {
					vert := p[40+76*side+17*j:]
					y := int16(binary.LittleEndian.Uint16(vert[4:])) + int16(s.lift*4096)
					binary.LittleEndian.PutUint16(vert[2:], uint16(y))
					binary.LittleEndian.PutUint16(vert[4:], 0)
					vert[12], vert[11] = byte(-int8(vert[11])), 0
				}
			}
		}
		out = append(out, n)
	}
	return out, nil
}
