package worlds

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"math"
)

// AppendIcetombRampArt adds the ramp's sprite to the actor builder's dungeon-art.csf.
// Its 24-byte OBJF header and all existing art records stay byte-for-byte intact.
func AppendIcetombRampArt(src Source, base []byte, resident []Resident) ([]byte, error) {
	objf, err := inflateCSF(base)
	if err != nil {
		return nil, fmt.Errorf("read dungeon art: %w", err)
	}
	const start = 24
	if len(objf) < start+12 || string(objf[:4]) != "FJBO" || word(objf, 4) != 0 || binary.LittleEndian.Uint64(objf[16:]) != start {
		return nil, fmt.Errorf("expected dungeon art from the Icetomb actor builder")
	}
	roots, err := parseForest(objf, start)
	if err != nil {
		return nil, fmt.Errorf("read dungeon art records: %w", err)
	}
	if len(roots) == 0 {
		return nil, fmt.Errorf("dungeon art has no records")
	}
	last := roots[len(roots)-1].old
	if last+12+int64(word(objf, int(last)+4)) != int64(len(objf)) {
		return nil, fmt.Errorf("unexpected bytes after the dungeon art records")
	}
	ramp, err := icetombRampArt(src)
	if err != nil {
		return nil, err
	}
	record := recordBytes(ramp)
	registered := newArt(roots, objf).dict
	if previous := registered[icetombRampModel]; previous != nil && bytes.Equal(recordBytes(previous), record) {
		return base, nil
	}
	var conflict error
	registers(ramp, func(id uint32, n *node) {
		if conflict != nil {
			return
		}
		if registered[id] != nil {
			conflict = fmt.Errorf("dungeon art already registers ramp DictID %#x", id)
			return
		}
		for _, file := range resident {
			if previous := file.Art.dict[id]; previous != nil && !bytes.Equal(recordBytes(previous), recordBytes(n)) {
				conflict = fmt.Errorf("%s registers ramp DictID %#x as different art", file.Name, id)
				return
			}
		}
	})
	if conflict != nil {
		return nil, conflict
	}
	return CompressCSF(append(objf, record...))
}

const (
	icetombRampModel = 0xE7FA3601
	// The edges tuck an eighth of a unit behind the rail faces and the upper lip.
	icetombRampHalfX = 6.375
	icetombRampHalfZ = 9.375
	icetombRampDepth = .5
)

// Fit Permafrost's lake ice at (5786, 5506) to the slab across Icetomb's ramp.
func icetombRampArt(src Source) (*node, error) {
	const donorID, lakePaletteID, lakeMaterialIndex, iceSurface = 0xA541CDA3, 0x64F9D644, 3, 0x04D220C9
	art, err := openArt(src, ArtSource{From: "TUNARIA.ESF", Zone: 11})
	if err != nil {
		return nil, err
	}
	donor := art.dict[donorID]
	if donor == nil {
		return nil, fmt.Errorf("Icetomb ice sprite is missing")
	}
	header, palette, prim := donor.child(0x2001), donor.child(0x1110), donor.child(0x1200)
	if header == nil || len(header.tail) != 32 || palette == nil || prim == nil || prim.version < 2 {
		return nil, fmt.Errorf("unexpected Icetomb ice sprite layout")
	}
	lake, err := openArt(src, ArtSource{From: "TUNARIA.ESF", Zone: 9})
	if err != nil {
		return nil, err
	}
	lakePalette, surface := lake.dict[lakePaletteID], lake.dict[iceSurface]
	if lakePalette == nil || surface == nil || len(surface.tail) < 4 {
		return nil, fmt.Errorf("Permafrost lake ice palette or texture is missing")
	}
	lakeMaterials := lakePalette.child(0x1101)
	if lakeMaterials == nil || len(lakeMaterials.kids) <= lakeMaterialIndex {
		return nil, fmt.Errorf("Permafrost lake ice material is missing")
	}
	material := cloneNode(lakeMaterials.kids[lakeMaterialIndex])
	if material.ty != 0x1100 || material.version != 3 || len(material.tail) < 32 || word(material.tail, 0) != 1 ||
		word(material.tail, 16) != iceSurface || word(material.tail, 24) != 3 || material.tail[31] != 204 {
		return nil, fmt.Errorf("unexpected Permafrost lake ice material")
	}
	h, p := cloneNode(header), cloneNode(palette)
	ph, materials, surfaces := p.child(0x1111), p.child(0x1101), p.child(0x1001)
	if ph == nil || len(ph.tail) != 4 || materials == nil {
		return nil, fmt.Errorf("unexpected Icetomb ice palette")
	}
	if surfaces == nil {
		surfaces = &node{ty: 0x1001}
		p.kids = []*node{ph, surfaces, materials}
	}
	s := cloneNode(surface)
	surfaces.kids = []*node{s}
	materials.kids = []*node{material}
	binary.LittleEndian.PutUint32(h.tail, icetombRampModel)
	for i, value := range [...]float32{-icetombRampHalfX, -icetombRampDepth, -icetombRampHalfZ, icetombRampHalfX, 0, icetombRampHalfZ} {
		binary.LittleEndian.PutUint32(h.tail[4+4*i:], math.Float32bits(value))
	}
	binary.LittleEndian.PutUint32(ph.tail, icetombRampModel+1)
	binary.LittleEndian.PutUint32(s.tail, icetombRampModel+3)
	binary.LittleEndian.PutUint32(material.tail[16:], icetombRampModel+3)
	mesh := &node{ty: prim.ty, version: prim.version, tail: icetombRampMesh()}
	return &node{ty: donor.ty, version: donor.version, kids: []*node{h, p, mesh}}, nil
}

