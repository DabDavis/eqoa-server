package gmweb

import (
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"os"
	"strconv"
	"sync"
	"testing"
	"time"

	"github.com/eqoa/server/internal/config"
)

// TestWikiBrowserHarness runs the panel and the wiki host on fixed loopback
// ports for a real browser's test (tools/gmwiki_browser_test.py), with made-up
// accounts and no wiki installed: the script uploads its own made-up pages.
// Skipped unless EQOA_WIKI_HARNESS is set to how long to run ("5m").
//
//	EQOA_WIKI_HARNESS=5m EQOA_WIKI_HARNESS_LOG=/tmp/panel.jsonl go test ./internal/gmweb/ -run TestWikiBrowserHarness -timeout 10m
//
// The panel is http://gm.test.localhost:18081 and the wiki
// http://wiki.test.localhost:18083 (Chromium resolves *.localhost to
// loopback; the two are one site, as two hosts of one domain are). Account
// "boss" (admin), password "correct horse", the test authenticator secret
// JBSWY3DPEHPK3PXPJBSWY3DPEHPK3PXP. EQOA_WIKI_HARNESS_RELAXED=1 serves the
// wiki without its CSP, so that a page's requests reach the panel and the
// panel's own checks are what stop them.
func TestWikiBrowserHarness(t *testing.T) {
	dur, err := time.ParseDuration(os.Getenv("EQOA_WIKI_HARNESS"))
	if err != nil {
		t.Skip("EQOA_WIKI_HARNESS unset: no browser harness")
	}
	panelPort, wikiPort := 18081, 18083
	if p, err := strconv.Atoi(os.Getenv("EQOA_WIKI_HARNESS_PORT")); err == nil {
		panelPort, wikiPort = p, p+2
	}
	panelURL := fmt.Sprintf("http://gm.test.localhost:%d", panelPort)
	wikiURL := fmt.Sprintf("http://wiki.test.localhost:%d", wikiPort)
	w := newWikiFixtureWith(t, func(c *config.Config) {
		c.GM.PublicURL = panelURL
		c.GM.Wiki.PublicURL = wikiURL
	})
	w.enrolTOTP(1)
	w.enrolTOTP(2)

	// every request the panel answers, for the script to read
	var mu sync.Mutex
	var logf *os.File
	if p := os.Getenv("EQOA_WIKI_HARNESS_LOG"); p != "" {
		logf, _ = os.Create(p)
		defer logf.Close()
	}
	panel := w.s.Handler()
	logged := http.HandlerFunc(func(rw http.ResponseWriter, r *http.Request) {
		sr := &statusRecorder{ResponseWriter: rw, status: 200}
		panel.ServeHTTP(sr, r)
		if logf != nil {
			b, _ := json.Marshal(map[string]any{"method": r.Method, "path": r.URL.Path, "status": sr.status,
				"origin": r.Header.Get("Origin"), "site": r.Header.Get("Sec-Fetch-Site"), "mode": r.Header.Get("Sec-Fetch-Mode"),
				"dest": r.Header.Get("Sec-Fetch-Dest"), "cookie": r.Header.Get("Cookie") != ""})
			mu.Lock()
			logf.Write(append(b, '\n'))
			mu.Unlock()
		}
	})
	wiki := w.s.WikiHandler()
	if os.Getenv("EQOA_WIKI_HARNESS_RELAXED") == "1" {
		inner := wiki
		wiki = http.HandlerFunc(func(rw http.ResponseWriter, r *http.Request) {
			inner.ServeHTTP(&cspStripper{ResponseWriter: rw}, r)
		})
	}
	for _, l := range []struct {
		port int
		h    http.Handler
	}{{panelPort, logged}, {wikiPort, wiki}} {
		ln, err := net.Listen("tcp", fmt.Sprintf("127.0.0.1:%d", l.port))
		if err != nil {
			t.Fatal(err)
		}
		srv := w.s.newHTTPServer(l.h)
		go srv.Serve(ln)
		defer srv.Close()
	}
	t.Logf("panel %s, wiki %s, for %v", panelURL, wikiURL, dur)
	time.Sleep(dur)
}

type statusRecorder struct {
	http.ResponseWriter
	status int
}

func (s *statusRecorder) WriteHeader(code int) {
	s.status = code
	s.ResponseWriter.WriteHeader(code)
}

func (s *statusRecorder) Unwrap() http.ResponseWriter { return s.ResponseWriter }

// cspStripper drops the wiki's CSP (the harness's relaxed run only).
type cspStripper struct{ http.ResponseWriter }

func (c *cspStripper) WriteHeader(code int) {
	c.Header().Del("Content-Security-Policy")
	c.ResponseWriter.WriteHeader(code)
}

func (c *cspStripper) Write(b []byte) (int, error) {
	c.Header().Del("Content-Security-Policy")
	return c.ResponseWriter.Write(b)
}
