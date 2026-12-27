package udp

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"math/rand"
	"net"
	"testing"
	"time"

	"github.com/eqoa/server/internal/entity"
	"github.com/eqoa/server/internal/protocol"
	"github.com/eqoa/server/internal/session"
)

// roundClient reads a session's datagrams as a client does: each channel's
// newest value put together from its messages, whole or against an earlier one.
type roundClient struct {
	t      *testing.T
	sess   *session.Session
	conn   *net.UDPConn
	values map[int]map[uint16][]byte // by slot, then message
	newest map[int]uint16
}

func newRoundClient(t *testing.T, sess *session.Session, conn *net.UDPConn) *roundClient {
	return &roundClient{t, sess, conn, map[int]map[uint16][]byte{}, map[int]uint16{}}
}

// read is the datagrams of a tick: how many, the entity updates in them, their
// bytes and the types of their other messages.
func (c *roundClient) read() (datagrams, updates, size int, others []protocol.MessageType) {
	c.t.Helper()
	buf := make([]byte, 65536)
	for {
		c.conn.SetReadDeadline(time.Now().Add(30 * time.Millisecond))
		n, _, err := c.conn.ReadFromUDP(buf)
		if err != nil {
			return
		}
		if n > MaxPacketSize+4 {
			c.t.Fatalf("a datagram of %d bytes: the most is %d and the CRC's 4", n, MaxPacketSize)
		}
		datagrams, size = datagrams+1, size+n
		p, err := ParsePacket(append([]byte(nil), buf[:n]...))
		if err != nil {
			c.t.Fatalf("a datagram of %d bytes does not parse: %v", n, err)
		}
		for _, m := range p.Body.Messages {
			slot := session.EntitySlot(byte(m.Type))
			if !m.Type.IsStateChannel() || slot < 1 {
				others = append(others, m.Type)
				continue
			}
			updates++
			v := append([]byte(nil), m.Data()...)
			if m.XORByte != 0 {
				ref, ok := c.values[slot][m.Sequence-uint16(m.XORByte)]
				if !ok {
					c.t.Fatalf("slot %d message %d is against %d, which never came", slot, m.Sequence, m.Sequence-uint16(m.XORByte))
				}
				for i := range min(len(v), len(ref)) {
					v[i] ^= ref[i]
				}
			}
			if c.values[slot] == nil {
				c.values[slot] = map[uint16][]byte{}
			}
			c.values[slot][m.Sequence], c.newest[slot] = v, m.Sequence
		}
	}
}

// ack acknowledges the newest message of each channel.
func (c *roundClient) ack() {
	for slot, seq := range c.newest {
		c.sess.Connection().GetServerObject(slot).UpdateBaseXor(seq)
	}
}

// holds says whether slot's value at the client is want.
func (c *roundClient) holds(slot int, want []byte) bool {
	seq, ok := c.newest[slot]
	return ok && bytes.Equal(c.values[slot][seq], want)
}

// roundValue is a creature's state with every byte set, so it goes whole.
func roundValue(rng *rand.Rand, slot int) []byte {
	v := make([]byte, entity.EntityStateSize)
	for i := range v {
		v[i] = byte(1 + rng.Intn(255))
	}
	v[0] = 1
	binary.LittleEndian.PutUint32(v[1:], uint32(100000+slot))
	return v
}

