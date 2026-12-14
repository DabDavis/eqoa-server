package udp

import (
	"encoding/binary"
	"net"
	"slices"
	"testing"
	"time"

	"github.com/eqoa/server/internal/config"
	"github.com/eqoa/server/internal/protocol"
	"github.com/eqoa/server/internal/session"
)

func holdSocket(t *testing.T) *net.UDPConn {
	t.Helper()
	c, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1)})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { c.Close() })
	return c
}

// A promoted client's real wire layout, including the unsigned software
// endpoint and (optionally) the instance. One reliable message per packet.
func holdAction(k session.Kept, seq uint16, instance bool) []byte {
	b := binary.LittleEndian.AppendUint16(nil, k.ClientEndpoint)
	b = binary.LittleEndian.AppendUint16(b, k.ServerEndpoint)
	body := []byte{0x23, byte(seq), byte(seq >> 8), 1, 0, 0, 0, 0xfb, 3, byte(seq), byte(seq >> 8), 0x34, 0x12, byte(seq)}
	flags := uint64(0x1800)
	if instance {
		flags |= 0x2000
	}
	b = append(b, protocol.Encode7BitUInt64(flags|uint64(len(body)))...)
	if instance {
		b = binary.LittleEndian.AppendUint32(b, k.InstanceID)
	}
	b = append(b, protocol.Encode7BitUInt64(uint64(k.PlayerObjectID))...)
	return protocol.AppendCRC(append(b, body...))
}

// Wait for a *wire* acknowledgement, not a change in the session object.
// Otherwise we could pass even if the old frozen report kept going out.
func holdAck(t *testing.T, c *net.UDPConn, want uint16) {
	t.Helper()
	c.SetReadDeadline(time.Now().Add(2 * time.Second))
	var b [2048]byte
	var last uint16
	for {
		n, _, err := c.ReadFromUDP(b[:])
		if err != nil {
			t.Fatalf("waiting for reliable ack %d, last %d: %v", want, last, err)
		}
		// Two endpoints, packed flags, instance, packed object, flags,
		// session ack, packet, flush ack, then reliable ack.
		if n < 15 || !protocol.ValidateCRC(b[:n]) {
			t.Fatal("invalid beat")
		}
		last = binary.LittleEndian.Uint16(b[n-6 : n-4])
		if last == want {
			return
		}
	}
}

func TestHoldAcknowledgesBeforeWorldReadyAndDeliversOnce(t *testing.T) {
	old := keepBeatEvery
	keepBeatEvery = 20 * time.Millisecond
	t.Cleanup(func() { keepBeatEvery = old })
	srv, client := holdSocket(t), holdSocket(t)
	k := keptNumbersSession(t, 0).Keep()
	k.Addr = client.LocalAddr().String()
	snap := &Snapshot{Sessions: []KeptSession{{Session: k}}}
	handlers := NewHandlerRegistry()
	var got []uint16
	handlers.Register(0x1234, func(s *session.Session, m *protocol.Message) { got = append(got, m.Sequence) })
	sm := session.NewManager()
	l := NewListener(config.DefaultConfig(), sm, handlers, nil)
	l.Adopt(srv)
	send := func(seq uint16, inst bool) {
		t.Helper()
		if _, err := client.WriteToUDP(holdAction(k, seq, inst), srv.LocalAddr().(*net.UDPAddr)); err != nil {
			t.Fatal(err)
		}
	}
	sb := StartSnapshotBeat(srv, snap)
	defer sb.Stop()
	send(1, true)
	holdAck(t, client, 1)
	if len(got) != 0 {
		t.Fatal("ran a command while the world was loading")
	}
	testResumeEach = func(*session.Session) {
		send(1, false) // retry straddles the change of session objects
		send(2, false)
		holdAck(t, client, 2)
		if len(got) != 0 {
			t.Fatal("ran a command while characters were being built")
		}
	}
	t.Cleanup(func() { testResumeEach = nil })
	if n, told := l.ResumeKept(snap, time.Now()); n != 1 || told != 0 {
		t.Fatalf("resumed %d, told %d", n, told)
	}
	addr := client.LocalAddr().(*net.UDPAddr)
	l.handlePacket(holdAction(k, 2, false), addr, nil)
	l.handlePacket(holdAction(k, 3, true), addr, nil)
	if !slices.Equal(got, []uint16{1, 2, 3}) {
		t.Fatalf("delivered %v", got)
	}
}

