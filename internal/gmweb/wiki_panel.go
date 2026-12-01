package gmweb

import (
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"
)

// The GM wiki's management in the panel, at api/wiki/: opening it, and for
// those who may, its versions, an upload, a rollback, the upload keys, the
// upload permission and the page counts. None of it is an operation (ops*.go):
// an API, OAuth or MCP token reaches none of it, and every route but the
// key's upload takes the page's browser session alone, with its CSRF token
// and origin checked (authenticate).
//
// WHO: reading, a GM or admin signed in with an authenticator code; an upload
// or a rollback, an admin signed in with one, or an account given the upload
// permission (gm_wiki_uploaders) signed in with one, which gives nothing else
// (a player's account with it alone signs in to this page and Security only);
// the keys, the permission and the page counts, an admin signed in with an
// authenticator code. An upload key (gm_wiki_keys: its SHA-256 alone) uploads
// a zip at api/wiki/upload-key and does nothing else anywhere.

const (
	roleWikiUploader = "wikiupload"
	wikiOnlyRefusal  = "this account's panel is the wiki's upload page alone: it has no API tokens or agents"
	wikiKeyHeader    = "X-Wiki-Upload-Key"
	wikiSHAHeader    = "X-Wiki-SHA256"
	wikiKeyPrefix    = "gmwk_"
	wikiKeyMaxDays   = 90
)

// wikiSchema is the wiki's two tables (made only when gm.wiki is on).
const wikiSchema = `
CREATE TABLE IF NOT EXISTS gm_wiki_keys (
	id              INTEGER PRIMARY KEY AUTOINCREMENT,
	name            TEXT NOT NULL,
	hash            TEXT NOT NULL UNIQUE,
	prefix          TEXT NOT NULL,
	created_by      INTEGER NOT NULL,
	created_by_name TEXT NOT NULL,
	created         TEXT NOT NULL,
	expires         TEXT NOT NULL,
	revoked         INTEGER NOT NULL DEFAULT 0,
	revoked_by      TEXT NOT NULL DEFAULT '',
	last_used       TEXT,
	last_ip         TEXT NOT NULL DEFAULT ''
);
CREATE TABLE IF NOT EXISTS gm_wiki_uploaders (
	accountid  INTEGER PRIMARY KEY,
	granted_by TEXT NOT NULL DEFAULT '',
	granted_at TEXT NOT NULL DEFAULT ''
);
`

// wikiOnly is whether a role is the wiki's upload permission and nothing else.
func (s *Server) wikiOnly(role string) bool { return role == roleWikiUploader }

// wikiUploaderFlag is whether an account holds the wiki's upload permission.
func (s *Server) wikiUploaderFlag(accountID int) bool {
	if s.wiki == nil {
		return false
	}
	var n int
	s.d.DB.QueryRow(`SELECT COUNT(*) FROM gm_wiki_uploaders WHERE accountid = ?`, accountID).Scan(&n)
	return n > 0
}

// wikiMayUpload is whether a browser session may upload and roll back.
func (s *Server) wikiMayUpload(a *actor) bool {
	if a.sess == nil || !a.MFA || a.mustEnrol {
		return false
	}
	return a.Admin || s.wikiUploaderFlag(a.AccountID)
}

// wikiAccess is what the page is told the account may do with the wiki.
func (s *Server) wikiAccess(acc accountState, role string, sess *gmSession, admin bool) map[string]any {
	read := false
	if sess != nil {
		_, st := s.wikiReaderCheck(sess)
		read = st == 0
	}
	upload := false
	if sess != nil {
		on, _ := s.totpEnabled(acc.ID)
		s.sessions.mu.Lock()
		mfa := sess.MFA
		s.sessions.mu.Unlock()
		upload = on && mfa && (admin || s.wikiUploaderFlag(acc.ID))
	}
	return map[string]any{"read": read, "upload": upload, "admin": admin && sess != nil, "url": s.wiki.origin.String(),
		"onlyUpload": s.wikiOnly(role)}
}

