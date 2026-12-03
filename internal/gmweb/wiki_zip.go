package gmweb

import (
	"archive/zip"
	"bufio"
	"bytes"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"regexp"
	"sort"
	"strings"
	"unicode"
	"unicode/utf8"
)

// The checks every wiki zip passes before it is kept (wiki_store.go): an
// upload's, a rollback's and a stored version's at a restart alike. Nothing in
// a zip is ever run or interpreted: its files are served as they are, each
// with the type its name's extension gives, and its manifest is read for a
// few fields shown as plain text.

// wikiLimits are the sizes a zip may reach; every one is counted as the bytes
// are read, never taken from what the zip says of itself.
type wikiLimits struct {
	MaxZip      int64 // the zip itself
	MaxUnpacked int64 // every file unpacked, together
	MaxFiles    int   // entries
	MaxFile     int64 // one file unpacked
}

var defaultWikiLimits = wikiLimits{
	MaxZip:      200 << 20,
	MaxUnpacked: 800 << 20,
	MaxFiles:    150000,
	MaxFile:     5 << 20,
}

// wikiManifestKind is what a wiki zip's manifest.json must say it is.
const wikiManifestKind = "eqoa-wiki-gm"

// wikiNameRE is every name a wiki file may have: lowercase words parted by
// hyphens, in folders of the same, ending in one of the four kinds served.
var wikiNameRE = regexp.MustCompile(`^(?:[a-z0-9-]+/)*[a-z0-9-]+\.(?:html|css|js|json)$`)

// wikiRefusal is a zip refused: public is told to the uploader and may name
// the file; audit is what the audit log and the server's log keep, which
// names no file of the wiki (only its place in the zip).
type wikiRefusal struct {
	public string
	audit  string
}

func (e *wikiRefusal) Error() string { return e.public }

// refuse is a refusal about the entry at index i (name may be "").
func refuseEntry(i int, name, why string) *wikiRefusal {
	return &wikiRefusal{
		public: fmt.Sprintf("entry %d %q: %s", i+1, clip(name, 200), why),
		audit:  fmt.Sprintf("entry %d: %s", i+1, why),
	}
}

func refuseZip(why string) *wikiRefusal { return &wikiRefusal{public: why, audit: why} }

// wikiSummary is what a checked zip is.
type wikiSummary struct {
	Files      int    `json:"files"`
	Pages      int    `json:"pages"`
	Unpacked   int64  `json:"unpacked"`
	Version    string `json:"version"`
	RulesBuild string `json:"rulesBuild"`
	Data       string `json:"data"` // the manifest's data, as compact JSON text
}

