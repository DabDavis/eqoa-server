package gmweb

import (
	"archive/zip"
	"bufio"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"
	"syscall"
	"time"
)

// The wiki's versions on disk, in gm.wiki.dir (mode 700, the server's user
// alone): each checked zip as zips/<its SHA-256>.zip, read straight from (never
// unpacked); state.json naming them and which is current, replaced in one
// rename; tmp/ the uploads in progress (emptied at a start); pagelog/ the page
// log. The current version is switched in one step after every check has
// passed, so a failed or cut-off upload leaves the old one serving, and a
// request already reading the old one finishes on it.

// wikiVersion is one stored version, as state.json keeps it and the panel
// shows it (its text fields are the manifest's, shown as plain text).
type wikiVersion struct {
	SHA256      string `json:"sha256"`
	Size        int64  `json:"size"`
	Files       int    `json:"files"`
	Pages       int    `json:"pages"`
	Unpacked    int64  `json:"unpacked"`
	Version     string `json:"version"`
	RulesBuild  string `json:"rulesBuild"`
	Data        string `json:"data"`
	UploadedBy  string `json:"uploadedBy"`
	Via         string `json:"via"`
	UploadedAt  string `json:"uploadedAt"`
	IP          string `json:"-"` // the audit log keeps it; never shown or stored here
	MadeCurrent string `json:"madeCurrent"`
}

type wikiState struct {
	Current  string         `json:"current"`
	Versions []*wikiVersion `json:"versions"`
	// OpenToGMs: every GM reads it. False (a new install's): only the
	// accounts in ClosedReaders (none at first, admins included: on a server
	// whose every GM is an admin, "admins" would be everyone), so a first
	// version is checked by one test session before the GMs see it.
	OpenToGMs     bool  `json:"openToGMs"`
	ClosedReaders []int `json:"closedReaders,omitempty"`
}

// wikiLive is the version being served: its zip open, its files by name.
type wikiLive struct {
	meta   *wikiVersion
	mu     sync.RWMutex
	closed bool
	f      *os.File
	files  map[string]*zip.File
}

var shaRE = regexp.MustCompile(`^[0-9a-f]{64}$`)

func (ws *wikiSite) zipPath(sha string) string {
	return filepath.Join(ws.dir, "zips", sha+".zip")
}

// openWikiLive opens a stored zip for serving.
func openWikiLive(path string, meta *wikiVersion) (*wikiLive, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	st, err := f.Stat()
	if err != nil {
		f.Close()
		return nil, err
	}
	zr, err := zip.NewReader(f, st.Size())
	if err != nil {
		f.Close()
		return nil, err
	}
	l := &wikiLive{meta: meta, f: f, files: make(map[string]*zip.File, len(zr.File))}
	for _, zf := range zr.File {
		l.files[zf.Name] = zf
	}
	return l, nil
}

// retire closes a replaced version once the requests reading it are done.
func (l *wikiLive) retire() {
	go func() {
		l.mu.Lock()
		defer l.mu.Unlock()
		l.closed = true
		l.f.Close()
	}()
}

// serve writes one file: ok false when the version has none; retry when it
// was closed before the read began.
func (l *wikiLive) serve(w http.ResponseWriter, r *http.Request, name, ctype string) (ok, retry bool) {
	l.mu.RLock()
	defer l.mu.RUnlock()
	if l.closed {
		return false, true
	}
	zf := l.files[name]
	if zf == nil {
		return false, false
	}
	rc, err := zf.Open()
	if err != nil {
		log.Printf("GM wiki: a file of version %s cannot be read: %v", l.meta.SHA256[:12], err)
		wikiText(w, http.StatusInternalServerError, "internal error")
		return true, false
	}
	defer rc.Close()
	w.Header().Set("Content-Type", ctype)
	w.Header().Set("Content-Length", fmt.Sprint(zf.UncompressedSize64))
	w.WriteHeader(http.StatusOK)
	if r.Method != http.MethodHead {
		io.Copy(w, rc)
	}
	return true, false
}

// writeWikiState replaces state.json in one rename.
func (ws *wikiSite) writeState(st wikiState) error {
	b, err := json.MarshalIndent(st, "", "  ")
	if err != nil {
		return err
	}
	tmp, err := os.CreateTemp(ws.dir, "state-*.json")
	if err != nil {
		return err
	}
	if _, err := tmp.Write(b); err != nil {
		tmp.Close()
		os.Remove(tmp.Name())
		return err
	}
	if err := tmp.Sync(); err != nil {
		tmp.Close()
		os.Remove(tmp.Name())
		return err
	}
	tmp.Close()
	if err := os.Rename(tmp.Name(), filepath.Join(ws.dir, "state.json")); err != nil {
		os.Remove(tmp.Name())
		return err
	}
	syncDir(ws.dir)
	return nil
}

