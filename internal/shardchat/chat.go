// Package shardchat carries player chat between the game servers.
package shardchat

import (
	"strings"

	"github.com/eqoa/server/internal/database"
)

// Realm is the prefix players see on a name from another server.
type Realm string

const (
	Vanilla Realm = "v"
	Sandbox Realm = "s"
	// Slagbreath is the third server, "Live Server" until 2026-12-22. "s" is Sandbox's.
	Slagbreath Realm = "b"
)

// FromConfig maps gm.shard_id to the player's spelling. The panel's default is Heirloom.
func FromConfig(id string) Realm {
	switch strings.ToLower(strings.TrimSpace(id)) {
	case "", "heirloom", "sandbox":
		return Sandbox
	case "live", "vanilla":
		return Vanilla
	case "slagbreath", "liveserver", "progression": // the last two its ids from before the name
		return Slagbreath
	}
	return ""
}

// Peers are the servers r's chat is linked to. Sandbox (Heirloom) links to each of the others, and connects to them;
// they are not linked to each other, and nothing is passed on from one to the next.
func (r Realm) Peers() []Realm {
	switch r {
	case Sandbox:
		return []Realm{Vanilla, Slagbreath}
	case Vanilla, Slagbreath:
		return []Realm{Sandbox}
	}
	return nil
}

// Other is the server r shares its mail and the Board of Memories with. Slagbreath shares them with none.
func (r Realm) Other() Realm {
	switch r {
	case Vanilla:
		return Sandbox
	case Sandbox:
		return Vanilla
	}
	return ""
}

func (r Realm) Name(character string) string { return string(r) + "." + character }

// Title is what players call the server.
func (r Realm) Title() string {
	switch r {
	case Vanilla:
		return "Vanilla"
	case Sandbox:
		return "Sandbox"
	case Slagbreath:
		return "Slagbreath"
	}
	return ""
}

// Address separates an explicit player address. An unqualified name stays local.
func Address(target string) (Realm, string) {
	prefix, name, dotted := strings.Cut(target, ".")
	if dotted {
		switch strings.ToLower(prefix) {
		case "v", "vanilla":
			return Vanilla, name
		case "s", "sandbox":
			return Sandbox, name
		case "b", "slagbreath":
			return Slagbreath, name
		}
	}
	return "", target
}

// Link carries the item as the sender's server saw it. Link IDs are local to a server.
type Link struct {
	Start int
	Name  string
	Item  database.CharInventoryEntry
}

type Message struct {
	Channel string // "shout" or "tell"
	From    string
	To      string `json:",omitempty"`
	Text    string
	Links   []Link `json:",omitempty"`
	// LFG is a "shout" said in the LFG channel (/l). A mark and not a Channel
	// of its own: a server from before it closes the link at an unknown
	// Channel, and takes this one as the shout it was.
	LFG bool `json:",omitempty"`
}

// A tell receipt names the character whose session was sent the tell. An empty
// name means nobody was online by that name. Away is their optional AFK line.
type Receipt struct {
	Name string
	Away string `json:",omitempty"`
}
