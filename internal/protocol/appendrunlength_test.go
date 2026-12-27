package protocol

import (
	"bytes"
	"math/rand"
	"testing"
)

// AppendRunLength writes RunLengthEncode's bytes after what dst holds, in its
// room when it has it, and they decode to the data.
func TestAppendRunLengthIsRunLengthEncode(t *testing.T) {
	rng := rand.New(rand.NewSource(20261227))
	room := make([]byte, 0, 4096)
	for i := 0; i < 20000; i++ {
		data := make([]byte, rng.Intn(500))
		for j := range data {
			if rng.Intn(4) > 0 == (i%2 == 0) {
				data[j] = byte(rng.Intn(256))
			}
		}
		want := RunLengthEncode(data)
		got := AppendRunLength(append(room, 7, 8, 9), data)
		if !bytes.Equal(got[:3], []byte{7, 8, 9}) || !bytes.Equal(got[3:], want) {
			t.Fatalf("%x: %x, want %x", data, got, want)
		}
		if &got[0] != &room[:1][0] {
			t.Fatal("not written in the room it was given")
		}
		if back := runLengthDecode(want); !bytes.Equal(back[:min(len(back), len(data))], data) && len(data) > 0 {
			t.Fatalf("%x decodes to %x", data, back)
		}
	}
	if got := testing.AllocsPerRun(100, func() { AppendRunLength(room, room[:300]) }); got != 0 {
		t.Errorf("%v allocations with the room there", got)
	}
}
