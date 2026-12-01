package shardpost

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/eqoa/server/internal/shardchat"
)

// join connects two links, and gives what cuts them apart.
func join(t *testing.T, sandbox, vanilla *Link) (cut func()) {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if c, err := websocket.Accept(w, r, nil); err == nil {
			_ = vanilla.Serve(ctx, c)
		}
	}))
	t.Cleanup(srv.Close)
	t.Cleanup(cancel)
	c, _, err := websocket.Dial(ctx, srv.URL, nil)
	if err != nil {
		t.Fatal(err)
	}
	go sandbox.Serve(ctx, c)
	for _, l := range []*Link{sandbox, vanilla} {
		connected(t, l, true)
	}
	return cancel
}

func connected(t *testing.T, l *Link, want bool) {
	t.Helper()
	for deadline := time.Now().Add(3 * time.Second); ; time.Sleep(time.Millisecond) {
		l.mu.Lock()
		on := l.conn != nil
		l.mu.Unlock()
		if on == want {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("%s connected: %v, want %v", l.Home, on, want)
		}
	}
}

// Both servers ask and are answered at once, each its own answer. One the other server does not know, or cannot read,
// is an error that leaves the link up. An ask waiting as the link goes is answered ErrAway at once, as is every one
// after it; the pair is still one. The controls: a server with no other, and one never joined, ask no one.
func TestLink(t *testing.T) {
	sandbox, vanilla := New(shardchat.Sandbox), New(shardchat.Vanilla)
	hold := make(chan struct{})
	for _, l := range []*Link{sandbox, vanilla} {
		On(l, "shout", func(s string) string { return string(l.Home) + ":" + strings.ToUpper(s) })
	}
	On(vanilla, "hang", func(struct{}) bool { <-hold; return true })
	var none *Link
	if none.Paired() || New("").Paired() || sandbox.Paired() {
		t.Fatal("paired with no other server")
	}
	if _, err := Ask[string, string](sandbox, "shout", "x"); !errors.Is(err, ErrAway) {
		t.Fatalf("never joined: %v", err)
	}

	cut := join(t, sandbox, vanilla)
	if !sandbox.Paired() || !vanilla.Paired() {
		t.Fatal("joined and not paired")
	}
	var wg sync.WaitGroup
	for i := range 40 {
		for l, other := range map[*Link]string{sandbox: "v", vanilla: "s"} {
			wg.Add(1)
			go func() {
				defer wg.Done()
				if got, err := Ask[string, string](l, "shout", fmt.Sprint("a", i)); err != nil || got != fmt.Sprintf("%s:A%d", other, i) {
					t.Errorf("%s, %d: %q, %v", l.Home, i, got, err)
				}
			}()
		}
	}
	wg.Wait()
	if _, err := Ask[string, string](sandbox, "newer", "x"); err == nil || errors.Is(err, ErrAway) {
		t.Errorf("an op it does not know: %v", err)
	}
	if _, err := Ask[int, string](sandbox, "shout", 4); err == nil || errors.Is(err, ErrAway) {
		t.Errorf("an ask it cannot read: %v", err)
	}
	if got, err := Ask[string, string](sandbox, "shout", "still"); err != nil || got != "v:STILL" {
		t.Errorf("after them: %q, %v", got, err)
	}

	answered := make(chan error, 1)
	go func() {
		_, err := Ask[struct{}, bool](sandbox, "hang", struct{}{})
		answered <- err
	}()
	for deadline := time.Now().Add(3 * time.Second); ; time.Sleep(time.Millisecond) {
		sandbox.mu.Lock()
		n := len(sandbox.pending)
		sandbox.mu.Unlock()
		if n == 1 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("the ask never went")
		}
	}
	start := time.Now()
	cut()
	if err := <-answered; !errors.Is(err, ErrAway) || time.Since(start) >= askWait {
		t.Errorf("the link gone: %v after %v", err, time.Since(start))
	}
	close(hold)
	connected(t, sandbox, false)
	connected(t, vanilla, false)
	start = time.Now()
	if _, err := Ask[string, string](sandbox, "shout", "x"); !errors.Is(err, ErrAway) || time.Since(start) > askWait/2 {
		t.Errorf("after it: %v after %v", err, time.Since(start))
	}
	if !sandbox.Paired() {
		t.Error("a link lost is a pair ended")
	}
	join(t, sandbox, vanilla)
	if got, err := Ask[string, string](vanilla, "shout", "again"); err != nil || got != "s:AGAIN" {
		t.Errorf("joined again: %q, %v", got, err)
	}
}
