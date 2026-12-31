package gmweb

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"log"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/coder/websocket"
	"github.com/eqoa/server/internal/shardchat"
)

// The connections between Heirloom and another server, each its own: the players'
// chat (a shardchat.Bridge to each), and with Vanilla the mail and the Board of Memories (shardpost.Link).
const (
	shardChatPath = "/api/shard/chat/v1"
	shardPostPath = "/api/shard/post/v1"
)
const chatKeyHeader = "X-EQOA-Chat-Key"

// shardSocket is this server's end of one.
type shardSocket interface {
	Serve(context.Context, *websocket.Conn) error
}

// A connection's credential cannot authorize a GM operation, nor the other
// connection.
func shardCredential(key, path string) string {
	mac := hmac.New(sha256.New, []byte(key))
	mac.Write([]byte(path))
	return hex.EncodeToString(mac.Sum(nil))
}

func chatCredential(key string) string { return shardCredential(key, shardChatPath) }

// chatPeer is realm's panel as Heirloom knows it: on this machine, with its
// key. what names the connection it is for, in the log.
func (s *Server) chatPeer(realm shardchat.Realm, what string) *shardPeer {
	for _, p := range s.peers {
		if shardchat.FromConfig(p.id) != realm || p.key == "" {
			continue
		}
		u, err := url.Parse(p.url)
		if err != nil || !(strings.EqualFold(u.Hostname(), "localhost") || net.ParseIP(u.Hostname()).IsLoopback()) {
			log.Printf("%s: %s's panel must have a loopback URL", what, realm.Title())
			return nil
		}
		return p
	}
	return nil
}

// Heirloom already knows the other servers' loopback panels and keys. One
// connection to each over that route carries player chat both ways, including
// replies after a restart.
func (s *Server) startShardChat() {
	if s.d.Chat == nil || s.d.Chat.Home != shardchat.Sandbox {
		return
	}
	for _, realm := range s.d.Chat.Home.Peers() {
		if p := s.chatPeer(realm, "Shard chat"); p != nil {
			if p.noChat {
				log.Printf("Shard chat: none with %s (gm.other_shards no_chat)", realm.Title())
				continue
			}
			go s.connectShard("Shard chat", p, shardChatPath, s.d.Chat.To(realm), nil)
		}
	}
}

// pairShardPost says whether the panels name each other, before a player can
// read the board: until Live's is connected, its board is closed, not empty.
func (s *Server) pairShardPost() {
	if s.d.Post == nil {
		return
	}
	switch s.d.Post.Home {
	case shardchat.Sandbox:
		s.d.Post.SetPaired(s.chatPeer(shardchat.Vanilla, "Shard post") != nil)
	case shardchat.Vanilla:
		s.d.Post.SetPaired(s.shardKey != "")
	}
}

// The mail and the board go the chat's way. A Live from before them (404) is
// no one to ask: Heirloom's board and mail go on alone, as before.
func (s *Server) startShardPost() {
	if s.d.Post == nil || s.d.Post.Home != shardchat.Sandbox {
		return
	}
	if p := s.chatPeer(shardchat.Vanilla, "Shard post"); p != nil {
		go s.connectShard("Shard post", p, shardPostPath, s.d.Post, func() { s.d.Post.SetPaired(false) })
	}
}

// connectShard keeps link connected to p's panel at path. unknown, when given,
// is called each time that panel answers that it has no such path.
func (s *Server) connectShard(what string, p *shardPeer, path string, link shardSocket, unknown func()) {
	opts := &websocket.DialOptions{
		HTTPClient: shardClient, // direct, no proxy or redirects
		HTTPHeader: http.Header{chatKeyHeader: {shardCredential(p.key, path)}},
	}
	ctx := s.chatCtx
	title := shardchat.FromConfig(p.id).Title()
	reported := false
	for ctx.Err() == nil {
		dialCtx, cancel := context.WithTimeout(ctx, 3*time.Second)
		c, resp, err := websocket.Dial(dialCtx, p.url+path, opts)
		cancel()
		if err == nil {
			log.Printf("%s: connected to %s", what, title)
			err = link.Serve(ctx, c)
			reported = false
		} else if unknown != nil && resp != nil && resp.StatusCode == http.StatusNotFound {
			unknown()
		}
		if !reported && ctx.Err() == nil {
			log.Printf("%s: disconnected from %s, reconnecting: %v", what, title, err)
			reported = true
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(3 * time.Second):
		}
	}
}

func (s *Server) handleShardChat(w http.ResponseWriter, r *http.Request) {
	link := s.d.Chat.To(shardchat.Sandbox)
	if link == nil {
		http.NotFound(w, r)
		return
	}
	s.acceptShard(w, r, "shard chat", shardChatPath, link)
}

func (s *Server) handleShardPost(w http.ResponseWriter, r *http.Request) {
	if s.d.Post == nil || s.d.Post.Home != shardchat.Vanilla {
		http.NotFound(w, r)
		return
	}
	s.acceptShard(w, r, "shard post", shardPostPath, s.d.Post)
}

// acceptShard takes Heirloom's connection at path, on a server it connects to.
func (s *Server) acceptShard(w http.ResponseWriter, r *http.Request, what, path string, link shardSocket) {
	if s.shardKey == "" {
		http.NotFound(w, r)
		return
	}
	if !handedFromHere(r) || r.Header.Get("Origin") != "" ||
		!hmac.Equal([]byte(r.Header.Get(chatKeyHeader)), []byte(shardCredential(s.shardKey, path))) {
		http.Error(w, what+" unavailable", http.StatusForbidden)
		return
	}
	c, err := websocket.Accept(w, r, nil)
	if err == nil {
		_ = link.Serve(s.chatCtx, c)
	}
}
