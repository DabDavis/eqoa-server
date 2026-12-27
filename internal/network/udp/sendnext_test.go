package udp

import (
	"bytes"
	"encoding/binary"
	"math/rand"
	"net"
	"sync"
	"testing"
	"time"

	"github.com/eqoa/server/internal/protocol"
	"github.com/eqoa/server/internal/session"
)

// sendNext sends, from a kept buffer, the packet PreparePacket builds in one of
// its own: two sessions given the same life, one's packets built, the other's
// sent and read off its socket.
func TestSendNextSendsPreparePacketsBytes(t *testing.T) {
	lo := &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1)}
	srv, err := net.ListenUDP("udp4", lo)
	if err != nil {
		t.Fatal(err)
	}
	defer srv.Close()
	cli, err := net.ListenUDP("udp4", lo)
	if err != nil {
		t.Fatal(err)
	}
	defer cli.Close()
	rdp := NewRDPHandler(&Listener{conn: srv, direct: directOf(srv)})
	mk := func() *session.Session {
		s := session.NewSession(cli.LocalAddr().(*net.UDPAddr), 9, 9, 1, 2, false)
		s.SetCharacterInWorld(true)
		return s
	}
	built, sent := mk(), mk()
	rng := rand.New(rand.NewSource(20261227))
	buf := make([]byte, 65536)
	packets, whole := 0, 0
	for tick := 0; tick < 3000; tick++ {
		for n := rng.Intn(8); n > 0; n-- {
			slot := rng.Intn(session.RetailEntitySlots)
			v := make([]byte, 162)
			rng.Read(v[:rng.Intn(163)])
			v[0], v[5] = 1, 0x82
			binary.LittleEndian.PutUint32(v[1:], uint32(1000+slot))
			built.Connection().GetServerObject(slot).SetData(v)
			sent.Connection().GetServerObject(slot).SetData(v)
		}
		if rng.Intn(6) == 0 {
			body := make([]byte, 2+rng.Intn(900))
			rng.Read(body)
			for _, s := range []*session.Session{built, sent} {
				m := protocol.NewMessage(protocol.MessageTypeReliable, protocol.OpcodeServerReady)
				m.SetData(body)
				s.Queue().AddWithSequence(m)
			}
		}
		rounds := make([]entityRound, 2)
		for i, s := range []*session.Session{built, sent} {
			rdp.GenerateStateUpdates(s)
			rounds[i] = newEntityRound(s.Connection())
		}
		for {
			want := rdp.preparePacket(built, NewPacketBuilder(), &rounds[0])
			n, err := rdp.sendNext(sent, &rounds[1])
			if err != nil {
				t.Fatal(err)
			}
			if n != len(want) {
				t.Fatalf("tick %d: %d bytes sent, %d built", tick, n, len(want))
			}
			if want == nil {
				break
			}
			cli.SetReadDeadline(time.Now().Add(2 * time.Second))
			got, _, err := cli.ReadFromUDP(buf)
			if err != nil {
				t.Fatalf("tick %d: %v", tick, err)
			}
			if !bytes.Equal(buf[:got], want) {
				t.Fatalf("tick %d: sent %x, built %x", tick, buf[:got], want)
			}
			packets++
			whole += got
		}
		for i, s := range []*session.Session{built, sent} {
			s.Connection().SetStateUpdateOffset(rounds[i].end())
		}
		// the client's word: every message to here, most ticks
		if rng.Intn(4) > 0 {
			for _, s := range []*session.Session{built, sent} {
				c := s.Connection()
				for slot := range session.RetailEntitySlots {
					if o := c.GetServerObject(slot); o.GetSeqNum() > 1 {
						o.UpdateBaseXor(o.GetSeqNum() - 1)
					}
				}
				c.SetClientAck(c.CurrentMessageSeq(), 0)
				s.Queue().RemoveReliables()
			}
		}
	}
	if packets < 2000 {
		t.Fatalf("only %d packets (%d bytes)", packets, whole)
	}
}

// Many goroutines sending at once never share a buffer: each datagram parses
// and carries its own session's entity alone (run with -race).
func TestSendNextSideBySide(t *testing.T) {
	lo := &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1)}
	srv, err := net.ListenUDP("udp4", lo)
	if err != nil {
		t.Fatal(err)
	}
	defer srv.Close()
	rdp := NewRDPHandler(&Listener{conn: srv, direct: directOf(srv)})
	var wg sync.WaitGroup
	for i := range 8 {
		cli, err := net.ListenUDP("udp4", lo)
		if err != nil {
			t.Fatal(err)
		}
		defer cli.Close()
		s := session.NewSession(cli.LocalAddr().(*net.UDPAddr), uint32(i+1), uint32(i+1), 1, 2, false)
		s.SetCharacterInWorld(true)
		wg.Add(1)
		go func() {
			defer wg.Done()
			buf := make([]byte, 65536)
			for v := range 300 {
				b := make([]byte, 162)
				b[0], b[5], b[100] = 1, 0x82, byte(v)
				binary.LittleEndian.PutUint32(b[1:], uint32(1000+i))
				s.Connection().GetServerObject(1).SetData(b)
				round := newEntityRound(s.Connection())
				if n, err := rdp.sendNext(s, &round); err != nil || n == 0 {
					t.Errorf("session %d: %d bytes, %v", i, n, err)
					return
				}
				cli.SetReadDeadline(time.Now().Add(5 * time.Second))
				n, _, err := cli.ReadFromUDP(buf)
				if err != nil {
					t.Errorf("session %d: %v", i, err)
					return
				}
				p, err := ParsePacket(append([]byte(nil), buf[:n]...))
				if err != nil {
					t.Errorf("session %d: %v", i, err)
					return
				}
				for _, m := range p.Body.Messages {
					if m.XORByte == 0 && session.EntitySlot(byte(m.Type)) == 1 && binary.LittleEndian.Uint32(m.Data()[1:]) != uint32(1000+i) {
						t.Errorf("session %d was sent entity %d", i, binary.LittleEndian.Uint32(m.Data()[1:]))
						return
					}
				}
			}
		}()
	}
	wg.Wait()
}

// A tick's packet of moving entities makes little garbage once its buffers are
// kept.
func TestATicksPacketMakesLittleGarbage(t *testing.T) {
	l := &Listener{}
	l.frozen.Store(true) // built and counted, and nothing goes to the socket
	rdp := NewRDPHandler(l)
	s := session.NewSession(&net.UDPAddr{IP: net.IPv4(127, 0, 0, 1), Port: 9}, 9, 9, 1, 2, false)
	s.SetCharacterInWorld(true)
	v := make([]byte, 162)
	v[0], v[5] = 1, 0x82
	n := 0
	turn := func() {
		n++
		v[100], v[101] = byte(n), byte(n>>8)
		for slot := range 8 {
			o := s.Connection().GetServerObject(slot)
			o.SetData(v)
			if q := o.GetSeqNum(); q > 2 {
				o.UpdateBaseXor(q - 2)
			}
		}
		rdp.GenerateStateUpdates(s)
		round := newEntityRound(s.Connection())
		if got, err := rdp.sendNext(s, &round); err != nil || got == 0 {
			t.Fatal(got, err)
		}
	}
	for range 60 {
		turn()
	}
	if got := testing.AllocsPerRun(300, turn); got > 6 {
		t.Errorf("%v allocations a tick's packet of eight entities", got)
	}
}