func TestHoldWindowSurvivesWrapGapsAndRebinding(t *testing.T) {
	s := keptNumbersSession(t, 0)
	s.Connection().SetLastReceivedMessageSeq(65534)
	k := s.Keep()
	q := new(keepInput)
	q.bind([]*session.Session{s})
	q.receive(s.RemoteAddr(), holdAction(k, 0, false))
	q.receive(s.RemoteAddr(), holdAction(k, 0, false))
	q.receive(s.RemoteAddr(), holdAction(k, 64, false)) // outside the 64-message window
	if r := s.Connection().NextPacketReport(); r.Ack != 65534 || r.Mask != 1 {
		t.Fatalf("before transfer: %+v", r)
	}
	real, err := session.NewManager().Resume(k)
	if err != nil {
		t.Fatal(err)
	}
	q.bind([]*session.Session{real})
	if r := real.Connection().NextPacketReport(); r.Ack != 65534 || r.Mask != 1 {
		t.Fatalf("after transfer: %+v", r)
	}
	q.receive(real.RemoteAddr(), holdAction(k, 65535, true))
	if r := real.Connection().NextPacketReport(); r.Ack != 0 || r.Mask != 0 {
		t.Fatalf("after gap: %+v", r)
	}
	handlers := NewHandlerRegistry()
	var got []uint16
	handlers.Register(0x1234, func(s *session.Session, m *protocol.Message) { got = append(got, m.Sequence) })
	l := NewListener(config.DefaultConfig(), session.NewManager(), handlers, nil)
	if n := q.deliver(l, real); n != 2 || !slices.Equal(got, []uint16{65535, 0}) {
		t.Fatalf("held %d delivered %v", n, got)
	}
	if n := q.deliver(l, real); n != 0 {
		t.Fatal("delivered twice")
	}
}

func TestHoldOnlyTakesItsOwnGameInput(t *testing.T) {
	s := keptNumbersSession(t, 0)
	k := s.Keep()
	q := new(keepInput)
	q.bind([]*session.Session{s})
	addr := s.RemoteAddr()
	bad := holdAction(k, 1, true)
	bad[len(bad)-1] ^= 1
	q.receive(addr, bad)
	for _, change := range []func(*session.Kept){
		func(k *session.Kept) { k.ClientEndpoint++ },
		func(k *session.Kept) { k.ServerEndpoint++ },
		func(k *session.Kept) { k.InstanceID++ },
		func(k *session.Kept) { k.PlayerObjectID++ },
	} {
		other := k
		change(&other)
		q.receive(addr, holdAction(other, 1, true))
	}
	other := *addr
	other.Port++
	q.receive(&other, holdAction(k, 1, false))
	lobby := clientSegment(0x7000, k.InstanceID, 0, 1, 1, 1)
	q.receive(addr, lobby)
	clear(lobby)
	if len(q.other) != 1 || !protocol.ValidateCRC(q.other[0].data) {
		t.Fatal("lobby packet lost or read buffer retained")
	}
	if r := s.Connection().NextPacketReport(); r.Ack != 0 || r.Mask != 0 {
		t.Fatalf("acknowledged unrelated input: %+v", r)
	}
	q.receive(addr, holdAction(k, 1, false))
	if s.Connection().LastReceivedMessageSeq() != 1 {
		t.Fatal("missed valid input after unrelated traffic")
	}
}

func TestHoldFullQueueLeavesNextMessageForRetry(t *testing.T) {
	s := keptNumbersSession(t, 0)
	q := new(keepInput)
	q.bind([]*session.Session{s})
	k := s.Keep()
	for seq := uint16(1); seq <= maxHeldReliable+1; seq++ {
		q.receive(s.RemoteAddr(), holdAction(k, seq, true))
	}
	if got := s.Connection().LastReceivedMessageSeq(); got != maxHeldReliable || q.overflow != 1 {
		t.Fatalf("ack %d, over capacity %d", got, q.overflow)
	}
	if !s.Connection().TakeReliable(maxHeldReliable + 1) {
		t.Fatal("refused a retry of the unsaved message")
	}
}

func TestHoldRefreshNeedsCumulativeAckThroughLastFragment(t *testing.T) {
	a, b := keptNumbersSession(t, 0), keptNumbersSession(t, 0)
	now := time.Now()
	r := keepRefresh{expected: 3, deadline: now.Add(time.Second)}
	for _, s := range []*session.Session{a, b} {
		m := numberedLine(1)
		m.SetData(make([]byte, 3000))
		s.Queue().AddWithSequence(m)
		r.queued(s)
		s.Connection().SetClientAck(1, 1)
	}
	if r.confirmed() != 0 {
		t.Fatal("one missing fragment counted as a completed refresh")
	}
	a.Connection().SetClientAck(3, 0)
	r.check(now)
	if r.confirmed() != 1 || r.expected != 3 {
		t.Fatalf("confirmed %d of %d", r.confirmed(), r.expected)
	}
	r.check(now.Add(time.Second))
	if r.targets != nil || r.expected != 0 {
		t.Fatal("held session references after check")
	}
}

