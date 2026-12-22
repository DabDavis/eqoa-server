// dbship copies a database file to another machine twice: whole while the
// server runs, then, with the server stopped, only the blocks that changed
// since (tools/keep_move.sh). The second is what players wait for, so the
// source reads its file once against the sums the first left, and nothing is
// asked of the other end first.
//
//	dbship sums FILE SUMS              the blocks' sums of a copy already sent
//	dbship send FILE SUMS | ssh new dbship apply FILE
//
// apply changes FILE in place and reads all of it back: it says "ok" only
// with every block as the source has it.
package main

import (
	"bufio"
	"bytes"
	"crypto/sha256"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"log"
	"os"
	"runtime"
	"sync"
)

const (
	block = 16 << 10
	magic = "dbship1\n"
	end   = ^uint32(0)
)

type sum = [sha256.Size]byte

func main() {
	log.SetFlags(0)
	if len(os.Args) < 3 {
		log.Fatal("usage: dbship sums FILE SUMS | send FILE SUMS | apply FILE")
	}
	var err error
	switch os.Args[1] {
	case "sums":
		err = writeSums(os.Args[2], os.Args[3])
	case "send":
		out := bufio.NewWriterSize(os.Stdout, 1<<20)
		if err = send(os.Args[2], os.Args[3], out); err == nil {
			err = out.Flush()
		}
	case "apply":
		err = apply(os.Args[2], bufio.NewReaderSize(os.Stdin, 1<<20))
		if err == nil {
			fmt.Println("ok")
		}
	default:
		err = errors.New("unknown command")
	}
	if err != nil {
		log.Fatalf("dbship: %v", err)
	}
}

// sums are f's blocks' sums, the last block short.
func sums(f *os.File) ([]sum, int64, error) {
	fi, err := f.Stat()
	if err != nil {
		return nil, 0, err
	}
	size := fi.Size()
	n := int((size + block - 1) / block)
	out := make([]sum, n)
	workers := runtime.NumCPU()
	errs := make([]error, workers)
	var wg sync.WaitGroup
	for w := range workers {
		wg.Add(1)
		go func() {
			defer wg.Done()
			from, to := n*w/workers, n*(w+1)/workers
			const many = 64
			buf := make([]byte, many*block)
			for i := from; i < to; i += many {
				want := int64(min(many, to-i)) * block
				want = min(want, size-int64(i)*block)
				if _, err := f.ReadAt(buf[:want], int64(i)*block); err != nil {
					errs[w] = err
					return
				}
				for j := int64(0); j*block < want; j++ {
					out[i+int(j)] = sha256.Sum256(buf[j*block : min((j+1)*block, want)])
				}
			}
		}()
	}
	wg.Wait()
	return out, size, errors.Join(errs...)
}

func writeSums(file, to string) error {
	f, err := os.Open(file)
	if err != nil {
		return err
	}
	defer f.Close()
	s, _, err := sums(f)
	if err != nil {
		return err
	}
	return os.WriteFile(to, bytes.Join(slicesOf(s), nil), 0o600)
}

func slicesOf(s []sum) [][]byte {
	out := make([][]byte, len(s))
	for i := range s {
		out[i] = s[i][:]
	}
	return out
}

func rootOf(s []sum) sum { return sha256.Sum256(bytes.Join(slicesOf(s), nil)) }

// send writes the size, each block that is not as the sums have it, and the
// whole file's sum. A database with a journal beside it is refused: its file
// alone is not its content.
func send(file, sumsFile string, w io.Writer) error {
	for _, j := range []string{"-journal", "-wal"} {
		if fi, err := os.Stat(file + j); err == nil && fi.Size() > 0 {
			return fmt.Errorf("%s%s is there: the database is still open or was not closed", file, j)
		}
	}
	old, err := os.ReadFile(sumsFile)
	if err != nil {
		return err
	}
	f, err := os.Open(file)
	if err != nil {
		return err
	}
	defer f.Close()
	s, size, err := sums(f)
	if err != nil {
		return err
	}
	io.WriteString(w, magic)
	binary.Write(w, binary.BigEndian, size)
	buf := make([]byte, block)
	sent := 0
	for i := range s {
		if at := i * sha256.Size; at+sha256.Size <= len(old) && bytes.Equal(old[at:at+sha256.Size], s[i][:]) {
			continue
		}
		n := min(block, size-int64(i)*block)
		if _, err := f.ReadAt(buf[:n], int64(i)*block); err != nil {
			return err
		}
		binary.Write(w, binary.BigEndian, uint32(i))
		if _, err := w.Write(buf[:n]); err != nil {
			return err
		}
		sent++
	}
	binary.Write(w, binary.BigEndian, end)
	root := rootOf(s)
	_, err = w.Write(root[:])
	log.Printf("dbship: %d of %d blocks sent", sent, len(s))
	return err
}

func apply(file string, r io.Reader) error {
	head := make([]byte, len(magic))
	if _, err := io.ReadFull(r, head); err != nil || string(head) != magic {
		return errors.New("not a dbship stream")
	}
	var size int64
	if err := binary.Read(r, binary.BigEndian, &size); err != nil {
		return err
	}
	f, err := os.OpenFile(file, os.O_RDWR, 0)
	if err != nil {
		return err
	}
	defer f.Close()
	if err := f.Truncate(size); err != nil {
		return err
	}
	buf := make([]byte, block)
	for {
		var i uint32
		if err := binary.Read(r, binary.BigEndian, &i); err != nil {
			return fmt.Errorf("the stream broke off: %w", err)
		}
		if i == end {
			break
		}
		at := int64(i) * block
		if at >= size {
			return fmt.Errorf("block %d is past the end", i)
		}
		n := min(block, size-at)
		if _, err := io.ReadFull(r, buf[:n]); err != nil {
			return fmt.Errorf("the stream broke off: %w", err)
		}
		if _, err := f.WriteAt(buf[:n], at); err != nil {
			return err
		}
	}
	var want sum
	if _, err := io.ReadFull(r, want[:]); err != nil {
		return fmt.Errorf("the stream broke off: %w", err)
	}
	s, _, err := sums(f)
	if err != nil {
		return err
	}
	if rootOf(s) != want {
		return errors.New("the copy is NOT the source's file: it was changed since the first copy")
	}
	return nil
}