func (s *Server) handleWikiAPI(w http.ResponseWriter, r *http.Request) {
	if s.wiki == nil {
		writeError(w, http.StatusNotFound, "not found")
		return
	}
	if r.URL.Path == "/api/wiki/upload-key" {
		s.wikiKeyUpload(w, r)
		return
	}
	a, err := s.authenticate(r)
	if err != nil {
		writeAuthError(w, err)
		return
	}
	if a.sess == nil {
		writeError(w, http.StatusForbidden, "the wiki is used and managed from the panel's page in a browser, never with a token")
		return
	}
	get, post := r.Method == http.MethodGet, r.Method == http.MethodPost
	switch r.URL.Path {
	case "/api/wiki/state":
		if !get {
			writeError(w, http.StatusMethodNotAllowed, "GET")
			return
		}
		s.wikiStateAPI(w, a)
	case "/api/wiki/open":
		if !post {
			writeError(w, http.StatusMethodNotAllowed, "POST")
			return
		}
		if a.limited() || !a.MFA || a.mustEnrol {
			writeError(w, http.StatusForbidden, wikiNotAllowed)
			return
		}
		if _, st := s.wikiReaderCheck(a.sess); st != 0 {
			writeError(w, http.StatusForbidden, wikiNotAllowed)
			return
		}
		code := s.newWikiCode(a.sess)
		writeJSON(w, http.StatusOK, map[string]any{"url": s.wiki.origin.String() + wikiGMPrefix + "enter#" + code,
			"expiresInSeconds": int(wikiCodeTTL / time.Second)})
	case "/api/wiki/upload":
		if !post {
			writeError(w, http.StatusMethodNotAllowed, "POST the zip")
			return
		}
		if !s.wikiMayUpload(a) {
			s.audit(a, "wiki", "", nil, nil, nil, "wiki upload refused: the account may not upload (an admin, or the wiki upload permission, signed in with an authenticator code)")
			writeError(w, http.StatusForbidden, "only an admin, or an account with the wiki upload permission, signed in with an authenticator code uploads the wiki")
			return
		}
		s.wikiReceive(w, r, a)
	case "/api/wiki/rollback":
		if !post {
			writeError(w, http.StatusMethodNotAllowed, "POST")
			return
		}
		if !s.wikiMayUpload(a) {
			writeError(w, http.StatusForbidden, "only an admin, or an account with the wiki upload permission, signed in with an authenticator code rolls the wiki back")
			return
		}
		s.wikiRollback(w, r, a)
	case "/api/wiki/keys":
		if !a.Admin {
			writeError(w, http.StatusForbidden, "upload keys are an admin's, signed in with an authenticator code")
			return
		}
		s.wikiKeysAPI(w, r, a)
	case "/api/wiki/uploaders":
		if !a.Admin {
			writeError(w, http.StatusForbidden, "the wiki upload permission is an admin's to give, signed in with an authenticator code")
			return
		}
		s.wikiUploadersAPI(w, r, a)
	case "/api/wiki/readers":
		if !post {
			writeError(w, http.StatusMethodNotAllowed, "POST")
			return
		}
		if !a.Admin {
			writeError(w, http.StatusForbidden, "opening the wiki to the GMs is an admin's, signed in with an authenticator code")
			return
		}
		var req struct {
			OpenToGMs *bool `json:"openToGMs"`
		}
		if err := decodeBody(r, &req); err != nil || req.OpenToGMs == nil {
			writeError(w, http.StatusBadRequest, `{"openToGMs": true|false}`)
			return
		}
		ws := s.wiki
		ws.stateMu.Lock()
		next := ws.state
		next.OpenToGMs = *req.OpenToGMs
		err := ws.writeState(next)
		if err == nil {
			ws.state = next
		}
		ws.stateMu.Unlock()
		if err != nil {
			writeError(w, http.StatusInternalServerError, err.Error())
			return
		}
		what := "closed the wiki to all but the admins"
		if *req.OpenToGMs {
			what = "opened the wiki to every GM"
		}
		s.audit(a, "wiki", "", nil, nil, nil, what)
		writeJSON(w, http.StatusOK, map[string]any{"openToGMs": *req.OpenToGMs})
	case "/api/wiki/pages":
		if !get {
			writeError(w, http.StatusMethodNotAllowed, "GET")
			return
		}
		if !a.Admin {
			writeError(w, http.StatusForbidden, "the page counts are an admin's, signed in with an authenticator code")
			return
		}
		days, _ := strconv.Atoi(r.URL.Query().Get("days"))
		if days < 1 || days > 90 {
			days = 30
		}
		c, err := s.wiki.plog.counts(days)
		if err != nil {
			writeError(w, http.StatusInternalServerError, err.Error())
			return
		}
		type row struct {
			Who   string `json:"who"`
			Pages int    `json:"pages"`
		}
		type dayRow struct {
			Day    string `json:"day"`
			Counts []row  `json:"counts"`
		}
		out := []dayRow{}
		for day, m := range c {
			d := dayRow{Day: day}
			for who, n := range m {
				d.Counts = append(d.Counts, row{who, n})
			}
			sort.Slice(d.Counts, func(i, j int) bool { return d.Counts[i].Pages > d.Counts[j].Pages })
			out = append(out, d)
		}
		sort.Slice(out, func(i, j int) bool { return out[i].Day > out[j].Day })
		writeJSON(w, http.StatusOK, map[string]any{"days": out})
	default:
		writeError(w, http.StatusNotFound, "not found")
	}
}

