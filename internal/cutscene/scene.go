package cutscene

import (
	"bytes"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"strings"
	"unicode"
)

const (
	MaxFrames = 24
	MaxMS     = 60000
	MaxTitle  = 80
)

type Point [3]float32

// Reject short or long vectors instead of silently padding or discarding axes.
func (p *Point) UnmarshalJSON(b []byte) error {
	var xyz []*float32
	if err := json.Unmarshal(b, &xyz); err != nil || len(xyz) != 3 {
		return errors.New("each camera point needs x, y and z")
	}
	for i, v := range xyz {
		if v == nil {
			return errors.New("null camera coordinate")
		}
		p[i] = *v
	}
	return nil
}

type Frame struct {
	At   uint16 `json:"at_ms"`
	Eye  Point  `json:"eye"`
	Look Point  `json:"look"`
	Cut  bool   `json:"cut,omitempty"` // hold the previous shot until this frame
}

func (f *Frame) UnmarshalJSON(b []byte) error {
	var v struct {
		At   *uint16 `json:"at_ms"`
		Eye  *Point  `json:"eye"`
		Look *Point  `json:"look"`
		Cut  bool    `json:"cut,omitempty"`
	}
	d := json.NewDecoder(bytes.NewReader(b))
	d.DisallowUnknownFields()
	if err := d.Decode(&v); err != nil {
		return err
	}
	if v.At == nil || v.Eye == nil || v.Look == nil {
		return errors.New("a mark needs at_ms, eye and look")
	}
	*f = Frame{At: *v.At, Eye: *v.Eye, Look: *v.Look, Cut: v.Cut}
	return nil
}

type Scene struct {
	Version int     `json:"version"`
	Title   string  `json:"title"`
	TitleAt uint16  `json:"title_at_ms"`
	Frames  []Frame `json:"frames"`
}

func Load(path string) (*Scene, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	b, err := io.ReadAll(io.LimitReader(f, 32769))
	if err != nil {
		return nil, err
	}
	if len(b) > 32768 {
		return nil, errors.New("scene exceeds 32 KiB")
	}
	d := json.NewDecoder(bytes.NewReader(b))
	d.DisallowUnknownFields()
	// A missing or null title cue must not silently become a cue at time zero.
	s := Scene{TitleAt: math.MaxUint16}
	if err := d.Decode(&s); err != nil {
		return nil, err
	}
	if d.Decode(new(any)) != io.EOF {
		return nil, errors.New("unexpected data after scene")
	}
	if err := s.Validate(); err != nil {
		return nil, err
	}
	return &s, nil
}

func (s *Scene) Validate() error {
	if s.Version != 1 || strings.TrimSpace(s.Title) == "" || len(s.Title) > MaxTitle || strings.IndexFunc(s.Title, unicode.IsControl) >= 0 {
		return errors.New("version 1 and a printable fight title of 1–80 UTF-8 bytes required")
	}
	if len(s.Frames) < 2 || len(s.Frames) > MaxFrames || s.Frames[0].At != 0 {
		return errors.New("use 2–24 camera marks starting at 0 ms")
	}
	for i, f := range s.Frames {
		if f.At > MaxMS || (i > 0 && f.At <= s.Frames[i-1].At) {
			return fmt.Errorf("mark %d: times must increase up to 60000 ms", i+1)
		}
		for _, point := range []Point{f.Eye, f.Look} {
			for _, v := range point {
				if math.IsNaN(float64(v)) || math.Abs(float64(v)) > 65536 {
					return fmt.Errorf("mark %d: invalid coordinate", i+1)
				}
			}
		}
		if math.Hypot(float64(f.Eye[0]-f.Look[0]), float64(f.Eye[2]-f.Look[2])) < 0.001 {
			return fmt.Errorf("mark %d: camera needs a horizontal look direction", i+1)
		}
	}
	if s.TitleAt >= s.Duration() {
		return errors.New("start the fight title before the last mark")
	}
	return nil
}

func (s *Scene) Duration() uint16 { return s.Frames[len(s.Frames)-1].At }

// EyeAt is the authored view's centre for streaming actors. Only the viewer's
// interest radius moves. Actions and proximity triggers use the character's position.
func (s *Scene) EyeAt(ms int64) Point {
	for i := 1; i < len(s.Frames); i++ {
		a, b := s.Frames[i-1], s.Frames[i]
		if ms >= int64(b.At) {
			continue
		}
		if b.Cut || ms <= int64(a.At) {
			return a.Eye
		}
		t := float32(ms-int64(a.At)) / float32(b.At-a.At)
		t = t * t * (3 - 2*t)
		var eye Point
		for j := range eye {
			eye[j] = a.Eye[j] + (b.Eye[j]-a.Eye[j])*t
		}
		return eye
	}
	return s.Frames[len(s.Frames)-1].Eye
}

// Append encodes a validated scene on the negotiated reliable channel.
func (s *Scene) Append(b []byte) []byte {
	b = binary.LittleEndian.AppendUint16(b, s.TitleAt)
	b = append(b, byte(len(s.Title)))
	b = append(b, s.Title...)
	b = append(b, byte(len(s.Frames)))
	for _, f := range s.Frames {
		b = binary.LittleEndian.AppendUint16(b, f.At)
		var cut byte
		if f.Cut {
			cut = 1
		}
		b = append(b, cut)
		for _, point := range []Point{f.Eye, f.Look} {
			for _, v := range point {
				b = binary.LittleEndian.AppendUint32(b, math.Float32bits(v))
			}
		}
	}
	return b
}
