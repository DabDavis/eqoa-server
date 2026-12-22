package shardchat

import (
	"context"
	"errors"
	"sync"
	"time"

	"github.com/coder/websocket"
	"github.com/coder/websocket/wsjson"
)

const deliveryTimeout = 2 * time.Second

var errUnavailable = errors.New("shard chat unavailable")

// One authenticated connection carries both directions. A tell's ID matches
// its receipt to the waiting sender. Neither messages nor receipts are replayed
// on reconnect: the old recipient may already have seen the message.
type frame struct {
	ID      uint64   `json:",omitempty"`
	Message *Message `json:",omitempty"`
	Receipt *Receipt `json:",omitempty"`
}

// Chat is this server's end of every link it has.
type Chat struct {
	Home  Realm
	links []*Bridge
}

// New makes a link to each of home's peers. receive takes a message with the server it came from.
func New(home Realm, receive func(Realm, Message) Receipt) *Chat {
	c := &Chat{Home: home}
	for _, peer := range home.Peers() {
		c.links = append(c.links, &Bridge{Peer: peer, pending: make(map[uint64]chan Receipt),
			receive: func(m Message) Receipt { return receive(peer, m) }})
	}
	return c
}

// To is the link to peer, nil when this server has none.
func (c *Chat) To(peer Realm) *Bridge {
	if c == nil {
		return nil
	}
	for _, b := range c.links {
		if b.Peer == peer {
			return b
		}
	}
	return nil
}

// Shout sends m over every link at once, so a server that does not answer holds
// up no other's. It returns when each has it, which keeps a player's shouts in order.
func (c *Chat) Shout(m Message) {
	if c == nil {
		return
	}
	var wg sync.WaitGroup
	for _, b := range c.links {
		wg.Go(func() { _, _ = b.Send(m) })
	}
	wg.Wait()
}

// Bridge is the link to one other server.
type Bridge struct {
	Peer    Realm
	receive func(Message) Receipt

	mu      sync.Mutex
	conn    *websocket.Conn
	next    uint64
	pending map[uint64]chan Receipt
}

// Send returns immediately when disconnected. A shout completes on write, a
// tell when the recipient's server answers. No game/world lock is held here.
func (b *Bridge) Send(m Message) (Receipt, error) {
	b.mu.Lock()
	c := b.conn
	if c == nil || (m.Channel == "tell" && len(b.pending) >= 128) {
		b.mu.Unlock()
		return Receipt{}, errUnavailable
	}
	f := frame{Message: &m}
	var answer chan Receipt
	if m.Channel == "tell" {
		b.next++
		f.ID = b.next
		answer = make(chan Receipt, 1)
		b.pending[f.ID] = answer
	}
	b.mu.Unlock()
	if answer != nil {
		defer func() {
			b.mu.Lock()
			delete(b.pending, f.ID)
			b.mu.Unlock()
		}()
	}
	ctx, cancel := context.WithTimeout(context.Background(), deliveryTimeout)
	defer cancel()
	if err := wsjson.Write(ctx, c, f); err != nil {
		return Receipt{}, err
	}
	if answer == nil {
		return Receipt{}, nil
	}
	select {
	case r, ok := <-answer:
		if ok {
			return r, nil
		}
		return Receipt{}, errUnavailable
	case <-ctx.Done():
		return Receipt{}, ctx.Err()
	}
}

// Serve owns c until it closes or ctx ends. Incoming player text is passed
// straight to local delivery, never into a command parser or back to the peer.
func (b *Bridge) Serve(ctx context.Context, c *websocket.Conn) error {
	defer c.CloseNow()
	c.SetReadLimit(256 << 10) // one bounded chat line and up to four item snapshots
	b.mu.Lock()
	if b.conn != nil {
		b.mu.Unlock()
		return errors.New("shard chat already connected")
	}
	b.conn = c
	b.mu.Unlock()
	defer func() {
		b.mu.Lock()
		b.conn = nil
		for id, ch := range b.pending {
			close(ch)
			delete(b.pending, id)
		}
		b.mu.Unlock()
	}()
	for {
		var f frame
		if err := wsjson.Read(ctx, c, &f); err != nil {
			return err
		}
		switch {
		case f.Message != nil && f.Receipt == nil:
			m := f.Message
			if !((m.Channel == "tell" && f.ID != 0 && m.To != "") ||
				(m.Channel == "shout" && f.ID == 0 && m.To == "")) {
				return errors.New("invalid shard chat destination")
			}
			r := b.receive(*m)
			if f.ID != 0 {
				writeCtx, cancel := context.WithTimeout(ctx, deliveryTimeout)
				err := wsjson.Write(writeCtx, c, frame{ID: f.ID, Receipt: &r})
				cancel()
				if err != nil {
					return err
				}
			}
		case f.Receipt != nil && f.Message == nil && f.ID != 0:
			b.mu.Lock()
			if ch := b.pending[f.ID]; ch != nil {
				ch <- *f.Receipt
				delete(b.pending, f.ID)
			}
			b.mu.Unlock()
		default:
			return errors.New("invalid shard chat frame")
		}
	}
}