// wikiStateAPI is the Wiki page's picture: the current version, and for an
// uploader every kept one.
func (s *Server) wikiStateAPI(w http.ResponseWriter, a *actor) {
	acc, _ := s.accountByID(a.AccountID)
	out := map[string]any{"access": s.wikiAccess(acc, a.Role, a.sess, a.Admin)}
	ws := s.wiki
	ws.stateMu.Lock()
	st := ws.state
	ws.stateMu.Unlock()
	if l := ws.cur.Load(); l != nil {
		out["current"] = l.meta
	}
	out["openToGMs"] = st.OpenToGMs
	if s.wikiMayUpload(a) {
		vs := st.Versions
		if vs == nil {
			vs = []*wikiVersion{}
		}
		out["versions"] = vs
		out["limits"] = ws.lim
		out["keep"] = ws.keep
	}
	writeJSON(w, http.StatusOK, out)
}

// wikiKeyUpload is an upload with an upload key: the key alone, in its
// header, never a cookie or a token.
func (s *Server) wikiKeyUpload(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeError(w, http.StatusMethodNotAllowed, "POST the zip")
		return
	}
	if s.crossSite(w, r) {
		return
	}
	a, err := s.wikiKeyActor(r)
	if err != nil {
		writeAuthError(w, err)
		return
	}
	s.wikiReceive(w, r, a)
}

// wikiKeyActor is who an upload key uploads as: its maker, through it.
func (s *Server) wikiKeyActor(r *http.Request) (*actor, error) {
	ws := s.wiki
	ip := clientIP(r)
	if ws.badKeys.empty(ip) {
		return nil, &authError{http.StatusTooManyRequests, "too many wrong upload keys from this address; wait a minute"}
	}
	fail := func(why string) (*actor, error) {
		ws.badKeys.allow(ip)
		s.audit(&actor{Username: "(upload key)", Via: "wikikey", IP: ip}, "wiki", "", nil, nil, nil, "wiki upload refused: "+why)
		return nil, &authError{http.StatusUnauthorized, "unknown, expired or cancelled upload key (send it in the " + wikiKeyHeader + " header)"}
	}
	v := strings.TrimSpace(r.Header.Get(wikiKeyHeader))
	if v == "" {
		return fail("no upload key")
	}
	if !strings.HasPrefix(v, wikiKeyPrefix) || len(v) > 100 {
		return fail("not an upload key")
	}
	h := hashToken(v)
	rows, err := s.d.DB.Query(`SELECT id, name, hash, created_by, expires FROM gm_wiki_keys WHERE revoked = 0`)
	if err != nil {
		return nil, err
	}
	var (
		id, by        int64
		name, expires string
		found         bool
	)
	for rows.Next() {
		var kid, kby int64
		var kname, khash, kexp string
		if rows.Scan(&kid, &kname, &khash, &kby, &kexp) != nil {
			continue
		}
		if constantEq(khash, h) && !found {
			id, name, by, expires, found = kid, kname, kby, kexp, true
		}
	}
	rows.Close()
	if !found {
		return fail("an unknown or cancelled upload key")
	}
	if time.Now().After(parseStamp(expires)) {
		return fail(fmt.Sprintf("upload key #%d %q has expired", id, name))
	}
	acc, err := s.accountByID(int(by))
	if err != nil || acc.Level < s.cfg.AdminLevel || acc.Status < 0 {
		return fail(fmt.Sprintf("upload key #%d %q: its maker is no longer an admin", id, name))
	}
	if on, _ := s.totpEnabled(acc.ID); !on {
		return fail(fmt.Sprintf("upload key #%d %q: its maker has no authenticator now", id, name))
	}
	s.d.DB.Exec(`UPDATE gm_wiki_keys SET last_used = ?, last_ip = ? WHERE id = ?`, now(), ip, id)
	return &actor{AccountID: acc.ID, Username: acc.Username, Level: acc.Level, Role: roleAdmin,
		Via: "wikikey:" + name, IP: ip}, nil
}

