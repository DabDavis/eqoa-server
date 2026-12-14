package udp

// Only the new image can promise delivery: the old one's snapshot is
// already on disk. During world load and character rebuild, drain the
// inherited socket into bounded queues. TakeReliable advances the same
// window beatPacket reports. Never run game handlers on a partial world.

import (
	"log"
	"net"
	"net/netip"
	"slices"
	"sync"
	"time"

	"github.com/eqoa/server/internal/protocol"
	"github.com/eqoa/server/internal/session"
)

const (
	maxHeldReliable = 256  // per player, including pieces of a fragmented message
	maxHeldOther    = 1024 // total datagrams for the ordinary listener
)

type heldDatagram struct {
	data []byte
	addr *net.UDPAddr
}

type holdKey struct {
	addr   netip.AddrPort
	object uint32
}

type heldPlayer struct {
	sess     *session.Session
	reliable []*protocol.Message
	position *protocol.Message
	latest   *Packet
}

type keepInput struct {
	players  map[holdKey]*heldPlayer
	other    []heldDatagram
	overflow int
}

func inputKey(addr *net.UDPAddr, object uint32) holdKey {
	a := addr.AddrPort()
	return holdKey{netip.AddrPortFrom(a.Addr().Unmap(), a.Port()), object}
}

// The first reader uses StartSnapshotBeat's temporary sessions. Once it
// stops, apply the same sequence numbers to the real receive windows before
// their first beat. No on-disk change and no acknowledgements moving back.
func (q *keepInput) bind(sessions []*session.Session) {
	next := make(map[holdKey]*heldPlayer)
	for _, s := range sessions {
		if !s.DidServerInitiate() || !s.CharacterInWorld() || s.PlayerObjectID() == 0 {
			continue
		}
		key := inputKey(s.RemoteAddr(), s.PlayerObjectID())
		p := q.players[key]
		if p == nil || p.sess.InstanceID() != s.InstanceID() {
			p = &heldPlayer{}
		} else {
			for _, m := range p.reliable {
				s.Connection().TakeReliable(m.Sequence)
			}
			if p.position != nil {
				s.Connection().GetClientState().ResumeInput(p.sess.Connection().GetClientState())
			}
		}
		p.sess = s
		next[key] = p
	}
	q.players = next
}

// start owns the socket's only reader until the returned function joins it.
// A short read deadline also stops an idle reader. Check stop even under load.
func (q *keepInput) start(c *net.UDPConn, sessions []*session.Session) func() {
	q.bind(sessions)
	if c == nil || len(q.players) == 0 {
		return func() {}
	}
	stop, done := make(chan struct{}), make(chan struct{})
	go func() {
		defer close(done)
		var buf [MaxReceiveSize]byte
		for {
			select {
			case <-stop:
				return
			default:
			}
			if err := c.SetReadDeadline(time.Now().Add(40 * time.Millisecond)); err != nil {
				return
			}
			n, addr, err := c.ReadFromUDP(buf[:])
			if e, ok := err.(net.Error); ok && e.Timeout() {
				continue
			}
			if err != nil {
				log.Printf("Keep: input stopped: %v", err)
				return
			}
			q.receive(addr, buf[:n])
		}
	}()
	return sync.OnceFunc(func() {
		close(stop)
		<-done
		c.SetReadDeadline(time.Time{})
	})
}

func (q *keepInput) receive(addr *net.UDPAddr, data []byte) {
	packet, err := ParsePacket(data)
	if err != nil {
		return
	}
	if packet.Body == nil || !packet.NamesSoftwareEndpoint() || packet.IsNewConnection() ||
		packet.Header.Flags&protocol.SegmentFlagResetConnection != 0 {
		// Leave logins, lobby sessions and resets to the normal path.
		if len(q.other) < maxHeldOther {
			q.other = append(q.other, heldDatagram{slices.Clone(data), addr})
		} else {
			q.overflow++
		}
		return
	}
	// SegmentHeader.Read reads the software destination as a signed
	// seven-bit integer. The client's endpoint is the unsigned wire value.
	v := int32(packet.Header.RemoteEndpoint)
	object := uint32(v<<1) ^ uint32(v>>31)
	p := q.players[inputKey(addr, object)]
	if p == nil {
		return
	}
	s := p.sess
	if packet.LocalEndpoint != s.ClientEndpoint() || packet.RemoteEndpoint != s.ServerEndpoint() ||
		packet.Header.Flags&protocol.SegmentFlagHasInstance != 0 && packet.GetInstanceID() != s.InstanceID() ||
		packet.Body.Flags&protocol.BodyFlagSessionAck != 0 && uint32(packet.Body.InstanceLocal) != s.InstanceID() {
		return
	}
	s.UpdateActivity()
	for _, m := range packet.Body.Messages {
		switch {
		case m.Type.IsReliable():
			// A full queue leaves further numbers unacknowledged. The client
			// retries them when normal handling resumes.
			if len(p.reliable) >= maxHeldReliable {
				q.overflow++
				continue
			}
			if s.Connection().TakeReliable(m.Sequence) {
				p.reliable = append(p.reliable, m)
			}
		case m.Type == protocol.MessageTypeClientUpdate:
			// A stationary client's last position ages out too. Retain its
			// decoded base for the next delta before the beat can name it.
			state := s.Connection().GetClientState()
			if len(m.Data()) > 0 && state.Newer(m.Sequence) && decodeClientUpdate(state, m) != nil {
				state.Took(m.Sequence)
				p.position = m
			}
		}
	}
	if p.latest == nil || session.SeqAfter(packet.Body.ArrivalNumber, p.latest.Body.ArrivalNumber) {
		packet.RawData = nil // the read buffer is reused
		packet.Body.Messages = nil
		p.latest = packet
	}
}

// deliver runs only for a successfully restored session after groups and
// visibility have been restored. Retries are already in its receive window.
func (q *keepInput) deliver(l *Listener, s *session.Session) int {
	p := q.players[inputKey(s.RemoteAddr(), s.PlayerObjectID())]
	if p == nil || p.sess != s || p.latest == nil {
		return 0
	}
	packet := p.latest
	p.latest = nil
	NewRDPHandler(l).ProcessIncoming(s, packet)
	// Packet reordering can put a final piece before its earlier pieces.
	// The bounded queue and receive window fit within half the sequence space.
	slices.SortStableFunc(p.reliable, func(a, b *protocol.Message) int {
		return int(int16(a.Sequence - b.Sequence))
	})
	packet.Body.Messages = p.reliable
	l.dispatchMessages(s, packet, nil, true)
	if m := p.position; m != nil {
		l.applyClientUpdate(s, m, s.Connection().GetClientState().GetBase(m.Sequence))
		s.Queue().SetBodyFlags(protocol.BodyFlagClientUpdateAck)
	}
	return len(p.reliable)
}
