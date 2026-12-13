package worlds

import (
	"encoding/binary"
	"fmt"
	"math"
)

// The Heirloom release builds the encounter art from its disc. Each body,
// palette, texture and vertex buffer has its own ID, so other Guk foliage
// and the native ground fog keep their original colors.
var (
	ShutakiGreenRing = SporeFloorArt{0x53470C00, 0x53470C10, 0x53470C20}
	ShutakiBlueRing  = SporeFloorArt{0x53470C30, 0x53470C40, 0x53470C50}
)

func gukEncounterArt(src Source, r ArtRecipe) ([]*node, error) {
	a, err := openArt(src, ArtSource{From: "TUNARIA.ESF", Zone: 157})
	if err != nil {
		return nil, err
	}
	cap, card, fog := a.dict[0xE40659E8], a.dict[0x1362D5D7], a.dict[0x7D7B33A6]
	if cap == nil || card == nil || fog == nil {
		return nil, fmt.Errorf("Guk mushroom, two-sided card or ground fog texture missing")
	}
	out := []*node{shutakiWispTexture()}
	for i, base := range []uint32{ShutakiGreenCap, ShutakiBlueCap, ShutakiGreenMist, ShutakiBlueMist, GukAssassinSmoke} {
		if base == GukAssassinSmoke && !r.AssassinSmoke || base != GukAssassinSmoke && !r.Shutaki {
			continue
		}
		mist, blue := i >= 2, i%2 != 0
		source := cap
		if mist {
			source = card
		}
		sprite := cloneNode(source)
		header, palette, prim := sprite.child(0x2001), sprite.child(0x1110), sprite.child(0x1200)
		if header == nil || palette == nil || prim == nil || len(header.tail) != 32 || len(prim.tail) < 32 {
			return nil, fmt.Errorf("unexpected Guk sprite layout")
		}
		ph := palette.child(0x1111)
		if ph == nil || len(ph.tail) < 4 {
			return nil, fmt.Errorf("missing Guk material header")
		}
		binary.LittleEndian.PutUint32(header.tail, base)
		binary.LittleEndian.PutUint32(ph.tail, base+1)
		binary.LittleEndian.PutUint32(prim.tail, base+2)
		surfaces, materials := palette.child(0x1001), palette.child(0x1101)
		if !mist {
			var err error
			prim.tail, err = shutakiCapMesh(prim.tail)
			if err != nil {
				return nil, err
			}
			for j, v := range [...]float32{-1.55, -.2, -1.1, 1.55, 1.2, 1.56} {
				binary.LittleEndian.PutUint32(header.tail[4+4*j:], math.Float32bits(v))
			}
		}
		if surfaces == nil || materials == nil {
			return nil, fmt.Errorf("missing Guk texture or material list")
		}
		if mist {
			surfaces.kids = []*node{cloneNode(fog)}
			bb := [6]float32{-2.85, 0, -4.1, 2.85, .8, 4.1}
			if base == GukAssassinSmoke {
				bb = [6]float32{-1.8, 0, -1.8, 1.8, 3.2, 1.8}
			}
			for j, v := range bb {
				binary.LittleEndian.PutUint32(header.tail[4+j*4:], math.Float32bits(v))
			}
			prim.tail = shutakiFogMesh(base + 2)
		}
		if len(materials.kids) != len(surfaces.kids) {
			return nil, fmt.Errorf("unexpected Guk material count")
		}
		for j, s := range surfaces.kids {
			id := base + 3 + uint32(j)
			if len(materials.kids[j].tail) < 20 || len(s.tail) < 1048 || word(s.tail, 12) != 1 || word(s.tail, 20) != 256 {
				return nil, fmt.Errorf("unexpected Guk texture format")
			}
			binary.LittleEndian.PutUint32(s.tail, id)
			binary.LittleEndian.PutUint32(materials.kids[j].tail[16:], id)
			if j != 0 {
				continue
			} // keep the mushroom stems natural
			for k := 24; k < 1048; k += 4 {
				p := s.tail[k : k+4]
				v := int(max(p[0], p[1], p[2]))
				if mist {
					v = max(125, v)
					p[3] = byte(min(190, int(p[3])*2))
				}
				if base == GukAssassinSmoke {
					shade := byte(v * 2 / 3)
					p[0], p[1], p[2] = shade, shade, shade
				} else if blue {
					p[0], p[1], p[2] = byte(v/4), byte(v*3/5), byte(v)
				} else {
					p[0], p[1], p[2] = byte(v/3), byte(v), byte(v/3)
				}
			}
		}
		out = append(out, sprite)
	}
	if r.Shutaki || r.AssassinSmoke {
		// Keep a full-scale transform for the particles. Collapse the disc
		// card's two triangle strips so the anchor itself draws no pixels.
		anchor := cloneNode(card)
		h, pal, prim := anchor.child(0x2001), anchor.child(0x1110), anchor.child(0x1200)
		if h == nil || len(h.tail) != 32 || prim == nil || len(prim.tail) != 184 || pal == nil || pal.child(0x1101) == nil || len(pal.child(0x1101).kids) != 1 {
			return nil, fmt.Errorf("unexpected Shutaki particle anchor geometry")
		}
		anchor.kids = []*node{h, pal, prim}
		binary.LittleEndian.PutUint32(h.tail, ShutakiMistAnchor)
		binary.LittleEndian.PutUint32(pal.child(0x1111).tail, ShutakiMistAnchor+1)
		binary.LittleEndian.PutUint32(prim.tail, ShutakiMistAnchor+2)
		pal.child(0x1001).kids = nil
		binary.LittleEndian.PutUint32(pal.child(0x1101).kids[0].tail[16:], shutakiCloudTexture)
		for strip := 0; strip < 2; strip++ {
			for vertex := 0; vertex < 4; vertex++ {
				pos := 40 + strip*76 + vertex*17
				clear(prim.tail[pos : pos+6])
			}
		}
		out = append(out, anchor)
	}
	if r.Shutaki {
		out = append(out, shutakiMistArt()...)
		for _, cap := range []struct {
			art SporeFloorArt
			rgb [3]byte
		}{
			{ShutakiGreenRing, [3]byte{42, 255, 90}},
			{ShutakiBlueRing, [3]byte{55, 145, 255}},
		} {
			for shape, id := range []int64{cap.art.Ready, cap.art.Safe, cap.art.Unsafe} {
				ring, err := gukCombatFloorSprite(card, uint32(id), ShutakiBedRadius, ShutakiBedRadius, cap.rgb, floorPattern(shape))
				if err != nil {
					return nil, err
				}
				out = append(out, ring)
			}
		}
		for _, id := range []uint32{ShutakiPoisonFog, ShutakiLightningFog} {
			bank, err := shutakiHallFog(card, id)
			if err != nil {
				return nil, err
			}
			out = append(out, bank)
		}
	}
	if r.AssassinSmoke {
		out = append(out, assassinCloudArt()...)
	}
	if r.BuggupLanes {
		lanes, err := buggupLaneArt(card)
		if err != nil {
			return nil, err
		}
		out = append(out, lanes...)
		if r.Shutaki && r.AssassinSmoke {
			signs, err := gukMiniArt(card)
			if err != nil {
				return nil, err
			}
			out = append(out, signs...)
		}
	}
	return out, nil
}

