package main

import (
	"bufio"
	"cmp"
	"fmt"
	"math"
	"os"
	"slices"

	"github.com/eqoa/pkg/pkg/esf"
)

// walkSlot is the play list's walk (entity.LocoWalk), manBody the human man, whose walk is right at
// manWalks a second (entity.NPCWalkSpeed): every body's pace is measured against his.
const (
	walkSlot = 1
	manBody  = 0x70D898C6
	manWalks = 5.0
)

// bakeWalks writes how fast each body's own walk carries it: its DictID and its pace at size 1, in
// units a second, as a man's is to his manWalks. A body with no feet on the ground to measure (a
// flyer, a ghost, a fish) is left out. It returns how many it wrote.
func bakeWalks(iso, path string) (int, error) {
	f, err := esf.OpenISOFile(iso, "CHAR.ESF")
	if err != nil {
		return 0, err
	}
	defer f.Close()
	if err := f.BuildDictionary(); err != nil {
		return 0, err
	}
	man, ok := bodyWalk(f, manBody)
	if !ok {
		return 0, fmt.Errorf("the human man's walk (%08X) is not to be measured", uint32(manBody))
	}
	keys := f.DictKeys()
	slices.SortFunc(keys, func(a, b int32) int { return cmp.Compare(uint32(a), uint32(b)) })
	out, err := os.Create(path)
	if err != nil {
		return 0, err
	}
	w := bufio.NewWriter(out)
	fmt.Fprintf(w, "# the bodies' walking pace (cmd/modelbake -walks): CHAR.ESF CSprite DictID, units a second at size 1, a man's 5\n")
	n := 0
	for _, k := range keys {
		if v, ok := bodyWalk(f, uint32(k)); ok {
			fmt.Fprintf(w, "%08X %.2f\n", uint32(k), v/man*manWalks)
			n++
		}
	}
	if err := w.Flush(); err != nil {
		out.Close()
		return 0, err
	}
	return n, out.Close()
}

// bodyWalk is how fast the body's walk carries it with its feet not slipping, at size 1; false for no
// body, no walk, or a walk that is none (strideOf).
func bodyWalk(f *esf.ObjFile, id uint32) (float64, bool) {
	o, err := f.FindObject(int32(id))
	if err != nil {
		return 0, false
	}
	c, ok := o.(*esf.CSprite)
	if !ok || c.Hierarchy == nil {
		return 0, false
	}
	// the play list's last entry of an action is the one CLIENT keeps
	for i := len(c.PlayList) - 1; i >= 0; i-- {
		e := c.PlayList[i]
		if e.Index != walkSlot {
			continue
		}
		upper, lower := clipOf(f, c, e.AnimDictID[0]), clipOf(f, c, e.AnimDictID[1])
		legs := lower
		if legs == nil {
			legs = upper
		}
		if legs == nil || legs.NumFrames < 2 {
			return 0, false
		}
		rate := math.Abs(float64(legs.FPS) * float64(legs.PlaySpeed) * float64(e.Speed))
		if rate == 0 {
			return 0, false
		}
		parents := make([]int, len(c.Hierarchy.Nodes))
		for j, b := range c.Hierarchy.Nodes {
			parents[j] = int(b.ParentID)
		}
		v, ok := strideOf(posedBones(c, upper, lower, int(legs.NumFrames)), parents, float64(legs.NumFrames)/rate, c.SkelType == skelCrawler)
		return v * float64(c.DefaultScale), ok
	}
	return 0, false
}

// skelCrawler is VICSpriteSkelType's kind of the spiders, the beetles and the snakes.
const skelCrawler = 3

// What a foot is, as a share of the body's height over its walk: how near the floor it comes
// (footNear), how far it swings at least (footSwings), how near its own lowest it is while planted
// (footPlanted); and of the longest stride and the fastest planted foot, what is not a tail's or a
// jaw's (footStride) nor one that never settles (footSettles).
const (
	footNear    = 0.16
	footSwings  = 0.02
	footPlanted = 0.05
	footStride  = 0.45
	footSettles = 0.3
)

