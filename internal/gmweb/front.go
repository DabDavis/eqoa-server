package gmweb

// The front (-role panel; config gm.front; the owner, 2026-12-22: "if you can
// decouple the gm panel also"): the panel GMs reach, in a process of its own
// with no game world. It signs GMs in, keeps the work board, the personal
// boards and the wiki, and hands every other call for this shard to the game
// server's own panel on this machine (gm.front.own_url), as it hands the other
// shards' calls to theirs (forward.go). A game server stopped takes its
// shard's calls with it, never the panel.

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net/http"
	"slices"
	"strings"
	"time"
)

// initFront sets up the game server's own panel, which this shard's calls go
// to. A key that cannot be read leaves that way shut, saying why, never the
// panel (initShards).
func (s *Server) initFront() error {
	if _, err := s.cfg.Behind(); err != nil {
		return err
	}
	p := &shardPeer{id: s.ownShard(), label: s.ownLabel(), url: strings.TrimRight(strings.TrimSpace(s.cfg.Front.OwnURL), "/")}
	if key, err := readShardKey(s.cfg.Front.KeyFile); err != nil {
		p.keyErr = fmt.Sprintf("this panel has no key for the %s server's own panel (gm.front.key_file): %v", p.label, err)
		log.Printf("GM panel: %s", p.keyErr)
	} else {
		p.key = key
	}
	s.front = p
	return nil
}

// runHere runs an operation of this panel's shard: in this process, or, from a
// front, by the game server's own panel. The boards and the work board are the
// front's own; a name no operation has, and a GM yet to enrol an
// authenticator, are refused here (run).
func (s *Server) runHere(a *actor, name string, raw json.RawMessage, r *http.Request) (any, error) {
	if _, ok := s.ops[name]; !ok || s.front == nil || hereOnlyOps[name] || a.mustEnrol {
		return s.run(a, name, raw, r)
	}
	return s.forward(s.front, a, name, raw, s.publicBase(r))
}

// handedBaseKey carries a handed call's Base to publicBase.
type handedBaseKey struct{}

var snapshotClient = &http.Client{
	// a panel on this machine: no proxy, no redirect followed; a large file
	Transport:     &http.Transport{Proxy: nil},
	CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
}

// proxySnapshot answers a snapshot link that an operation made on a panel this
// one hands calls to (forward.go), by asking those panels: whether one of them
// had it.
func (s *Server) proxySnapshot(w http.ResponseWriter, r *http.Request) bool {
	panels := slices.Clone(s.peers)
	if s.front != nil {
		panels = slices.Insert(panels, 0, s.front)
	}
	for _, p := range panels {
		ctx, cancel := context.WithTimeout(r.Context(), 30*time.Minute)
		defer cancel()
		req, err := http.NewRequestWithContext(ctx, r.Method, p.url+r.URL.EscapedPath(), nil)
		if err != nil {
			continue
		}
		resp, err := snapshotClient.Do(req)
		if err != nil {
			continue
		}
		defer resp.Body.Close()
		if resp.StatusCode == http.StatusNotFound {
			continue
		}
		for _, h := range []string{"Content-Type", "Content-Disposition", "Content-Length", "Cache-Control"} {
			if v := resp.Header.Get(h); v != "" {
				w.Header().Set(h, v)
			}
		}
		_ = http.NewResponseController(w).SetWriteDeadline(time.Now().Add(30 * time.Minute))
		w.WriteHeader(resp.StatusCode)
		if _, err := io.Copy(w, resp.Body); err != nil {
			log.Printf("GM panel: a snapshot from the %s shard's panel was cut off: %v", p.label, err)
		}
		return true
	}
	return false
}
