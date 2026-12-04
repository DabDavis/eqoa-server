package worlds

import (
	"encoding/binary"
	"math"
)

// Two native spell effects share one feathered texture. Their particle definitions
// use normal alpha blending and depth testing so the caps show through the haze.
const (
	ShutakiPoisonCloud  uint32 = 0x53470800
	ShutakiStormCloud   uint32 = 0x53470810
	shutakiCloudTexture uint32 = 0x53470820
)

func shutakiMistArt() []*node {
	out := []*node{shutakiWispTexture()}
	for _, phase := range []struct {
		fx      uint32
		r, g, b float32
	}{
		{ShutakiPoisonCloud, .54, .82, .46},
		{ShutakiStormCloud, .46, .67, .96},
	} {
		def := phase.fx + 1
		var data []byte
		word := func(n uint32) { data = binary.LittleEndian.AppendUint32(data, n) }
		scalar := func(v float32) { word(math.Float32bits(v)) }
		// C020 header: texture, blend, depth write/test, single-image texture, motifs.
		for _, v := range []uint32{shutakiCloudTexture, 3, 0, 1, 1, 0} {
			word(v)
		}
		// Friction, births/sec, life, speed, initial and final diameter (with
		// variances), inherited velocity and motion-driven spawn rate.
		for _, v := range []float32{0, 7, 1, 2.1, .5, .75, .32, 2.3, .65, 4.1, .9, 0, 0} {
			scalar(v)
		}
		// No per-particle variation in the start/end colors.
		for i := 0; i < 8; i++ {
			scalar(0)
		}
		for i := 0; i < 32; i++ {
			u := float64(i) / 31
			scalar(phase.r)
			scalar(phase.g)
			scalar(phase.b)
			scalar(float32(.35 * math.Sin(math.Pi*u)))
		}
		scalar(1) // one fade in and out per wisp
		// Random azimuth scatters births and velocity parallel to the ground.
		for _, vector := range [][3]float32{
			{1.18, .52, 0}, {math.Pi, 0, 0}, // inner offset and angle variation
			{}, {}, // outer offset and angle variation
			{1, .13, 0}, {.8, .08, 0}, // nozzle direction and angle variation
		} {
			for _, v := range vector {
				scalar(v)
			}
		}
		word(0) // gravity off
		preset := &node{ty: 0xC000, kids: []*node{{ty: 0xC010, tail: binary.LittleEndian.AppendUint32(nil, def)}, {ty: 0xC020, version: 1, tail: data}}}

		// Caster list only. Start an emitter at the anchor, wait, and stop
		// birthing before the next pulse. Existing wisps finish their lifespan.
		var events []byte
		events = binary.LittleEndian.AppendUint32(events, 3)
		for _, ev := range [][11]uint32{{3, 0, def, 0xffff}, {1, 1, 950, 1000}, {4}} {
			for _, v := range ev {
				events = binary.LittleEndian.AppendUint32(events, v)
			}
		}
		events = append(events, make([]byte, 8)...) // target and area lists
		effect := &node{ty: 0xC200, version: 2, kids: []*node{{ty: 0xC210, tail: binary.LittleEndian.AppendUint32(nil, phase.fx)}, {ty: 0xC220, tail: events}}}
		out = append(out, preset, effect)
	}
	return out
}

func shutakiWispTexture() *node {
	const size = 64
	var data []byte
	for _, v := range []uint32{shutakiCloudTexture, size, size, 1, 7, 256} {
		data = binary.LittleEndian.AppendUint32(data, v)
	}
	for a := 0; a < 256; a++ {
		data = append(data, 255, 255, 255, byte(a))
	}
	for n := size; n > 0; n /= 2 {
		data = binary.LittleEndian.AppendUint32(data, uint32(n))
		for y := 0; y < n; y++ {
			for x := 0; x < n; x++ {
				u, v := (float64(x)+.5)*2/float64(n)-1, (float64(y)+.5)*2/float64(n)-1
				// Bent, overlapping filaments with completely transparent edges.
				wave := v - .09*math.Sin(4*u+.7) - .05*math.Sin(8*u)
				edge := math.Pow(1-u*u, 2) * math.Pow(1-v*v, 2)
				density := .58*math.Exp(-16*wave*wave) + .3*math.Exp(-110*math.Pow(wave-.19*math.Sin(5*u+1), 2))
				data = append(data, byte(255*edge*density))
			}
		}
	}
	return &node{ty: 0x1000, tail: data}
}
