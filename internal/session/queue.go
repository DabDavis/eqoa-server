package session

import (
	"fmt"
	"log"
	"sync"
	"time"

	"github.com/eqoa/server/internal/protocol"
)

// MaxFragmentSize is the maximum data size for a single reliable message.
// Messages larger than this are split into 0xFA (SegmentReliable) fragments.
// Matches Java eqoa.live: Connection.sendMessage() fragments at 1156 bytes.
const MaxFragmentSize = 1156

// MessageQueue manages outbound messages for a session.
type MessageQueue struct {
	mu sync.Mutex

	session *Session

	// Pending messages to send
	pending []*protocol.Message

	// Reliable messages awaiting acknowledgment
	reliable []*protocol.Message

	// Body flags for next packet
	bodyFlags protocol.SegmentBodyFlags
}

// NewMessageQueue creates a new message queue.
func NewMessageQueue(session *Session) *MessageQueue {
	return &MessageQueue{
		session:  session,
		pending:  make([]*protocol.Message, 0, 16),
		reliable: make([]*protocol.Message, 0, 16),
	}
}

// Add adds a message to the queue.
func (q *MessageQueue) Add(msg *protocol.Message) {
	q.mu.Lock()
	defer q.mu.Unlock()

	q.pending = append(q.pending, msg)
}

// AddWithSequence adds a reliable message with sequence number.
// If the message data exceeds MaxFragmentSize, it is split into 0xFA (SegmentReliable)
// fragments followed by a final 0xFB (Reliable) message, matching Java eqoa.live behavior.
func (q *MessageQueue) AddWithSequence(msg *protocol.Message) uint16 {
	q.mu.Lock()
	defer q.mu.Unlock()

	data := msg.Data()

	// What the client is shown, for a petition's server view (transcript.go)
	if q.session != nil && inTranscript(msg.Opcode) {
		q.session.shown.note(msg.Opcode, data, time.Now())
	}

	// Fragment large reliable messages (Java: Connection.sendMessage)
	if msg.Type == protocol.MessageTypeReliable && len(data) > MaxFragmentSize {
		log.Printf("Fragmenting message opcode=0x%04X size=%d into %d fragments",
			msg.Opcode, len(data), (len(data)+MaxFragmentSize-1)/MaxFragmentSize)

		offset := 0
		var lastSeq uint16

		// Send full-size fragments as 0xFA (SegmentReliable)
		for offset+MaxFragmentSize < len(data) {
			frag := &protocol.Message{
				Type:   protocol.MessageTypeSegmentReliable,
				Opcode: msg.Opcode,
			}
			frag.SetData(data[offset : offset+MaxFragmentSize])

			seq := q.session.Connection().NextMessageSeq()
			frag.Sequence = seq
			frag.UpdateTime()
			frag.Queued = frag.LastSent

			q.pending = append(q.pending, frag)
			q.reliable = append(q.reliable, frag)
			lastSeq = seq

			offset += MaxFragmentSize
		}

		// Final fragment stays as 0xFB (Reliable) with remaining data
		msg.SetData(data[offset:])
		seq := q.session.Connection().NextMessageSeq()
		msg.Sequence = seq
		msg.UpdateTime()
		msg.Queued = msg.LastSent

		q.pending = append(q.pending, msg)
		q.reliable = append(q.reliable, msg)
		lastSeq = seq

		log.Printf("Fragmented: %d fragments, last seq=%d", (offset/MaxFragmentSize)+1, lastSeq)
		return lastSeq
	}

	// Normal (non-fragmented) path
	seq := q.session.Connection().NextMessageSeq()
	msg.Sequence = seq
	msg.UpdateTime()
	msg.Queued = msg.LastSent

	q.pending = append(q.pending, msg)

	// Track reliable messages for retransmission
	if msg.Type.IsReliable() {
		q.reliable = append(q.reliable, msg)
	}

	return seq
}