func syncDir(dir string) {
	if d, err := os.Open(dir); err == nil {
		d.Sync()
		d.Close()
	}
}

// loadWikiState reads state.json at a start, drops what an interrupted
// upload left, and opens the current version after checking its SHA-256.
func (s *Server) loadWikiState() error {
	ws := s.wiki
	tmps, _ := filepath.Glob(filepath.Join(ws.dir, "tmp", "*"))
	for _, t := range tmps {
		os.Remove(t)
	}
	stray, _ := filepath.Glob(filepath.Join(ws.dir, "state-*.json"))
	for _, t := range stray {
		os.Remove(t)
	}
	b, err := os.ReadFile(filepath.Join(ws.dir, "state.json"))
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("gm.wiki: %w", err)
	}
	var st wikiState
	if err := json.Unmarshal(b, &st); err != nil {
		return fmt.Errorf("gm.wiki: state.json: %w", err)
	}
	var keep []*wikiVersion
	known := map[string]bool{}
	for _, v := range st.Versions {
		if v != nil && shaRE.MatchString(v.SHA256) && !known[v.SHA256] {
			keep = append(keep, v)
			known[v.SHA256] = true
		}
	}
	st.Versions = keep
	// a zip no version names (an install cut off between its rename and the
	// state's) is dropped
	zips, _ := filepath.Glob(filepath.Join(ws.dir, "zips", "*.zip"))
	for _, z := range zips {
		if !known[strings.TrimSuffix(filepath.Base(z), ".zip")] {
			os.Remove(z)
		}
	}
	ws.state = st
	if st.Current == "" {
		return nil
	}
	meta := st.find(st.Current)
	if meta == nil {
		log.Printf("GM wiki: state.json names a current version it does not list; none served")
		return nil
	}
	sum, size, err := fileSHA256(ws.zipPath(meta.SHA256))
	if err != nil || sum != meta.SHA256 || size != meta.Size {
		log.Printf("GM wiki: the current version's zip is missing or changed (%v); none served until one is installed", err)
		return nil
	}
	l, err := openWikiLive(ws.zipPath(meta.SHA256), meta)
	if err != nil {
		log.Printf("GM wiki: the current version cannot be opened: %v", err)
		return nil
	}
	ws.cur.Store(l)
	return nil
}

func (st *wikiState) find(sha string) *wikiVersion {
	for _, v := range st.Versions {
		if v.SHA256 == sha {
			return v
		}
	}
	return nil
}

func fileSHA256(path string) (string, int64, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", 0, err
	}
	defer f.Close()
	h := sha256.New()
	n, err := io.Copy(h, f)
	if err != nil {
		return "", 0, err
	}
	return hex.EncodeToString(h.Sum(nil)), n, nil
}

// diskFree is the space an unprivileged writer has left where dir is.
func diskFree(dir string) (int64, error) {
	var st syscall.Statfs_t
	if err := syscall.Statfs(dir, &st); err != nil {
		return 0, err
	}
	return int64(st.Bavail) * int64(st.Bsize), nil
}