// Every channel a tick takes a change from is in that tick's datagrams: with
// all slots new at once, their values of the most bytes there are, the client
// has each in as many ticks as the round robin takes, none waiting for its
// resend (session.ResendInterval, a second). Until 2026-12-27 those that did
// not fit were dropped, held as sent.
func TestNoUpdateIsTakenThatDoesNotGo(t *testing.T) {
	for _, slots := range []int{session.RetailEntitySlots, 48, 128, 204} {
		t.Run(fmt.Sprint(slots), func(t *testing.T) {
			rng := rand.New(rand.NewSource(int64(slots)))
			r, sess, cli := slotsTick(t, slots)
			c := newRoundClient(t, sess, cli)
			want := map[int][]byte{}
			for slot := 1; slot < slots; slot++ {
				want[slot] = roundValue(rng, slot)
				sess.Connection().GetServerObject(slot).SetData(want[slot])
			}
			// what fits a datagram whole, and what a tick sends of them
			fit := (MaxPacketSize - headerRoom) / (entity.EntityStateSize + 12)
			ticks := (slots-1)/min(fit*statePacketsPerTick(slots), MaxStateUpdatesPerTick*statePacketsPerTick(slots)) + 1
			if ticks >= session.ResendInterval {
				t.Fatalf("%d ticks: a resend would hide a lost one", ticks)
			}
			for k := 0; k < ticks; k++ {
				r.TickSession(sess)
				if n, _, _, _ := c.read(); n > statePacketsPerTick(slots) {
					t.Fatalf("tick %d: %d datagrams, want at most %d", k, n, statePacketsPerTick(slots))
				}
				// what is held as sent is at the client
				for slot := 1; slot < slots; slot++ {
					if !sess.Connection().GetServerObject(slot).IsDirty() && !c.holds(slot, want[slot]) {
						t.Fatalf("tick %d: slot %d is held as sent and never went", k, slot)
					}
				}
			}
			for slot := 1; slot < slots; slot++ {
				if !c.holds(slot, want[slot]) {
					t.Errorf("slot %d is not at the client after %d ticks", slot, ticks)
				}
			}
		})
	}
}

// A walking crowd's updates, about twenty bytes each, share a datagram: twenty
// to a client keeping 48 slots in one, where they were ten and ten in two. A
// PS2 is sent no more than its ten.
func TestSmallUpdatesShareADatagram(t *testing.T) {
	for slots, updates := range map[int]int{session.RetailEntitySlots: 10, 48: 20, 96: 40} {
		rng := rand.New(rand.NewSource(7))
		r, sess, cli := slotsTick(t, slots)
		c := newRoundClient(t, sess, cli)
		for k := 0; k < 9; k++ {
			r.TickSession(sess)
			c.read()
			c.ack()
		}
		values := map[int][]byte{}
		for k := 0; k < 12; k++ {
			for slot := 1; slot < slots; slot++ {
				o := sess.Connection().GetServerObject(slot)
				v := o.GetData()
				for _, i := range []int{6, 7, 8, 14, 15, 16, 40} { // a place, a heading
					v[i] = byte(rng.Intn(256))
				}
				o.SetData(v)
				values[slot] = v
			}
			r.TickSession(sess)
			n, got, size, _ := c.read()
			if n != 1 || got != updates {
				t.Fatalf("%d slots, tick %d: %d updates in %d datagrams of %d bytes, want %d in one", slots, k, got, n, size, updates)
			}
			c.ack()
		}
		// the crowd stands still: each last value is there soon
		for k := 0; k < 9; k++ {
			r.TickSession(sess)
			c.read()
			c.ack()
		}
		for slot, v := range values {
			if !c.holds(slot, v) {
				t.Errorf("%d slots: slot %d's last value is not at the client", slots, slot)
			}
		}
	}
}

// The player's own stats go before any creature's: they were queued after the
// creatures, so the first left out of a full packet.
func TestThePlayersOwnStateGoesFirst(t *testing.T) {
	rng := rand.New(rand.NewSource(3))
	r, sess, cli := slotsTick(t, session.RetailEntitySlots)
	c := newRoundClient(t, sess, cli)
	conn := sess.Connection()
	for slot := 1; slot < session.RetailEntitySlots; slot++ {
		conn.GetServerObject(slot).SetData(roundValue(rng, slot))
	}
	stats := conn.GetClientStatUpdate()
	v := stats.GetData()
	for i := range v {
		v[i] = byte(1 + rng.Intn(255))
	}
	stats.SetData(v)
	r.TickSession(sess)
	n, updates, size, others := c.read()
	if n != 1 || updates == 0 {
		t.Fatalf("%d datagrams with %d updates", n, updates)
	}
	found := false
	for _, ty := range others {
		found = found || ty == protocol.MessageTypeStatUpdate
	}
	if !found {
		t.Fatalf("a packet of %d bytes and %d creatures without the player's stats: %v", size, updates, others)
	}
	if size < MaxPacketSize-entity.EntityStateSize-12 {
		t.Errorf("%d bytes: the packet had room for one more", size)
	}
}