// Requeue re-adds a message to the front of the pending queue.
// Used when a reliable message didn't fit in the current packet.
func (q *MessageQueue) Requeue(msg *protocol.Message) {
	q.mu.Lock()
	defer q.mu.Unlock()
	// Prepend to front so it's sent first next tick
	q.pending = append([]*protocol.Message{msg}, q.pending...)
}

// RequeueBatch re-adds multiple messages to the front of the pending queue,
// preserving their original order.
func (q *MessageQueue) RequeueBatch(msgs []*protocol.Message) {
	if len(msgs) == 0 {
		return
	}
	q.mu.Lock()
	defer q.mu.Unlock()
	q.pending = append(msgs, q.pending...)
}

// HasPending returns whether there are pending messages.
func (q *MessageQueue) HasPending() bool {
	q.mu.Lock()
	defer q.mu.Unlock()
	return len(q.pending) > 0
}

// CheckQueue returns whether there are messages to send.
func (q *MessageQueue) CheckQueue() bool {
	q.mu.Lock()
	defer q.mu.Unlock()
	return len(q.pending) > 0 || q.bodyFlags != 0
}

// GetPending returns and clears pending messages.
func (q *MessageQueue) GetPending() []*protocol.Message { return q.TakePending(nil) }

// TakePending is GetPending into the caller's slice (what it holds is written
// over): a packet a tick a player takes what is queued, and the queue keeps its
// own slice for the next.
func (q *MessageQueue) TakePending(into []*protocol.Message) []*protocol.Message {
	q.mu.Lock()
	defer q.mu.Unlock()

	if len(q.pending) == 0 {
		return into[:0]
	}

	into = append(into[:0], q.pending...)
	clear(q.pending)
	if q.pending = q.pending[:0]; cap(q.pending) > 1024 {
		q.pending = nil // a world entry's burst does not stay
	}
	return into
}

// PeekPending returns pending messages without removing them.
func (q *MessageQueue) PeekPending() []*protocol.Message {
	q.mu.Lock()
	defer q.mu.Unlock()

	if len(q.pending) == 0 {
		return nil
	}

	// Return a copy to avoid holding the lock
	result := make([]*protocol.Message, len(q.pending))
	copy(result, q.pending)
	return result
}

// SetBodyFlags sets the body flags for the next packet.
func (q *MessageQueue) SetBodyFlags(flags protocol.SegmentBodyFlags) {
	q.mu.Lock()
	defer q.mu.Unlock()
	q.bodyFlags |= flags
}

// ClearBodyFlags clears and returns the body flags.
func (q *MessageQueue) ClearBodyFlags() protocol.SegmentBodyFlags {
	q.mu.Lock()
	defer q.mu.Unlock()
	flags := q.bodyFlags
	q.bodyFlags = 0
	return flags
}

// GetBodyFlags returns the current body flags.
func (q *MessageQueue) GetBodyFlags() protocol.SegmentBodyFlags {
	q.mu.Lock()
	defer q.mu.Unlock()
	return q.bodyFlags
}

// RemoveReliables removes acknowledged reliable messages.
func (q *MessageQueue) RemoveReliables() {
	q.mu.Lock()
	defer q.mu.Unlock()

	clientAck, clientMask := q.session.Connection().ClientAck()

	// Remove messages that have been acknowledged. They are NOT handed back
	// to the message pool: one may still sit in q.pending (a resend put back
	// when its packet was full) or in a packet being built on another
	// goroutine (PreparePacket holds what it drained outside the lock), and a
	// pooled message is reused at once, for any session (the tick builds
	// dozens a session): its sequence number, type and bytes overwritten
	// under the reference, a packet of one client carrying another's
	// message, or a reliable message given a fresh number nobody would
	// resend. The garbage collector takes them.
	newReliable := q.reliable[:0]
	for _, msg := range q.reliable {
		if ClientHolds(msg.Sequence, clientAck, clientMask) {
			msg.Acked = true
		} else {
			newReliable = append(newReliable, msg)
		}
	}
	for i := len(newReliable); i < len(q.reliable); i++ {
		q.reliable[i] = nil
	}
	q.reliable = newReliable
}