// installWiki makes a checked zip (at tmp, still in tmp/; "" for one
// already stored, a rollback) the current
// version: kept as zips/<sha>.zip, state.json naming it current, then
// served. Old versions past the kept count are deleted (never the current);
// their SHA-256s are returned for the audit log.
func (s *Server) installWiki(tmp string, meta *wikiVersion) (pruned []*wikiVersion, err error) {
	ws := s.wiki
	dst := ws.zipPath(meta.SHA256)
	fresh := false
	if _, err := os.Stat(dst); errors.Is(err, os.ErrNotExist) {
		if err := os.Rename(tmp, dst); err != nil {
			return nil, err
		}
		syncDir(filepath.Dir(dst))
		fresh = true
	} else if tmp != "" && tmp != dst {
		os.Remove(tmp) // the same bytes are kept already
	}
	l, err := openWikiLive(dst, meta)
	if err != nil {
		if fresh {
			os.Remove(dst)
		}
		return nil, err
	}
	ws.stateMu.Lock()
	next := wikiState{Current: meta.SHA256, OpenToGMs: ws.state.OpenToGMs, ClosedReaders: ws.state.ClosedReaders}
	for _, v := range ws.state.Versions {
		if v.SHA256 != meta.SHA256 {
			next.Versions = append(next.Versions, v)
		}
	}
	if old := ws.state.find(meta.SHA256); old != nil && !fresh {
		// the same zip again: its first upload's record stands, made current now
		cp := *old
		cp.MadeCurrent = meta.MadeCurrent
		meta = &cp
		l.meta = meta
	}
	next.Versions = append([]*wikiVersion{meta}, next.Versions...)
	// most recently current first; past the kept count, the oldest go
	sort.SliceStable(next.Versions, func(i, j int) bool { return next.Versions[i].MadeCurrent > next.Versions[j].MadeCurrent })
	for len(next.Versions) > ws.keep {
		last := next.Versions[len(next.Versions)-1]
		if last.SHA256 == next.Current {
			break
		}
		pruned = append(pruned, last)
		next.Versions = next.Versions[:len(next.Versions)-1]
	}
	if err := ws.writeState(next); err != nil {
		ws.stateMu.Unlock()
		l.f.Close()
		if fresh {
			os.Remove(dst)
		}
		return nil, fmt.Errorf("the version could not be recorded (the old one stays): %w", err)
	}
	ws.state = next
	ws.stateMu.Unlock()
	if old := ws.cur.Swap(l); old != nil {
		old.retire()
	}
	for _, p := range pruned {
		os.Remove(ws.zipPath(p.SHA256))
	}
	return pruned, nil
}

// pageLog is the wiki's page log: one JSON line a page opened (who, when,
// which page of which version), a file a day, kept days days, the server's
// user alone reading it. Never in the database: a line a page would fill the
// audit log and take the game's database connection.
type pageLog struct {
	mu   sync.Mutex
	dir  string
	days int
	day  string
	f    *os.File
}

type pageLine struct {
	T       string `json:"t"`
	Account int    `json:"account"`
	User    string `json:"user"`
	Page    string `json:"page"`
	Version string `json:"version"`
	SHA256  string `json:"sha256"`
}

func (p *pageLog) write(t time.Time, account int, user, page, version, sha string) {
	b, _ := json.Marshal(pageLine{T: stamp(t), Account: account, User: user, Page: page, Version: version, SHA256: sha})
	p.mu.Lock()
	defer p.mu.Unlock()
	day := t.UTC().Format("2006-01-02")
	if p.f == nil || p.day != day {
		if p.f != nil {
			p.f.Close()
		}
		f, err := os.OpenFile(filepath.Join(p.dir, "pages-"+day+".log"), os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
		if err != nil {
			log.Printf("GM wiki: page log: %v", err)
			p.f = nil
			return
		}
		p.f, p.day = f, day
		p.pruneLocked(t)
	}
	p.f.Write(append(b, '\n'))
}

// pruneLocked deletes the days past the kept ones.
func (p *pageLog) pruneLocked(t time.Time) {
	cut := t.UTC().AddDate(0, 0, -p.days).Format("2006-01-02")
	files, _ := filepath.Glob(filepath.Join(p.dir, "pages-*.log"))
	for _, f := range files {
		day := strings.TrimSuffix(strings.TrimPrefix(filepath.Base(f), "pages-"), ".log")
		if day < cut {
			os.Remove(f)
		}
	}
}

func (p *pageLog) close() {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.f != nil {
		p.f.Close()
		p.f = nil
	}
}

// counts is pages opened per day per account, the last days days.
func (p *pageLog) counts(days int) (map[string]map[string]int, error) {
	out := map[string]map[string]int{}
	cut := time.Now().UTC().AddDate(0, 0, -days).Format("2006-01-02")
	files, err := filepath.Glob(filepath.Join(p.dir, "pages-*.log"))
	if err != nil {
		return nil, err
	}
	for _, path := range files {
		day := strings.TrimSuffix(strings.TrimPrefix(filepath.Base(path), "pages-"), ".log")
		if day <= cut {
			continue
		}
		f, err := os.Open(path)
		if err != nil {
			continue
		}
		sc := bufio.NewScanner(f)
		sc.Buffer(make([]byte, 64<<10), 1<<20)
		for sc.Scan() {
			var l pageLine
			if json.Unmarshal(sc.Bytes(), &l) != nil {
				continue
			}
			who := fmt.Sprintf("%s (#%d)", l.User, l.Account)
			if out[day] == nil {
				out[day] = map[string]int{}
			}
			out[day][who]++
		}
		f.Close()
	}
	return out, nil
}