// A burst of messages takes the packets first; the creatures' updates go in
// what they leave, and none is lost for it.
func TestABurstLosesNoUpdate(t *testing.T) {
	rng := rand.New(rand.NewSource(11))
	r, sess, cli := slotsTick(t, 48)
	c := newRoundClient(t, sess, cli)
	conn := sess.Connection()
	for k := 0; k < 12; k++ {
		if k < 6 {
			for m := 0; m < 3; m++ {
				msg := protocol.NewMessage(protocol.MessageTypeReliable, protocol.OpcodeClientMessage)
				msg.SetData(bytes.Repeat([]byte{byte(m + 1)}, 300+rng.Intn(400)))
				sess.Queue().AddWithSequence(msg)
			}
			for slot := 1; slot < 48; slot += 1 + rng.Intn(3) {
				conn.GetServerObject(slot).SetData(roundValue(rng, slot))
			}
		}
		r.TickSession(sess)
		c.read()
		for slot := 1; slot < 48; slot++ {
			o := conn.GetServerObject(slot)
			if !o.IsDirty() && !c.holds(slot, o.GetData()) {
				t.Fatalf("tick %d: slot %d is held as sent and its value never went", k, slot)
			}
		}
		c.ack()
	}
	for slot := 1; slot < 48; slot++ {
		if !c.holds(slot, conn.GetServerObject(slot).GetData()) {
			t.Errorf("slot %d's last value is not at the client", slot)
		}
	}
}

// An update of the longest value updateRoom allows is written whole in the room
// it was asked for, whatever its bytes, and one of ten more would not always be.
func TestAnUpdateFitsItsRoom(t *testing.T) {
	rng := rand.New(rand.NewSource(5))
	b := NewPacketBuilder()
	for left := 40; left <= MaxPacketSize; left++ {
		n := updateRoom(left)
		if n <= 0 {
			t.Fatalf("no value fits in %d bytes", left)
		}
		v := make([]byte, n)
		for k := 0; k < 6; k++ {
			for i := range v {
				v[i] = byte(1 + rng.Intn(255))
				if k > 1 && rng.Intn(6) < k-1 {
					v[i] = 0
				}
			}
			b.Reset()
			b.writer.Advance(MaxPacketSize - left)
			if err := b.WriteState(5, 9, 0, v); err != nil {
				t.Fatalf("a value of %d bytes in %d left: %v", n, left, err)
			}
			if k == 0 && b.Remaining() > 6 {
				t.Fatalf("a value of %d bytes in %d left leaves %d: updateRoom is short", n, left, b.Remaining())
			}
		}
	}
}

// Our clients' creatures are longer than a PS2's (the live look, trims and
// auras), and of several lengths at once: all of them get there.
func TestLongerCreaturesFitToo(t *testing.T) {
	rng := rand.New(rand.NewSource(13))
	r, sess, cli := slotsTick(t, 48)
	c := newRoundClient(t, sess, cli)
	conn := sess.Connection()
	for k := 0; k < 14; k++ {
		if k < 5 {
			for slot := 1; slot < 48; slot++ {
				v := make([]byte, entity.LiveEntityStateSize+rng.Intn(140))
				copy(v, roundValue(rng, slot))
				for i := entity.EntityStateSize; i < len(v); i++ {
					v[i] = byte(1 + rng.Intn(255))
				}
				conn.GetServerObject(slot).PutData(v)
			}
		}
		r.TickSession(sess)
		c.read()
		for slot := 1; slot < 48; slot++ {
			o := conn.GetServerObject(slot)
			if !o.IsDirty() && !c.holds(slot, o.GetData()) {
				t.Fatalf("tick %d: slot %d is held as sent and its value never went", k, slot)
			}
		}
		c.ack()
	}
	for slot := 1; slot < 48; slot++ {
		if !c.holds(slot, conn.GetServerObject(slot).GetData()) {
			t.Errorf("slot %d's last value is not at the client", slot)
		}
	}
}
