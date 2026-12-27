package udp

// The entity channels' updates, written into a packet while they fit it.
//
// Until 2026-12-27 they were messages like any other: ten changed channels
// were queued for a packet, whatever their size, and a client with more slots
// than CLIENT's 24 had its next ten in a packet of their own. On the
// production server at 460 players an update was about 20 bytes, so most
// packets went a sixth full, two for a player each turn, and each costs the
// kernel 10 to 20 us; and ten creatures come newly into view, or a burst of
// messages before them, did not fit: what was left over was dropped, though its
// channel held it as sent, and it waited ResendInterval, a second, to go again.
//
// Now the packet is written first and takes the updates that fit after it: a
// channel's change is taken only with room for it whole (updateRoom), and is
// the next packet's first otherwise. A turn sends a client no more updates than
// before.

import (
	"github.com/eqoa/server/internal/protocol"
	"github.com/eqoa/server/internal/session"
)

// MaxStateUpdatesPerTick is how many entity channels' updates a tick may send
// a client for each statePacketsPerTick: ten for a PS2.
const MaxStateUpdatesPerTick = 10

// updateRoom is the longest value whose update is sure to fit in left bytes of
// a packet: its type, size (three bytes at 255 or more), number and reference
// go before it, and the run-length code can make it two bytes longer for each
// 127 begun, and one (TestAnUpdateFitsItsRoom). A PS2's creature is 162 bytes,
// one of our clients' up to about 340 (its trims and auras).
func updateRoom(left int) int {
	left -= 1 + 3 + 2 + 1 + 1
	return left - 2*((left+126)/127)
}

// headerRoom is what a packet with nothing to say but the round's updates
// writes before them, at the most: its endpoints, segment, flags and acks.
const headerRoom = 64

// statePacketsPerTick is how many packets a tick may send a client keeping
// slots entity slots: one for each RetailEntitySlots, so 1 for a PS2.
func statePacketsPerTick(slots int) int {
	return (slots + session.RetailEntitySlots - 1) / session.RetailEntitySlots
}

// entityRound is a tick's round robin over a client's entity channels, slots 1
// to n: slot 1 + (start+k)%n is the k-th visited, and visited of them have
// been; sent of them had a change to send, of most in the tick.
type entityRound struct {
	start, visited, n int
	sent, most        int
}

// newEntityRound is conn's round for a tick, from where the last one stopped.
func newEntityRound(conn *session.ConnectionData) entityRound {
	slots := conn.EntitySlots()
	return entityRound{start: conn.StateUpdateOffset(), n: slots - 1, most: MaxStateUpdatesPerTick * statePacketsPerTick(slots)}
}

// more is whether the round has channels to visit and updates to spare.
func (e *entityRound) more() bool { return e.visited < e.n && e.sent < e.most }

// end is where the next tick's round starts: the first channel this one did
// not visit.
func (e *entityRound) end() int { return (e.start + e.visited) % e.n }

// entityUpdate is one entity channel's message: its value is in the room it was
// made in until the next is made there.
type entityUpdate struct {
	ch      protocol.MessageType
	seq     uint16
	xorByte byte
	value   []byte
}

// next is the round's next channel with a change to send, its value of at most
// most bytes made in room; the channel holds it as sent. False when the round
// is over, or the next change is longer: that channel is then the first the
// round's next call asks.
func (e *entityRound) next(conn *session.ConnectionData, room []byte, most int) (entityUpdate, bool) {
	if !e.more() {
		return entityUpdate{}, false
	}
	objects := conn.EntityObjects()
	for e.more() {
		slot := 1 + (e.start+e.visited)%e.n
		if slot >= len(objects) || objects[slot] == nil {
			e.visited++
			continue
		}
		value, seq, xorByte, fits := objects[slot].AppendXORDeltaWithin(room[:0], most)
		if !fits {
			break
		}
		e.visited++
		if value != nil {
			e.sent++
			return entityUpdate{protocol.MessageType(session.EntityChannel(slot)), seq, xorByte, value}, true
		}
	}
	return entityUpdate{}, false
}