// ClientHolds reports whether the client holds our reliable message seq by
// its guaranteed ack and mask: at or before the ack, or a bit of the mask
// (bit i the message ack+2+i, connection_get_ack_mask's), as CLIENT's own
// connection_record_guaranteed_ack retires them.
func ClientHolds(seq, ack uint16, mask uint64) bool {
	d := int(int16(seq - ack))
	if d <= 0 {
		return true
	}
	if d >= 2 && d-2 < 64 {
		return mask>>uint(d-2)&1 != 0
	}
	return false
}

// maxResendWait is the longest a message waits between resends, however
// often it went: a client gone quiet costs a packet every few seconds, not
// one every tick (the production server's dead sessions resent 4 messages each tick, 600
// lines a minute a session, for as long as they lingered).
const maxResendWait = 4 * time.Second

// resendWait is how long msg waits after its last send before it goes again:
// rto, twice as long for each time it already went again (four times at
// most), never past maxResendWait (or rto, when that is longer).
func resendWait(msg *protocol.Message, rto time.Duration) time.Duration {
	n := msg.Tries
	if n > 3 {
		n = 3
	}
	w := rto << uint(n)
	if limit := max(rto, maxResendWait); w > limit {
		w = limit
	}
	return w
}

// HasRetransmits reports whether any unacknowledged reliable message has gone
// unanswered for longer than its wait (resendWait of delay). Non-mutating, so
// it is safe to use as a "do we need to send a packet at all" check.
func (q *MessageQueue) HasRetransmits(delay time.Duration) bool {
	q.mu.Lock()
	defer q.mu.Unlock()

	if len(q.reliable) == 0 {
		return false
	}
	inPending := q.pendingReliablesLocked()
	now := time.Now()
	if q.ackMovingLocked(now, delay) {
		return false
	}
	for _, msg := range q.reliable {
		if inPending[msg] {
			continue
		}
		if now.Sub(msg.LastSent) >= resendWait(msg, delay) {
			return true
		}
	}
	return false
}

// ackMovingLocked reports whether the client's ack moved within delay: its
// acks are coming, so nothing waiting is lost yet (a lost message holds the
// ack where it is: the ack cannot pass it). Caller holds q.mu.
func (q *MessageQueue) ackMovingLocked(now time.Time, delay time.Duration) bool {
	if q.session == nil || q.session.Connection() == nil {
		return false
	}
	return q.session.Connection().Net().AckMovedWithin(now, delay)
}

// InFlightBytes is how many bytes of reliable messages went out and wait
// for their acknowledgement (PreparePacket keeps them under SendWindowBytes).
func (q *MessageQueue) InFlightBytes() int {
	q.mu.Lock()
	defer q.mu.Unlock()
	return q.inFlightLocked()
}

func (q *MessageQueue) inFlightLocked() int {
	n := 0
	for _, msg := range q.reliable {
		if !msg.Acked && Sent(msg) {
			n += msg.Size() + 8
		}
	}
	return n
}

// Sent reports whether a reliable message went out at least once: its last
// send is past its queueing (AddWithSequence stamps both alike).
func Sent(msg *protocol.Message) bool {
	return msg.Tries > 0 || msg.LastSent.After(msg.Queued)
}

// TakeRetransmits returns up to max unacknowledged reliable messages whose
// wait has passed (resendWait of delay), oldest first, marking each as sent
// again.
//
// Without this the server sent every reliable message exactly once. A single
// lost packet stalled the connection permanently: the PS2 dropped one
// MemoryDump fragment during world entry, its guaranteedAck froze at that
// sequence, and the server cheerfully kept sending later fragments that the
// client could never assemble. The Go client never showed it because a
// loopback UDP socket does not drop.
func (q *MessageQueue) TakeRetransmits(delay time.Duration, max int) []*protocol.Message {
	return q.TakeResends(delay, max, 0)
}