// errWriter is a file whose write failure (a full disk) is told apart from
// the body's read failure (an upload cut off).
type errWriter struct {
	w   io.Writer
	err error
}

func (e *errWriter) Write(p []byte) (int, error) {
	n, err := e.w.Write(p)
	if err != nil && e.err == nil {
		e.err = err
	}
	return n, err
}

// wikiReceive takes a zip upload whose sender is checked: one at a time,
// streamed to a private temporary file under its own time limit, checked in
// full, then installed in one step. Every outcome is in the audit log.
func (s *Server) wikiReceive(w http.ResponseWriter, r *http.Request, a *actor) {
	ws := s.wiki
	refuse := func(status int, public, audit string) {
		s.audit(a, "wiki", "", nil, nil, nil, "wiki upload refused: "+audit)
		writeError(w, status, public)
	}
	expected := strings.ToLower(strings.TrimSpace(r.Header.Get(wikiSHAHeader)))
	if !shaRE.MatchString(expected) {
		refuse(http.StatusBadRequest, "send the zip's SHA-256 (64 hex digits) in the "+wikiSHAHeader+" header", "no expected SHA-256 sent")
		return
	}
	if r.ContentLength > ws.lim.MaxZip {
		refuse(http.StatusRequestEntityTooLarge, fmt.Sprintf("the zip is over %s", humanBytes(ws.lim.MaxZip)),
			fmt.Sprintf("%d bytes announced, over the limit (expected sha256 %s)", r.ContentLength, expected))
		return
	}
	if !ws.upMu.TryLock() {
		refuse(http.StatusConflict, "another wiki upload or rollback is in progress; try again when it is done",
			"another upload or rollback was in progress (expected sha256 "+expected+")")
		return
	}
	defer ws.upMu.Unlock()
	need := ws.lim.MaxZip
	if r.ContentLength > 0 {
		need = r.ContentLength
	}
	free, err := ws.freeSpace(filepath.Join(ws.dir, "tmp"))
	if err != nil || free < need+ws.minFree {
		refuse(http.StatusInsufficientStorage, "the server's disk is too full for this upload; nothing was changed",
			fmt.Sprintf("not enough free disk (%s free, %s needed; expected sha256 %s)", humanBytes(free), humanBytes(need+ws.minFree), expected))
		return
	}
	// this route's own time: a slow connection may take minutes
	rc := http.NewResponseController(w)
	rc.SetReadDeadline(time.Now().Add(ws.timeout))
	rc.SetWriteDeadline(time.Now().Add(ws.timeout + 2*time.Minute))

	tmp, err := os.CreateTemp(filepath.Join(ws.dir, "tmp"), "up-*.zip")
	if err != nil {
		refuse(http.StatusInternalServerError, "the upload could not be stored: "+err.Error(), "the temporary file could not be made: "+err.Error())
		return
	}
	done := false
	defer func() {
		if !done {
			tmp.Close()
			os.Remove(tmp.Name())
		}
	}()
	h := sha256.New()
	fw := &errWriter{w: tmp}
	n, err := io.Copy(io.MultiWriter(fw, h), io.LimitReader(r.Body, ws.lim.MaxZip+1))
	if fw.err != nil {
		refuse(http.StatusInsufficientStorage, "the upload could not be written (the disk may be full); nothing was changed",
			fmt.Sprintf("writing failed after %d bytes: %v (expected sha256 %s)", n, fw.err, expected))
		return
	}
	if err != nil {
		var mb *http.MaxBytesError
		if errors.As(err, &mb) {
			refuse(http.StatusRequestEntityTooLarge, fmt.Sprintf("the zip is over %s", humanBytes(ws.lim.MaxZip)),
				fmt.Sprintf("over the limit after %d bytes (expected sha256 %s)", n, expected))
			return
		}
		s.audit(a, "wiki", "", nil, nil, nil, fmt.Sprintf("wiki upload interrupted after %d bytes: %v (expected sha256 %s); nothing was changed", n, err, expected))
		writeError(w, http.StatusBadRequest, "the upload stopped before the end; nothing was changed")
		return
	}
	if n > ws.lim.MaxZip {
		refuse(http.StatusRequestEntityTooLarge, fmt.Sprintf("the zip is over %s", humanBytes(ws.lim.MaxZip)),
			fmt.Sprintf("over the limit (expected sha256 %s)", expected))
		return
	}
	if err := tmp.Sync(); err != nil {
		refuse(http.StatusInsufficientStorage, "the upload could not be written; nothing was changed", "sync failed: "+err.Error())
		return
	}
	tmp.Close()
	sum := hex.EncodeToString(h.Sum(nil))
	if sum != expected {
		refuse(http.StatusBadRequest, "the zip that arrived is not the one meant: its SHA-256 is "+sum+", not "+expected,
			fmt.Sprintf("SHA-256 mismatch: %d bytes arrived with sha256 %s, expected %s", n, sum, expected))
		return
	}
	summ, err := checkWikiZip(tmp.Name(), ws.lim)
	if err != nil {
		var rf *wikiRefusal
		if errors.As(err, &rf) {
			refuse(http.StatusUnprocessableEntity, "the zip was refused: "+rf.public,
				fmt.Sprintf("%s (sha256 %s, %d bytes)", rf.audit, sum, n))
			return
		}
		refuse(http.StatusInternalServerError, "the zip could not be checked: "+err.Error(), fmt.Sprintf("the check failed: %v (sha256 %s)", err, sum))
		return
	}
	meta := &wikiVersion{
		SHA256: sum, Size: n, Files: summ.Files, Pages: summ.Pages, Unpacked: summ.Unpacked,
		Version: summ.Version, RulesBuild: summ.RulesBuild, Data: summ.Data,
		UploadedBy: a.Username, Via: a.Via, UploadedAt: now(), IP: a.IP, MadeCurrent: now(),
	}
	pruned, err := s.installWiki(tmp.Name(), meta)
	if err != nil {
		refuse(http.StatusInternalServerError, "the zip passed every check but could not be installed; the old version stays: "+err.Error(),
			fmt.Sprintf("install failed: %v (sha256 %s)", err, sum))
		return
	}
	done = true
	s.audit(a, "wiki", "", nil, nil, nil, fmt.Sprintf("wiki upload installed: version %s, sha256 %s, %d bytes, %d files (%d pages), %d bytes unpacked",
		meta.Version, sum, n, summ.Files, summ.Pages, summ.Unpacked))
	s.auditPruned(a, pruned)
	writeJSON(w, http.StatusOK, map[string]any{"installed": meta, "deleted": prunedSHAs(pruned)})
}

