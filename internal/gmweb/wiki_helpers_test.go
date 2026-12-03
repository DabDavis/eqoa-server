package gmweb

import (
	"archive/zip"
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"strings"
	"testing"

	"github.com/eqoa/server/internal/config"
)

// The GM wiki's tests use made-up pages only.

// wikiFixture is the panel with the wiki on, and the wiki host's own server.
type wikiFixture struct {
	*fixture
	wts    *httptest.Server
	origin string
	dir    string
}

func newWikiFixture(t *testing.T) *wikiFixture {
	return newWikiFixtureWith(t, nil)
}

func newWikiFixtureWith(t *testing.T, tweak func(*config.Config)) *wikiFixture {
	t.Helper()
	wl := httptest.NewUnstartedServer(nil)
	origin := "http://" + wl.Listener.Addr().String()
	dir := filepath.Join(t.TempDir(), "wiki")
	f := newFixtureWith(t, func(c *config.Config) {
		c.GM.Wiki = config.GMWikiConfig{Enabled: true, Port: 2, PublicURL: origin, Dir: dir}
		if tweak != nil {
			tweak(c)
		}
	})
	f.s.wiki.freeSpace = func(string) (int64, error) { return 1 << 40, nil }
	wl.Config.Handler = f.s.WikiHandler()
	wl.Start()
	t.Cleanup(wl.Close)
	return &wikiFixture{fixture: f, wts: wl, origin: origin, dir: dir}
}

// loginMFA signs a person in with the test authenticator's code.
func (c *client) loginMFA(user string) {
	c.f.t.Helper()
	var id int
	c.f.db.QueryRow(`SELECT accountid FROM accountinfo WHERE username = ?`, user).Scan(&id)
	c.f.enrolTOTP(id)
	code, out := c.do("POST", "/api/auth/login", map[string]any{"username": user, "password": testPassword, "code": totpNow(testTOTPSecret)})
	if code != 200 {
		c.f.t.Fatalf("login %s with a code: %d %v", user, code, out)
	}
	c.csrf, _ = out["csrf"].(string)
}

type zfile struct{ name, body string }

