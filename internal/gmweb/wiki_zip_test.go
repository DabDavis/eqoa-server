package gmweb

import (
	"archive/zip"
	"bytes"
	"encoding/binary"
	"fmt"
	"hash/crc32"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

// rawZip is a zip whose entries' headers are written as given.
func rawZip(t *testing.T, entries ...func(zw *zip.Writer)) []byte {
	t.Helper()
	var b bytes.Buffer
	zw := zip.NewWriter(&b)
	for _, e := range entries {
		e(zw)
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

func plain(name, body string) func(*zip.Writer) {
	return func(zw *zip.Writer) {
		w, _ := zw.CreateHeader(&zip.FileHeader{Name: name, Method: zip.Deflate})
		io.WriteString(w, body)
	}
}

func withHeader(fh *zip.FileHeader, body string) func(*zip.Writer) {
	return func(zw *zip.Writer) {
		w, _ := zw.CreateHeader(fh)
		io.WriteString(w, body)
	}
}

func raw(fh *zip.FileHeader, data []byte) func(*zip.Writer) {
	return func(zw *zip.Writer) {
		w, err := zw.CreateRaw(fh)
		if err != nil {
			panic(err)
		}
		w.Write(data)
	}
}

// good are a good wiki's entries (index, a page, a manifest counting them
// and any extra), for bad zips that differ in one thing.
func goodWith(extra ...func(*zip.Writer)) []func(*zip.Writer) {
	return append([]func(*zip.Writer){plain("index.html", "<p>made-up</p>"), plain("a/b.html", "<p>b</p>")}, extra...)
}

func manifestFor(files, pages int) func(*zip.Writer) {
	return plain("manifest.json", `{"kind":"eqoa-wiki-gm","version":"t1","rules_build":"r","data":{},"files":`+
		strconv.Itoa(files)+`,"pages":`+strconv.Itoa(pages)+`}`)
}

func checkBytes(t *testing.T, b []byte, lim wikiLimits) error {
	t.Helper()
	p := filepath.Join(t.TempDir(), "z.zip")
	os.WriteFile(p, b, 0o600)
	_, err := checkWikiZip(p, lim)
	return err
}

// duplicateEntry is a zip whose directory names the first entry's data
// twice, under another name: overlapping entries, a zip bomb's trick.
func duplicateEntry(t *testing.T, b []byte) []byte {
	t.Helper()
	eocd := bytes.LastIndex(b, []byte{0x50, 0x4b, 0x05, 0x06})
	cdOff := int(binary.LittleEndian.Uint32(b[eocd+16:]))
	cdSize := int(binary.LittleEndian.Uint32(b[eocd+12:]))
	cd := b[cdOff : cdOff+cdSize]
	nameLen := int(binary.LittleEndian.Uint16(cd[28:]))
	extraLen := int(binary.LittleEndian.Uint16(cd[30:]))
	commentLen := int(binary.LittleEndian.Uint16(cd[32:]))
	first := append([]byte{}, cd[:46+nameLen+extraLen+commentLen]...)
	// the same entry, another name of the same length
	name := first[46 : 46+nameLen]
	copy(name, bytes.Repeat([]byte("z"), nameLen-5))
	copy(name[nameLen-5:], ".html")
	out := append([]byte{}, b[:cdOff+cdSize]...)
	out = append(out, first...)
	end := append([]byte{}, b[eocd:]...)
	binary.LittleEndian.PutUint16(end[8:], binary.LittleEndian.Uint16(end[8:])+1)
	binary.LittleEndian.PutUint16(end[10:], binary.LittleEndian.Uint16(end[10:])+1)
	binary.LittleEndian.PutUint32(end[12:], uint32(cdSize+len(first)))
	return append(out, end...)
}

// Every bad zip of the wiki's rules is refused, saying why; a good one passes
// with what its manifest says.
func TestEveryBadWikiZipIsRefused(t *testing.T) {
	lim := defaultWikiLimits
	good := rawZip(t, append(goodWith(), manifestFor(3, 2))...)
	sum, err := func() (*wikiSummary, error) {
		p := filepath.Join(t.TempDir(), "g.zip")
		os.WriteFile(p, good, 0o600)
		return checkWikiZip(p, lim)
	}()
	if err != nil || sum.Files != 3 || sum.Pages != 2 || sum.Version != "t1" || sum.RulesBuild != "r" {
		t.Fatalf("a good zip: %+v %v", sum, err)
	}
	// files and pages as lists pass too
	listed := rawZip(t, append(goodWith(), plain("manifest.json",
		`{"kind":"eqoa-wiki-gm","version":"t1","files":["index.html","a/b.html","manifest.json"],"pages":["index.html","a/b.html"]}`))...)
	if err := checkBytes(t, listed, lim); err != nil {
		t.Fatalf("listed files: %v", err)
	}

	sym := &zip.FileHeader{Name: "link.html", Method: zip.Store}
	sym.SetMode(os.ModeSymlink | 0o777)
	pipe := &zip.FileHeader{Name: "pipe.html", Method: zip.Store}
	pipe.SetMode(os.ModeNamedPipe | 0o644)
	dev := &zip.FileHeader{Name: "dev.html", Method: zip.Store}
	dev.SetMode(os.ModeDevice | 0o644)
	dir := &zip.FileHeader{Name: "a/", Method: zip.Store}
	dir.SetMode(os.ModeDir | 0o755)
	enc := &zip.FileHeader{Name: "enc.html", Method: zip.Store, Flags: 0x1}
	body := []byte("<p>x</p>")
	bz := &zip.FileHeader{Name: "bz.html", Method: 12, CRC32: crc32.ChecksumIEEE(body), CompressedSize64: uint64(len(body)), UncompressedSize64: uint64(len(body))}
	badCRC := &zip.FileHeader{Name: "crc.html", Method: zip.Store, CRC32: 1, CompressedSize64: uint64(len(body)), UncompressedSize64: uint64(len(body))}
	falseSize := &zip.FileHeader{Name: "size.html", Method: zip.Store, CRC32: crc32.ChecksumIEEE(body), CompressedSize64: uint64(len(body)), UncompressedSize64: 3}
	// a deflated stream that unpacks to more than it says
	var defl bytes.Buffer
	{
		zw := zip.NewWriter(&defl)
		w, _ := zw.CreateHeader(&zip.FileHeader{Name: "x", Method: zip.Deflate})
		w.Write(bytes.Repeat([]byte("a"), 100000))
		zw.Close()
	}
	zr, _ := zip.NewReader(bytes.NewReader(defl.Bytes()), int64(defl.Len()))
	rr, _ := zr.File[0].OpenRaw()
	deflData, _ := io.ReadAll(rr)
	lying := &zip.FileHeader{Name: "lying.html", Method: zip.Deflate, CRC32: zr.File[0].CRC32,
		CompressedSize64: uint64(len(deflData)), UncompressedSize64: 10}
	bomb := &zip.FileHeader{Name: "bomb.html", Method: zip.Deflate}

	cases := []struct {
		name string
		zip  []byte
		lim  *wikiLimits
		want string
	}{
		{"dot-dot", rawZip(t, append(goodWith(plain("../up.html", "x")), manifestFor(4, 3))...), nil, "leaves its folder"},
		{"inner dot-dot", rawZip(t, append(goodWith(plain("a/../../up.html", "x")), manifestFor(4, 3))...), nil, "leaves its folder"},
		{"absolute", rawZip(t, append(goodWith(plain("/abs.html", "x")), manifestFor(4, 3))...), nil, "absolute path"},
		{"backslash", rawZip(t, append(goodWith(plain(`a\b2.html`, "x")), manifestFor(4, 3))...), nil, "backslash"},
		{"drive", rawZip(t, append(goodWith(plain("c:/x.html", "x")), manifestFor(4, 3))...), nil, "drive name"},
		{"control", rawZip(t, append(goodWith(plain("a\x01.html", "x")), manifestFor(4, 3))...), nil, "control character"},
		{"upper case", rawZip(t, append(goodWith(plain("Page.html", "x")), manifestFor(4, 3))...), nil, "not allowed"},
		{"space", rawZip(t, append(goodWith(plain("a page.html", "x")), manifestFor(4, 3))...), nil, "not allowed"},
		{"repeated", rawZip(t, append(goodWith(plain("a/b.html", "again")), manifestFor(4, 3))...), nil, "may not repeat"},
		{"png", rawZip(t, append(goodWith(plain("i.png", "x")), manifestFor(4, 2))...), nil, "not allowed"},
		{"txt", rawZip(t, append(goodWith(plain("i.txt", "x")), manifestFor(4, 2))...), nil, "not allowed"},
		{"no extension", rawZip(t, append(goodWith(plain("readme", "x")), manifestFor(4, 2))...), nil, "not allowed"},
		{"htm", rawZip(t, append(goodWith(plain("x.htm", "x")), manifestFor(4, 2))...), nil, "not allowed"},
		{"other json", rawZip(t, append(goodWith(plain("data/x.json", "{}")), manifestFor(4, 2))...), nil, "JSON file other than"},
		{"folder entry", rawZip(t, append(goodWith(withHeader(dir, "")), manifestFor(4, 2))...), nil, "folder entry"},
		{"symlink", rawZip(t, append(goodWith(withHeader(sym, "index.html")), manifestFor(4, 3))...), nil, "not a regular file"},
		{"named pipe", rawZip(t, append(goodWith(withHeader(pipe, "")), manifestFor(4, 3))...), nil, "not a regular file"},
		{"device", rawZip(t, append(goodWith(withHeader(dev, "")), manifestFor(4, 3))...), nil, "not a regular file"},
		{"encrypted", rawZip(t, append(goodWith(raw(enc, body)), manifestFor(4, 3))...), nil, "encrypted"},
		{"bzip2", rawZip(t, append(goodWith(raw(bz, body)), manifestFor(4, 3))...), nil, "compression method 12"},
		{"bad CRC", rawZip(t, append(goodWith(raw(badCRC, body)), manifestFor(4, 3))...), nil, "CRC"},
		{"false size", rawZip(t, append(goodWith(raw(falseSize, body)), manifestFor(4, 3))...), nil, "not the size"},
		{"false deflate size", rawZip(t, append(goodWith(raw(lying, deflData)), manifestFor(4, 3))...), nil, "not the size"},
		{"zip bomb, one file", rawZip(t, append(goodWith(withHeader(bomb, strings.Repeat("a", 6<<20))), manifestFor(4, 3))...), nil, "over 5.0 MB"},
		{"zip bomb, all files", rawZip(t, append(goodWith(plain("c.html", strings.Repeat("a", 3000)), plain("d.html", strings.Repeat("a", 3000))), manifestFor(5, 4))...),
			&wikiLimits{MaxZip: 1 << 20, MaxUnpacked: 4000, MaxFiles: 100, MaxFile: 5000}, "together pass"},
		{"overlapping entries", duplicateEntry(t, rawZip(t, append(goodWith(), manifestFor(3, 2))...)), nil, "overlaps"},
		{"too many files", rawZip(t, append(goodWith(plain("c.html", "x"), plain("d.html", "x")), manifestFor(5, 4))...),
			&wikiLimits{MaxZip: 1 << 20, MaxUnpacked: 1 << 20, MaxFiles: 4, MaxFile: 1 << 20}, "the limit of 4 files"},
		{"too big", good, &wikiLimits{MaxZip: 100, MaxUnpacked: 1 << 20, MaxFiles: 10, MaxFile: 1 << 20}, "the zip is over"},
		{"not UTF-8", rawZip(t, append(goodWith(plain("c.html", "\xff\xfe")), manifestFor(4, 3))...), nil, "UTF-8"},
		{"cut off", good[:len(good)-30], nil, "not a readable zip"},
		{"cut in the data", append(append([]byte{}, good[:40]...), good[len(good)-22:]...), nil, ""},
		{"not a zip", []byte("<html>not a zip at all</html>"), nil, "not a readable zip"},
		{"empty", rawZip(t), nil, "empty zip"},
		{"no index", rawZip(t, plain("a.html", "x"), manifestFor(2, 1)), nil, "no index.html"},
		{"no manifest", rawZip(t, goodWith()...), nil, "no manifest.json"},
		{"manifest not JSON", rawZip(t, append(goodWith(), plain("manifest.json", "kind: wiki"))...), nil, "not a JSON object"},
		{"manifest two values", rawZip(t, append(goodWith(), plain("manifest.json", `{"kind":"eqoa-wiki-gm"} {}`))...), nil, "more than one"},
		{"manifest wrong kind", rawZip(t, append(goodWith(), plain("manifest.json", `{"kind":"other","version":"1","files":3,"pages":2}`))...), nil, "kind must be"},
		{"manifest no version", rawZip(t, append(goodWith(), plain("manifest.json", `{"kind":"eqoa-wiki-gm","files":3,"pages":2}`))...), nil, "no version"},
		{"manifest files wrong", rawZip(t, append(goodWith(), manifestFor(2, 2))...), nil, "files says 2"},
		{"manifest pages wrong", rawZip(t, append(goodWith(), manifestFor(3, 5))...), nil, "pages says 5"},
		{"manifest list wrong", rawZip(t, append(goodWith(), plain("manifest.json",
			`{"kind":"eqoa-wiki-gm","version":"1","files":["index.html","x.html","manifest.json"],"pages":2}`))...), nil, "lacks"},
		{"manifest in a folder", rawZip(t, append(goodWith(), plain("w/manifest.json", `{}`))...), nil, "JSON file other than"},
	}
	for _, tc := range cases {
		l := lim
		if tc.lim != nil {
			l = *tc.lim
		}
		err := checkBytes(t, tc.zip, l)
		if err == nil {
			t.Errorf("%s: passed", tc.name)
			continue
		}
		var rf *wikiRefusal
		if !asRefusal(err, &rf) {
			t.Errorf("%s: not a refusal: %v", tc.name, err)
			continue
		}
		if !strings.Contains(rf.public, tc.want) {
			t.Errorf("%s: %q, want %q", tc.name, rf.public, tc.want)
		}
		if strings.Contains(rf.audit, `"`) && strings.Contains(rf.audit, ".html") {
			t.Errorf("%s: the audit words name a file: %q", tc.name, rf.audit)
		}
	}
}

func asRefusal(err error, rf **wikiRefusal) bool {
	r, ok := err.(*wikiRefusal)
	if ok {
		*rf = r
	}
	return ok
}

// A directory claiming millions of entries is refused from its end record,
// before it is read.
func TestAHugeDirectoryIsRefusedUnread(t *testing.T) {
	good := rawZip(t, append(goodWith(), manifestFor(3, 2))...)
	b := append([]byte{}, good...)
	eocd := bytes.LastIndex(b, []byte{0x50, 0x4b, 0x05, 0x06})
	binary.LittleEndian.PutUint16(b[eocd+8:], 0xFFFE)
	binary.LittleEndian.PutUint16(b[eocd+10:], 0xFFFE)
	lim := defaultWikiLimits
	lim.MaxFiles = 1000
	if err := checkBytes(t, b, lim); err == nil {
		t.Fatal("a directory whose count is wrong passed")
	}
}

// The end record's 16-bit count is not believed: a directory of more entries
// than the limit whose end record says few (the count mod 65536, as
// archive/zip checks it) is refused by walking the directory, before
// archive/zip reads a header of it.
func TestADirectoryLongerThanItsCountIsRefused(t *testing.T) {
	var entries []func(*zip.Writer)
	for i := 0; i < 70; i++ {
		entries = append(entries, plain(fmt.Sprintf("p%d.html", i), "x"))
	}
	b := rawZip(t, entries...)
	eocd := bytes.LastIndex(b, []byte{0x50, 0x4b, 0x05, 0x06})
	binary.LittleEndian.PutUint16(b[eocd+8:], 3)
	binary.LittleEndian.PutUint16(b[eocd+10:], 3)
	lim := defaultWikiLimits
	lim.MaxFiles = 10
	if err := checkBytes(t, b, lim); err == nil || !strings.Contains(err.Error(), "the limit of 10 files") {
		t.Fatalf("a directory longer than its count: %v", err)
	}
	n, err := zipEntryCount(bytes.NewReader(b), int64(len(b)), 1000)
	if err != nil || n != 70 {
		t.Fatalf("the walk counted %d, %v", n, err)
	}
	// a directory too long to hold no more than the limit is refused from its size alone
	if n, _ := zipEntryCount(bytes.NewReader(b), int64(len(b)), 2); n <= 2 {
		t.Fatalf("a long directory under a limit of 2: %d", n)
	}
	// a broken directory entry
	cdOff := int(binary.LittleEndian.Uint32(b[eocd+16:]))
	bad := append([]byte{}, b...)
	second := cdOff + 4 + bytes.Index(bad[cdOff+4:], []byte{0x50, 0x4b, 0x01, 0x02})
	copy(bad[second:], []byte{0, 0, 0, 0})
	if _, err := zipEntryCount(bytes.NewReader(bad), int64(len(bad)), 1000); err == nil {
		t.Fatal("a broken directory entry was walked")
	}
}
