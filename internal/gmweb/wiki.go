package gmweb

import (
	"crypto/subtle"
	_ "embed"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"runtime/debug"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

// The GM wiki: a private set of plain pages (HTML, CSS, scripts) for GMs only,
// kept as a checked zip (wiki_zip.go, wiki_store.go) and served by a listener
// of its own on a host name of its own (gm.wiki.public_url), which serves
// nothing but the wiki: no panel page, no API, no MCP, no OAuth, no upload.
// A page of the wiki can then never act in the panel as the GM reading it:
// the panel's cookie is a __Host- one of the panel's host, its answers carry
// no CORS headers, every change needs the session's CSRF token, and a request
// a page of another origin makes with it is refused (authenticate: Origin,
// Sec-Fetch-Site).
//
// HOW A GM GETS IN: the panel's Wiki button (POST api/wiki/open: a browser
// session, a GM or admin now, signed in with an authenticator code) makes a
// random code that works once, for a minute, kept only as its hash and tied to
// that panel session. The new tab opens the wiki host's /_gm/enter with the
// code in the address's fragment (never sent to a server, so never in a proxy's
// log); its script POSTs the code to /_gm/claim and is answered with the wiki
// host's own cookie (__Host-, Secure, HttpOnly, SameSite=Strict, Path=/),
// tied to the same panel session, and moves to the wiki's index.
//
// EVERY REQUEST to the wiki host is checked again: the cookie's panel session
// alive (signing out ends it), the account a GM or admin now and not banned,
// the session signed in with an authenticator code that the account still has.
// Anyone else gets the same 401 or 403 whatever the address, a file that
// exists or not. Wiki requests are not counted against the panel's per-account
// request limit; each page opened is written to the page log (its own file,
// kept gm.wiki.page_log_days), which admins read as counts per GM per day.

const (
	wikiCodeTTL    = time.Minute
	wikiMaxCodes   = 1000
	wikiMaxSess    = 2000
	wikiCodePrefix = "wc_"
	wikiGMPrefix   = "/_gm/" // the handoff's own paths: no wiki name has an underscore
)

// wikiCSP is every wiki answer's policy: the wiki's own scripts and styles,
// data: images, nothing fetched, framed, posted or based elsewhere.
const wikiCSP = "default-src 'none'; script-src 'self'; style-src 'self'; img-src data:; frame-ancestors 'none'; base-uri 'none'; form-action 'none'"

// wikiEnterCSP is the handoff page's: its own script, which posts the code
// to its own host.
const wikiEnterCSP = "default-src 'none'; script-src 'self'; connect-src 'self'; frame-ancestors 'none'; base-uri 'none'; form-action 'none'"

// wikiSite is the wiki's state.
type wikiSite struct {
	origin  *url.URL
	dir     string
	lim     wikiLimits
	keep    int
	minFree int64
	timeout time.Duration
	// freeSpace is the space left where the uploads are written (a test's
	// full disk replaces it)
	freeSpace func(dir string) (int64, error)

	// the versions (wiki_store.go): state is the file's picture, under
	// stateMu; cur the version served, swapped in one step
	stateMu sync.Mutex
	state   wikiState
	cur     atomic.Pointer[wikiLive]
	// one upload or rollback at a time
	upMu sync.Mutex

	// the handoff codes and the wiki host's sessions, by their hashes
	hmu   sync.Mutex
	codes map[string]*wikiCode
	sess  map[string]*wikiSess

	// wrong upload keys and wrong codes, per address; the wrong keys not yet
	// in the audit log (under hmu)
	badKeys, badCodes *bucketLimiter
	wrongKeys         map[string]*wrongKeys

	plog *pageLog
	srv  *http.Server
}

type wikiCode struct {
	panelToken string
	accountID  int
	expires    time.Time
}

type wikiSess struct {
	panelToken string
	accountID  int
	created    time.Time
}

// initWiki readies the wiki when gm.wiki is on: its private folder, the
// version a restart left current, the page log.
func (s *Server) initWiki() error {
	c := s.cfg.Wiki
	if !c.Enabled {
		return nil
	}
	if c.Port == 0 || c.PublicURL == "" || c.Dir == "" {
		return errors.New("gm.wiki: enabled needs port, public_url and dir")
	}
	if c.Port == s.cfg.Port {
		return errors.New("gm.wiki.port must be a port of its own, not the panel's")
	}
	u, err := url.Parse(strings.TrimRight(c.PublicURL, "/"))
	if err != nil || (u.Scheme != "https" && u.Scheme != "http") || u.Host == "" || u.Path != "" || u.User != nil || u.RawQuery != "" {
		return fmt.Errorf("gm.wiki.public_url %q is not an origin (https://host, no path)", c.PublicURL)
	}
	if s.public != nil && strings.EqualFold(u.Host, s.public.Host) {
		return errors.New("gm.wiki.public_url must be a host name of its own, not the panel's")
	}
	dir, err := filepath.Abs(c.Dir)
	if err != nil {
		return err
	}
	if err := s.wikiDirAllowed(dir); err != nil {
		return err
	}
	w := &wikiSite{
		origin: u, dir: dir, lim: defaultWikiLimits, keep: max(5, c.KeepVersions),
		minFree: int64(c.MinFreeMB) << 20, timeout: c.UploadTimeout, freeSpace: diskFree,
		codes: map[string]*wikiCode{}, sess: map[string]*wikiSess{},
		badKeys: newBucketLimiter(10, 10), badCodes: newBucketLimiter(20, 20),
	}
	if c.MinFreeMB <= 0 {
		w.minFree = 1024 << 20
	}
	if w.timeout <= 0 {
		w.timeout = 15 * time.Minute
	}
	days := c.PageLogDays
	if days <= 0 {
		days = 90
	}
	for _, d := range []string{dir, filepath.Join(dir, "zips"), filepath.Join(dir, "tmp"), filepath.Join(dir, "pagelog")} {
		if err := os.MkdirAll(d, 0o700); err != nil {
			return fmt.Errorf("gm.wiki.dir: %w", err)
		}
		if err := os.Chmod(d, 0o700); err != nil {
			return fmt.Errorf("gm.wiki.dir: %w", err)
		}
	}
	w.plog = &pageLog{dir: filepath.Join(dir, "pagelog"), days: days}
	if _, err := s.d.DB.Exec(wikiSchema); err != nil {
		return err
	}
	s.wiki = w
	if err := s.loadWikiState(); err != nil {
		return err
	}
	return nil
}

// wikiDirAllowed refuses a wiki folder inside the backups (or the snapshots
// waiting there), the patch payloads or the worlds the server serves, or any
// git repository.
func (s *Server) wikiDirAllowed(dir string) error {
	inside := func(root string) bool {
		rel, err := filepath.Rel(root, dir)
		return err == nil && rel != ".." && !strings.HasPrefix(rel, "../")
	}
	type named struct{ what, path string }
	roots := []named{{"the backups", s.backupDir()}}
	base := []string{""}
	if s.d.Config.Server.DBPath != "" {
		base = append(base, filepath.Dir(s.d.Config.Server.DBPath))
	}
	for _, p := range []named{{"the patch payloads (patch.dir)", s.d.Config.Patch.Dir}, {"the served worlds (patch.worlds_dir)", s.d.Config.Patch.WorldsDir}} {
		if p.path == "" {
			continue
		}
		if filepath.IsAbs(p.path) {
			roots = append(roots, p)
			continue
		}
		for _, b := range base {
			roots = append(roots, named{p.what, filepath.Join(b, p.path)})
		}
	}
	for _, r := range roots {
		if abs, err := filepath.Abs(r.path); err == nil && inside(abs) {
			return fmt.Errorf("gm.wiki.dir %s is inside %s (%s): give it a private folder of its own", dir, r.what, abs)
		}
	}
	for d := dir; ; d = filepath.Dir(d) {
		if _, err := os.Lstat(filepath.Join(d, ".git")); err == nil {
			return fmt.Errorf("gm.wiki.dir %s is inside a git repository (%s): give it a private folder of its own", dir, d)
		}
		if filepath.Dir(d) == d {
			return nil
		}
	}
}

// startWiki listens on the wiki host's own port.
func (s *Server) startWiki() error {
	if s.wiki == nil {
		return nil
	}
	addr := net.JoinHostPort(s.cfg.Bind, fmt.Sprint(s.cfg.Wiki.Port))
	ln, err := net.Listen("tcp", addr)
	if err != nil {
		return fmt.Errorf("GM wiki: %w", err)
	}
	s.wiki.srv = s.newHTTPServer(s.WikiHandler())
	go func() {
		if err := s.wiki.srv.Serve(ln); err != nil && !errors.Is(err, http.ErrServerClosed) {
			log.Printf("GM wiki: %v", err)
		}
	}()
	cur := "no version installed"
	if l := s.wiki.cur.Load(); l != nil {
		cur = "version " + l.meta.Version + " (sha256 " + l.meta.SHA256[:12] + ")"
	}
	log.Printf("GM wiki on %s (%s): %s", s.wiki.origin, addr, cur)
	return nil
}

func (s *Server) stopWiki() {
	if s.wiki == nil {
		return
	}
	if s.wiki.srv != nil {
		s.wiki.srv.Close()
	}
	s.wiki.plog.close()
}

// wikiCookieName is the wiki host's cookie: a __Host- one on https.
func (s *Server) wikiCookieName() string {
	if s.wiki.origin.Scheme == "https" {
		return "__Host-eqoa_wiki"
	}
	return "eqoa_wiki"
}

// wikiHeaders are on every answer of the wiki host, an error's included.
func (s *Server) wikiHeaders(h http.Header) {
	h.Set("Cache-Control", "no-store, private")
	h.Set("Pragma", "no-cache")
	h.Set("X-Robots-Tag", "noindex, nofollow, noarchive")
	h.Set("Referrer-Policy", "no-referrer")
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("X-Frame-Options", "DENY")
	h.Set("Cross-Origin-Opener-Policy", "same-origin")
	h.Set("Cross-Origin-Resource-Policy", "same-origin")
	h.Set("Content-Security-Policy", wikiCSP)
	if s.wiki.origin.Scheme == "https" {
		h.Set("Strict-Transport-Security", "max-age=63072000")
	}
}

// wikiText answers a short plain text: a refusal, a missing page.
func wikiText(w http.ResponseWriter, status int, msg string) {
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	w.WriteHeader(status)
	io.WriteString(w, msg+"\n")
}

const (
	wikiNotSignedIn = "Not signed in. Open the wiki from the GM panel's Wiki page."
	wikiNotAllowed  = "This wiki is for GMs signed in to the GM panel with an authenticator code."
)

// WikiHandler is the wiki host's whole surface.
func (s *Server) WikiHandler() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		s.wikiHeaders(w.Header())
		defer func() {
			if v := recover(); v != nil {
				log.Printf("GM wiki: panic on %s: %v\n%s", r.Method, v, debug.Stack())
				wikiText(w, http.StatusInternalServerError, "internal error")
			}
		}()
		r.Body = http.MaxBytesReader(w, r.Body, 4<<10)
		switch r.URL.Path {
		case wikiGMPrefix + "enter":
			s.wikiEnterPage(w, r)
			return
		case wikiGMPrefix + "enter.js":
			s.wikiEnterScript(w, r)
			return
		case wikiGMPrefix + "claim":
			s.wikiClaim(w, r)
			return
		}
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			w.Header().Set("Allow", "GET, HEAD")
			wikiText(w, http.StatusMethodNotAllowed, "GET only")
			return
		}
		// a page of another origin (a same-site neighbour's included) makes
		// a GM's browser fetch nothing here: no page log line, no read
		if sfs := r.Header.Get("Sec-Fetch-Site"); sfs != "" && sfs != "same-origin" && sfs != "none" {
			wikiText(w, http.StatusForbidden, wikiNotAllowed)
			return
		}
		acc, status := s.wikiCheck(r)
		if status != 0 {
			msg := wikiNotSignedIn
			if status == http.StatusForbidden {
				msg = wikiNotAllowed
			}
			wikiText(w, status, msg)
			return
		}
		s.wikiServe(w, r, acc)
	})
}

