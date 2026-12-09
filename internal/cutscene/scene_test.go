package cutscene

import (
	"bytes"
	"encoding/binary"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestLoadAndEncodeScene(t *testing.T) {
	const good = `{"version":1,"title":"King","title_at_ms":500,"frames":[{"at_ms":0,"eye":[0,3,0],"look":[0,3,5]},{"at_ms":1000,"eye":[2,3,0],"look":[2,3,5]}]}`
	path := filepath.Join(t.TempDir(), "scene.json")
	write := func(s string) {
		t.Helper()
		if err := os.WriteFile(path, []byte(s), 0600); err != nil {
			t.Fatal(err)
		}
	}
	write(good)
	s, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	b := s.Append(nil)
	if len(b) != 62 || !bytes.Equal(b[:8], []byte{0xf4, 1, 4, 'K', 'i', 'n', 'g', 2}) || binary.LittleEndian.Uint16(b[35:37]) != 1000 {
		t.Fatalf("bad wire format %x", b)
	}
	if eye := s.EyeAt(500); eye != (Point{1, 3, 0}) {
		t.Fatalf("midpoint %v", eye)
	}
	s.Frames[1].Cut = true
	if s.EyeAt(999) != s.Frames[0].Eye || s.EyeAt(1000) != s.Frames[1].Eye {
		t.Fatal("cut did not hold until next mark")
	}
	for _, bad := range []string{
		strings.Replace(good, `"title_at_ms":500,`, "", 1),
		strings.Replace(good, `"at_ms":0,`, "", 1),
		strings.Replace(good, "[0,3,0]", "[0,null,0]", 1),
		strings.Replace(good, "[0,3,0]", "[0,3]", 1),
		strings.Replace(good, "[0,3,5]", "[0,5,0]", 1),
		strings.Replace(good, "1000", "0", 1),
		strings.Replace(good, `"eye":`, `"eyes":`, 1),
		good + "{}", good + strings.Repeat(" ", 32768),
	} {
		write(bad)
		if _, err := Load(path); err == nil {
			t.Fatalf("accepted invalid scene %.100s", bad)
		}
	}
}
