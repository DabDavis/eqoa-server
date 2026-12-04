package worlds

import (
	"encoding/binary"
	"math"
)

// Each lane has a short tile at the caster's feet, three-unit tiles down the
// line, and a native particle effect played by each tile on impact.
type BuggupLaneArt struct {
	LaneFloorArt
	Effect uint32
}

var (
	BuggupEarth = BuggupLaneArt{LaneFloorArt{0x53470A00, 0x53470A10}, 0x53470900}
	BuggupFire  = BuggupLaneArt{LaneFloorArt{0x53470A20, 0x53470A30}, 0x53470910}
	BuggupAir   = BuggupLaneArt{LaneFloorArt{0x53470A40, 0x53470A50}, 0x53470920}
	BuggupWater = BuggupLaneArt{LaneFloorArt{0x53470A60, 0x53470A70}, 0x53470930}
)

const GukShadowCloud uint32 = 0x53470940

// Distances and velocities are in world units. The emission time is in ms.
// Short elemental bursts overlap the next half-second pulse. The smoke
// expands and lifts more slowly, from a single cast at the vanish location.
type gukEmitter struct {
	fx                                    uint32
	color                                 [3]float32
	rate, life, speed, startSize, endSize float32
	opacity                               float64
	offset, axis, angle                   [3]float32
	gravity                               bool
	ms                                    uint32
}

func buggupLaneArt(card *node) ([]*node, error) {
	var out []*node
	for _, lane := range []struct {
		art       BuggupLaneArt
		color     [3]byte
		particles gukEmitter
	}{
		{BuggupEarth, [3]byte{216, 169, 45}, gukEmitter{
			fx: BuggupEarth.Effect, color: [3]float32{.78, .55, .21},
			rate: 24, life: .36, speed: 2.8, startSize: .48, endSize: .25, opacity: .95,
			offset: [3]float32{1.25, .12, 0}, axis: [3]float32{.3, 1, 0}, angle: [3]float32{1, .4, .4}, gravity: true,
			ms: 300,
		}},
		{BuggupFire, [3]byte{255, 75, 24}, gukEmitter{
			fx: BuggupFire.Effect, color: [3]float32{1, .34, .07},
			rate: 23, life: .4, speed: 2.7, startSize: 1.6, endSize: .6, opacity: .9,
			offset: [3]float32{1, .25, 0}, axis: [3]float32{0, 1, 0}, angle: [3]float32{1, .45, .45},
			ms: 310,
		}},
		{BuggupAir, [3]byte{190, 112, 255}, gukEmitter{
			fx: BuggupAir.Effect, color: [3]float32{.83, .70, 1},
			rate: 14, life: .42, speed: 2.7, startSize: 1.5, endSize: 2, opacity: .75,
			offset: [3]float32{1.1, .48, 0}, axis: [3]float32{0, .12, 1}, angle: [3]float32{.7, .1, .1},
			ms: 300,
		}},
		{BuggupWater, [3]byte{45, 208, 255}, gukEmitter{
			fx: BuggupWater.Effect, color: [3]float32{.27, .83, 1},
			rate: 25, life: .45, speed: 3, startSize: .65, endSize: .35, opacity: .9,
			offset: [3]float32{1, .18, 0}, axis: [3]float32{.8, 1, 0}, angle: [3]float32{.8, .5, .5}, gravity: true,
			ms: 300,
		}},
	} {
		for i, id := range []int64{lane.art.Lead, lane.art.Body} {
			n, err := gukCombatFloorSprite(card, uint32(id), BuggupLaneHalfWidth, .5+float32(i), lane.color, elementalLane)
			if err != nil {
				return nil, err
			}
			out = append(out, n)
		}
		out = append(out, gukParticleArt(lane.particles)...)
	}
	return out, nil
}

func gukCombatFloorSprite(card *node, id uint32, halfX, halfZ float32, rgb [3]byte, shape floorPattern) (*node, error) {
	n, err := gukFloorSprite(card, id, halfX, halfZ, rgb, shape)
	if err != nil {
		return nil, err
	}
	// The native client settles each actor onto the floor. Lift the
	// actual vertices as well so the warning stays above the depth plane.
	header, prim := n.child(0x2001).tail, n.child(0x1200).tail
	const lift = .125
	binary.LittleEndian.PutUint32(header[8:], math.Float32bits(lift))
	binary.LittleEndian.PutUint32(header[20:], math.Float32bits(lift))
	for strip := 0; strip < 2; strip++ {
		for v := 0; v < 4; v++ {
			binary.LittleEndian.PutUint16(prim[40+76*strip+17*v+2:], lift*4096)
		}
	}
	// Keep the 32x32 mip and below for the combat art archive.
	tex := n.child(0x1110).child(0x1001).kids[0]
	data := tex.tail
	binary.LittleEndian.PutUint32(data[4:], 32)
	binary.LittleEndian.PutUint32(data[8:], 32)
	binary.LittleEndian.PutUint32(data[16:], 6)
	tex.tail = append(data[:1048], data[1048+4+128*128+4+64*64:]...)
	return n, nil
}

func assassinCloudArt() []*node {
	return gukParticleArt(gukEmitter{fx: GukShadowCloud, color: [3]float32{.46, .45, .51},
		rate: 52, life: 1.05, speed: 1.35, startSize: 1.1, endSize: 3.5, opacity: .8,
		offset: [3]float32{.45, .85, 0}, axis: [3]float32{.8, .75, 0}, angle: [3]float32{math.Pi, .7, .5}, ms: 320})
}

// Opacity silhouettes in billboard space (-1..1 on each axis).
func gukParticleMask(fx uint32, u, v float64) float64 {
	switch fx {
	case BuggupEarth.Effect:
		// A chipped, uneven stone with a lighter top face.
		edge := 1 - max(math.Abs(u+.22*v)*1.5, math.Abs(v-.13*u)*1.55, math.Abs(u-v)*1.12)
		return min(1, 8*max(0, edge)) * (.72 - .25*v)
	case BuggupFire.Effect:
		// A flame tongue, tapering and bending toward the tip.
		width := .32 + .18*v
		x := (u - .14*math.Sin(4*v)) / width
		return math.Exp(-1.8*x*x) * max(0, 1-v*v)
	case BuggupWater.Effect:
		// A rounded droplet with a narrow tail.
		return max(0, 1-math.Pow(u/(.40+.18*v), 2)-1.3*v*v)
	case GukShadowCloud:
		// A billowing smoke knot with an irregular feathered edge.
		a := math.Atan2(v, u)
		r := math.Hypot(u, v) / (.81 + .10*math.Sin(3*a) + .06*math.Cos(5*a))
		return math.Pow(max(0, 1-r*r), 1.6) * (.8 + .2*math.Cos(6*u-4*v))
	}
	return 0
}