// wikiCheck is every check of a wiki request: (the account, 0), or the
// refusal's status. Nothing about the address asked is looked at before it.
func (s *Server) wikiCheck(r *http.Request) (accountState, int) {
	c, err := r.Cookie(s.wikiCookieName())
	if err != nil || c.Value == "" || len(c.Value) > 200 {
		return accountState{}, http.StatusUnauthorized
	}
	key := hashToken(c.Value)
	ws := s.wiki
	ws.hmu.Lock()
	ses := ws.sess[key]
	ws.hmu.Unlock()
	if ses == nil {
		return accountState{}, http.StatusUnauthorized
	}
	drop := func(status int) (accountState, int) {
		ws.hmu.Lock()
		delete(ws.sess, key)
		ws.hmu.Unlock()
		return accountState{}, status
	}
	panel := s.sessions.get(ses.panelToken)
	if panel == nil || panel.AccountID != ses.accountID {
		return drop(http.StatusUnauthorized) // signed out, or the panel session ran out
	}
	acc, status := s.wikiReaderCheck(panel)
	if status != 0 {
		return drop(status)
	}
	return acc, 0
}

// wikiReaderCheck is whether a panel session may read the wiki now: a GM or
// admin (and not banned), signed in with an authenticator code the account
// still has. 0 or the refusal's status.
func (s *Server) wikiReaderCheck(panel *gmSession) (accountState, int) {
	acc, err := s.accountByID(panel.AccountID)
	if err != nil {
		return acc, http.StatusUnauthorized
	}
	if !s.isGM(acc) {
		return acc, http.StatusForbidden
	}
	s.wiki.stateMu.Lock()
	open := s.wiki.state.OpenToGMs || slices.Contains(s.wiki.state.ClosedReaders, acc.ID)
	s.wiki.stateMu.Unlock()
	if !open {
		return acc, http.StatusForbidden // not opened to the GMs yet: its test readers alone
	}
	if !s.mfaCurrent(panel) {
		return acc, http.StatusForbidden
	}
	return acc, 0
}