// TakeResends is TakeRetransmits with a budget of bytes (0: none): it takes
// due messages, oldest first (the one the client waits on before any after
// it), while they fit the budget, the first whatever its size, so a packet's
// resends leave room for what is new.
func (q *MessageQueue) TakeResends(delay time.Duration, max, budget int) []*protocol.Message {
	q.mu.Lock()
	defer q.mu.Unlock()

	if len(q.reliable) == 0 || max <= 0 {
		return nil
	}
	inPending := q.pendingReliablesLocked()
	now := time.Now()
	if q.ackMovingLocked(now, delay) {
		return nil
	}

	var out []*protocol.Message
	used := 0
	for _, msg := range q.reliable {
		if len(out) >= max {
			break
		}
		// Still queued (its first send, or a resend put back): not now
		if inPending[msg] {
			continue
		}
		if now.Sub(msg.LastSent) < resendWait(msg, delay) {
			continue
		}
		size := msg.Size() + 8 // its type, size and number, the opcode
		if budget > 0 && len(out) > 0 && used+size > budget {
			break
		}
		msg.LastSent = now
		msg.Tries++
		out = append(out, msg)
		used += size
	}
	if len(out) > 0 {
		q.noteResentLocked(len(out), now)
	}
	return out
}

// pendingReliablesLocked is the set of reliable messages still in q.pending,
// by message: by number it took a state message of the same number for one.
func (q *MessageQueue) pendingReliablesLocked() map[*protocol.Message]bool {
	set := make(map[*protocol.Message]bool, len(q.pending))
	for _, msg := range q.pending {
		if msg.Type.IsReliable() {
			set[msg] = true
		}
	}
	return set
}

// Sendable reports whether a reliable message waits in the queue that may go
// now: not acknowledged, within window of the client's ack, and with fewer
// than windowBytes in flight (0: no bound).
func (q *MessageQueue) Sendable(ack uint16, window uint16, windowBytes int) bool {
	q.mu.Lock()
	defer q.mu.Unlock()
	if windowBytes > 0 && q.inFlightLocked() >= windowBytes {
		return false
	}
	for _, msg := range q.pending {
		if msg.Type.IsReliable() && !msg.Acked && !SeqAfter(msg.Sequence, ack+window) {
			return true
		}
	}
	return false
}

// NextFits reports whether a packet built now would carry a reliable message
// that waits in the queue, by PreparePacket's own rule for each: not
// acknowledged, within window of the client's ack, and, for one that never
// went, either nothing in flight or room for it under windowBytes. Sendable is
// the tick's looser test for a session it sends a packet to anyway; this one
// is for a session sent a packet only when it would carry something (one at
// character select: udp.RDPHandler.SendWaiting).
func (q *MessageQueue) NextFits(ack uint16, window uint16, windowBytes int) bool {
	q.mu.Lock()
	defer q.mu.Unlock()
	inFlight := q.inFlightLocked()
	for _, msg := range q.pending {
		if !msg.Type.IsReliable() || msg.Acked || SeqAfter(msg.Sequence, ack+window) {
			continue
		}
		if !Sent(msg) && inFlight > 0 && inFlight+msg.Size()+8 > windowBytes {
			continue
		}
		return true
	}
	return false
}

// Waits reports whether a reliable message of opcode is still the queue's:
// queued or sent, and not acknowledged (a long one's fragments carry its
// opcode). For a list a client may ask for again (the server's worlds'
// recipes, 70 KB): one asked for while the last still waits is not queued a
// second time, so a client that asks over and over grows nothing.
func (q *MessageQueue) Waits(opcode protocol.GameOpcode) bool {
	q.mu.Lock()
	defer q.mu.Unlock()
	for _, msg := range q.reliable {
		if msg.Opcode == opcode && !msg.Acked {
			return true
		}
	}
	return false
}

