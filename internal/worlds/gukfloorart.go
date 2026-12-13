package worlds

import (
	"encoding/binary"
	"fmt"
	"math"
)

// The model IDs are private to the Guk patch. Lead and Body cover the first
// one-unit span and each subsequent three-unit span of Buggup's totem path.
type SporeFloorArt struct{ Ready, Safe, Unsafe int64 }
type LaneFloorArt struct{ Lead, Body int64 }

var (
	GreenSporeFloor = SporeFloorArt{0x53470500, 0x53470510, 0x53470520}
	BlueSporeFloor  = SporeFloorArt{0x53470530, 0x53470540, 0x53470550}
	EarthLaneFloor  = LaneFloorArt{0x53470560, 0x53470570}
	FireLaneFloor   = LaneFloorArt{0x53470580, 0x53470590}
	AirLaneFloor    = LaneFloorArt{0x534705A0, 0x534705B0}
	WaterLaneFloor  = LaneFloorArt{0x534705C0, 0x534705D0}
)

const (
	BuggupLaneHalfWidth = 2.5
	ShutakiBedRadius    = 1.8
	ShutakiExposedFloor = 0x534705E0
)

type floorPattern int

const (
	sporeReady floorPattern = iota
	sporeSafe
	sporeUnsafe
	elementalLane
	exposedHall
)

func gukFloorArt(src Source) ([]*node, error) {
	a, err := openArt(src, ArtSource{From: "TUNARIA.ESF", Zone: 157})
	if err != nil {
		return nil, err
	}
	card := a.dict[0x1362D5D7] // Guk's two-sided, single-material card
	if card == nil {
		return nil, fmt.Errorf("Guk floor card missing")
	}
	var out []*node
	add := func(id int64, x, z float32, rgb [3]byte, shape floorPattern) error {
		sprite, err := gukFloorSprite(card, uint32(id), x, z, rgb, shape)
		if err == nil {
			out = append(out, sprite)
		}
		return err
	}
	for _, bed := range []struct {
		art SporeFloorArt
		rgb [3]byte
	}{
		{GreenSporeFloor, [3]byte{42, 255, 90}}, {BlueSporeFloor, [3]byte{55, 145, 255}},
	} {
		for i, id := range []int64{bed.art.Ready, bed.art.Safe, bed.art.Unsafe} {
			if err := add(id, 1, 1, bed.rgb, floorPattern(i)); err != nil {
				return nil, err
			}
		}
	}
	for _, lane := range []struct {
		art LaneFloorArt
		rgb [3]byte
	}{
		{EarthLaneFloor, [3]byte{216, 169, 45}}, {FireLaneFloor, [3]byte{255, 75, 24}},
		{AirLaneFloor, [3]byte{190, 112, 255}}, {WaterLaneFloor, [3]byte{45, 208, 255}},
	} {
		if err := add(lane.art.Lead, BuggupLaneHalfWidth, .5, lane.rgb, elementalLane); err != nil {
			return nil, err
		}
		if err := add(lane.art.Body, BuggupLaneHalfWidth, 1.5, lane.rgb, elementalLane); err != nil {
			return nil, err
		}
	}
	if err := add(ShutakiExposedFloor, 4, 4, [3]byte{156, 74, 28}, exposedHall); err != nil {
		return nil, err
	}
	return out, nil
}

// Copy the disc's cosmetic card with private IDs and horizontal bounds.
func gukCardSprite(card *node, id uint32, halfX, halfZ float32) (*node, error) {
	n := cloneNode(card)
	h, pal, prim := n.child(0x2001), n.child(0x1110), n.child(0x1200)
	if h == nil || len(h.tail) != 32 || pal == nil || prim == nil || len(prim.tail) != 184 {
		return nil, fmt.Errorf("unexpected Guk floor card")
	}
	ph, ss, ms := pal.child(0x1111), pal.child(0x1001), pal.child(0x1101)
	if ph == nil || len(ph.tail) != 4 || ss == nil || len(ss.kids) != 1 || ms == nil || len(ms.kids) != 1 {
		return nil, fmt.Errorf("unexpected Guk floor palette")
	}
	t, m := ss.kids[0].tail, ms.kids[0].tail
	if len(t) < 1048 || word(t, 4) != 128 || word(t, 8) != 128 || word(t, 12) != 1 || word(t, 16) != 8 || word(t, 20) != 256 || len(m) != 80 {
		return nil, fmt.Errorf("unexpected Guk floor material")
	}
	n.kids = []*node{h, pal, prim} // cosmetic only
	binary.LittleEndian.PutUint32(h.tail, id)
	for i, v := range [...]float32{-halfX, 0, -halfZ, halfX, 0, halfZ} {
		binary.LittleEndian.PutUint32(h.tail[4+4*i:], math.Float32bits(v))
	}
	binary.LittleEndian.PutUint32(ph.tail, id+1)
	binary.LittleEndian.PutUint32(prim.tail, id+2)
	binary.LittleEndian.PutUint32(t, id+3)
	binary.LittleEndian.PutUint32(m[16:], id+3)
	return n, nil
}