// mfaCurrent is whether a session signed in with (or enrolled) the
// authenticator the account has NOW: an authenticator removed, however (the
// page, admin SQL, a tool), and enrolled again elsewhere does not carry an
// old session's sign-in over. A session read back after a restart, whose
// enrolment is not known, holds only an enrolment older than itself.
func (s *Server) mfaCurrent(panel *gmSession) bool {
	enabled := s.totpEnrolment(panel.AccountID)
	if enabled == "" {
		return false
	}
	s.sessions.mu.Lock()
	mfa, enrol, created := panel.MFA, panel.mfaEnrol, panel.Created
	s.sessions.mu.Unlock()
	if !mfa {
		return false
	}
	if enrol != "" {
		return enrol == enabled
	}
	t := parseStamp(enabled)
	return !t.IsZero() && !t.After(created)
}

// totpEnrolment is when the account's authenticator was enrolled, or "".
func (s *Server) totpEnrolment(accountID int) string {
	var enabled string
	s.d.DB.QueryRow(`SELECT enabled FROM gm_totp WHERE accountid = ?`, accountID).Scan(&enabled)
	return enabled
}

// newWikiCode makes the handoff code for a panel session (wiki_panel.go has
// checked it).
func (s *Server) newWikiCode(panel *gmSession) string {
	code := wikiCodePrefix + randomHex(32)
	ws := s.wiki
	now := time.Now()
	ws.hmu.Lock()
	defer ws.hmu.Unlock()
	for k, c := range ws.codes {
		if now.After(c.expires) {
			delete(ws.codes, k)
		}
	}
	if len(ws.codes) >= wikiMaxCodes {
		for k := range ws.codes {
			delete(ws.codes, k)
			if len(ws.codes) < wikiMaxCodes {
				break
			}
		}
	}
	ws.codes[hashToken(code)] = &wikiCode{panelToken: panel.Token, accountID: panel.AccountID, expires: now.Add(wikiCodeTTL)}
	return code
}

