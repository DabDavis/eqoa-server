package gmweb

import (
	"archive/zip"
	"bytes"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// Who uploads and rolls back: an admin and an account with the permission,
// each signed in with a code; the key uploads and nothing else; the
// permission gives nothing else.
func TestWhoUploadsAndRollsBackTheWiki(t *testing.T) {
	w := newWikiFixture(t)
	v1, v2 := wikiZip(t, "v1"), wikiZip(t, "v2")
	boss := w.browser()
	boss.login("boss")
	if st, out := boss.upload(v1); st != 200 {
		t.Fatalf("an admin with a code: %d %v", st, out)
	}

	// refused: nobody, a GM, a GM with a code, an admin without one, the
	// roles below a GM, every token
	anon := w.browser()
	if st, _ := anon.upload(v2); st != 401 {
		t.Fatalf("nobody: %d", st)
	}
	gm := w.browser()
	gm.login("gm")
	if st, _ := gm.upload(v2); st != 403 {
		t.Fatalf("a GM: %d", st)
	}
	gmc := w.browser()
	gmc.loginMFA("gm")
	if st, _ := gmc.upload(v2); st != 403 {
		t.Fatalf("a GM with a code: %d", st)
	}
	w.addAccount(10, "boss2", 2)
	bossNoCode := w.browser()
	if st, _ := bossNoCode.do("POST", "/api/auth/login", map[string]any{"username": "boss2", "password": testPassword}); st != 200 {
		t.Fatal("boss2 sign-in")
	}
	_, sess := bossNoCode.do("GET", "/api/auth/session", nil)
	bossNoCode.csrf = sess["csrf"].(string)
	if st, _ := bossNoCode.upload(v2); st != 403 {
		t.Fatalf("an admin without a code: %d", st)
	}
	w.newTester()
	tess := w.browser()
	tess.loginMFA("tess")
	if st, _ := tess.upload(v2); st != 403 {
		t.Fatalf("a tester: %d", st)
	}
	tok := boss.workToken("t", "admin")
	if st, _ := w.bearer(tok).upload(v2); st != 403 {
		t.Fatalf("an admin's API token: %d", st)
	}
	if st, _ := w.bearer(tok).do("POST", "/api/wiki/rollback", map[string]any{"sha256": shaHex(v1)}); st != 403 {
		t.Fatalf("a token's rollback: %d", st)
	}

	// the permission alone: a player's account given it
	w.addAccount(11, "uploader", 0)
	if st, out := boss.do("POST", "/api/wiki/uploaders", map[string]any{"account": "uploader", "on": true}); st != 200 {
		t.Fatalf("grant: %d %v", st, out)
	}
	if st, _ := gmc.do("POST", "/api/wiki/uploaders", map[string]any{"account": "gm", "on": true}); st != 403 {
		t.Fatalf("a GM granted the permission: %d", st)
	}
	upNoCode := w.browser()
	upNoCode.login("uploader")
	if st, _ := upNoCode.upload(v2); st != 403 {
		t.Fatalf("the permission without a code: %d", st)
	}
	up := w.browser()
	up.loginMFA("uploader")
	_, s := up.do("GET", "/api/auth/session", nil)
	if role := s["user"].(map[string]any)["role"]; role != roleWikiUploader {
		t.Fatalf("its role: %v", role)
	}
	if st, out := up.upload(v2); st != 200 {
		t.Fatalf("the permission with a code uploads: %d %v", st, out)
	}
	if st, out := up.do("POST", "/api/wiki/rollback", map[string]any{"sha256": shaHex(v1)}); st != 200 {
		t.Fatalf("the permission with a code rolls back: %d %v", st, out)
	}
	if _, st := w.openCode(up); st != 403 {
		t.Fatalf("the permission alone reads the wiki: %d", st)
	}
	for _, op := range []string{"server_status", "search", "update_row", "audit_log", "list_tables", "work_board"} {
		if st, _ := up.op(op, map[string]any{}); st != 403 {
			t.Errorf("the permission alone calls %s: %d", op, st)
		}
	}
	for _, p := range []string{"/api/wiki/keys", "/api/wiki/pages", "/api/wiki/uploaders"} {
		if st, _ := up.do("GET", p, nil); st != 403 {
			t.Errorf("the permission alone reads %s: %d", p, st)
		}
	}
	if st, _ := up.do("POST", "/api/tokens", map[string]any{"action": "create", "name": "x", "scope": "read", "days": 1}); st != 403 {
		t.Fatalf("the permission alone makes a token: %d", st)
	}
	w.enrolTOTP(11)
	if st, _ := w.browser().do("POST", "/api/auth/token", map[string]any{"username": "uploader", "password": testPassword,
		"code": totpNow(testTOTPSecret), "name": "x"}); st != 403 {
		t.Fatalf("the permission alone signs a terminal in: %d", st)
	}
	w.enrolTOTP(11)
	if _, ot := oauthTokens(t, w.fixture, "uploader", "read", totpNow(testTOTPSecret)); ot["access_token"] != nil {
		t.Fatal("the permission alone connects an agent")
	}
	// a GM with the permission and a code uploads, and reads
	boss.do("POST", "/api/wiki/uploaders", map[string]any{"account": "gm", "on": true})
	if st, _ := gmc.upload(v2); st != 200 {
		t.Fatalf("a GM with the permission: %d", st)
	}
	// taken away: at once
	boss.do("POST", "/api/wiki/uploaders", map[string]any{"account": "uploader", "on": false})
	if st, _ := up.upload(v1); st != 401 {
		t.Fatalf("after the permission was taken: %d", st)
	}

	// the key: uploads; never rolls back, reads, or works anywhere else
	_, k := boss.do("POST", "/api/wiki/keys", map[string]any{"action": "create", "name": "ci", "days": 1})
	key := k["key"].(string)
	kc := w.browser()
	if st, out := kc.uploadAs("/api/wiki/upload-key", v1, shaHex(v1), key); st != 200 {
		t.Fatalf("the key uploads: %d %v", st, out)
	}
	for _, tc := range []struct{ method, path string }{
		{"POST", "/api/wiki/rollback"}, {"GET", "/api/wiki/state"}, {"POST", "/api/wiki/open"}, {"GET", "/api/wiki/keys"},
		{"POST", "/api/wiki/upload"}, {"POST", "/api/op/server_status"}, {"GET", "/api/ops"}, {"POST", "/mcp"},
		{"GET", "/api/tokens"}, {"GET", "/api/auth/session"}, {"POST", "/api/wiki/readers"}, {"GET", "/api/wiki/pages"},
	} {
		for _, hdr := range []string{"Authorization", wikiKeyHeader} {
			req, _ := http.NewRequest(tc.method, w.ts.URL+tc.path, strings.NewReader(`{"sha256":"`+shaHex(v2)+`"}`))
			req.Header.Set("Content-Type", "application/json")
			if hdr == "Authorization" {
				req.Header.Set(hdr, "Bearer "+key)
			} else {
				req.Header.Set(hdr, key)
			}
			resp, err := http.DefaultClient.Do(req)
			if err != nil {
				t.Fatal(err)
			}
			resp.Body.Close()
			if resp.StatusCode < 400 {
				t.Errorf("the key (%s) at %s %s: %d", hdr, tc.method, tc.path, resp.StatusCode)
			}
		}
	}
	// the key in the address is no key
	if st, _ := kc.uploadAs("/api/wiki/upload-key?key="+key, v2, shaHex(v2), ""); st != 401 {
		t.Fatalf("the key in the address: %d", st)
	}
	// cancelled: at once
	boss.do("POST", "/api/wiki/keys", map[string]any{"action": "revoke", "id": k["id"]})
	if st, _ := kc.uploadAs("/api/wiki/upload-key", v2, shaHex(v2), key); st != 401 {
		t.Fatalf("a cancelled key: %d", st)
	}
	// expired
	_, k2 := boss.do("POST", "/api/wiki/keys", map[string]any{"action": "create", "name": "old", "days": 1})
	mustExec(t, w.db, `UPDATE gm_wiki_keys SET expires = ? WHERE id = ?`, stamp(time.Now().Add(-time.Minute)), k2["id"])
	if st, _ := kc.uploadAs("/api/wiki/upload-key", v2, shaHex(v2), k2["key"].(string)); st != 401 {
		t.Fatalf("an expired key: %d", st)
	}
	// its maker no longer an admin
	_, k3 := boss.do("POST", "/api/wiki/keys", map[string]any{"action": "create", "name": "made", "days": 1})
	mustExec(t, w.db, `UPDATE accountinfo SET acctlevel = 1 WHERE accountid = 1`)
	if st, _ := kc.uploadAs("/api/wiki/upload-key", v2, shaHex(v2), k3["key"].(string)); st != 401 {
		t.Fatalf("a key of a demoted maker: %d", st)
	}
	mustExec(t, w.db, `UPDATE accountinfo SET acctlevel = 2 WHERE accountid = 1`)
	// keys are an admin's with a code to make
	if st, _ := gmc.do("POST", "/api/wiki/keys", map[string]any{"action": "create", "name": "x", "days": 1}); st != 403 {
		t.Fatalf("a GM made a key: %d", st)
	}
	if st, _ := bossNoCode.do("POST", "/api/wiki/keys", map[string]any{"action": "create", "name": "x", "days": 1}); st != 403 {
		t.Fatalf("an admin without a code made a key: %d", st)
	}
	// the list shows no value or hash
	_, list := boss.do("GET", "/api/wiki/keys", nil)
	if s := fmt.Sprint(list); strings.Contains(s, key) || strings.Contains(s, hashToken(key)) {
		t.Fatal("the key list shows a key")
	}
	// wrong keys again and again: limited by address
	bad := 0
	for i := 0; i < 15; i++ {
		st, _ := kc.uploadAs("/api/wiki/upload-key", v2, shaHex(v2), wikiKeyPrefix+fmt.Sprint(i))
		if st == 429 {
			bad++
		}
	}
	if bad == 0 {
		t.Fatal("wrong keys are not limited")
	}
	// wrong keys: one audit line an address a window, not one a try
	keyLines := func() int {
		n := 0
		for _, l := range w.auditDetails("wiki") {
			if strings.HasPrefix(l, "(upload key)") {
				n++
			}
		}
		return n
	}
	if n := keyLines(); n != 1 {
		t.Fatalf("%d audit lines for %d wrong keys", n, 19)
	}
	w.s.wiki.hmu.Lock()
	w.s.wiki.wrongKeys["127.0.0.1"].written = time.Now().Add(-wrongKeyEvery - time.Second)
	w.s.wiki.hmu.Unlock()
	w.s.wiki.badKeys = newBucketLimiter(1000, 1000)
	kc.uploadAs("/api/wiki/upload-key", v2, shaHex(v2), wikiKeyPrefix+"again")
	if n := keyLines(); n != 2 {
		t.Fatalf("after a window: %d key lines", n)
	}
	// the audit log: every step, by name
	lines := strings.Join(w.auditDetails("wiki"), "\n")
	for _, want := range []string{"wiki upload installed", "wiki rolled back", "gave the wiki upload permission to uploader",
		"took the wiki upload permission from uploader", "made wiki upload key", "cancelled wiki upload key", "wikikey:ci",
		"wiki upload refused: the account may not upload", "wiki upload refused: no upload key", "wrong upload keys from this address since"} {
		if !strings.Contains(lines, want) {
			t.Errorf("no audit line %q in:\n%s", want, lines)
		}
	}
	if strings.Contains(lines, key) {
		t.Fatal("a key in the audit log")
	}
}

// installedVersion is the version the wiki host serves now.
func (w *wikiFixture) installedVersion(c *client) string {
	w.t.Helper()
	_, body, _ := w.wikiGet(c, "/town/inn.html")
	return body
}

// A zip refused, an upload cut off, a full disk, two at once: the old
// version serves on, and nothing is left behind.
func TestAFailedUploadLeavesTheOldWiki(t *testing.T) {
	w := newWikiFixture(t)
	w.install(wikiZip(t, "v1"))
	gm := w.browser()
	gm.loginMFA("gm")
	w.enter(gm)
	boss := w.browser()
	boss.login("boss")
	serves := func(what string) {
		t.Helper()
		if v := w.installedVersion(gm); !strings.Contains(v, "version v1") {
			t.Fatalf("%s: the wiki now serves %q", what, v)
		}
	}
	still := func(what string) {
		t.Helper()
		serves(what)
		if left, _ := filepath.Glob(filepath.Join(w.dir, "tmp", "*")); len(left) != 0 {
			t.Fatalf("%s: left behind %v", what, left)
		}
	}
	v2 := wikiZip(t, "v2")

	// a wrong SHA-256, none, a refused zip
	if st, out := boss.uploadAs("/api/wiki/upload", v2, shaHex([]byte("other")), ""); st != 400 || !strings.Contains(fmt.Sprint(out), "SHA-256") {
		t.Fatalf("a wrong SHA-256: %d %v", st, out)
	}
	still("a wrong SHA-256")
	if st, _ := boss.uploadAs("/api/wiki/upload", v2, "", ""); st != 400 {
		t.Fatalf("no SHA-256: %d", st)
	}
	bad := buildZip(t, withManifest("v3", []zfile{{"index.html", "x"}, {"../escape.html", "x"}}))
	if st, out := boss.upload(bad); st != 422 || !strings.Contains(fmt.Sprint(out), "escape.html") {
		t.Fatalf("a bad zip: %d %v", st, out)
	}
	still("a bad zip")
	if lines := strings.Join(w.auditDetails("wiki"), "\n"); strings.Contains(lines, "escape.html") {
		t.Fatal("the audit log names a file of the zip")
	}

	// a full disk
	w.s.wiki.freeSpace = func(string) (int64, error) { return 10 << 20, nil }
	if st, _ := boss.upload(v2); st != http.StatusInsufficientStorage {
		t.Fatalf("a full disk: %d", st)
	}
	still("a full disk")
	w.s.wiki.freeSpace = func(string) (int64, error) { return 1 << 40, nil }

	// too big, as announced
	w.s.wiki.lim.MaxZip = 1000
	if st, _ := boss.upload(v2); st != 413 {
		t.Fatalf("over the size: %d", st)
	}
	w.s.wiki.lim = defaultWikiLimits
	still("too big")

	// cut off partway: the connection closed before the end
	conn, err := net.Dial("tcp", strings.TrimPrefix(w.ts.URL, "http://"))
	if err != nil {
		t.Fatal(err)
	}
	var ck string
	for _, c := range boss.http.Jar.Cookies(mustURL(t, w.ts.URL)) {
		ck += c.Name + "=" + c.Value + "; "
	}
	fmt.Fprintf(conn, "POST /api/wiki/upload HTTP/1.1\r\nHost: %s\r\nContent-Type: application/zip\r\nContent-Length: %d\r\n%s: %s\r\n%s: %s\r\nCookie: %s\r\n\r\n",
		strings.TrimPrefix(w.ts.URL, "http://"), len(v2), csrfHeader, boss.csrf, wikiSHAHeader, shaHex(v2), ck)
	conn.Write(v2[:len(v2)/2])
	time.Sleep(100 * time.Millisecond)
	conn.Close()
	deadline := time.Now().Add(5 * time.Second)
	for !strings.Contains(strings.Join(w.auditDetails("wiki"), "\n"), "interrupted") {
		if time.Now().After(deadline) {
			t.Fatalf("no interrupted line:\n%s", strings.Join(w.auditDetails("wiki"), "\n"))
		}
		time.Sleep(20 * time.Millisecond)
	}
	time.Sleep(50 * time.Millisecond)
	still("an upload cut off")

	// two at once: the second is refused while the first is in progress
	pr, pw := io.Pipe()
	t.Cleanup(func() { pw.CloseWithError(io.ErrUnexpectedEOF) })
	done := make(chan int, 1)
	go func() {
		req, _ := http.NewRequest("POST", w.ts.URL+"/api/wiki/upload", pr)
		req.ContentLength = int64(len(v2))
		req.Header.Set("Content-Type", "application/zip")
		req.Header.Set(csrfHeader, boss.csrf)
		req.Header.Set(wikiSHAHeader, shaHex(v2))
		resp, err := boss.http.Do(req)
		if err != nil {
			done <- 0
			return
		}
		resp.Body.Close()
		done <- resp.StatusCode
	}()
	pw.Write(v2[:100])
	time.Sleep(200 * time.Millisecond)
	other := w.browser()
	other.login("boss")
	if st, out := other.upload(v2); st != 409 {
		t.Fatalf("a second upload at once: %d %v", st, out)
	}
	if st, _ := other.do("POST", "/api/wiki/rollback", map[string]any{"sha256": shaHex(v2)}); st != 409 && st != 404 {
		t.Fatalf("a rollback during an upload: %d", st)
	}
	serves("during an upload")
	pw.Write(v2[100:])
	pw.Close()
	if st := <-done; st != 200 {
		t.Fatalf("the first upload: %d", st)
	}
	if v := w.installedVersion(gm); !strings.Contains(v, "version v2") {
		t.Fatalf("after the first upload: %q", v)
	}
	lines := strings.Join(w.auditDetails("wiki"), "\n")
	for _, want := range []string{"SHA-256 mismatch", "no expected SHA-256", "not enough free disk", "over the limit", "interrupted",
		"another upload or rollback was in progress", "entry 2: a path that leaves its folder"} {
		if !strings.Contains(lines, want) {
			t.Errorf("no audit line %q", want)
		}
	}
}

func mustURL(t *testing.T, s string) *url.URL {
	u, err := url.Parse(s)
	if err != nil {
		t.Fatal(err)
	}
	return u
}

// A slow upload of 100 MB takes the route's own time, while every other
// route keeps the panel's limits.
func TestASlowLargeUploadHasItsOwnTime(t *testing.T) {
	if testing.Short() {
		t.Skip("a 100 MB upload")
	}
	w := newWikiFixture(t)
	w.s.readTimeout, w.s.writeTimeout = time.Second, 2*time.Second
	ts := httptest.NewUnstartedServer(nil)
	ts.Config = w.s.newHTTPServer(w.s.Handler())
	ts.Start()
	t.Cleanup(ts.Close)
	w.ts = ts

	// 25 made-up pages of 4 MB, stored: 100 MB
	var files []zfile
	files = append(files, zfile{"index.html", "<p>big</p>"})
	page := strings.Repeat("<p>made-up text</p>\n", (4<<20)/20)
	for i := 0; i < 25; i++ {
		files = append(files, zfile{fmt.Sprintf("big/p%02d.html", i), page})
	}
	files = withManifest("big", files)
	var b bytes.Buffer
	zw := zip.NewWriter(&b)
	for _, f := range files {
		fw, _ := zw.CreateHeader(&zip.FileHeader{Name: f.name, Method: zip.Store})
		io.WriteString(fw, f.body)
	}
	zw.Close()
	big := b.Bytes()
	if len(big) < 100<<20 {
		t.Fatalf("only %d bytes", len(big))
	}

	boss := w.browser()
	boss.login("boss")
	slow := &slowReader{r: bytes.NewReader(big), chunk: len(big) / 30, every: 100 * time.Millisecond}
	req, _ := http.NewRequest("POST", ts.URL+"/api/wiki/upload", slow)
	req.ContentLength = int64(len(big))
	req.Header.Set("Content-Type", "application/zip")
	req.Header.Set(csrfHeader, boss.csrf)
	req.Header.Set(wikiSHAHeader, shaHex(big))
	start := time.Now()
	resp, err := boss.http.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	out, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != 200 || time.Since(start) < 2*time.Second {
		t.Fatalf("a slow 100 MB upload: %d after %v: %s", resp.StatusCode, time.Since(start), out)
	}
	// another route with a slow body is cut off at the panel's time
	slow2 := &slowReader{r: strings.NewReader(`{"username":"boss","password":"` + strings.Repeat("x", 100) + `"}`), chunk: 5, every: 200 * time.Millisecond}
	req, _ = http.NewRequest("POST", ts.URL+"/api/auth/login", slow2)
	req.ContentLength = int64(slow2.r.(*strings.Reader).Len())
	req.Header.Set("Content-Type", "application/json")
	resp, err = http.DefaultClient.Do(req)
	if err == nil {
		resp.Body.Close()
		if resp.StatusCode != 400 {
			t.Fatalf("a slow body elsewhere was taken: %d", resp.StatusCode)
		}
	}
	// and the 4 MiB limit stands elsewhere
	if st, _ := boss.do("POST", "/api/op/server_status", map[string]any{"x": strings.Repeat("y", 5<<20)}); st != 400 && st != 413 {
		t.Fatalf("a 5 MiB body elsewhere: %d", st)
	}
}

type slowReader struct {
	r     io.Reader
	chunk int
	every time.Duration
	n     int
}

// Read sleeps each time another chunk's worth has gone.
func (s *slowReader) Read(p []byte) (int, error) {
	if len(p) > s.chunk {
		p = p[:s.chunk]
	}
	n, err := s.r.Read(p)
	if (s.n+n)/s.chunk != s.n/s.chunk || s.chunk <= 16 {
		time.Sleep(s.every)
	}
	s.n += n
	return n, err
}

// A good upload and a rollback with no restart while a GM is reading; the
// version current survives a restart; at least five are kept, the oldest
// deleted and never the current.
func TestTheWikiSwitchesWhileReadAndSurvivesARestart(t *testing.T) {
	w := newWikiFixture(t)
	bigPage := strings.Repeat("<p>v1 long made-up page</p>\n", 200000) // ~5 MB of text: a read in progress
	if len(bigPage) > int(defaultWikiLimits.MaxFile) {
		bigPage = bigPage[:defaultWikiLimits.MaxFile-10]
	}
	v1 := wikiZip(t, "v1", zfile{"long.html", bigPage})
	w.install(v1)
	gm := w.browser()
	gm.loginMFA("gm")
	w.enter(gm)

	// a read of v1 begun
	req, _ := http.NewRequest("GET", w.wts.URL+"/long.html", nil)
	resp, err := gm.http.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	head := make([]byte, 1000)
	io.ReadFull(resp.Body, head)

	// v2 installed meanwhile, no restart
	boss := w.browser()
	boss.login("boss")
	if st, out := boss.upload(wikiZip(t, "v2")); st != 200 {
		t.Fatalf("v2: %d %v", st, out)
	}
	if v := w.installedVersion(gm); !strings.Contains(v, "version v2") {
		t.Fatalf("after the upload: %q", v)
	}
	rest, err := io.ReadAll(resp.Body)
	resp.Body.Close()
	if err != nil || string(head)+string(rest) != bigPage {
		t.Fatalf("the read in progress did not finish on v1: %v, %d bytes", err, len(head)+len(rest))
	}
	// rolled back, no restart
	if st, out := boss.do("POST", "/api/wiki/rollback", map[string]any{"sha256": shaHex(v1)}); st != 200 {
		t.Fatalf("rollback: %d %v", st, out)
	}
	if v := w.installedVersion(gm); !strings.Contains(v, "version v1") {
		t.Fatalf("after the rollback: %q", v)
	}
	// a rollback re-checks the kept zip's SHA-256
	v2sha := shaHex(wikiZip(t, "v2"))
	zp := w.s.wiki.zipPath(v2sha)
	good, _ := os.ReadFile(zp)
	os.WriteFile(zp, append(append([]byte{}, good...), 0), 0o600)
	if st, _ := boss.do("POST", "/api/wiki/rollback", map[string]any{"sha256": v2sha}); st != 409 {
		t.Fatalf("a rollback to a changed zip: %d", st)
	}
	os.WriteFile(zp, good, 0o600)

	// a restart: the same version, from the same folder
	w.s.stopWiki()
	s2, err := New(w.s.d)
	if err != nil {
		t.Fatal(err)
	}
	if cur := s2.wiki.cur.Load(); cur == nil || cur.meta.SHA256 != shaHex(v1) {
		t.Fatalf("after a restart: %+v", cur)
	}
	wts2 := httptest.NewServer(s2.WikiHandler())
	defer wts2.Close()
	s2.wiki.freeSpace = w.s.wiki.freeSpace

	// six more versions: five kept, the oldest gone, never the current
	for i := 3; i <= 8; i++ {
		if st, out := boss.upload(wikiZip(t, fmt.Sprintf("v%d", i))); st != 200 {
			t.Fatalf("v%d: %d %v", i, st, out)
		}
	}
	w.s.wiki.stateMu.Lock()
	vs := w.s.wiki.state.Versions
	cur := w.s.wiki.state.Current
	w.s.wiki.stateMu.Unlock()
	if len(vs) != 5 || cur != shaHex(wikiZip(t, "v8")) {
		t.Fatalf("%d kept, current %s", len(vs), cur)
	}
	zips, _ := filepath.Glob(filepath.Join(w.dir, "zips", "*.zip"))
	if len(zips) != 5 {
		t.Fatalf("%d zips on disk", len(zips))
	}
	if _, err := os.Stat(w.s.wiki.zipPath(shaHex(v1))); !os.IsNotExist(err) {
		t.Fatal("the oldest version's zip is still there")
	}
	if !strings.Contains(strings.Join(w.auditDetails("wiki"), "\n"), "wiki old version deleted") {
		t.Fatal("no audit line for a deleted version")
	}
	// the state the page shows: the manifest's fields, as given
	_, st := boss.do("GET", "/api/wiki/state", nil)
	c := st["current"].(map[string]any)
	if c["version"] != "v8" || c["rulesBuild"] != "rb-v8" || !strings.Contains(fmt.Sprint(c["data"]), "2000-01-01") ||
		c["uploadedBy"] != "boss" || c["files"].(float64) != 6 || c["pages"].(float64) != 3 {
		t.Fatalf("current: %v", c)
	}
	if len(st["versions"].([]any)) != 5 {
		t.Fatalf("versions: %v", st["versions"])
	}
	// a GM reader sees the current version, not the list
	_, gst := gm.do("GET", "/api/wiki/state", nil)
	if gst["current"] == nil || gst["versions"] != nil {
		t.Fatalf("a GM's state: %v", gst)
	}
}

// The snapshot leaves the wiki's tables out: no key hash, no permission.
func TestASnapshotLeavesTheWikiTablesOut(t *testing.T) {
	w := newWikiFixture(t)
	boss := w.browser()
	boss.login("boss")
	_, k := boss.do("POST", "/api/wiki/keys", map[string]any{"action": "create", "name": "ci", "days": 1})
	w.addAccount(11, "uploader", 0)
	boss.do("POST", "/api/wiki/uploaders", map[string]any{"account": "uploader", "on": true})
	w.install(wikiZip(t, "v1"))
	out := filepath.Join(t.TempDir(), "snap.db")
	if _, err := w.db.WriteSnapshot(out, "test"); err != nil {
		t.Fatal(err)
	}
	raw, _ := os.ReadFile(out)
	if bytes.Contains(raw, []byte(hashToken(k["key"].(string)))) || bytes.Contains(raw, []byte(k["key"].(string))) {
		t.Fatal("the key's hash is in the snapshot")
	}
	if bytes.Contains(raw, []byte("Test wiki v1")) {
		t.Fatal("the wiki is in the snapshot")
	}
	// and the wiki's folder is never among the backups
	if _, err := New(withWikiDir(w.s.d, filepath.Join(w.s.backupDir(), "wiki"))); err == nil || !strings.Contains(err.Error(), "inside the backups") {
		t.Fatalf("a wiki folder inside the backups: %v", err)
	}
}

func withWikiDir(d Deps, dir string) Deps {
	cfg := *d.Config
	cfg.GM.Wiki.Dir = dir
	d.Config = &cfg
	return d
}
