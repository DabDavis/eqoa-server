// Package shardpost is how one game server asks the other for what their players share: the mail between them
// (handlers/mailshard.go) and the one Board of Memories (handlers/memoryshard.go).
//
// It is a connection of its own, beside the chat's (shardchat.Bridge) and over the same two panels (gmweb/shardchat.go).
// A server from before it would end the chat's at the first frame it did not know, every few seconds, while one
// of the two had been updated and the other not.
package shardpost

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sync"
	"sync/atomic"
	"time"

	"github.com/coder/websocket"
	"github.com/coder/websocket/wsjson"
	"github.com/eqoa/server/internal/shardchat"
)

const (
	askWait    = 2 * time.Second // the player who asked waits this long at most, and no one else
	asksAtOnce = 128
	frameMost  = 8 << 20 // the board's whole list
)

// ErrAway is an ask the other server did not answer. It may still have done what was asked: the answer may be what
// was lost.
var ErrAway = errors.New("the other server did not answer")

// frame is an ask (Op) or the answer to the one of its ID. Neither is sent again on another connection.
type frame struct {
	ID   uint64
	Op   string          `json:",omitempty"`
	Body json.RawMessage `json:",omitempty"`
	Err  string          `json:",omitempty"`
}

// Link is this server's end.
type Link struct {
	Home shardchat.Realm

	paired  atomic.Bool
	answers map[string]func(json.RawMessage) (any, error)

	mu      sync.Mutex
	conn    *websocket.Conn
	next    uint64
	pending map[uint64]chan frame
}

func New(home shardchat.Realm) *Link {
	return &Link{Home: home, answers: map[string]func(json.RawMessage) (any, error){}, pending: map[uint64]chan frame{}}
}

// SetPaired is whether there is another server to ask: the panels name each other (gmweb), and the other one is not
// from before this.
func (l *Link) SetPaired(on bool) { l.paired.Store(on) }

// Paired is whether there is another server to ask, connected now or not. A nil Link has none.
func (l *Link) Paired() bool { return l != nil && l.Home.Other() != "" && l.paired.Load() }

// On has the other server's asks of op answered. An answer runs where the link is read, so it must ask nothing of the
// other server itself. Every op is set before the link is served.
func On[In, Out any](l *Link, op string, answer func(In) Out) {
	l.answers[op] = func(body json.RawMessage) (any, error) {
		var in In
		if err := json.Unmarshal(body, &in); err != nil {
			return nil, err
		}
		return answer(in), nil
	}
}

// Ask asks op of the other server and waits for its answer: askWait at most, not at all with none connected. No game
// or world lock may be held.
func Ask[In, Out any](l *Link, op string, in In) (out Out, err error) {
	body, err := json.Marshal(in)
	if err != nil {
		return out, err
	}
	if !l.Paired() {
		return out, ErrAway
	}
	l.mu.Lock()
	c := l.conn
	if c == nil || len(l.pending) >= asksAtOnce {
		l.mu.Unlock()
		return out, ErrAway
	}
	l.next++
	id, answer := l.next, make(chan frame, 1)
	l.pending[id] = answer
	l.mu.Unlock()
	defer func() {
		l.mu.Lock()
		delete(l.pending, id)
		l.mu.Unlock()
	}()
	ctx, cancel := context.WithTimeout(context.Background(), askWait)
	defer cancel()
	if err := wsjson.Write(ctx, c, frame{ID: id, Op: op, Body: body}); err != nil {
		return out, ErrAway
	}
	select {
	case f, ok := <-answer:
		switch {
		case !ok:
			return out, ErrAway
		case f.Err != "":
			return out, fmt.Errorf("the other server: %s: %s", op, f.Err)
		}
		return out, json.Unmarshal(f.Body, &out)
	case <-ctx.Done():
		return out, ErrAway
	}
}

// Serve owns c until it closes or ctx ends.
func (l *Link) Serve(ctx context.Context, c *websocket.Conn) error {
	defer c.CloseNow()
	c.SetReadLimit(frameMost)
	l.mu.Lock()
	if l.conn != nil {
		l.mu.Unlock()
		return errors.New("already connected")
	}
	l.conn = c
	l.mu.Unlock()
	l.SetPaired(true)
	defer func() {
		l.mu.Lock()
		l.conn = nil
		for id, ch := range l.pending {
			close(ch)
			delete(l.pending, id)
		}
		l.mu.Unlock()
	}()
	for {
		var f frame
		if err := wsjson.Read(ctx, c, &f); err != nil {
			return err
		}
		if f.Op == "" {
			l.mu.Lock()
			if ch := l.pending[f.ID]; ch != nil {
				ch <- f
				delete(l.pending, f.ID)
			}
			l.mu.Unlock()
			continue
		}
		writeCtx, cancel := context.WithTimeout(ctx, askWait)
		err := wsjson.Write(writeCtx, c, l.answer(f))
		cancel()
		if err != nil {
			return err
		}
	}
}

// answer answers f. One that cannot be leaves the link up: the other server may be newer.
func (l *Link) answer(f frame) frame {
	out := frame{ID: f.ID}
	do := l.answers[f.Op]
	if do == nil {
		out.Err = "not known here"
		return out
	}
	v, err := do(f.Body)
	if err == nil {
		out.Body, err = json.Marshal(v)
	}
	if err != nil {
		out.Err = err.Error()
	}
	return out
}