// wikiEnterPage is the handoff's page: nothing of the wiki, a script that
// takes the code from the address's fragment.
func (s *Server) wikiEnterPage(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		wikiText(w, http.StatusMethodNotAllowed, "GET only")
		return
	}
	w.Header().Set("Content-Security-Policy", wikiEnterCSP)
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	io.WriteString(w, `<!doctype html><html lang="en"><head><meta charset="utf-8"><meta name="viewport" content="width=device-width">`+
		`<meta name="robots" content="noindex"><title>GM wiki</title><script src="/_gm/enter.js" defer></script></head>`+
		`<body><p id="m">Opening the GM wiki…</p></body></html>`)
}

func (s *Server) wikiEnterScript(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		wikiText(w, http.StatusMethodNotAllowed, "GET only")
		return
	}
	w.Header().Set("Content-Type", "text/javascript; charset=utf-8")
	io.WriteString(w, `(async () => {
  const m = document.getElementById('m');
  const code = location.hash.slice(1);
  history.replaceState(null, '', location.pathname);
  if (!code) { m.textContent = 'Open the wiki from the GM panel.'; return; }
  try {
    const res = await fetch('/_gm/claim', { method: 'POST', credentials: 'same-origin',
      headers: { 'Content-Type': 'application/json' }, body: JSON.stringify({ code }) });
    if (res.ok) { location.replace('/'); return; }
    m.textContent = (await res.text()) || 'Refused.';
  } catch (e) {
    m.textContent = 'The server cannot be reached.';
  }
})();
`)
}

