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

// runLengthByteByByte is AppendRunLength as it stood until 2026-12-27, a byte at a time: eqoa.live's
// rule word for word, which every client's decoder was tried against.
func runLengthByteByByte(data []byte) []byte {
	var out []byte
	for i := 0; i < len(data); {
		j := i
		for j < len(data) && data[j] == 0 && j-i < 0x7F {
			j++
		}
		zeroes := j - i
		for j < len(data) && (data[j] != 0 || j == len(data)-1 || data[j+1] != 0) && j-i-zeroes < 0x7F {
			j++
		}
		n := j - i - zeroes
		out = append(append(out, byte(n|0x80), byte(zeroes)), data[i+zeroes:j]...)
		i = j
	}
	return append(out, 0)
}

// Counting zeroes eight at a time writes the same bytes: runs of every length to past two counts of 0x7F,
// at every place in a word, and random states thin and thick.
func TestAppendRunLengthIsTheByteByByteCode(t *testing.T) {
	same := func(data []byte) {
		t.Helper()
		if got, want := AppendRunLength(nil, data), runLengthByteByByte(data); !bytes.Equal(got, want) {
			t.Fatalf("%x: %x, want %x", data, got, want)
		}
	}
	for zeroes := 0; zeroes <= 300; zeroes++ {
		for lead := 0; lead < 9; lead++ {
			for tail := 0; tail < 10; tail++ {
				data := make([]byte, lead+zeroes+tail)
				for j := range data {
					if j < lead || j >= lead+zeroes {
						data[j] = byte(j + 1)
					}
				}
				same(data)
			}
		}
	}
	rng := rand.New(rand.NewSource(42))
	for i := 0; i < 60000; i++ {
		data := make([]byte, rng.Intn(420))
		for n := rng.Intn(1 + len(data)>>(i%8)); n > 0; n-- {
			data[rng.Intn(len(data))] = byte(rng.Intn(256))
		}
		same(data)
	}
}