func prunedSHAs(p []*wikiVersion) []string {
	out := []string{}
	for _, v := range p {
		out = append(out, v.SHA256)
	}
	return out
}

func (s *Server) auditPruned(a *actor, pruned []*wikiVersion) {
	for _, v := range pruned {
		s.audit(a, "wiki", "", nil, nil, nil, fmt.Sprintf("wiki old version deleted (past the %d kept): version %s, sha256 %s, %d bytes",
			s.wiki.keep, v.Version, v.SHA256, v.Size))
	}
}

// wikiRollback makes a kept version current again: {"sha256"}, its zip's
// SHA-256 and every check made again first.
func (s *Server) wikiRollback(w http.ResponseWriter, r *http.Request, a *actor) {
	var req struct {
		SHA256 string `json:"sha256"`
	}
	if err := decodeBody(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	ws := s.wiki
	sha := strings.ToLower(strings.TrimSpace(req.SHA256))
	refuse := func(status int, msg string) {
		s.audit(a, "wiki", "", nil, nil, nil, "wiki rollback refused: "+msg)
		writeError(w, status, msg)
	}
	if !shaRE.MatchString(sha) {
		refuse(http.StatusBadRequest, "sha256 is a kept version's 64 hex digits")
		return
	}
	if !ws.upMu.TryLock() {
		refuse(http.StatusConflict, "another wiki upload or rollback is in progress; try again when it is done")
		return
	}
	defer ws.upMu.Unlock()
	ws.stateMu.Lock()
	meta := ws.state.find(sha)
	var cp wikiVersion
	if meta != nil {
		cp = *meta
	}
	ws.stateMu.Unlock()
	if meta == nil {
		refuse(http.StatusNotFound, "no kept version has sha256 "+sha)
		return
	}
	got, size, err := fileSHA256(ws.zipPath(sha))
	if err != nil || got != sha || size != cp.Size {
		refuse(http.StatusConflict, fmt.Sprintf("the kept zip of %s is missing or changed (its SHA-256 no longer matches); not rolled back", sha))
		return
	}
	if _, err := checkWikiZip(ws.zipPath(sha), ws.lim); err != nil {
		refuse(http.StatusConflict, fmt.Sprintf("the kept zip of %s no longer passes the checks; not rolled back", sha))
		return
	}
	prev := ""
	if l := ws.cur.Load(); l != nil {
		prev = l.meta.Version + " (sha256 " + l.meta.SHA256 + ")"
	}
	cp.MadeCurrent = now()
	pruned, err := s.installWiki("", &cp)
	if err != nil {
		refuse(http.StatusInternalServerError, "the rollback failed; the old version stays: "+err.Error())
		return
	}
	s.audit(a, "wiki", "", nil, nil, nil, fmt.Sprintf("wiki rolled back to version %s, sha256 %s, %d bytes (was %s)", cp.Version, sha, cp.Size, prev))
	s.auditPruned(a, pruned)
	writeJSON(w, http.StatusOK, map[string]any{"current": cp})
}

// wikiKeyInfo is an upload key as the page lists it: never its value or hash.
type wikiKeyInfo struct {
	ID        int64  `json:"id"`
	Name      string `json:"name"`
	Prefix    string `json:"prefix"`
	CreatedBy string `json:"createdBy"`
	Created   string `json:"created"`
	Expires   string `json:"expires"`
	Revoked   bool   `json:"revoked"`
	RevokedBy string `json:"revokedBy,omitempty"`
	LastUsed  string `json:"lastUsed,omitempty"`
	LastIP    string `json:"lastIP,omitempty"`
}

// wikiKeysAPI: GET lists the upload keys; POST {"action": "create", "name",
// "days"} makes one and shows its value this once; POST {"action": "revoke",
// "id"} cancels one at once.
func (s *Server) wikiKeysAPI(w http.ResponseWriter, r *http.Request, a *actor) {
	switch r.Method {
	case http.MethodGet:
		rows, err := s.d.DB.Query(`SELECT id, name, prefix, created_by_name, created, expires, revoked, revoked_by,
			COALESCE(last_used, ''), last_ip FROM gm_wiki_keys ORDER BY id DESC LIMIT 200`)
		if err != nil {
			writeError(w, http.StatusInternalServerError, err.Error())
			return
		}
		defer rows.Close()
		out := []wikiKeyInfo{}
		for rows.Next() {
			var k wikiKeyInfo
			var rev int
			if err := rows.Scan(&k.ID, &k.Name, &k.Prefix, &k.CreatedBy, &k.Created, &k.Expires, &rev, &k.RevokedBy, &k.LastUsed, &k.LastIP); err != nil {
				writeError(w, http.StatusInternalServerError, err.Error())
				return
			}
			k.Revoked = rev != 0
			out = append(out, k)
		}
		writeJSON(w, http.StatusOK, map[string]any{"keys": out})
	case http.MethodPost:
		var req struct {
			Action string `json:"action"`
			Name   string `json:"name"`
			Days   int    `json:"days"`
			ID     int64  `json:"id"`
		}
		if err := decodeBody(r, &req); err != nil {
			writeError(w, http.StatusBadRequest, err.Error())
			return
		}
		switch req.Action {
		case "create":
			name := cleanName(req.Name, 60)
			if name == "" {
				writeError(w, http.StatusBadRequest, "a key needs a name of 1 to 60 characters (what or who it is for)")
				return
			}
			if req.Days == 0 {
				req.Days = 30
			}
			if req.Days < 1 || req.Days > wikiKeyMaxDays {
				writeError(w, http.StatusBadRequest, fmt.Sprintf("days is 1 to %d: every key expires", wikiKeyMaxDays))
				return
			}
			value := newTokenValue(wikiKeyPrefix)
			exp := stamp(time.Now().Add(time.Duration(req.Days) * 24 * time.Hour))
			res, err := s.d.DB.Exec(`INSERT INTO gm_wiki_keys (name, hash, prefix, created_by, created_by_name, created, expires)
				VALUES (?, ?, ?, ?, ?, ?, ?)`, name, hashToken(value), value[:len(wikiKeyPrefix)+6], a.AccountID, a.Username, now(), exp)
			if err != nil {
				writeError(w, http.StatusInternalServerError, err.Error())
				return
			}
			id, _ := res.LastInsertId()
			s.audit(a, "wiki", "", nil, nil, nil, fmt.Sprintf("made wiki upload key #%d %q (expires %s)", id, name, exp))
			writeJSON(w, http.StatusOK, map[string]any{"id": id, "key": value, "name": name, "expires": exp,
				"header": wikiKeyHeader, "url": s.publicBase(r) + "/api/wiki/upload-key"})
		case "revoke":
			var name string
			var rev int
			if err := s.d.DB.QueryRow(`SELECT name, revoked FROM gm_wiki_keys WHERE id = ?`, req.ID).Scan(&name, &rev); err != nil {
				writeError(w, http.StatusNotFound, "no such key")
				return
			}
			if rev == 0 {
				if _, err := s.d.DB.Exec(`UPDATE gm_wiki_keys SET revoked = 1, revoked_by = ? WHERE id = ?`, a.Username, req.ID); err != nil {
					writeError(w, http.StatusInternalServerError, err.Error())
					return
				}
				s.audit(a, "wiki", "", nil, nil, nil, fmt.Sprintf("cancelled wiki upload key #%d %q", req.ID, name))
			}
			writeJSON(w, http.StatusOK, map[string]any{"revoked": req.ID})
		default:
			writeError(w, http.StatusBadRequest, `action is "create" or "revoke"`)
		}
	default:
		writeError(w, http.StatusMethodNotAllowed, "GET or POST")
	}
}

// wikiUploadersAPI: GET lists who holds the wiki upload permission; POST
// {"account": name, "on": bool} gives or takes it.
func (s *Server) wikiUploadersAPI(w http.ResponseWriter, r *http.Request, a *actor) {
	switch r.Method {
	case http.MethodGet:
		rows, err := s.d.DB.Query(`SELECT u.accountid, COALESCE(a.username, ''), COALESCE(a.acctlevel, 0), u.granted_by, u.granted_at
			FROM gm_wiki_uploaders u LEFT JOIN accountinfo a ON a.accountid = u.accountid ORDER BY u.accountid`)
		if err != nil {
			writeError(w, http.StatusInternalServerError, err.Error())
			return
		}
		defer rows.Close()
		out := []map[string]any{}
		for rows.Next() {
			var id, level int
			var user, by, at string
			if err := rows.Scan(&id, &user, &level, &by, &at); err != nil {
				writeError(w, http.StatusInternalServerError, err.Error())
				return
			}
			out = append(out, map[string]any{"accountid": id, "username": user, "level": level, "grantedBy": by, "grantedAt": at})
		}
		writeJSON(w, http.StatusOK, map[string]any{"uploaders": out})
	case http.MethodPost:
		var req struct {
			Account string `json:"account"`
			On      *bool  `json:"on"`
		}
		if err := decodeBody(r, &req); err != nil {
			writeError(w, http.StatusBadRequest, err.Error())
			return
		}
		if req.On == nil {
			writeError(w, http.StatusBadRequest, `{"account": name, "on": true|false}`)
			return
		}
		acc, err := s.accountByName(strings.TrimSpace(req.Account))
		if errors.Is(err, errNoAccount) {
			writeError(w, http.StatusNotFound, "no such account")
			return
		}
		if err != nil {
			writeError(w, http.StatusInternalServerError, err.Error())
			return
		}
		var res sql.Result
		if *req.On {
			res, err = s.d.DB.Exec(`INSERT OR IGNORE INTO gm_wiki_uploaders (accountid, granted_by, granted_at) VALUES (?, ?, ?)`, acc.ID, a.Username, now())
		} else {
			res, err = s.d.DB.Exec(`DELETE FROM gm_wiki_uploaders WHERE accountid = ?`, acc.ID)
		}
		if err != nil {
			writeError(w, http.StatusInternalServerError, err.Error())
			return
		}
		if n, _ := res.RowsAffected(); n > 0 {
			what := "gave the wiki upload permission to"
			if !*req.On {
				what = "took the wiki upload permission from"
			}
			s.audit(a, "wiki", "", nil, nil, nil, fmt.Sprintf("%s %s (#%d, acctlevel %d)", what, acc.Username, acc.ID, acc.Level))
		}
		writeJSON(w, http.StatusOK, map[string]any{"account": acc.Username, "on": *req.On})
	default:
		writeError(w, http.StatusMethodNotAllowed, "GET or POST")
	}
}
