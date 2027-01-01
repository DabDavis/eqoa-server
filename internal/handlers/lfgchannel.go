package handlers

import (
	"log"
	"maps"
	"strings"
	"sync"

	"github.com/eqoa/server/internal/entity"
	"github.com/eqoa/server/internal/session"
)

// The LFG channel (jibrish, 2026-12-25: "create a new chat channel ... LFG ...
// It should work like shout chat otherwise, and people should be able to close
// the channel if they like"): "/l <text>" ("#l", and a PS2's "/t l <text>") is
// heard by everyone a shout is, the linked shards' players too, and is held to
// what a shout is (mutes, filters, /ignore, Slagbreath's limit, counted
// apart). "/l off" closes it for the character, kept over a logout and a
// restart, and "/l on" opens it. The Rust client may also keep it as the chat
// mode its plain text goes to, as Say or Shout is (ChatModeLFG). The group search's /lfg is another (lfg.go).

// lfgKind is the channel's name to the mutes, Snoop and the chat filter.
const lfgKind = "lfg"

// lfgSays follows the speaker's name: the client tells the channel by it
// (eqoa-rust-client-vanilla's chat.rs, kind_of).
const lfgSays = " tells LFG: "

// lfgRGB is its lines' colour, a light blue no other channel has.
var lfgRGB = [3]byte{120, 200, 255}

// The lines /l answers with.
const (
	lfgUsageLine  = "Type /l and your message to talk in LFG. /l off closes the channel, /l on opens it."
	lfgClosedLine = "LFG is closed: you no longer hear it. Type /l on to open it."
	lfgOpenLine   = "LFG is open. Type /l and your message to talk in it."
	lfgShutLine   = "You closed LFG. Type /l on to open it."
)

// lfgClosedStore is where /l off is kept (database.SQLiteDB).
type lfgClosedStore interface {
	LFGClosed() ([]uint32, error)
	SetLFGClosed(serverID uint32, on bool) error
}

// lfgChannel is the channel's state: who closed it, and Slagbreath's limit.
// Zone keeps its own in another (zonechat.go).
type lfgChannel struct {
	limits shoutLimits

	mu     sync.Mutex
	store  lfgClosedStore
	closed map[uint32]bool // by CharServerID
}

// SetLFGClosedStore sets where /l off is kept, and reads who has closed LFG.
func (h *ChatHandler) SetLFGClosedStore(s lfgClosedStore) {
	h.lfg.keepIn(s, "LFG")
}

// keepIn sets the channel's store, and reads who has closed it.
func (c *lfgChannel) keepIn(s lfgClosedStore, name string) {
	ids, err := s.LFGClosed()
	if err != nil {
		log.Printf("%s: who closed it is not read: %v", name, err)
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	c.store, c.closed = s, map[uint32]bool{}
	for _, id := range ids {
		c.closed[id] = true
	}
}

// set closes the channel for the character or opens it, and keeps that.
func (c *lfgChannel) set(id uint32, closed bool) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.store != nil {
		if err := c.store.SetLFGClosed(id, closed); err != nil {
			return err
		}
	}
	if c.closed == nil {
		c.closed = map[uint32]bool{}
	}
	if closed {
		c.closed[id] = true
	} else {
		delete(c.closed, id)
	}
	return nil
}

// shut is a copy of who has the channel closed.
func (c *lfgChannel) shut() map[uint32]bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return maps.Clone(c.closed)
}

// lfgLine is what follows /l: off, on, or a line for the channel.
func (h *ChatHandler) lfgLine(sess *session.Session, player *entity.Player, line chatText) {
	word := strings.ToLower(strings.TrimSpace(line.text))
	switch word {
	case "":
		SendClientMessage(sess, lfgUsageLine)
		return
	case "off", "on":
		if err := h.lfg.set(player.CharServerID, word == "off"); err != nil {
			log.Printf("LFG: '%s' %s not kept: %v", player.Name, word, err)
			SendErrorMessage(sess, "LFG could not be opened or closed just now: try again.")
			return
		}
		if word == "off" {
			SendClientMessage(sess, lfgClosedLine)
		} else {
			SendClientMessage(sess, lfgOpenLine)
		}
		return
	}
	if !h.gmChatGate(sess, player, lfgKind, line.text) {
		return
	}
	h.lfgSay(sess, player, line)
}

// lfgSay is a line for the channel, from /l or typed in its mode (ChatModeLFG,
// where every word is said, "off" too), once the mutes have let it by.
func (h *ChatHandler) lfgSay(sess *session.Session, player *entity.Player, line chatText) {
	if h.lfg.shut()[player.CharServerID] {
		SendErrorMessage(sess, lfgShutLine)
		return
	}
	if line = line.clean(chatLineMost); strings.TrimSpace(line.text) == "" {
		return
	}
	if !h.withinLimit(sess, &h.lfg.limits, "talk in LFG") {
		return
	}
	line = hateFiltered(sess, player, lfgKind, line) // chatfilter.go: the other shard is sent it starred
	h.broadcastLFG(player.Name, line, sess, player)
	m := shardMessage("shout", player.Name, "", line)
	m.LFG = true
	h.shards.Shout(m)
}

// broadcastLFG is a line of the channel, this shard's or another's, to every
// player in the world who has not closed it.
func (h *ChatHandler) broadcastLFG(name string, message chatText, sess *session.Session, player *entity.Player) {
	line := message.wrap(name+lfgSays, "").made()
	n := h.broadcast(name, line, lfgRGB, h.lfg.shut(), sess, player)
	log.Printf("LFGChat: %q to %d players", line.text, n)
}
