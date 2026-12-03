package worlds

import (
	"encoding/binary"
	"fmt"
	"math"
)

const (
	GukThroneBarrier = 0x53470450
	GukDoorBarrier   = 0x53470460
)

// Take the scrolling material from the Freeport caster guild dome and fit it to
// flat panels. Private IDs let the patch and the original Freeport zone coexist.
func gukBarrierArt(src Source) ([]*node, error) {
	const domeID, blueSurface = 0x22E7B7CA, 0x5E08E06B
	a, err := openArt(src, ArtSource{From: "TUNARIA.ESF", Zone: 84})
	if err != nil {
		return nil, err
	}
	dome, surf := a.dict[domeID], a.dict[blueSurface]
	if dome == nil || surf == nil || len(surf.tail) < 4 {
		return nil, fmt.Errorf("Freeport caster guild dome or blue surface missing")
	}
	header, pal, prim := dome.child(0x2001), dome.child(0x1110), dome.child(0x1200)
	if header == nil || len(header.tail) != 32 || pal == nil || prim == nil || prim.version < 2 {
		return nil, fmt.Errorf("unexpected Freeport dome layout")
	}
	mats, surfaces, ph := pal.child(0x1101), pal.child(0x1001), pal.child(0x1111)
	if mats == nil || surfaces == nil || ph == nil || len(ph.tail) != 4 {
		return nil, fmt.Errorf("missing Freeport dome palette")
	}
	var material *node
	for _, m := range mats.kids {
		if m.ty == 0x1100 && m.version == 3 && len(m.tail) >= 20 && word(m.tail, 0) == 1 && word(m.tail, 16) == blueSurface {
			material = m
			break
		}
	}
	if material == nil {
		return nil, fmt.Errorf("missing Freeport dome scrolling blue material")
	}
	var out []*node
	// The encounter places adjoining panels at size 2. Each throne panel
	// covers 4 by 6.5 units and each doorway panel covers 3 by 6 units.
	for _, spec := range []struct {
		id                uint32
		halfWidth, height float32
	}{
		{GukThroneBarrier, 1, 3.25}, {GukDoorBarrier, .75, 3},
	} {
		id := spec.id
		h, p, mesh := cloneNode(header), cloneNode(pal), cloneNode(prim)
		binary.LittleEndian.PutUint32(h.tail, id)
		for i, v := range [...]float32{-spec.halfWidth, 0, 0, spec.halfWidth, spec.height, 0} {
			binary.LittleEndian.PutUint32(h.tail[4+i*4:], math.Float32bits(v))
		}
		binary.LittleEndian.PutUint32(p.child(0x1111).tail, id+1)
		t, m := cloneNode(surf), cloneNode(material)
		binary.LittleEndian.PutUint32(t.tail, id+3)
		binary.LittleEndian.PutUint32(m.tail[16:], id+3)
		p.child(0x1001).kids = []*node{t}
		p.child(0x1101).kids = []*node{m}
		mesh.tail = gukBarrierMesh(id+2, spec.halfWidth, spec.height)
		out = append(out, &node{ty: dome.ty, version: dome.version, kids: []*node{h, p, mesh}})
	}
	return out, nil
}

func gukBarrierMesh(id uint32, halfWidth, height float32) []byte {
	const positionBits, uvBits, normalBits = 12, 10, 7
	var b []byte
	// A type 2 vertex buffer with one material and two four-vertex strips.
	for _, n := range []uint32{id, 2, 1, 2, 8, positionBits, uvBits, normalBits} {
		b = binary.LittleEndian.AppendUint32(b, n)
	}
	for side, normal := range []byte{127, 129} {
		b = binary.LittleEndian.AppendUint32(b, 4)
		b = binary.LittleEndian.AppendUint32(b, 0)
		for j := 0; j < 4; j++ {
			i := j ^ side // opposite winding on the back
			u, up := i&1, i>>1
			x := int16(float32(2*u-1) * halfWidth * (1 << positionBits))
			y := int16(float32(up) * height * (1 << positionBits))
			for _, n := range [...]int16{x, y, 0, int16(u << uvBits), int16(2 * (1 - up) << uvBits)} {
				b = binary.LittleEndian.AppendUint16(b, uint16(n))
			}
			b = append(b, 0, 0, normal, 0, 0, 0, 255)
		}
	}
	return b
}