// buildZip is a zip of the files, deflated, in order.
func buildZip(t *testing.T, files []zfile) []byte {
	t.Helper()
	var b bytes.Buffer
	zw := zip.NewWriter(&b)
	for _, f := range files {
		w, err := zw.CreateHeader(&zip.FileHeader{Name: f.name, Method: zip.Deflate})
		if err != nil {
			t.Fatal(err)
		}
		io.WriteString(w, f.body)
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

// wikiFiles are a made-up wiki's files of a version, a manifest that counts
// them added.
func wikiFiles(version string, extra ...zfile) []zfile {
	files := []zfile{
		{"index.html", `<!doctype html><title>Test wiki ` + version + `</title><link rel="stylesheet" href="style.css"><script src="app.js"></script><a href="town/inn.html">Inn</a>`},
		{"style.css", "body { color: #123; }"},
		{"app.js", "document.title += '';"},
		{"town/inn.html", "<p>The made-up inn of version " + version + "</p>"},
		{"town/index.html", "<p>Made-up towns</p>"},
	}
	files = append(files, extra...)
	return withManifest(version, files)
}

func withManifest(version string, files []zfile) []zfile {
	pages := 0
	for _, f := range files {
		if strings.HasSuffix(f.name, ".html") {
			pages++
		}
	}
	m, _ := json.Marshal(map[string]any{"kind": wikiManifestKind, "version": version, "rules_build": "rb-" + version,
		"data": map[string]any{"one": map[string]any{"date": "2000-01-01", "build": "x1"}}, "pages": pages, "files": len(files) + 1})
	return append(files, zfile{"manifest.json", string(m)})
}

func wikiZip(t *testing.T, version string, extra ...zfile) []byte {
	return buildZip(t, wikiFiles(version, extra...))
}

func shaHex(b []byte) string {
	s := sha256.Sum256(b)
	return hex.EncodeToString(s[:])
}

// upload sends a zip through the page's route with its SHA-256.
func (c *client) upload(zip []byte) (int, map[string]any) {
	return c.uploadAs("/api/wiki/upload", zip, shaHex(zip), "")
}

// uploadAs sends a zip to a route with a SHA-256 and an upload key.
func (c *client) uploadAs(path string, zip []byte, sha, key string) (int, map[string]any) {
	c.f.t.Helper()
	req, _ := http.NewRequest("POST", c.f.ts.URL+path, bytes.NewReader(zip))
	req.Header.Set("Content-Type", "application/zip")
	if sha != "" {
		req.Header.Set(wikiSHAHeader, sha)
	}
	if key != "" {
		req.Header.Set(wikiKeyHeader, key)
	}
	if c.csrf != "" {
		req.Header.Set(csrfHeader, c.csrf)
	}
	if c.auth != "" {
		req.Header.Set("Authorization", "Bearer "+c.auth)
	}
	resp, err := c.http.Do(req)
	if err != nil {
		c.f.t.Fatal(err)
	}
	defer resp.Body.Close()
	var out map[string]any
	raw, _ := io.ReadAll(resp.Body)
	json.Unmarshal(raw, &out)
	if out == nil {
		out = map[string]any{"_raw": string(raw)}
	}
	return resp.StatusCode, out
}

// wikiGet asks the wiki host for a path with the client's cookies.
func (w *wikiFixture) wikiGet(c *client, path string) (int, string, http.Header) {
	w.t.Helper()
	return w.wikiDo(c, "GET", path, nil)
}

func (w *wikiFixture) wikiDo(c *client, method, path string, hdr map[string]string) (int, string, http.Header) {
	w.t.Helper()
	req, _ := http.NewRequest(method, w.wts.URL+path, nil)
	for k, v := range hdr {
		req.Header.Set(k, v)
	}
	resp, err := c.http.Do(req)
	if err != nil {
		w.t.Fatal(err)
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, string(b), resp.Header
}

// openCode is the panel's Wiki button: the code it gives (or the refusal).
func (w *wikiFixture) openCode(c *client) (string, int) {
	w.t.Helper()
	code, out := c.do("POST", "/api/wiki/open", map[string]any{})
	if code != 200 {
		return "", code
	}
	u, err := url.Parse(fmt.Sprint(out["url"]))
	if err != nil || !strings.HasPrefix(u.String(), w.origin+"/_gm/enter#") {
		w.t.Fatalf("open: %v", out)
	}
	return u.Fragment, 200
}

// claim is the handoff page's script: the code for the wiki host's cookie.
func (w *wikiFixture) claim(c *client, code string) (int, string, http.Header) {
	w.t.Helper()
	b, _ := json.Marshal(map[string]string{"code": code})
	req, _ := http.NewRequest("POST", w.wts.URL+"/_gm/claim", bytes.NewReader(b))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Origin", w.origin)
	resp, err := c.http.Do(req)
	if err != nil {
		w.t.Fatal(err)
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, string(body), resp.Header
}

// enter opens the wiki for a signed-in client, failing the test if refused.
func (w *wikiFixture) enter(c *client) {
	w.t.Helper()
	code, st := w.openCode(c)
	if st != 200 {
		w.t.Fatalf("open refused: %d", st)
	}
	if st, body, _ := w.claim(c, code); st != 200 {
		w.t.Fatalf("claim: %d %s", st, body)
	}
}

// install uploads a version as a fresh admin.
func (w *wikiFixture) install(zip []byte) map[string]any {
	w.t.Helper()
	boss := w.browser()
	boss.login("boss")
	code, out := boss.upload(zip)
	if code != 200 {
		w.t.Fatalf("install: %d %v", code, out)
	}
	if code, o := boss.do("POST", "/api/wiki/readers", map[string]any{"openToGMs": true}); code != 200 {
		w.t.Fatalf("open to GMs: %d %v", code, o)
	}
	return out
}

// auditDetails are the audit log's lines of an action, oldest first.
func (f *fixture) auditDetails(action string) []string {
	f.t.Helper()
	rows, err := f.db.Query(`SELECT username || ' | ' || via || ' | ' || detail FROM gm_audit WHERE action = ? ORDER BY id`, action)
	if err != nil {
		f.t.Fatal(err)
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var s string
		rows.Scan(&s)
		out = append(out, s)
	}
	return out
}