// strideOf is how fast a walk carries its body with no foot slipping: bones holds each frame's places
// of the bones (parents their parents, -1 the root's), cycle the seconds they take. The feet are the
// ends of the chains that swing near the floor, and each says the speed twice: a foot on the ground
// half of the cycle sweeps back under the body as far as the body goes in that half, and while it is
// planted it goes back as fast as the body goes on. In a walk the two agree; in a flyer's, whose legs
// hang, they do not (false). A crawler with no feet at all (a snake) goes as fast as the wave runs
// down it (waveOf).
func strideOf(bones [][][3]float64, parents []int, cycle float64, crawler bool) (float64, bool) {
	frames, n := len(bones), len(parents)
	low, high := math.Inf(1), math.Inf(-1)
	for _, fr := range bones {
		for _, p := range fr {
			low, high = min(low, p[1]), max(high, p[1])
		}
	}
	height := high - low
	type foot struct{ sweep, planted float64 }
	feet := map[int]foot{}
	for i := range n {
		floor, back, ahead := math.Inf(1), math.Inf(1), math.Inf(-1)
		for _, fr := range bones {
			floor = min(floor, fr[i][1])
			back, ahead = min(back, fr[i][2]), max(ahead, fr[i][2])
		}
		if floor-low > footNear*height || ahead-back < footSwings*height {
			continue
		}
		var sum [2]float64 // its steps on the ground, by the way it goes
		var num [2]int
		for t, fr := range bones {
			next := bones[(t+1)%frames]
			if fr[i][1]-floor < footPlanted*height && next[i][1]-floor < footPlanted*height {
				way, d := 0, next[i][2]-fr[i][2]
				if d >= 0 {
					way = 1
				}
				sum[way] += math.Abs(d)
				num[way]++
			}
		}
		f := foot{sweep: ahead - back}
		if way := boolInt(num[1] > num[0]); num[way] > 0 {
			f.planted = sum[way] / float64(num[way]) * float64(frames) / cycle
		}
		feet[i] = f
	}
	// of the bones of one chain, its end alone
	for i := range feet {
		for p := parents[i]; p >= 0 && p < n; p = parents[p] {
			delete(feet, p)
		}
	}
	if len(feet) == 0 {
		if crawler {
			return waveOf(bones, cycle)
		}
		return 0, false
	}
	longest := 0.0
	for _, f := range feet {
		longest = max(longest, f.sweep)
	}
	fastest, walks := 0.0, 0
	for i, f := range feet {
		if f.sweep < footStride*longest {
			delete(feet, i)
			continue
		}
		fastest = max(fastest, f.planted)
		walks++
	}
	sweep, planted, settled := 0.0, 0.0, 0
	for _, f := range feet {
		sweep += f.sweep / float64(walks)
		if f.planted >= footSettles*fastest {
			planted += f.planted
			settled++
		}
	}
	planted /= float64(max(settled, 1))
	swept := 2 * sweep / cycle
	if walks < 2 || sweep < walkStrideLeast*height || planted < walkAgree[0]*swept || planted > walkAgree[1]*swept {
		return 0, false
	}
	return (swept + planted) / 2, true
}

// A walk's stride is walkStrideLeast of the body's height at the least, and its planted feet go
// between walkAgree's shares of what their sweep says. The disc's walkers are all within 0.75 and
// 1.16; its flyers 0 to 0.53 or 1.7 to 2.8, and what floats has one foot or no stride.
const walkStrideLeast = 0.24

var walkAgree = [2]float64{0.7, 1.3}

// waveOf is how fast a wave runs down a body, each bone's sideways swing at the cycle's own pace a
// phase later than the one before it: a snake goes on as fast as its wave goes back. False when the
// phases are not a wave's (a straight line along the body).
func waveOf(bones [][][3]float64, cycle float64) (float64, bool) {
	type swing struct{ z, phase, amp float64 }
	var all []swing
	top := 0.0
	for i := range bones[0] {
		var re, im, z float64
		for t := range bones {
			a := 2 * math.Pi * float64(t) / float64(len(bones))
			re += bones[t][i][0] * math.Cos(a)
			im += bones[t][i][0] * math.Sin(a)
			z += bones[t][i][2] / float64(len(bones))
		}
		s := swing{z, math.Atan2(im, re), math.Hypot(re, im)}
		top = max(top, s.amp)
		all = append(all, s)
	}
	all = slices.DeleteFunc(all, func(s swing) bool { return s.amp <= 0.15*top })
	if len(all) < waveBones {
		return 0, false
	}
	slices.SortFunc(all, func(a, b swing) int { return cmp.Compare(a.z, b.z) })
	var sz, sp, szz, szp, spp float64
	for i := range all {
		if i > 0 {
			all[i].phase -= 2 * math.Pi * math.Round((all[i].phase-all[i-1].phase)/(2*math.Pi))
		}
		z, p := all[i].z, all[i].phase
		sz, sp, szz, szp, spp = sz+z, sp+p, szz+z*z, szp+z*p, spp+p*p
	}
	n := float64(len(all))
	cov, vz, vp := n*szp-sz*sp, n*szz-sz*sz, n*spp-sp*sp
	if vz <= 0 || vp <= 0 || cov*cov < waveStraight*vz*vp {
		return 0, false
	}
	return 2 * math.Pi / math.Abs(cov/vz) / cycle, true
}

