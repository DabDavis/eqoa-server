package gmweb

import (
	"bytes"
	"encoding/json"
	"io"
	"log"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// wikiHeadersOK checks the headers every wiki answer carries.
func wikiHeadersOK(t *testing.T, what string, h http.Header) {
	t.Helper()
	want := map[string]string{
		"Cache-Control":              "no-store, private",
		"X-Robots-Tag":               "noindex, nofollow, noarchive",
		"Referrer-Policy":            "no-referrer",
		"X-Content-Type-Options":     "nosniff",
		"X-Frame-Options":            "DENY",
		"Cross-Origin-Opener-Policy": "same-origin",
	}
	for k, v := range want {
		if h.Get(k) != v {
			t.Errorf("%s: %s = %q, want %q", what, k, h.Get(k), v)
		}
	}
	csp := h.Get("Content-Security-Policy")
	if csp != wikiCSP && csp != wikiEnterCSP {
		t.Errorf("%s: CSP %q", what, csp)
	}
	for k := range h {
		if strings.HasPrefix(k, "Access-Control-") || k == "Etag" || k == "Last-Modified" || k == "Expires" && h.Get(k) != "" {
			t.Errorf("%s: %s sent", what, k)
		}
	}
}

// Nothing new is served, made or listed with gm.wiki off: the default, and
// Live's config.
func TestTheWikiIsOffUnlessConfigured(t *testing.T) {
	f := newFixture(t)
	if f.s.wiki != nil {
		t.Fatal("the wiki is on without its config")
	}
	boss := f.browser()
	boss.login("boss")
	for _, p := range []string{"/api/wiki/state", "/api/wiki/open", "/api/wiki/upload", "/api/wiki/upload-key", "/api/wiki/keys"} {
		if code, _ := boss.do("POST", p, map[string]any{}); code != 404 {
			t.Errorf("%s with the wiki off: %d", p, code)
		}
	}
	var n int
	f.db.QueryRow(`SELECT COUNT(*) FROM sqlite_master WHERE name LIKE 'gm_wiki%'`).Scan(&n)
	if n != 0 {
		t.Fatalf("%d wiki tables made with the wiki off", n)
	}
	_, out := boss.do("GET", "/api/auth/session", nil)
	if _, ok := out["wiki"]; ok {
		t.Fatal("the session offers a wiki that is off")
	}
}

// Only a GM or an admin signed in to a browser with an authenticator code
// reads the wiki; everyone else, every way, is refused with nothing of it.
func TestOnlyAGMSignedInWithACodeReadsTheWiki(t *testing.T) {
	w := newWikiFixture(t)
	w.install(wikiZip(t, "v1"))

	// a GM and an admin with a code read it
	for _, who := range []string{"gm", "boss"} {
		c := w.browser()
		c.loginMFA(who)
		w.enter(c)
		if st, body, _ := w.wikiGet(c, "/"); st != 200 || !strings.Contains(body, "Test wiki v1") {
			t.Fatalf("%s reads the index: %d %.80s", who, st, body)
		}
	}

	// nobody signed in, and a player (no panel at all)
	anon := w.browser()
	if st, body, _ := w.wikiGet(anon, "/index.html"); st != 401 || strings.Contains(body, "wiki v1") {
		t.Fatalf("nobody: %d %s", st, body)
	}
	player := w.browser()
	if code, _ := player.do("POST", "/api/auth/login", map[string]any{"username": "player", "password": testPassword}); code != 401 {
		t.Fatalf("a player signed in to the panel: %d", code)
	}

	// a GM without an authenticator
	w.addAccount(12, "gmplain", 1)
	gmNoCode := w.browser()
	gmNoCode.login("gmplain")
	if _, st := w.openCode(gmNoCode); st != 403 {
		t.Fatalf("a GM without a code opened the wiki: %d", st)
	}

	// a tester, a sub GM and a storyteller, each with an authenticator
	w.newTester()
	w.addAccount(8, "subby", 0)
	w.setTester("subby", true)
	mustExec(t, w.db, `UPDATE gm_testers SET subgm = 1 WHERE accountid = 8`)
	w.addAccount(6, "sage", 0)
	w.setStoryteller("sage", true)
	for _, who := range []string{"tess", "subby", "sage"} {
		c := w.browser()
		c.loginMFA(who)
		if _, st := w.openCode(c); st != 403 {
			t.Errorf("%s opened the wiki: %d", who, st)
		}
	}

	// API, OAuth and MCP tokens, and the upload key, open nothing
	boss := w.browser()
	boss.login("boss")
	tok := boss.workToken("t", "admin")
	if code, _ := w.bearer(tok).do("POST", "/api/wiki/open", map[string]any{}); code != 403 {
		t.Fatalf("an API token opened the wiki: %d", code)
	}
	w.enrolTOTP(2)
	_, ot := oauthTokens(t, w.fixture, "gm", "write", totpNow(testTOTPSecret))
	if code, _ := w.bearer(ot["access_token"].(string)).do("POST", "/api/wiki/open", map[string]any{}); code != 403 {
		t.Fatalf("an OAuth token opened the wiki: %d", code)
	}
	if isErr, text := atMCP(w.bearer(tok), "wiki_open", `{}`); !isErr {
		t.Fatalf("MCP has a wiki tool: %s", text)
	}
	for _, op := range w.s.opList {
		if strings.Contains(op.Name, "wiki") {
			t.Fatalf("the wiki is an operation: %s", op.Name)
		}
	}
	_, k := boss.do("POST", "/api/wiki/keys", map[string]any{"action": "create", "name": "ci", "days": 1})
	key := k["key"].(string)
	for _, h := range []map[string]string{{"Authorization": "Bearer " + tok}, {"Authorization": "Bearer " + key}, {wikiKeyHeader: key}} {
		if st, body, _ := w.wikiDo(anon, "GET", "/index.html", h); st != 401 || strings.Contains(body, "wiki v1") {
			t.Fatalf("the wiki with %v: %d", h, st)
		}
	}

	// a GM in the wiki: banned, demoted, the authenticator removed, signed out
	for _, tc := range []struct {
		name string
		do   func(c *client)
		want int
	}{
		{"banned", func(*client) { mustExec(t, w.db, `UPDATE accountinfo SET acctstatus = -1 WHERE accountid = 9`) }, 403},
		{"demoted", func(*client) { mustExec(t, w.db, `UPDATE accountinfo SET acctlevel = 0 WHERE accountid = 9`) }, 403},
		{"authenticator removed", func(c *client) {
			code, out := c.do("POST", "/api/auth/totp", map[string]any{"action": "disable", "code": totpNow(testTOTPSecret)})
			if code != 200 {
				t.Fatalf("remove: %d %v", code, out)
			}
		}, 403},
		{"signed out", func(c *client) { c.do("POST", "/api/auth/logout", map[string]any{}) }, 401},
	} {
		mustExec(t, w.db, `DELETE FROM accountinfo WHERE accountid = 9`)
		mustExec(t, w.db, `DELETE FROM characters WHERE accountid = 9`)
		w.addAccount(9, "gm9", 1)
		c := w.browser()
		c.loginMFA("gm9")
		w.enter(c)
		if st, _, _ := w.wikiGet(c, "/town/inn.html"); st != 200 {
			t.Fatalf("%s: before: %d", tc.name, st)
		}
		mustExec(t, w.db, `UPDATE gm_totp SET last_step = 0 WHERE accountid = 9`)
		tc.do(c)
		if st, body, _ := w.wikiGet(c, "/town/inn.html"); st != tc.want || strings.Contains(body, "inn") {
			t.Fatalf("%s: %d (want %d) %s", tc.name, st, tc.want, body)
		}
		// and it stays shut, the cookie's session gone
		if st, _, _ := w.wikiGet(c, "/style.css"); st == 200 {
			t.Fatalf("%s: a file after", tc.name)
		}
	}
}

// A first version is read by nobody but its test readers (admins included:
// on a server whose every GM is an admin) until an admin opens it to the GMs;
// closing it shuts the GMs out at once.
func TestTheWikiIsClosedUntilOpened(t *testing.T) {
	w := newWikiFixture(t)
	boss := w.browser()
	boss.login("boss")
	if st, out := boss.upload(wikiZip(t, "v1")); st != 200 {
		t.Fatalf("upload: %d %v", st, out)
	}
	gm := w.browser()
	gm.loginMFA("gm")
	if _, st := w.openCode(gm); st != 403 {
		t.Fatalf("a GM before it is opened: %d", st)
	}
	if _, st := w.openCode(boss); st != 403 {
		t.Fatalf("an admin before it is opened, not a test reader: %d", st)
	}
	if st, _ := gm.do("POST", "/api/wiki/readers", map[string]any{"closedReaders": []string{"gm"}}); st != 403 {
		t.Fatalf("a GM named itself a test reader: %d", st)
	}
	if st, _ := boss.do("POST", "/api/wiki/readers", map[string]any{"closedReaders": []string{"player"}}); st != 400 {
		t.Fatalf("a player as a test reader: %d", st)
	}
	if st, out := boss.do("POST", "/api/wiki/readers", map[string]any{"closedReaders": []string{"boss"}}); st != 200 {
		t.Fatalf("test reader: %d %v", st, out)
	}
	w.enter(boss)
	if st, _, _ := w.wikiGet(boss, "/"); st != 200 {
		t.Fatalf("the test reader: %d", st)
	}
	if _, st := w.openCode(gm); st != 403 {
		t.Fatalf("a GM while closed: %d", st)
	}
	if st, _ := gm.do("POST", "/api/wiki/readers", map[string]any{"openToGMs": true}); st != 403 {
		t.Fatalf("a GM opened it: %d", st)
	}
	boss.do("POST", "/api/wiki/readers", map[string]any{"openToGMs": true})
	w.enter(gm)
	if st, _, _ := w.wikiGet(gm, "/"); st != 200 {
		t.Fatalf("a GM after it is opened: %d", st)
	}
	boss.do("POST", "/api/wiki/readers", map[string]any{"openToGMs": false})
	if st, _, _ := w.wikiGet(gm, "/"); st != 403 {
		t.Fatalf("a GM after it is closed again: %d", st)
	}
	if st, _, _ := w.wikiGet(boss, "/"); st != 200 {
		t.Fatalf("the test reader after it is closed again: %d", st)
	}
	lines := strings.Join(w.auditDetails("wiki"), "\n")
	for _, want := range []string{"opened the wiki to every GM", "closed the wiki to all but its test readers", "test readers while closed: boss"} {
		if !strings.Contains(lines, want) {
			t.Fatalf("audit lacks %q: %s", want, lines)
		}
	}
}

// Every kind of file by a direct link, with and without a sign-in; the
// refusal the same whether the file exists or not; the headers on every
// answer; nothing cached.
func TestEveryWikiAnswerHasItsHeadersAndRefusesAlike(t *testing.T) {
	w := newWikiFixture(t)
	w.install(wikiZip(t, "v1"))
	gm := w.browser()
	gm.loginMFA("gm")
	w.enter(gm)
	anon := w.browser()

	types := map[string]string{
		"/":              "text/html; charset=utf-8",
		"/index.html":    "text/html; charset=utf-8",
		"/town/":         "text/html; charset=utf-8",
		"/town/inn.html": "text/html; charset=utf-8",
		"/style.css":     "text/css; charset=utf-8",
		"/app.js":        "text/javascript; charset=utf-8",
		"/manifest.json": "application/json; charset=utf-8",
	}
	missing := []string{"/nope.html", "/town/nope.css", "/x.js", "/Index.html", "/a.png", "/api/auth/session",
		"/mcp", "/oauth/authorize", "/api/wiki/upload", "/_gm/other", "/town", "/%2e%2e/index.html"}
	var refusal string
	for path, ct := range types {
		st, body, h := w.wikiGet(gm, path)
		if st != 200 || h.Get("Content-Type") != ct || body == "" {
			t.Errorf("GM %s: %d %q", path, st, h.Get("Content-Type"))
		}
		wikiHeadersOK(t, "GM "+path, h)
		st, body, h = w.wikiGet(anon, path)
		if st != 401 {
			t.Errorf("anonymous %s: %d", path, st)
		}
		wikiHeadersOK(t, "anonymous "+path, h)
		if refusal == "" {
			refusal = body
		} else if body != refusal {
			t.Errorf("anonymous %s: a different refusal %q", path, body)
		}
	}
	for _, path := range missing {
		st, body, h := w.wikiGet(gm, path)
		if st == 200 {
			t.Errorf("GM %s served: %.80s", path, body)
		}
		wikiHeadersOK(t, "GM missing "+path, h)
		st, body, h = w.wikiGet(anon, path)
		if st != 401 || body != refusal {
			t.Errorf("anonymous missing %s: %d %q", path, st, body)
		}
		wikiHeadersOK(t, "anonymous missing "+path, h)
	}
	// other methods; the handoff's own paths
	for _, m := range []string{"POST", "PUT", "DELETE", "OPTIONS"} {
		st, _, h := w.wikiDo(gm, m, "/index.html", nil)
		if st != 405 {
			t.Errorf("%s: %d", m, st)
		}
		wikiHeadersOK(t, m, h)
	}
	for _, p := range []string{"/_gm/enter", "/_gm/enter.js"} {
		st, body, h := w.wikiGet(anon, p)
		if st != 200 || strings.Contains(body, "wiki v1") {
			t.Errorf("%s: %d", p, st)
		}
		wikiHeadersOK(t, p, h)
	}
	st, _, h := w.wikiGet(anon, "/_gm/claim")
	if st != 405 {
		t.Errorf("GET claim: %d", st)
	}
	wikiHeadersOK(t, "GET claim", h)
	st, _, h = w.claim(anon, "wc_nothing")
	if st != 401 {
		t.Errorf("a made-up code: %d", st)
	}
	wikiHeadersOK(t, "a made-up code", h)
	// HEAD has the headers and no body
	if st, body, h := w.wikiDo(gm, "HEAD", "/index.html", nil); st != 200 || body != "" {
		t.Errorf("HEAD: %d %q", st, body)
	} else {
		wikiHeadersOK(t, "HEAD", h)
	}
}

// The handoff's code: once, for a minute, for the session that made it; the
// wiki's cookie is no good on the panel and the panel's none on the wiki.
func TestTheWikiCodeWorksOnceForItsSession(t *testing.T) {
	w := newWikiFixture(t)
	w.install(wikiZip(t, "v1"))
	a := w.browser()
	a.loginMFA("gm")

	// used twice
	code, _ := w.openCode(a)
	if st, _, h := w.claim(a, code); st != 200 || !strings.Contains(h.Get("Set-Cookie"), "HttpOnly") ||
		!strings.Contains(h.Get("Set-Cookie"), "SameSite=Strict") || !strings.Contains(h.Get("Set-Cookie"), "Path=/") {
		t.Fatalf("claim: %d %q", st, h.Get("Set-Cookie"))
	}
	other := w.browser()
	if st, _, _ := w.claim(other, code); st != 401 {
		t.Fatalf("a code used twice: %d", st)
	}
	// expired
	code, _ = w.openCode(a)
	w.s.wiki.hmu.Lock()
	w.s.wiki.codes[hashToken(code)].expires = time.Now().Add(-time.Second)
	w.s.wiki.hmu.Unlock()
	if st, _, _ := w.claim(other, code); st != 401 {
		t.Fatalf("an expired code: %d", st)
	}
	// from another origin
	code, _ = w.openCode(a)
	req, _ := http.NewRequest("POST", w.wts.URL+"/_gm/claim", strings.NewReader(`{"code":"`+code+`"}`))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Origin", w.ts.URL)
	if resp, _ := other.http.Do(req); resp.StatusCode != 403 {
		t.Fatalf("a claim from the panel's origin: %d", resp.StatusCode)
	}
	// a code is its session's: claimed in another browser, it reads as that
	// session, and ends with it
	b := w.browser()
	b.loginMFA("boss")
	code, _ = w.openCode(a)
	if st, _, _ := w.claim(other, code); st != 200 {
		t.Fatalf("claim in another browser: %d", st)
	}
	w.enter(b)
	a.do("POST", "/api/auth/logout", map[string]any{})
	if st, _, _ := w.wikiGet(other, "/"); st != 401 {
		t.Fatalf("a code's wiki session outlived the panel session that made it: %d", st)
	}
	if st, _, _ := w.wikiGet(b, "/"); st != 200 {
		t.Fatalf("another GM's wiki closed with it: %d", st)
	}
	// a code made before signing out is dead after
	c := w.browser()
	c.loginMFA("gm")
	code, _ = w.openCode(c)
	c.do("POST", "/api/auth/logout", map[string]any{})
	if st, _, _ := w.claim(c, code); st != 401 {
		t.Fatalf("a code after signing out: %d", st)
	}

	// the wiki's cookie alone on the panel; the panel's alone on the wiki
	d := w.browser()
	d.loginMFA("boss")
	w.enter(d)
	panelURL, _ := url.Parse(w.ts.URL)
	var wikiCookie, panelCookie *http.Cookie
	for _, ck := range d.http.Jar.Cookies(panelURL) {
		switch ck.Name {
		case w.s.wikiCookieName():
			wikiCookie = ck
		case w.s.cookieName():
			panelCookie = ck
		}
	}
	if wikiCookie == nil || panelCookie == nil || wikiCookie.Value == panelCookie.Value {
		t.Fatalf("cookies: %v %v", wikiCookie, panelCookie)
	}
	ask := func(base, path string, ck *http.Cookie) int {
		req, _ := http.NewRequest("GET", base+path, nil)
		req.AddCookie(ck)
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		return resp.StatusCode
	}
	if st := ask(w.ts.URL, "/api/auth/session", wikiCookie); st != 401 {
		t.Fatalf("the wiki's cookie on the panel: %d", st)
	}
	if st := ask(w.ts.URL, "/api/auth/session", &http.Cookie{Name: w.s.cookieName(), Value: wikiCookie.Value}); st != 401 {
		t.Fatalf("the wiki's cookie's value as the panel's: %d", st)
	}
	if st := ask(w.wts.URL, "/index.html", panelCookie); st != 401 {
		t.Fatalf("the panel's cookie on the wiki: %d", st)
	}
	if st := ask(w.wts.URL, "/index.html", &http.Cookie{Name: w.s.wikiCookieName(), Value: panelCookie.Value}); st != 401 {
		t.Fatalf("the panel's cookie's value as the wiki's: %d", st)
	}
	if st := ask(w.wts.URL, "/index.html", wikiCookie); st != 200 {
		t.Fatalf("the wiki's own cookie: %d", st)
	}
}

// A page on the wiki's host (another origin of the same site, whose requests
// carry the panel's SameSite=Strict cookie) gets nothing from the panel: no
// read with CORS, no change without the CSRF token, none from its origin
// with it, and no GET anywhere changes anything.
func TestAWikiPageCannotUseThePanel(t *testing.T) {
	w := newWikiFixture(t)
	boss := w.browser()
	boss.login("boss")
	send := func(method, path, origin, site, ctype string, csrf bool, body string) (int, http.Header, string) {
		req, _ := http.NewRequest(method, w.ts.URL+path, strings.NewReader(body))
		if origin != "" {
			req.Header.Set("Origin", origin)
		}
		if site != "" {
			req.Header.Set("Sec-Fetch-Site", site)
		}
		if ctype != "" {
			req.Header.Set("Content-Type", ctype)
		}
		if csrf {
			req.Header.Set(csrfHeader, boss.csrf)
		}
		resp, err := boss.http.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		b, _ := io.ReadAll(resp.Body)
		return resp.StatusCode, resp.Header, string(b)
	}
	// the session (with its CSRF token) read from the wiki's origin
	st, h, body := send("GET", "/api/auth/session", w.origin, "same-site", "", false, "")
	if st != 403 || strings.Contains(body, boss.csrf) || h.Get("Access-Control-Allow-Origin") != "" {
		t.Fatalf("the session read from the wiki's origin: %d %q %.80s", st, h.Get("Access-Control-Allow-Origin"), body)
	}
	// and a plain same-origin read still works
	if st, _, body := send("GET", "/api/auth/session", "", "same-origin", "", false, ""); st != 200 || !strings.Contains(body, boss.csrf) {
		t.Fatalf("the page's own read: %d", st)
	}
	// changes from the wiki's origin: a fetch, a form, plain text; with and without the token
	for _, tc := range []struct {
		path, ctype, body string
		csrf              bool
		site              string
	}{
		{"/api/op/update_row", "application/json", `{"table":"npcs","key":{"id":502},"values":{"npc_level":9}}`, true, "same-site"},
		{"/api/op/update_row", "application/json", `{"table":"npcs","key":{"id":502},"values":{"npc_level":9}}`, false, "same-site"},
		{"/api/op/update_row", "application/json", `{"table":"npcs","key":{"id":502},"values":{"npc_level":9}}`, true, ""},
		{"/api/op/update_row", "application/x-www-form-urlencoded", `table=npcs`, false, "same-site"},
		{"/api/op/update_row", "text/plain", `{"table":"npcs","key":{"id":502},"values":{"npc_level":9}}`, false, ""},
		{"/api/auth/logout", "text/plain", `{}`, false, "same-site"},
		{"/api/tokens", "application/json", `{"action":"create","name":"x","scope":"admin","days":1}`, true, "same-site"},
		{"/api/wiki/keys", "application/json", `{"action":"create","name":"x","days":1}`, true, "same-site"},
		{"/api/wiki/open", "application/json", `{}`, true, "same-site"},
		{"/api/wiki/upload", "application/zip", `PK`, true, "same-site"},
	} {
		st, h, body := send("POST", tc.path, w.origin, tc.site, tc.ctype, tc.csrf, tc.body)
		if st != 403 || h.Get("Access-Control-Allow-Origin") != "" {
			t.Errorf("POST %s from the wiki's origin (%s, csrf %v): %d %.100s", tc.path, tc.ctype, tc.csrf, st, body)
		}
	}
	var lvl int
	w.db.QueryRow(`SELECT npc_level FROM npcs WHERE id = 502`).Scan(&lvl)
	if lvl == 9 {
		t.Fatal("a change from the wiki's origin was made")
	}
	if st, _, _ := send("GET", "/api/auth/session", "", "same-origin", "", false, ""); st != 200 {
		t.Fatal("the session ended by another origin's request")
	}

	// no GET with the cookie changes anything: every route, every operation
	w.install(wikiZip(t, "v1"))
	before := w.digest()
	audits := len(w.auditDetails("wiki"))
	paths := []string{"/", "/index.html", "/api/auth/session", "/api/auth/login", "/api/auth/logout", "/api/auth/totp",
		"/api/auth/token", "/api/tokens", "/api/tokens?all=1", "/api/ops", "/api/openapi.json", "/api/guide", "/mcp",
		"/.well-known/oauth-authorization-server", "/oauth/register", "/oauth/token", "/oauth/revoke",
		"/api/shard/op/server_status", "/api/snapshot/x", "/api/wiki/state", "/api/wiki/open", "/api/wiki/upload",
		"/api/wiki/upload-key", "/api/wiki/rollback", "/api/wiki/keys", "/api/wiki/uploaders", "/api/wiki/pages"}
	for _, op := range w.s.opList {
		paths = append(paths, "/api/op/"+op.Name+"?dry_run=false&confirm=true")
	}
	for _, p := range paths {
		for _, site := range []string{"same-origin", "same-site"} {
			send("GET", p, w.origin, site, "", true, "")
		}
	}
	if w.digest() != before {
		t.Fatal("a GET changed the database")
	}
	if n := len(w.auditDetails("wiki")); n != audits {
		t.Fatal("a GET wrote a wiki audit line")
	}
	if st, _, _ := w.wikiGet(boss, "/"); st == 200 {
		t.Fatal("a GET opened the wiki")
	}
}

// Reading the wiki is not counted against the panel's per-account limit;
// each page opened is logged (no script, style or data), with no code or key
// in it or in the audit log or the server's log; admins alone read the counts.
func TestReadingTheWikiIsLoggedNotLimited(t *testing.T) {
	var logged bytes.Buffer
	log.SetOutput(&logged)
	defer log.SetOutput(os.Stderr)

	w := newWikiFixture(t)
	w.install(wikiZip(t, "v1"))
	gm := w.browser()
	gm.loginMFA("gm")
	code, _ := w.openCode(gm)
	if st, _, _ := w.claim(gm, code); st != 200 {
		t.Fatal("claim")
	}
	pages := 0
	for i := 0; i < 700; i++ {
		p := []string{"/", "/town/inn.html", "/style.css", "/app.js", "/manifest.json", "/town/"}[i%6]
		if st, _, _ := w.wikiGet(gm, p); st != 200 {
			t.Fatalf("read %d (%s): %d", i, p, st)
		}
		if strings.HasSuffix(p, ".html") || strings.HasSuffix(p, "/") {
			pages++
		}
	}
	// the panel is as quick and as open as before
	start := time.Now()
	if st, out := gm.op("server_status", nil); st != 200 {
		t.Fatalf("the panel after 700 wiki reads: %d %v", st, out)
	}
	if time.Since(start) > 2*time.Second {
		t.Fatal("the panel slowed")
	}

	// the page log: a line a page, who, which page, which version
	files, _ := filepath.Glob(filepath.Join(w.dir, "pagelog", "pages-*.log"))
	if len(files) != 1 {
		t.Fatalf("page log files: %v", files)
	}
	if fi, _ := os.Stat(files[0]); fi.Mode().Perm() != 0o600 {
		t.Fatalf("the page log's mode: %v", fi.Mode())
	}
	if fi, _ := os.Stat(w.dir); fi.Mode().Perm() != 0o700 {
		t.Fatalf("the wiki folder's mode: %v", fi.Mode())
	}
	raw, _ := os.ReadFile(files[0])
	lines := strings.Split(strings.TrimSpace(string(raw)), "\n")
	if len(lines) != pages {
		t.Fatalf("%d page lines for %d pages", len(lines), pages)
	}
	for _, l := range lines {
		if !strings.Contains(l, `"user":"gm"`) || !strings.Contains(l, `"version":"v1"`) || strings.Contains(l, ".css") || strings.Contains(l, ".js\"") {
			t.Fatalf("a page line: %s", l)
		}
	}
	// counts: an admin's alone
	if st, _ := gm.do("GET", "/api/wiki/pages", nil); st != 403 {
		t.Fatalf("a GM read the counts: %d", st)
	}
	boss := w.browser()
	boss.login("boss")
	st, out := boss.do("GET", "/api/wiki/pages?days=7", nil)
	days, _ := out["days"].([]any)
	if st != 200 || len(days) != 1 {
		t.Fatalf("counts: %d %v", st, out)
	}
	c := days[0].(map[string]any)["counts"].([]any)[0].(map[string]any)
	if c["who"] != "gm (#2)" || int(c["pages"].(float64)) != pages {
		t.Fatalf("counts: %v", c)
	}
	// a key made and used: its value nowhere in the logs
	_, k := boss.do("POST", "/api/wiki/keys", map[string]any{"action": "create", "name": "ci-key", "days": 1})
	key := k["key"].(string)
	if st, out := w.browser().uploadAs("/api/wiki/upload-key", wikiZip(t, "v2"), shaHex(wikiZip(t, "v2")), key); st != 200 {
		t.Fatalf("key upload: %d %v", st, out)
	}
	var audit strings.Builder
	for _, a := range [][]string{w.auditDetails("wiki"), w.auditDetails("login")} {
		audit.WriteString(strings.Join(a, "\n"))
	}
	all := string(raw) + audit.String() + logged.String()
	for what, secret := range map[string]string{"code": code, "key": key, "key hash": hashToken(key), "code hash": hashToken(code)} {
		if strings.Contains(all, secret) {
			t.Fatalf("the %s is in a log", what)
		}
	}
	if !strings.Contains(audit.String(), "wikikey:ci-key") {
		t.Fatalf("the key's upload is not in the audit log by its name:\n%s", audit.String())
	}
	if strings.Contains(logged.String(), "inn") {
		t.Fatal("a page's name is in the server's log")
	}
}

// Requests another site's page makes (a same-site neighbour's included) get
// nothing from the wiki host but its handoff page; the handoff's claim only
// from its own page.
func TestTheWikiHostRefusesOtherSitesRequests(t *testing.T) {
	w := newWikiFixture(t)
	w.install(wikiZip(t, "v1"))
	gm := w.browser()
	gm.loginMFA("gm")
	w.enter(gm)
	for _, site := range []string{"same-site", "cross-site"} {
		st, body, h := w.wikiDo(gm, "GET", "/town/inn.html", map[string]string{"Sec-Fetch-Site": site})
		if st != 403 || strings.Contains(body, "inn") {
			t.Fatalf("%s: %d", site, st)
		}
		wikiHeadersOK(t, site, h)
		for _, p := range []string{"/_gm/enter", "/_gm/enter.js"} {
			if st, _, _ := w.wikiDo(gm, "GET", p, map[string]string{"Sec-Fetch-Site": site}); st != 200 {
				t.Fatalf("%s %s: %d", site, p, st)
			}
		}
	}
	for _, site := range []string{"same-origin", "none", ""} {
		if st, _, _ := w.wikiDo(gm, "GET", "/town/inn.html", map[string]string{"Sec-Fetch-Site": site}); st != 200 {
			t.Fatalf("%q: %d", site, st)
		}
	}
	// no page line for the refused ones
	files, _ := filepath.Glob(filepath.Join(w.dir, "pagelog", "pages-*.log"))
	raw, _ := os.ReadFile(files[0])
	if n := strings.Count(string(raw), "\n"); n != 3 {
		t.Fatalf("%d page lines, want 3", n)
	}
	code, _ := w.openCode(gm)
	req, _ := http.NewRequest("POST", w.wts.URL+"/_gm/claim", strings.NewReader(`{"code":"`+code+`"}`))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Origin", w.origin)
	req.Header.Set("Sec-Fetch-Site", "same-site")
	if resp, _ := http.DefaultClient.Do(req); resp.StatusCode != 403 {
		t.Fatalf("a claim another site's page made: %d", resp.StatusCode)
	}
}

// The Wiki page's state shows the version only to those who may read or
// upload it, and never an address.
func TestTheWikiStateShowsOnlyWhatTheAccountMay(t *testing.T) {
	w := newWikiFixture(t)
	boss := w.browser()
	boss.login("boss")
	if st, _ := boss.upload(wikiZip(t, "v1")); st != 200 {
		t.Fatal("upload")
	}
	// closed: a GM sees no version
	gm := w.browser()
	gm.loginMFA("gm")
	if _, out := gm.do("GET", "/api/wiki/state", nil); out["current"] != nil || out["versions"] != nil {
		t.Fatalf("a GM of a closed wiki: %v", out)
	}
	boss.do("POST", "/api/wiki/readers", map[string]any{"openToGMs": true})
	if _, out := gm.do("GET", "/api/wiki/state", nil); out["current"] == nil || out["versions"] != nil {
		t.Fatalf("a GM of an open wiki: %v", out)
	}
	// a GM without a code, a tester: nothing
	w.addAccount(12, "gmplain", 1)
	plain := w.browser()
	plain.login("gmplain")
	w.newTester()
	tess := w.browser()
	tess.loginMFA("tess")
	for name, c := range map[string]*client{"a GM without a code": plain, "a tester": tess} {
		if _, out := c.do("GET", "/api/wiki/state", nil); out["current"] != nil || out["versions"] != nil {
			t.Fatalf("%s: %v", name, out)
		}
	}
	// an uploader alone: the versions, no address anywhere
	w.addAccount(11, "uploader", 0)
	boss.do("POST", "/api/wiki/uploaders", map[string]any{"account": "uploader", "on": true})
	up := w.browser()
	up.loginMFA("uploader")
	_, out := up.do("GET", "/api/wiki/state", nil)
	if out["versions"] == nil {
		t.Fatalf("an uploader: %v", out)
	}
	for name, c := range map[string]*client{"admin": boss, "gm": gm, "uploader": up} {
		code, raw := c.do("GET", "/api/wiki/state", nil)
		b, _ := json.Marshal(raw)
		if code != 200 || strings.Contains(string(b), `"ip"`) || strings.Contains(string(b), `"127.0.0.1"`) {
			t.Fatalf("%s sees an address: %s", name, b)
		}
	}
	if st, _ := os.ReadFile(filepath.Join(w.dir, "state.json")); strings.Contains(string(st), "127.0.0.1") {
		t.Fatal("state.json keeps an address")
	}
}

// The wiki holds a session to the authenticator it signed in with: one
// removed and enrolled again, by any way, shuts an older session out.
func TestTheWikiNeedsTheCurrentAuthenticator(t *testing.T) {
	w := newWikiFixture(t)
	w.install(wikiZip(t, "v1"))
	gm := w.browser()
	gm.loginMFA("gm")
	w.enter(gm)
	if st, _, _ := w.wikiGet(gm, "/"); st != 200 {
		t.Fatal("before")
	}
	// removed and enrolled again behind the panel's back (admin SQL, a tool)
	mustExec(t, w.db, `UPDATE gm_totp SET enabled = ? WHERE accountid = 2`, stamp(time.Now().Add(time.Hour)))
	if st, _, _ := w.wikiGet(gm, "/"); st != 403 {
		t.Fatalf("a session of the old enrolment: %d", st)
	}
	if _, st := w.openCode(gm); st != 403 {
		t.Fatalf("a code for a session of the old enrolment: %d", st)
	}
	// a new sign-in with the new one reads it
	gm2 := w.browser()
	mustExec(t, w.db, `UPDATE gm_totp SET last_step = 0 WHERE accountid = 2`)
	code, out := gm2.do("POST", "/api/auth/login", map[string]any{"username": "gm", "password": testPassword, "code": totpNow(testTOTPSecret)})
	if code != 200 {
		t.Fatalf("sign-in: %d %v", code, out)
	}
	gm2.csrf = out["csrf"].(string)
	w.enter(gm2)
	// a session read back after a restart (enrolment unknown): an enrolment
	// older than the session passes, a newer one does not
	w.s.sessions.mu.Lock()
	for _, ss := range w.s.sessions.m {
		ss.mfaEnrol = ""
	}
	w.s.sessions.mu.Unlock()
	mustExec(t, w.db, `UPDATE gm_totp SET enabled = ? WHERE accountid = 2`, stamp(time.Now().Add(-time.Hour)))
	if st, _, _ := w.wikiGet(gm2, "/"); st != 200 {
		t.Fatalf("an older enrolment after a restart: %d", st)
	}
	mustExec(t, w.db, `UPDATE gm_totp SET enabled = ? WHERE accountid = 2`, stamp(time.Now().Add(time.Hour)))
	if st, _, _ := w.wikiGet(gm2, "/"); st != 403 {
		t.Fatalf("a newer enrolment after a restart: %d", st)
	}
}

// The wiki's folder is never among the backups, the served payloads or
// worlds, or in a git repository.
func TestTheWikiFolderMustBePrivate(t *testing.T) {
	w := newWikiFixture(t)
	tmp := t.TempDir()
	os.MkdirAll(filepath.Join(tmp, "repo", ".git"), 0o700)
	patches := filepath.Join(tmp, "patches")
	worlds := filepath.Join(tmp, "worlds")
	for _, tc := range []struct{ dir, want string }{
		{filepath.Join(w.s.backupDir(), "wiki"), "inside the backups"},
		{filepath.Join(tmp, "repo", "a", "wiki"), "inside a git repository"},
		{filepath.Join(patches, "wiki"), "patch payloads"},
		{filepath.Join(worlds, "x", "wiki"), "served worlds"},
	} {
		d := withWikiDir(w.s.d, tc.dir)
		d.Config.Patch.Dir, d.Config.Patch.WorldsDir = patches, worlds
		if _, err := New(d); err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%s: %v", tc.dir, err)
		}
	}
	d := withWikiDir(w.s.d, filepath.Join(tmp, "private", "wiki"))
	d.Config.Patch.Dir, d.Config.Patch.WorldsDir = patches, worlds
	if _, err := New(d); err != nil {
		t.Fatalf("a private folder: %v", err)
	}
}