func TestHoldRefreshBudgetDefersButNeverConsumesNextDump(t *testing.T) {
	now := time.Now()
	s := keptNumbersSession(t, 0)
	s.SetResumeDump(now, true)
	s.SetResumeMoved(true)
	if due, _ := takeResumeWithinBudget(s, now, resumeDumpBudget); due || !s.ResumePending() || !s.ResumeMoved() {
		t.Fatal("took or changed the deferred dump")
	}
	if due, dead := takeResumeWithinBudget(s, now.Add(100*time.Millisecond), 0); !due || !dead || s.ResumePending() {
		t.Fatal("lost the pending respawn")
	}
	if due, _ := takeResumeWithinBudget(s, now.Add(time.Second), 0); due {
		t.Fatal("queued the same dump twice")
	}
}

func TestHoldHundredSessionsStaySeparateAcrossHandoff(t *testing.T) {
	const players = 100
	base := keptNumbersSession(t, 0).Keep()
	copies, actual := session.NewManager(), session.NewManager()
	var first, second []*session.Session
	for i := range players {
		k := base
		a := &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1), Port: 40000 + i}
		k.Addr = a.String()
		k.InstanceID += uint32(i)
		k.PlayerObjectID += uint32(i)
		k.SessionID = k.PlayerObjectID
		c, err := copies.Resume(k)
		if err != nil {
			t.Fatal(err)
		}
		s, err := actual.Resume(k)
		if err != nil {
			t.Fatal(err)
		}
		first = append(first, c)
		second = append(second, s)
	}
	q := new(keepInput)
	q.bind(first)
	for i, s := range first {
		k := s.Keep()
		q.receive(second[(i+1)%players].RemoteAddr(), holdAction(k, 1, true))
		if s.Connection().LastReceivedMessageSeq() != 0 {
			t.Fatal("wrong port accepted")
		}
		q.receive(s.RemoteAddr(), holdAction(k, 1, true))
	}
	q.bind(second)
	for _, s := range second {
		k := s.Keep()
		q.receive(s.RemoteAddr(), holdAction(k, 1, false))
		q.receive(s.RemoteAddr(), holdAction(k, 2, false))
		if s.Connection().LastReceivedMessageSeq() != 2 {
			t.Fatal("missing ack")
		}
	}
	h := NewHandlerRegistry()
	got := make(map[*session.Session][]uint16)
	h.Register(0x1234, func(s *session.Session, m *protocol.Message) { got[s] = append(got[s], m.Sequence) })
	l := NewListener(config.DefaultConfig(), actual, h, nil)
	for _, s := range second {
		q.deliver(l, s)
		if !slices.Equal(got[s], []uint16{1, 2}) {
			t.Fatalf("delivered %v", got[s])
		}
	}
}

// A player stops moving during the hold. The last 0x40 can sit in
// CLIENT's outstanding queue just like a reliable action. Acknowledge
// the fully decoded base, carry it to the new session, and never claim a
// missing base. An earlier acknowledged base can still be used in flight.
func TestHoldAcknowledgesStationaryPositionAndCarriesBases(t *testing.T) {
	s := keptNumbersSession(t, 0)
	k := s.Keep()
	q := new(keepInput)
	q.bind([]*session.Session{s})
	position := func(seq uint16, ref, delta byte) {
		b := binary.LittleEndian.AppendUint16(nil, k.ClientEndpoint)
		b = binary.LittleEndian.AppendUint16(b, k.ServerEndpoint)
		body := []byte{0x23, byte(seq), byte(seq >> 8), 1, 0, 0, 0, 0x40, 1, byte(seq), byte(seq >> 8), ref, 0x10, delta, 0}
		b = append(b, protocol.Encode7BitUInt64(0x1800|uint64(len(body)))...)
		b = append(b, protocol.Encode7BitUInt64(uint64(k.PlayerObjectID))...)
		q.receive(s.RemoteAddr(), protocol.AppendCRC(append(b, body...)))
	}
	check := func(want uint16, value byte) {
		t.Helper()
		b := beatPacket(s)
		ack := b[len(b)-8 : len(b)-4]
		if !slices.Equal(ack, []byte{0x40, byte(want), byte(want >> 8), 0xf8}) {
			t.Fatalf("wire state ack %x want %d", ack, want)
		}
		if base := s.Connection().GetClientState().GetBase(want); !slices.Equal(base, []byte{value}) {
			t.Fatalf("base %d: %x", want, base)
		}
	}
	position(11, 1, 7) // no 10
	if _, ok := s.Connection().GetClientState().Received(); ok {
		t.Fatal("acknowledged a missing base")
	}
	position(11, 0, 7)
	check(11, 7)
	position(12, 1, 2)
	check(12, 5)
	actual, err := session.NewManager().Resume(k)
	if err != nil {
		t.Fatal(err)
	}
	q.bind([]*session.Session{actual})
	s = actual
	check(12, 5)
	position(13, 2, 1)
	check(13, 6)
	position(14, 5, 2)
	position(11, 0, 2)
	check(13, 6)
}
