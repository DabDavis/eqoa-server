package main

import (
	"encoding/base64"
	"encoding/binary"
	"math"

	"github.com/eqoa/server/internal/cutscene"
	"github.com/eqoa/server/internal/ground"
)

// Store local preview geometry in the portable studio, separately from the
// editable scene. The exported scene and the network packet only carry marks.
func previewMesh(g *ground.Ground, world uint8, s *cutscene.Scene) (string, error) {
	lo, hi := s.Frames[0].Eye, s.Frames[0].Eye
	for _, f := range s.Frames {
		for _, p := range []cutscene.Point{f.Eye, f.Look} {
			for i, v := range p {
				lo[i] = min(lo[i], v)
				hi[i] = max(hi[i], v)
			}
		}
	}
	const margin = 40
	tris, err := g.PreviewTriangles(world, ground.Vertex{X: lo[0] - margin, Y: lo[1] - margin, Z: lo[2] - margin}, ground.Vertex{X: hi[0] + margin, Y: hi[1] + margin, Z: hi[2] + margin}, 80000)
	if err != nil {
		return "", err
	}
	b := make([]byte, 0, len(tris)*36)
	for _, t := range tris {
		for _, v := range t {
			for _, n := range [...]float32{v.X, v.Y, v.Z} {
				b = binary.LittleEndian.AppendUint32(b, math.Float32bits(n))
			}
		}
	}
	return base64.StdEncoding.EncodeToString(b), nil
}
