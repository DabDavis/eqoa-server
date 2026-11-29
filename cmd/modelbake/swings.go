package main

import (
	"bufio"
	"cmp"
	"encoding/binary"
	"fmt"
	"math"
	"os"
	"slices"

	"github.com/eqoa/pkg/pkg/esf"
)

// swingActions are the animation actions of CLIENT's attacks (entity/critswing.go attackAction).
var swingActions = []int32{22, 23, 24, 25, 26, 27, 28, 29, 31, 32, 33, 35, 36, 40, 41, 42}

// bakeSwings writes each body's attack animations: its DictID, whether it holds items, and each
// action's length in milliseconds. A body with no attack animation is left out: it has no swing to
// see. It returns how many it wrote.
func bakeSwings(iso, path string) (int, error) {
	f, err := esf.OpenISOFile(iso, "CHAR.ESF")
	if err != nil {
		return 0, err
	}
	defer f.Close()
	if err := f.BuildDictionary(); err != nil {
		return 0, err
	}
	keys := f.DictKeys()
	slices.SortFunc(keys, func(a, b int32) int { return cmp.Compare(uint32(a), uint32(b)) })
	out, err := os.Create(path)
	if err != nil {
		return 0, err
	}
	w := bufio.NewWriter(out)
	fmt.Fprintf(w, "# the bodies' attack animations (cmd/modelbake -swings): CHAR.ESF CSprite DictID, 1 if it holds items, action:milliseconds\n")
	n := 0
	for _, k := range keys {
		o, err := f.FindObject(k)
		if err != nil {
			continue
		}
		c, ok := o.(*esf.CSprite)
		if !ok {
			continue
		}
		line := ""
		for _, a := range swingActions {
			if ms := actionMS(f, c, a); ms > 0 {
				line += fmt.Sprintf(" %d:%d", a, ms)
			}
		}
		if line == "" {
			continue
		}
		holds := 0
		if holdsItems(f, c) {
			holds = 1
		}
		fmt.Fprintf(w, "%08X %d%s\n", uint32(k), holds, line)
		n++
	}
	if err := w.Flush(); err != nil {
		out.Close()
		return 0, err
	}
	return n, out.Close()
}

// actionMS is how long the body's action runs once, 0 for none: its own clip, else the one CLIENT
// borrows (VICSprite::SetDefaultEntries): a secondary hand's 22's then 23's, any other 23's. Its
// frames less one (it stops on its last) at its rate times the entry's speed.
func actionMS(f *esf.ObjFile, c *esf.CSprite, action int32) int {
	from := []int32{action, 23}
	switch action {
	case 22, 24, 27, 32, 36, 40:
		from = []int32{action, 22, 23}
	}
	for _, a := range from {
		// the play list's last entry of an action is the one CLIENT keeps
		for i := len(c.PlayList) - 1; i >= 0; i-- {
			e := c.PlayList[i]
			if e.Index != a {
				continue
			}
			clip := clipOf(f, c, e.AnimDictID[0])
			if clip == nil {
				break // no clip: CLIENT borrows
			}
			rate := math.Abs(float64(clip.FPS) * float64(e.Speed))
			if rate == 0 {
				return 0
			}
			return int(math.Round(float64(clip.NumFrames-1) / rate * 1000))
		}
	}
	return 0
}

// clipOf is a clip by its DictID: the body's own, else the file's; nil for none.
func clipOf(f *esf.ObjFile, c *esf.CSprite, id int32) *esf.HSpriteAnim {
	if id == 0 {
		return nil
	}
	for _, a := range c.Animations {
		if a.DictID == id {
			return a
		}
	}
	if o, err := f.FindObject(id); err == nil {
		if a, ok := o.(*esf.HSpriteAnim); ok {
			return a
		}
	}
	return nil
}

// holdsItems reads the flag a CSprite's header ends with from version 4 (m_flags & 1): whether items
// attach to the body at all. An older header's body holds them.
func holdsItems(f *esf.ObjFile, c *esf.CSprite) bool {
	h := c.ObjInfo().Child(esf.TypeCSpriteHeader)
	if h == nil || h.Version < 4 {
		return true
	}
	const at = 4 + 24 + 4 + 4 + 8 // its id, box, skeleton, scale, race and sex
	b := f.RawBytes(h.Offset, at+4)
	return len(b) < at+4 || binary.LittleEndian.Uint32(b[at:]) != 0
}