// wikiNameProblem is what is wrong with a name, or "".
func wikiNameProblem(name string) string {
	switch {
	case name == "":
		return "an empty name"
	case !utf8.ValidString(name):
		return "a name that is not UTF-8"
	case strings.IndexFunc(name, unicode.IsControl) >= 0:
		return "a control character in the name"
	case strings.Contains(name, `\`):
		return "a backslash in the name"
	case strings.HasPrefix(name, "/"):
		return "an absolute path"
	case len(name) >= 2 && name[1] == ':':
		return "a drive name"
	case strings.HasSuffix(name, "/"):
		return "a folder entry (only files may be in the zip)"
	}
	for _, part := range strings.Split(name, "/") {
		if part == ".." || part == "." || part == "" {
			return "a path that leaves its folder or has an empty part"
		}
	}
	if len(name) > 1024 {
		return "a name over 1024 bytes"
	}
	if !wikiNameRE.MatchString(name) {
		return "a name or file type that is not allowed (lowercase letters, digits and hyphens; .html, .css, .js, or the top manifest.json)"
	}
	if strings.HasSuffix(name, ".json") && name != "manifest.json" {
		return "a JSON file other than the top-level manifest.json"
	}
	return ""
}

// zipDirectory finds the central directory from the zip's end record (its
// zip64 one too): where it starts and how long it is.
func zipDirectory(f io.ReaderAt, size int64) (off, length int64, err error) {
	const eocdLen = 22
	if size < eocdLen {
		return 0, 0, errors.New("too short to be a zip")
	}
	tail := int64(eocdLen + 65535)
	if tail > size {
		tail = size
	}
	buf := make([]byte, tail)
	if _, err := f.ReadAt(buf, size-tail); err != nil && err != io.EOF {
		return 0, 0, err
	}
	pos := -1
	for i := len(buf) - eocdLen; i >= 0; i-- {
		if binary.LittleEndian.Uint32(buf[i:]) == 0x06054b50 {
			if int(binary.LittleEndian.Uint16(buf[i+20:]))+i+eocdLen <= len(buf) {
				pos = i
				break
			}
		}
	}
	if pos < 0 {
		return 0, 0, errors.New("no end-of-directory record (a broken or cut-off zip)")
	}
	length = int64(binary.LittleEndian.Uint32(buf[pos+12:]))
	off = int64(binary.LittleEndian.Uint32(buf[pos+16:]))
	if binary.LittleEndian.Uint16(buf[pos+10:]) == 0xFFFF || length == 0xFFFFFFFF || off == 0xFFFFFFFF {
		// zip64: the locator sits just before the end record
		at := size - tail + int64(pos) - 20
		if at >= 0 {
			loc := make([]byte, 20)
			if _, err := f.ReadAt(loc, at); err != nil {
				return 0, 0, err
			}
			if binary.LittleEndian.Uint32(loc) == 0x07064b50 {
				roff := int64(binary.LittleEndian.Uint64(loc[8:]))
				if roff < 0 || roff+56 > size {
					return 0, 0, errors.New("a zip64 record out of the file")
				}
				rec := make([]byte, 56)
				if _, err := f.ReadAt(rec, roff); err != nil {
					return 0, 0, err
				}
				if binary.LittleEndian.Uint32(rec) != 0x06064b50 {
					return 0, 0, errors.New("a broken zip64 record")
				}
				length = int64(binary.LittleEndian.Uint64(rec[40:]))
				off = int64(binary.LittleEndian.Uint64(rec[48:]))
			}
		}
	}
	if off < 0 || length < 0 || off > size || length > size-off {
		return 0, 0, errors.New("its directory lies outside the file")
	}
	return off, length, nil
}

// zipEntryCount counts the central directory's entries by walking them, up
// to max+1, before archive/zip reads it: the end record's count is a 16-bit
// number a zip may set to anything, and archive/zip reads every header it
// finds, so a directory of millions of tiny entries must be refused unread.
func zipEntryCount(f io.ReaderAt, size int64, max int) (int, error) {
	off, length, err := zipDirectory(f, size)
	if err != nil {
		return 0, err
	}
	if length/46 > int64(max) { // a header is 46 bytes at least
		return max + 1, nil
	}
	r := bufio.NewReaderSize(io.NewSectionReader(f, off, length), 64<<10)
	var h [46]byte
	n := 0
	for {
		if _, err := io.ReadFull(r, h[:]); err == io.EOF {
			return n, nil
		} else if err != nil {
			return 0, errors.New("a cut-off directory entry")
		}
		if binary.LittleEndian.Uint32(h[:]) != 0x02014b50 {
			return 0, errors.New("a broken directory entry")
		}
		n++
		if n > max {
			return n, nil
		}
		skip := int64(binary.LittleEndian.Uint16(h[28:])) + int64(binary.LittleEndian.Uint16(h[30:])) + int64(binary.LittleEndian.Uint16(h[32:]))
		if _, err := r.Discard(int(skip)); err != nil {
			return 0, errors.New("a cut-off directory entry")
		}
	}
}

// checkWikiZip checks the zip at path in full: every check of the wiki's
// rules, every file read to its end against its CRC.
func checkWikiZip(path string, lim wikiLimits) (*wikiSummary, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		return nil, err
	}
	if st.Size() > lim.MaxZip {
		return nil, refuseZip(fmt.Sprintf("the zip is over %s", humanBytes(lim.MaxZip)))
	}
	n, err := zipEntryCount(f, st.Size(), lim.MaxFiles)
	if err != nil {
		return nil, refuseZip("not a readable zip: " + err.Error())
	}
	if n > lim.MaxFiles {
		return nil, refuseZip(fmt.Sprintf("more entries than the limit of %d files", lim.MaxFiles))
	}
	zr, err := zip.NewReader(f, st.Size())
	if err != nil {
		return nil, refuseZip("not a readable zip: " + err.Error())
	}
	if len(zr.File) > lim.MaxFiles {
		return nil, refuseZip(fmt.Sprintf("%d entries: over the limit of %d files", len(zr.File), lim.MaxFiles))
	}
	if len(zr.File) == 0 {
		return nil, refuseZip("an empty zip")
	}

	// the directory first: names, kinds, methods, no two entries' data shared
	type span struct {
		i          int
		start, end int64
	}
	spans := make([]span, 0, len(zr.File))
	seen := make(map[string]int, len(zr.File))
	sum := &wikiSummary{}
	hasIndex := false
	for i, zf := range zr.File {
		if why := wikiNameProblem(zf.Name); why != "" {
			return nil, refuseEntry(i, zf.Name, why)
		}
		low := strings.ToLower(zf.Name)
		if j, dup := seen[low]; dup {
			return nil, refuseEntry(i, zf.Name, fmt.Sprintf("the same name as entry %d (names may not repeat, in any case)", j+1))
		}
		seen[low] = i
		if zf.Flags&0x1 != 0 || zf.Flags&0x40 != 0 {
			return nil, refuseEntry(i, zf.Name, "an encrypted file")
		}
		if zf.Method != zip.Store && zf.Method != zip.Deflate {
			return nil, refuseEntry(i, zf.Name, fmt.Sprintf("compression method %d (only store and deflate)", zf.Method))
		}
		if m := zf.Mode(); !m.IsRegular() {
			return nil, refuseEntry(i, zf.Name, fmt.Sprintf("not a regular file (%v): links, folders and special files are refused", m.Type()))
		}
		if zf.CreatorVersion>>8 == 3 { // unix: the file type bits, whatever Mode made of them
			if t := (zf.ExternalAttrs >> 16) & 0xF000; t != 0 && t != 0x8000 {
				return nil, refuseEntry(i, zf.Name, "not a regular file: links and special files are refused")
			}
		}
		off, err := zf.DataOffset()
		if err != nil {
			return nil, refuseEntry(i, zf.Name, "a broken entry: "+err.Error())
		}
		if off < 0 || int64(zf.CompressedSize64) < 0 || off+int64(zf.CompressedSize64) > st.Size() {
			return nil, refuseEntry(i, zf.Name, "its data runs past the end of the zip (cut off)")
		}
		spans = append(spans, span{i, off, off + int64(zf.CompressedSize64)})
		if zf.Name == "index.html" {
			hasIndex = true
		}
		if strings.HasSuffix(zf.Name, ".html") {
			sum.Pages++
		}
	}
	sort.Slice(spans, func(a, b int) bool { return spans[a].start < spans[b].start })
	for k := 1; k < len(spans); k++ {
		if spans[k].start < spans[k-1].end {
			i := spans[k].i
			return nil, refuseEntry(i, zr.File[i].Name, "its data overlaps another entry's (a zip bomb's trick)")
		}
	}
	if !hasIndex {
		return nil, refuseZip("no index.html at the top of the zip")
	}
	if _, ok := seen["manifest.json"]; !ok {
		return nil, refuseZip("no manifest.json at the top of the zip")
	}

	// then every file, read to its end: the real bytes counted, the CRC checked
	var w bytes.Buffer
	var manifest []byte
	for i, zf := range zr.File {
		rc, err := zf.Open()
		if err != nil {
			return nil, refuseEntry(i, zf.Name, "cannot be read: "+err.Error())
		}
		w.Reset()
		_, err = io.Copy(&w, &io.LimitedReader{R: rc, N: lim.MaxFile + 1})
		rc.Close()
		data := w.Bytes()
		if int64(len(data)) > lim.MaxFile {
			return nil, refuseEntry(i, zf.Name, fmt.Sprintf("over %s unpacked", humanBytes(lim.MaxFile)))
		}
		if err != nil {
			why := err.Error()
			if errors.Is(err, zip.ErrChecksum) {
				why = "its CRC does not match (a damaged file)"
			} else if errors.Is(err, zip.ErrFormat) || errors.Is(err, io.ErrUnexpectedEOF) {
				why = "broken or cut off, or not the size the zip lists"
			}
			return nil, refuseEntry(i, zf.Name, why)
		}
		sum.Unpacked += int64(len(data))
		if sum.Unpacked > lim.MaxUnpacked {
			return nil, refuseEntry(i, zf.Name, fmt.Sprintf("the files together pass %s unpacked", humanBytes(lim.MaxUnpacked)))
		}
		if !utf8.Valid(data) {
			return nil, refuseEntry(i, zf.Name, "not valid UTF-8 text")
		}
		if zf.Name == "manifest.json" {
			manifest = append([]byte(nil), data...)
		}
		sum.Files++
	}
	if err := sum.readManifest(manifest, seen); err != nil {
		return nil, err
	}
	return sum, nil
}

// readManifest checks the manifest against the zip and takes the fields the
// panel shows. files and pages may be counts or lists.
func (sum *wikiSummary) readManifest(raw []byte, names map[string]int) error {
	bad := func(why string) error { return refuseZip("manifest.json: " + why) }
	var m map[string]json.RawMessage
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	if err := dec.Decode(&m); err != nil || m == nil {
		return bad("not a JSON object")
	}
	if _, err := dec.Token(); err != io.EOF {
		return bad("more than one JSON value")
	}
	str := func(key string) (string, bool) {
		var v string
		if json.Unmarshal(m[key], &v) != nil {
			return "", false
		}
		return v, true
	}
	if k, ok := str("kind"); !ok || k != wikiManifestKind {
		return bad(fmt.Sprintf("kind must be %q", wikiManifestKind))
	}
	v, ok := str("version")
	if !ok || strings.TrimSpace(v) == "" {
		return bad("no version")
	}
	sum.Version = cleanName(v, 64)
	if rb, ok := str("rules_build"); ok {
		sum.RulesBuild = cleanName(rb, 64)
	}
	if d, ok := m["data"]; ok {
		var c bytes.Buffer
		if json.Compact(&c, d) == nil {
			sum.Data = cleanName(c.String(), 600)
		}
	}
	count := func(key string, want int, isName func(string) bool) error {
		rawv, ok := m[key]
		if !ok {
			return bad("no " + key)
		}
		var n json.Number
		if json.Unmarshal(rawv, &n) == nil {
			got, err := n.Int64()
			if err != nil || got != int64(want) {
				return bad(fmt.Sprintf("%s says %s, the zip has %d", key, n, want))
			}
			return nil
		}
		var list []json.RawMessage
		if json.Unmarshal(rawv, &list) != nil {
			return bad(key + " is neither a count nor a list")
		}
		if len(list) != want {
			return bad(fmt.Sprintf("%s lists %d, the zip has %d", key, len(list), want))
		}
		for _, e := range list {
			var name string
			if json.Unmarshal(e, &name) == nil {
				if _, in := names[strings.ToLower(name)]; !in || !isName(name) {
					return bad(key + " lists a file the zip lacks")
				}
			}
		}
		return nil
	}
	if err := count("files", sum.Files, func(string) bool { return true }); err != nil {
		return err
	}
	return count("pages", sum.Pages, func(n string) bool { return strings.HasSuffix(n, ".html") })
}
