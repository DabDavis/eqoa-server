package entity

import (
	"fmt"
	"strings"

	"github.com/eqoa/server/internal/database"
)

// npcKey is an NPC's class key (database.NPCClassKey) for the name it was
// made from. The per-viewer channel work (a decoration's art, a name's dyes
// and robe) looks rows up by it for each session with the NPC in view each
// tick (a profile of the Live shard, 2026-11-20: thousands of channels a
// tick), and the key is a pure function of the name, so it is kept until the
// name changes.
type npcKey struct {
	name, key string
	ok        bool
}

// classKey is database.NPCClassKey(n.Name). It writes the NPC: only for
// callers holding the world's lock to write (the tick's channel passes), never
// under a read lock, where two readers would write it at once.
func (n *NPC) classKey() string {
	if !n.key.ok || n.key.name != n.Name {
		n.key = npcKey{name: n.Name, key: database.NPCClassKey(n.Name), ok: true}
	} else if npcKeyCheck {
		if k := database.NPCClassKey(n.Name); k != n.key.key {
			panic(fmt.Sprintf("npckey: %q kept the key %q, NPCClassKey says %q", n.Name, n.key.key, k))
		}
	}
	return n.key.key
}

// lowerName is strings.ToLower(strings.TrimSpace(n.Name)), which the quests' marks
// go by, from the key kept for the name (a view asks it of every creature in it).
// It writes nothing: the tick's workers may ask it of one NPC at once.
func (n *NPC) lowerName() string {
	if l := len(n.Name); l == 0 || n.Name[l-1] == '$' || n.Name[l-1] <= ' ' {
		return strings.ToLower(strings.TrimSpace(n.Name)) // its class key is not it
	}
	if n.key.ok && n.key.name == n.Name {
		return n.key.key
	}
	return database.NPCClassKey(n.Name)
}

// npcKeyCheck has classKey check a kept key against NPCClassKey (this
// package's tests set it, main_test.go).
var npcKeyCheck bool
