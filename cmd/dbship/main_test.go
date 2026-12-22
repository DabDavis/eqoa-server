package main

import (
	"bytes"
	"math/rand"
	"os"
	"path/filepath"
	"testing"
)

func TestTheSecondCopyIsTheSourceWhole(t *testing.T) {
	for _, c := range []struct {
		name string
		size int
	}{{"grown", 90*block + 5}, {"cut", 40*block + 9}, {"same", 70 * block}} {
		dir := t.TempDir()
		src, dst, sf := filepath.Join(dir, "a"), filepath.Join(dir, "b"), filepath.Join(dir, "s")
		first := make([]byte, 70*block)
		rand.New(rand.NewSource(1)).Read(first)
		os.WriteFile(src, first, 0o600)
		os.WriteFile(dst, first, 0o600)
		if err := writeSums(src, sf); err != nil {
			t.Fatal(err)
		}
		now := make([]byte, c.size)
		copy(now, first)
		now[3*block+1] ^= 1
		os.WriteFile(src, now, 0o600)
		var s bytes.Buffer
		if err := send(src, sf, &s); err != nil {
			t.Fatal(err)
		}
		whole := s.Bytes()
		if err := apply(dst, bytes.NewReader(whole)); err != nil {
			t.Fatalf("%s: %v", c.name, err)
		}
		if got, _ := os.ReadFile(dst); !bytes.Equal(got, now) {
			t.Fatalf("%s: not the source", c.name)
		}
		if err := apply(dst, bytes.NewReader(whole[:len(whole)-1])); err == nil {
			t.Fatalf("%s: a stream cut short passed", c.name)
		}
		got, _ := os.ReadFile(dst)
		got[20*block] ^= 1 // not a block that was sent
		os.WriteFile(dst, got, 0o600)
		if err := apply(dst, bytes.NewReader(whole)); err == nil {
			t.Fatalf("%s: a wrong copy passed", c.name)
		}
	}
}

func TestAnOpenDatabaseIsNotSent(t *testing.T) {
	f := filepath.Join(t.TempDir(), "a")
	os.WriteFile(f, []byte("x"), 0o600)
	os.WriteFile(f+"-wal", []byte("x"), 0o600)
	writeSums(f, f+".s")
	if err := send(f, f+".s", &bytes.Buffer{}); err == nil {
		t.Fatal("sent")
	}
}