const (
	ShutakiGreenCap   = 0x53470400
	ShutakiBlueCap    = 0x53470410
	ShutakiGreenMist  = 0x53470420
	ShutakiBlueMist   = 0x53470430
	GukAssassinSmoke  = 0x53470440
	ShutakiMistAnchor = 0x53470830
)

// The four caps share an entity slot and one footprint, even on a retail client.
func shutakiCapMesh(src []byte) ([]byte, error) {
	const stride = 17 // packed position, UV, normal and vertex color (type 2)
	if len(src) < 32 || word(src, 4) != 2 || word(src, 20) != 12 {
		return nil, fmt.Errorf("unsupported mushroom vertices")
	}
	out := append([]byte(nil), src[:32]...)
	binary.LittleEndian.PutUint32(out[12:], word(src, 12)*4)
	binary.LittleEndian.PutUint32(out[16:], word(src, 16)*4)
	for _, cap := range [...][3]float32{{0, 0, 5}, {-1, -.55, 3}, {1, -.55, 4}, {0, 1.1, 3.5}} {
		pos := 32
		for face := uint32(0); face < word(src, 12); face++ {
			n := int(word(src, pos))
			if n < 3 || pos+8+n*stride > len(src) {
				return nil, fmt.Errorf("incomplete mushroom strip")
			}
			out = append(out, src[pos:pos+8]...)
			pos += 8
			for i := 0; i < n; i++ {
				v := append([]byte(nil), src[pos:pos+stride]...)
				pos += stride
				for axis, offset := range [...]float32{cap[0], 0, cap[1]} {
					q := float32(int16(binary.LittleEndian.Uint16(v[2*axis:])))*cap[2] + 4096*offset
					binary.LittleEndian.PutUint16(v[2*axis:], uint16(int16(q)))
				}
				out = append(out, v...)
			}
		}
		if pos != len(src) {
			return nil, fmt.Errorf("unexpected mushroom mesh trailer")
		}
	}
	return out, nil
}

// Two overlapping, gently inclined sheets. Both sides draw when the camera
// drops to the floor. The native fog texture feathers the banks into one another.
func shutakiFogMesh(id uint32) []byte {
	var b []byte
	for _, n := range []uint32{id, 2, 1, 4, 16, 12, 10, 7} {
		b = binary.LittleEndian.AppendUint32(b, n)
	}
	for sheet := 0; sheet < 2; sheet++ {
		for side := 0; side < 2; side++ {
			b = binary.LittleEndian.AppendUint32(b, 4)
			b = binary.LittleEndian.AppendUint32(b, 0)
			for j := 0; j < 4; j++ {
				i := j
				if side == 1 {
					i ^= 1
				}
				u, v := i&1, i>>1
				x, z := float32(2*u-1)*2.85, float32(2*v-1)*4.1
				y := float32(.12) + float32(v)*.48
				if sheet == 1 {
					y = .77 - float32(u)*.52
				}
				if id == GukAssassinSmoke+2 {
					x, y, z = float32(2*u-1)*1.8, float32(1-v)*3.2, 0
					if sheet == 1 {
						x, z = z, x
					}
				}
				for _, n := range []int16{int16(x * 4096), int16(y * 4096), int16(z * 4096), int16(u * 1024), int16(v * 1024)} {
					b = binary.LittleEndian.AppendUint16(b, uint16(n))
				}
				ny := byte(127)
				if side == 1 {
					ny = 129
				}
				b = append(b, 0, ny, 0, 0, 0, 0, 255)
			}
		}
	}
	return b
}