// Retain the disc card's strip layout and texture format. Repaint every mip so
// the same boundary survives a change of viewing distance.
func gukFloorSprite(card *node, id uint32, halfX, halfZ float32, rgb [3]byte, shape floorPattern) (*node, error) {
	n, err := gukCardSprite(card, id, halfX, halfZ)
	if err != nil {
		return nil, err
	}
	prim, pal := n.child(0x1200), n.child(0x1110)
	t, m := pal.child(0x1001).kids[0].tail, pal.child(0x1101).kids[0].tail
	binary.LittleEndian.PutUint32(m[8:], 0xffffffff) // emissive
	binary.LittleEndian.PutUint32(m[24:], 1)         // additive layer
	// Black outside the footprint; dim wash, colored rim and bright detail inside.
	clear(t[24:1048])
	for i, c := range rgb {
		t[28+i] = c / 3
		t[32+i] = c
		t[36+i] = byte((int(c) + 255) / 2)
	}
	t[31], t[35], t[39] = 150, 255, 255
	pos := 1048
	for size := 128; size >= 1; size /= 2 {
		if pos+4+size*size > len(t) || int(word(t, pos)) != size {
			return nil, fmt.Errorf("invalid Guk floor mip %d", size)
		}
		pos += 4
		for y := 0; y < size; y++ {
			for x := 0; x < size; x++ {
				u, v := (float64(x)+.5)*2/float64(size)-1, (float64(y)+.5)*2/float64(size)-1
				t[pos] = gukFloorPixel(u, v, shape)
				pos++
			}
		}
	}
	if pos != len(t) {
		return nil, fmt.Errorf("unexpected Guk floor texture trailer")
	}
	for side := 0; side < 2; side++ {
		for j := 0; j < 4; j++ {
			i := j ^ side
			u, v := i&1, i>>1
			vert := prim.tail[40+side*76+j*17:]
			x, z := float32(2*u-1)*halfX, float32(1-2*v)*halfZ
			for k, q := range [...]int16{int16(x * 4096), 0, int16(z * 4096), int16(u * 1024), int16(v * 1024)} {
				binary.LittleEndian.PutUint16(vert[2*k:], uint16(q))
			}
			vert[10], vert[11], vert[12] = 0, 127, 0
			if side == 1 {
				vert[11] = 129
			}
		}
	}
	return n, nil
}

func gukFloorPixel(u, v float64, shape floorPattern) byte {
	if int64(shape) >= GukFork {
		return gukSignPixel(int64(shape), u, v)
	}
	if shape == exposedHall {
		// Each eight-unit square has a bed two units to either side of its center.
		if math.Hypot(4*u, 4*math.Abs(v)-2) <= ShutakiBedRadius {
			return 0
		}
		if math.Cos(4*math.Pi*(u+v)) > .94 {
			return 2
		}
		return 1
	}
	if shape == elementalLane {
		if math.Abs(u) > .89 {
			return 3
		}
		if math.Abs(v) > .93 {
			return 2
		}
		return 1
	}
	r := math.Hypot(u, v)
	switch {
	case r > 1:
		return 0
	case shape == sporeSafe && (r > .88 || r > .68 && r < .77):
		return 3
	case shape == sporeUnsafe && r < .75 && math.Abs(math.Abs(u)-math.Abs(v)) < .105:
		return 3
	case r > .88:
		return 2
	default:
		return 1
	}
}