// waveBones is how many bones a wave is read off at the least, waveStraight how straight their phases
// lie (r squared): the disc's snakes 0.995.
const (
	waveBones    = 10
	waveStraight = 0.98
)

func boolInt(b bool) int {
	if b {
		return 1
	}
	return 0
}

// place is a bone's rotation (rows, a row vector on the left as the engine has it) and its spot.
type place struct {
	r [3][3]float64
	t [3]float64
}

func placeOf(q [4]float64, scale float64, t [3]float64) place {
	n := math.Sqrt(q[0]*q[0] + q[1]*q[1] + q[2]*q[2] + q[3]*q[3])
	if n == 0 {
		n = 1
	}
	x, y, z, w := q[0]/n, q[1]/n, q[2]/n, q[3]/n
	p := place{t: t, r: [3][3]float64{
		{1 - 2*(y*y+z*z), 2 * (x*y + z*w), 2 * (x*z - y*w)},
		{2 * (x*y - z*w), 1 - 2*(x*x+z*z), 2 * (y*z + x*w)},
		{2 * (x*z + y*w), 2 * (y*z - x*w), 1 - 2*(x*x+y*y)},
	}}
	for i := range p.r {
		for j := range p.r[i] {
			p.r[i][j] *= scale
		}
	}
	return p
}

// in is a, given in its parent's space, in the space the parent is in.
func (a place) in(parent place) place {
	o := place{t: parent.t}
	for j := range 3 {
		for k := range 3 {
			o.t[j] += a.t[k] * parent.r[k][j]
			for i := range 3 {
				o.r[i][j] += a.r[i][k] * parent.r[k][j]
			}
		}
	}
	return o
}

// inverse is a rigid place's (no scale).
func (a place) inverse() place {
	var o place
	for i := range 3 {
		for j := range 3 {
			o.r[i][j] = a.r[j][i]
			o.t[j] -= a.t[i] * a.r[j][i]
		}
	}
	return o
}

// posedBones is where each bone is in each frame of the walk, the lower clip's bones over the upper's
// (CLIENT blends the two by half of the body), the rest as the body stands (its bind pose, which the
// disc keeps in the body's own space).
func posedBones(c *esf.CSprite, upper, lower *esf.HSpriteAnim, frames int) [][][3]float64 {
	nodes := c.Hierarchy.Nodes
	stand := make([]place, len(nodes))
	for i, b := range nodes {
		stand[i] = placeOf([4]float64{float64(b.Quat[0]), float64(b.Quat[1]), float64(b.Quat[2]), float64(b.Quat[3])}, 1,
			[3]float64{float64(b.Pos.X), float64(b.Pos.Y), float64(b.Pos.Z)})
	}
	local := make([]place, len(nodes))
	for i, b := range nodes {
		local[i] = stand[i]
		if p := int(b.ParentID); p >= 0 && p < len(nodes) {
			local[i] = stand[i].in(stand[p].inverse())
		}
	}
	tracks := make([]*esf.AnimNode, len(nodes))
	for _, clip := range []*esf.HSpriteAnim{lower, upper} {
		if clip == nil || int(clip.NumFrames) != frames {
			continue
		}
		for i := range clip.Nodes {
			if b := c.BoneRefMap.ResolveBoneIndex(clip.Nodes[i].RefID); b >= 0 && int(b) < len(nodes) && tracks[b] == nil {
				tracks[b] = &clip.Nodes[i]
			}
		}
	}
	out := make([][][3]float64, frames)
	at := make([]place, len(nodes))
	for t := range frames {
		out[t] = make([][3]float64, len(nodes))
		for i, b := range nodes {
			at[i] = local[i]
			if k := tracks[i]; k != nil && t < len(k.Frames) {
				fr := k.Frames[t]
				at[i] = placeOf([4]float64{float64(fr.Quat[0]), float64(fr.Quat[1]), float64(fr.Quat[2]), float64(fr.Quat[3])}, float64(fr.Scale)/512,
					[3]float64{float64(fr.Pos[0]) / 512, float64(fr.Pos[1]) / 512, float64(fr.Pos[2]) / 512})
			}
			if p := int(b.ParentID); p >= 0 && p < i {
				at[i] = at[i].in(at[p])
			}
			out[t][i] = at[i].t
		}
	}
	return out
}