// wikiClaim swaps a handoff code for the wiki host's cookie.
func (s *Server) wikiClaim(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		wikiText(w, http.StatusMethodNotAllowed, "POST only")
		return
	}
	// the handoff page's own request: same origin, as JSON
	if sfs := r.Header.Get("Sec-Fetch-Site"); sfs != "" && sfs != "same-origin" {
		wikiText(w, http.StatusForbidden, "cross-origin request refused")
		return
	}
	if o := r.Header.Get("Origin"); o == "" || !strings.EqualFold(strings.TrimRight(o, "/"), s.wiki.origin.String()) {
		wikiText(w, http.StatusForbidden, "cross-origin request refused")
		return
	}
	ip := clientIP(r)
	ws := s.wiki
	if ws.badCodes.empty(ip) {
		wikiText(w, http.StatusTooManyRequests, "too many wrong codes from this address; wait a minute")
		return
	}
	var req struct {
		Code string `json:"code"`
	}
	if err := decodeBody(r, &req); err != nil {
		wikiText(w, http.StatusBadRequest, "send {\"code\": ...} as JSON")
		return
	}
	refused := func(status int, msg string) {
		ws.badCodes.allow(ip)
		wikiText(w, status, msg)
	}
	if !strings.HasPrefix(req.Code, wikiCodePrefix) || len(req.Code) > 100 {
		refused(http.StatusUnauthorized, "That link is not a wiki sign-in. Open the wiki again from the GM panel.")
		return
	}
	key := hashToken(req.Code)
	ws.hmu.Lock()
	code := ws.codes[key]
	delete(ws.codes, key) // once, whatever follows
	ws.hmu.Unlock()
	if code == nil || time.Now().After(code.expires) {
		refused(http.StatusUnauthorized, "That link was used or has run out (they work once, for a minute). Open the wiki again from the GM panel.")
		return
	}
	panel := s.sessions.get(code.panelToken)
	if panel == nil || panel.AccountID != code.accountID {
		refused(http.StatusUnauthorized, wikiNotSignedIn)
		return
	}
	if _, status := s.wikiReaderCheck(panel); status != 0 {
		wikiText(w, status, wikiNotAllowed)
		return
	}
	tok := randomHex(32)
	now := time.Now()
	ws.hmu.Lock()
	for k, ss := range ws.sess {
		if now.Sub(ss.created) > sessionMaxAge {
			delete(ws.sess, k)
		}
	}
	if len(ws.sess) >= wikiMaxSess {
		for k := range ws.sess {
			delete(ws.sess, k)
			if len(ws.sess) < wikiMaxSess {
				break
			}
		}
	}
	ws.sess[hashToken(tok)] = &wikiSess{panelToken: panel.Token, accountID: panel.AccountID, created: now}
	ws.hmu.Unlock()
	http.SetCookie(w, &http.Cookie{
		Name: s.wikiCookieName(), Value: tok, Path: "/", MaxAge: int(sessionMaxAge / time.Second),
		HttpOnly: true, Secure: ws.origin.Scheme == "https", SameSite: http.SameSiteStrictMode,
	})
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

// wikiTypes are the only files served, by their names' ends.
var wikiTypes = map[string]string{
	".html": "text/html; charset=utf-8",
	".css":  "text/css; charset=utf-8",
	".js":   "text/javascript; charset=utf-8",
	".json": "application/json; charset=utf-8",
}

// wikiServe answers one file of the version current when it began.
func (s *Server) wikiServe(w http.ResponseWriter, r *http.Request, acc accountState) {
	name := strings.TrimPrefix(r.URL.Path, "/")
	if name == "" || strings.HasSuffix(name, "/") {
		name += "index.html"
	}
	if wikiNameProblem(name) != "" {
		wikiText(w, http.StatusNotFound, "No such page.")
		return
	}
	for try := 0; try < 3; try++ {
		live := s.wiki.cur.Load()
		if live == nil {
			wikiText(w, http.StatusServiceUnavailable, "No wiki is installed yet.")
			return
		}
		ok, retry := live.serve(w, r, name, wikiTypes[filepath.Ext(name)])
		if retry {
			continue // replaced and closed between the load and the read: the new one
		}
		if !ok {
			wikiText(w, http.StatusNotFound, "No such page.")
			return
		}
		if r.Method == http.MethodGet && strings.HasSuffix(name, ".html") {
			s.wiki.plog.write(time.Now(), acc.ID, acc.Username, name, live.meta.Version, live.meta.SHA256)
		}
		return
	}
	wikiText(w, http.StatusServiceUnavailable, "The wiki is being replaced; reload.")
}

// isWikiUploadPath is whether a path is one of the two routes that take a
// zip, whose body and time limits are raised (secure, wiki_panel.go).
func isWikiUploadPath(p string) bool {
	return p == "/api/wiki/upload" || p == "/api/wiki/upload-key"
}

// constantEq compares two hashes without leaking where they differ.
func constantEq(a, b string) bool {
	return subtle.ConstantTimeCompare([]byte(a), []byte(b)) == 1
}
