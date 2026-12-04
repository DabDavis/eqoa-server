package worlds

import (
	"encoding/binary"
	"math"
	"math/bits"
)

// Two native spell effects share one feathered texture. Their particle definitions
// use normal alpha blending and depth testing so the caps show through the haze.
const (
	ShutakiPoisonCloud  uint32 = 0x53470800
	ShutakiStormCloud   uint32 = 0x53470810
	shutakiCloudTexture uint32 = 0x53470820
)

func shutakiMistArt() []*node {
	var out []*node
	for _, phase := range []struct {
		fx      uint32
		r, g, b float32
	}{
		{ShutakiPoisonCloud, .54, .82, .46},
		{ShutakiStormCloud, .46, .67, .96},
	} {
		out = append(out, gukParticleArt(gukEmitter{
			fx: phase.fx, color: [3]float32{phase.r, phase.g, phase.b},
			rate: 7, life: 2.1, speed: .75, startSize: 2.3, endSize: 4.1, opacity: .35,
			offset: [3]float32{1.18, .52, 0}, axis: [3]float32{1, .13, 0}, angle: [3]float32{.8, .08, 0}, ms: 950,
		})...)
	}
	return out
}

func gukParticleArt(p gukEmitter) []*node {
	def := p.fx + 1
	texture := shutakiCloudTexture
	var out []*node
	if p.fx != ShutakiPoisonCloud && p.fx != ShutakiStormCloud && p.fx != BuggupAir.Effect {
		texture = p.fx + 2
		out = append(out, gukParticleTexture(texture, 32, func(u, v float64) float64 { return gukParticleMask(p.fx, u, v) }))
	}
	var data []byte
	word := func(n uint32) { data = binary.LittleEndian.AppendUint32(data, n) }
	scalar := func(v float32) { word(math.Float32bits(v)) }
	// C020 header: texture, blend, depth write/test, single-image texture, motifs.
	for _, v := range []uint32{texture, 3, 0, 1, 1, 0} {
		word(v)
	}
	// Friction, births/sec, life, speed, initial and final diameter (with
	// variances), inherited velocity and motion-driven spawn rate.
	lifeVar, sizeVar, endVar := p.life*.2, p.startSize*.25, p.endSize*.2
	if p.fx == ShutakiPoisonCloud || p.fx == ShutakiStormCloud {
		lifeVar, sizeVar, endVar = .5, .65, .9
	}
	for _, v := range []float32{0, p.rate, 1, p.life, lifeVar, p.speed, .32, p.startSize, sizeVar, p.endSize, endVar, 0, 0} {
		scalar(v)
	}
	// No per-particle variation in the start/end colors.
	for i := 0; i < 8; i++ {
		scalar(0)
	}
	for i := 0; i < 32; i++ {
		u := float64(i) / 31
		scalar(p.color[0])
		scalar(p.color[1])
		scalar(p.color[2])
		scalar(float32(p.opacity * math.Sin(math.Pi*u)))
	}
	scalar(1) // one fade in and out per wisp
	// Random azimuth scatters births and velocity parallel to the ground.
	for _, vector := range [][3]float32{
		p.offset, {math.Pi, 0, 0}, // inner offset and angle variation
		{}, {}, // outer offset and angle variation
		p.axis, p.angle, // nozzle direction and angle variation
	} {
		for _, v := range vector {
			scalar(v)
		}
	}
	if p.gravity {
		word(1)
	} else {
		word(0)
	}
	preset := &node{ty: 0xC000, kids: []*node{{ty: 0xC010, tail: binary.LittleEndian.AppendUint32(nil, def)}, {ty: 0xC020, version: 1, tail: data}}}

	// Caster list only. Start an emitter at the anchor, wait, and stop
	// birthing before the next pulse. Existing wisps finish their lifespan.
	var events []byte
	events = binary.LittleEndian.AppendUint32(events, 3)
	for _, ev := range [][11]uint32{{3, 0, def, 0xffff}, {1, 1, p.ms, 1000}, {4}} {
		for _, v := range ev {
			events = binary.LittleEndian.AppendUint32(events, v)
		}
	}
	events = append(events, make([]byte, 8)...) // target and area lists
	effect := &node{ty: 0xC200, version: 2, kids: []*node{{ty: 0xC210, tail: binary.LittleEndian.AppendUint32(nil, p.fx)}, {ty: 0xC220, tail: events}}}
	return append(out, preset, effect)
}

func shutakiWispTexture() *node {
	return gukParticleTexture(shutakiCloudTexture, 64, func(u, v float64) float64 {
		// Bent, overlapping filaments with completely transparent edges.
		wave := v - .09*math.Sin(4*u+.7) - .05*math.Sin(8*u)
		edge := math.Pow(1-u*u, 2) * math.Pow(1-v*v, 2)
		density := .58*math.Exp(-16*wave*wave) + .3*math.Exp(-110*math.Pow(wave-.19*math.Sin(5*u+1), 2))
		return edge * density
	})
}

func gukParticleTexture(id uint32, size int, mask func(float64, float64) float64) *node {
	var data []byte
	for _, v := range []uint32{id, uint32(size), uint32(size), 1, uint32(bits.Len(uint(size))), 256} {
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
				data = append(data, byte(255*min(1, max(0, mask(u, v)))))
			}
		}
	}
	return &node{ty: 0x1000, tail: data}
}