// noteResentLocked counts a packet's resends for the session's stats and,
// every netLogEvery while it resends, writes its "Net:" line: who, how many
// went again, and its stream as it stands (Report). It replaced a line a
// packet with no session named ("Queue: retransmitting 4 unacked reliable
// message(s), first seq=206"), 7,583 a minute on the production server at 03:54 UTC
// 2026-11-09. Caller must hold q.mu.
func (q *MessageQueue) noteResentLocked(msgs int, now time.Time) {
	if q.session == nil || q.session.Connection() == nil {
		return
	}
	st := q.session.Connection().Net()
	st.NoteResent(msgs, now)
	due, n, pkts, over := st.takeLogWindow(now)
	if !due {
		return
	}
	span := ""
	if over > 0 {
		span = fmt.Sprintf(" over %.0fs", over.Seconds())
	}
	log.Printf("Net: %s resent %d reliable message(s) in %d packet(s)%s; %s",
		q.session.Label(), n, pkts, span, q.reportLocked(now))
}

// Report is the session's reliable stream now, for #net (handlers/netcmd.go).
func (q *MessageQueue) Report(now time.Time) NetReport {
	q.mu.Lock()
	defer q.mu.Unlock()
	return q.reportLocked(now)
}

// reportLocked is Report with q.mu held.
func (q *MessageQueue) reportLocked(now time.Time) NetReport {
	var r NetReport
	inPending := q.pendingReliablesLocked()
	for _, msg := range q.reliable {
		if inPending[msg] && msg.LastSent.Equal(msg.Queued) {
			continue // queued, never sent
		}
		if r.Unacked == 0 {
			r.FirstSeq = msg.Sequence
		}
		r.LastSeq = msg.Sequence
		r.Unacked++
		if !msg.Queued.IsZero() {
			if age := now.Sub(msg.Queued); age > r.Oldest {
				r.Oldest = age
			}
		}
	}
	r.Pending = len(q.pending)
	if q.session != nil && q.session.Connection() != nil {
		q.session.Connection().Net().fill(&r, now)
	}
	return r
}

// pendingSeqs is the set of sequence numbers still awaiting their first send.
// Caller must hold q.mu.
func (q *MessageQueue) pendingSeqs() map[uint16]bool {
	set := make(map[uint16]bool, len(q.pending))
	for _, msg := range q.pending {
		set[msg.Sequence] = true
	}
	return set
}

// GetUnacknowledged returns reliable messages that need retransmission.
func (q *MessageQueue) GetUnacknowledged() []*protocol.Message {
	q.mu.Lock()
	defer q.mu.Unlock()

	if len(q.reliable) == 0 {
		return nil
	}

	// Return a copy to avoid holding the lock
	result := make([]*protocol.Message, len(q.reliable))
	copy(result, q.reliable)
	return result
}

// Clear removes all messages from the queue.
func (q *MessageQueue) Clear() {
	q.mu.Lock()
	defer q.mu.Unlock()

	// Return the unreliable to the pool, which only q.pending holds. A
	// reliable one may be in both lists (queued, not yet sent): put back
	// twice, the pool would hand the same message to two owners. Those the
	// garbage collector takes (RemoveReliables).
	for _, msg := range q.pending {
		if !msg.Type.IsReliable() {
			protocol.PutMessage(msg)
		}
	}
	for _, msg := range q.reliable {
		msg.Acked = true // never sent from a stale reference
	}

	q.pending = q.pending[:0]
	q.reliable = q.reliable[:0]
	q.bodyFlags = 0
}

// PendingCount returns the number of pending messages.
func (q *MessageQueue) PendingCount() int {
	q.mu.Lock()
	defer q.mu.Unlock()
	return len(q.pending)
}

// ReliableCount returns the number of unacknowledged reliable messages.
func (q *MessageQueue) ReliableCount() int {
	q.mu.Lock()
	defer q.mu.Unlock()
	return len(q.reliable)
}
