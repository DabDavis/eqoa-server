package entity

import (
	"encoding/binary"
	"hash/fnv"
	"time"
)

// A GM's respawn window (the owner, 2026-12-03: the raid bosses "at a random 7-11 h"): table
// npcrespawn's max_seconds above its seconds makes the row's NPC come back at a time
// between the two, drawn for each death. The draw is the death's own (its row and the
// moment it died), not a roll kept anywhere, so every reader agrees on it: the corpse
// system, #raidboss's and the GM panel's "back at", the placeholder check; and a restart
// keeping the world (keepnpc.go, which keeps the death's time) keeps it too.

// RespawnRule is a row's respawn time: Min, or with Max above it any time between them.
type RespawnRule struct{ Min, Max time.Duration }

// respawnDue is how long after its corpse goes this death's creature comes back:
// RespawnTime, or with a window (RespawnMax above it) this death's time in it.
func (n *NPC) respawnDue() time.Duration {
	if n.RespawnMax <= n.RespawnTime {
		return n.RespawnTime
	}
	return n.RespawnTime + time.Duration(respawnDraw(n.ServerID, n.DeathTime)*float64(n.RespawnMax-n.RespawnTime))
}

// respawnDraw is a death's place in its window, 0 to below 1, from the NPC's id and when it
// died: the same for the same death, spread evenly over deaths.
func respawnDraw(id EntityID, died time.Time) float64 {
	var b [12]byte
	binary.LittleEndian.PutUint32(b[0:4], uint32(id))
	binary.LittleEndian.PutUint64(b[4:12], uint64(died.UnixNano()))
	h := fnv.New64a()
	h.Write(b[:])
	x := h.Sum64()
	// fnv's low bits are its weakest: mix before taking the top 53
	x ^= x >> 33
	x *= 0xff51afd7ed558ccd
	x ^= x >> 33
	return float64(x>>11) / float64(1<<53)
}
