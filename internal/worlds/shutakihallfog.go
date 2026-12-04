package worlds

import (
	"encoding/binary"
	"math"
)

const (
	ShutakiPoisonFog     = 0x53470B00
	ShutakiLightningFog  = 0x53470B10
	ShutakiFogHalfLength = 2
)

// Each bank fills one four-unit section of the eight-unit-wide passage. The two
// low surfaces drift across the passage. Feathered ends overlap the next bank.
func shutakiHallFog(card *node, id uint32) (*node, error) {
	rgb := [3]byte{139, 193, 125}
	if id == ShutakiLightningFog {
		rgb = [3]byte{125, 170, 220}
	}
	const halfBank = ShutakiFogHalfLength + 1
	n, err := gukCardSprite(card, id, halfBank, 4)
	if err != nil {
		return nil, err
	}
	pal := n.child(0x1110)
	tex := gukParticleTexture(id+3, 64, func(u, v float64) float64 {
		x, z := math.Pi*u, math.Pi*v
		// Integer frequencies tile in both directions. The smaller curls
		// break up the broad banks without a visible texture border.
		x += .56*math.Sin(z) + .26*math.Cos(2*z-x)
		z += .65*math.Cos(x+z) + .22*math.Sin(2*x-z)
		density := .46 + .18*math.Sin(2*x-z) + .15*math.Cos(2*z+x) +
			.11*math.Sin(4*x+3*z+.85*math.Sin(3*z)) + .08*math.Cos(3*x-6*z) +
			.055*math.Sin(9*x+5*z) + .035*math.Cos(11*z-7*x)
		// Keep the fade stationary as the wisps drift across the passage.
		edge := min(1., (1-math.Abs(u))*1.5)
		return (.015 + .62*density*density) * edge * edge * (3 - 2*edge)
	})
	for a := range 256 {
		for i, c := range rgb {
			tex.tail[24+4*a+i] = byte(int(c) * (190 + a/4) / 255)
		}
	}
	pal.child(0x1001).kids = []*node{tex}
	mats := pal.child(0x1101)
	mats.kids = append(mats.kids, cloneNode(mats.kids[0]))
	for i, rate := range []float32{.082, -.067} {
		m := mats.kids[i].tail
		binary.LittleEndian.PutUint32(m[8:], 0xffffffff) // stay visible in the dark passage
		binary.LittleEndian.PutUint32(m[20:], 0)         // wrap at tile boundaries
		binary.LittleEndian.PutUint32(m[24:], 3)         // translucent
		binary.LittleEndian.PutUint32(m[28:], 0xffffffff)
		binary.LittleEndian.PutUint32(m[72:], 0)
		binary.LittleEndian.PutUint32(m[76:], math.Float32bits(rate))
	}
	binary.LittleEndian.PutUint32(n.child(0x2001).tail[20:], math.Float32bits(.86))
	const stations = 9
	var mesh []byte
	for _, v := range []uint32{id + 2, 2, 2, 4, 4 * 2 * stations, 12, 10, 7} {
		mesh = binary.LittleEndian.AppendUint32(mesh, v)
	}
	for layer := range 2 {
		for side := range 2 {
			mesh = binary.LittleEndian.AppendUint32(mesh, 2*stations)
			mesh = binary.LittleEndian.AppendUint32(mesh, uint32(layer))
			for j := range 2 * stations {
				u, row := (j^side)&1, j/2
				v := float64(row) / (stations - 1)
				height := .22 + .12*math.Sin(2*math.Pi*v)
				if layer == 1 {
					height = .63 + .22*math.Cos(2*math.Pi*v)
				}
				for _, q := range []int16{int16((2*u - 1) * halfBank * 4096), int16(height * 4096), int16((row - 4) * 4096), int16(u * 1024), int16(v * 1024)} {
					mesh = binary.LittleEndian.AppendUint16(mesh, uint16(q))
				}
				ny := byte(127)
				if side == 1 {
					ny = 129
				}
				mesh = append(mesh, 0, ny, 0, 255, 255, 255, 255)
			}
		}
	}
	n.child(0x1200).tail = mesh
	return n, nil
}
