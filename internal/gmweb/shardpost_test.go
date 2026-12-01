package gmweb

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"github.com/eqoa/server/internal/config"
	"github.com/eqoa/server/internal/shardchat"
	"github.com/eqoa/server/internal/shardpost"
)

// The two panels join the servers' mail and board. They are a pair from the start, connected or not, so that Live's
// board is closed until it is. A Live from before them (404) ends the pair on Heirloom, whose own goes on
// alone, until Live is updated. The control: a panel that names no other is no pair.
func TestShardPostPanelConnection(t *testing.T) {
	key := filepath.Join(t.TempDir(), "key")
	if err := os.WriteFile(key, []byte(testShardKey), 0600); err != nil {
		t.Fatal(err)
	}
	panel := func(cfg config.GMConfig) *Server {
		ctx, cancel := context.WithCancel(context.Background())
		t.Cleanup(cancel)
		post := shardpost.New(shardchat.FromConfig(cfg.ShardID))
		shardpost.On(post, "who", func(struct{}) string { return cfg.ShardID })
		s := &Server{cfg: cfg, d: Deps{Post: post}, chatCtx: ctx, stopChat: cancel}
		if err := s.initShards(); err != nil {
			t.Fatal(err)
		}
		s.pairShardPost()
		return s
	}
	if panel(config.GMConfig{ShardID: "heirloom"}).d.Post.Paired() || panel(config.GMConfig{ShardID: "live"}).d.Post.Paired() ||
		panel(config.GMConfig{ShardID: "other", ShardKeyFile: key}).d.Post.Paired() {
		t.Fatal("a pair with no other server")
	}

	live := panel(config.GMConfig{ShardID: "live", ShardKeyFile: key})
	var updated atomic.Bool
	var asked atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		asked.Add(1)
		if !updated.Load() {
			http.NotFound(w, r)
			return
		}
		live.Handler().ServeHTTP(w, r)
	}))
	t.Cleanup(srv.Close)
	box := panel(config.GMConfig{ShardID: "heirloom", OtherShards: []config.GMShardPanel{{Name: "live", URL: srv.URL, KeyFile: key}}})
	if !box.d.Post.Paired() || !live.d.Post.Paired() {
		t.Fatal("named and not a pair")
	}
	box.startShardPost()
	live.startShardPost() // it waits to be connected to
	until := func(what string, is func() bool) {
		t.Helper()
		for deadline := time.Now().Add(10 * time.Second); !is(); time.Sleep(5 * time.Millisecond) {
			if time.Now().After(deadline) {
				t.Fatal(what)
			}
		}
	}
	until("an older Live is still asked", func() bool { return asked.Load() > 0 && !box.d.Post.Paired() })

	updated.Store(true)
	for s, other := range map[*Server]string{box: "live", live: "heirloom"} {
		until("never joined", func() bool {
			got, err := shardpost.Ask[struct{}, string](s.d.Post, "who", struct{}{})
			return err == nil && got == other
		})
		if !s.d.Post.Paired() {
			t.Errorf("%s: joined and not a pair", s.cfg.ShardID)
		}
	}
}

// The mail's and the board's connection is taken from this machine alone, by its own credential: not the GM key, not
// the chat's; nor does the chat take theirs. Heirloom, and a server with no link, take none.
func TestShardPostAcceptsOnlyTheLocalPeer(t *testing.T) {
	post, chat := shardpost.New(shardchat.Vanilla), shardchat.New(shardchat.Vanilla, nil)
	ours := shardCredential(testShardKey, shardPostPath)
	ask := func(s *Server, path, address, key, proxy, origin string) int {
		r := httptest.NewRequest(http.MethodGet, path, nil)
		r.RemoteAddr = address
		r.Header.Set(chatKeyHeader, key)
		if proxy != "" {
			r.Header.Set("X-Forwarded-For", proxy)
		}
		if origin != "" {
			r.Header.Set("Origin", origin)
		}
		w := httptest.NewRecorder()
		s.Handler().ServeHTTP(w, r)
		return w.Code
	}
	live := &Server{d: Deps{Post: post, Chat: chat}, shardKey: testShardKey}
	for _, c := range []struct{ name, path, address, key, proxy, origin string }{
		{"no credential", shardPostPath, "127.0.0.1:1234", "", "", ""},
		{"the GM key", shardPostPath, "127.0.0.1:1234", testShardKey, "", ""},
		{"the chat's", shardPostPath, "127.0.0.1:1234", chatCredential(testShardKey), "", ""},
		{"the post's, for the chat", shardChatPath, "127.0.0.1:1234", ours, "", ""},
		{"a proxy", shardPostPath, "127.0.0.1:1234", ours, "192.0.2.1", ""},
		{"not local", shardPostPath, "192.0.2.1:1234", ours, "", ""},
		{"a browser", shardPostPath, "127.0.0.1:1234", ours, "", "http://localhost"},
	} {
		if got := ask(live, c.path, c.address, c.key, c.proxy, c.origin); got != http.StatusForbidden {
			t.Errorf("%s: %d", c.name, got)
		}
	}
	// the control: the right credential, refused only as the request is no websocket's
	if got := ask(live, shardPostPath, "127.0.0.1:1234", ours, "", ""); got != http.StatusUpgradeRequired {
		t.Errorf("the right credential: %d", got)
	}
	for name, s := range map[string]*Server{
		"no key":   {d: Deps{Post: post}},
		"no link":  {shardKey: testShardKey},
		"Heirloom": {d: Deps{Post: shardpost.New(shardchat.Sandbox)}, shardKey: testShardKey},
	} {
		if got := ask(s, shardPostPath, "127.0.0.1:1234", ours, "", ""); got != http.StatusNotFound {
			t.Errorf("%s: %d", name, got)
		}
	}
}