func icetombRampMesh() []byte {
	const positionBits, uvBits, normalBits = 10, 10, 7
	const x, y, z = icetombRampHalfX, icetombRampDepth, icetombRampHalfZ
	type point [3]float32
	topColor, edgeColor, bottomColor := [3]byte{0, 0, 15}, [3]byte{10, 20, 28}, [3]byte{0, 0, 8}
	faces := [...]struct {
		strip [4]point
		norm  [3]byte
		color [3]byte
	}{
		{[4]point{{-x, 0, z}, {x, 0, z}, {-x, 0, -z}, {x, 0, -z}}, [3]byte{0, 127, 0}, topColor},
		{[4]point{{x, -y, z}, {-x, -y, z}, {x, -y, -z}, {-x, -y, -z}}, [3]byte{0, 129, 0}, bottomColor},
		{[4]point{{-x, -y, z}, {x, -y, z}, {-x, 0, z}, {x, 0, z}}, [3]byte{0, 0, 127}, edgeColor},
		{[4]point{{x, -y, -z}, {-x, -y, -z}, {x, 0, -z}, {-x, 0, -z}}, [3]byte{0, 0, 129}, edgeColor},
		{[4]point{{x, -y, z}, {x, -y, -z}, {x, 0, z}, {x, 0, -z}}, [3]byte{127, 0, 0}, edgeColor},
		{[4]point{{-x, -y, -z}, {-x, -y, z}, {-x, 0, -z}, {-x, 0, z}}, [3]byte{129, 0, 0}, edgeColor},
	}
	var mesh []byte
	for _, value := range [...]uint32{icetombRampModel + 2, 2, 1, uint32(len(faces)), 4 * uint32(len(faces)), positionBits, uvBits, normalBits} {
		mesh = binary.LittleEndian.AppendUint32(mesh, value)
	}
	for _, face := range faces {
		mesh = binary.LittleEndian.AppendUint32(mesh, 4)
		mesh = binary.LittleEndian.AppendUint32(mesh, 0)
		for vertex := range face.strip {
			// The disc's front faces use clockwise winding.
			i := vertex ^ 1
			p := face.strip[i]
			for _, coordinate := range p {
				mesh = binary.LittleEndian.AppendUint16(mesh, uint16(int16(coordinate*(1<<positionBits))))
			}
			// The sample at (5786, 5506) has UV (1.739, 1.353), increasing by .002 per world unit.
			u := int16(math.Round((1.739 + float64(p[0])/500) * (1 << uvBits)))
			v := int16(math.Round((1.353 + float64(p[2]-p[1])/500) * (1 << uvBits)))
			mesh = binary.LittleEndian.AppendUint16(mesh, uint16(u))
			mesh = binary.LittleEndian.AppendUint16(mesh, uint16(v))
			mesh = append(mesh, face.norm[:]...)
			mesh = append(mesh, face.color[:]...)
			mesh = append(mesh, 255)
		}
	}
	return mesh
}
