package udp

import (
	"encoding/binary"
	"net"
	"sync"
	"testing"
	"time"

	"github.com/eqoa/server/internal/session"
)

// Many sessions ticked side by side each get their own channels, whole, while
// the reader builds packets for them too and their channels are written
// (run with -race).
func TestSessionsTickedSideBySide(t *testing.T) {
	const sessions, slots = 6 * tickBatch, session.RetailEntitySlots
	lo := &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1)}
	srv, err := net.ListenUDP("udp4", lo)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { srv.Close() })
	rdp := NewRDPHandler(&Listener{conn: srv, direct: directOf(srv)})
	var all []*session.Session
	var clients []*net.UDPConn
	// entity is what slot of session i carries, its value the v-th written
	entity := func(i, slot int) uint32 { return uint32(1000*(i+1) + slot) }
	write := func(i, v int) {
		for slot := 1; slot < slots; slot++ {
			b := make([]byte, 162)
			b[0], b[5] = 1, 0x82 // flag, a creature
			binary.LittleEndian.PutUint32(b[1:], entity(i, slot))
			b[100] = byte(v)
			all[i].Connection().GetServerObject(slot).SetData(b)
		}
	}
	for i := range sessions {
		cli, err := net.ListenUDP("udp4", lo)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { cli.Close() })
		s := session.NewSession(cli.LocalAddr().(*net.UDPAddr), uint32(i+1), uint32(i+1), 1, 2, false)
		s.SetCharacterInWorld(true)
		all, clients = append(all, s), append(clients, cli)
		write(i, 0)
	}

	// read checks every datagram waiting for session i and counts its
	// entity channels
	buf := make([]byte, 65536)
	read := func(i int) (channels int) {
		for {
			clients[i].SetReadDeadline(time.Now().Add(5 * time.Millisecond))
			n, _, err := clients[i].ReadFromUDP(buf)
			if err != nil {
				return channels
			}
			p, err := ParsePacket(append([]byte(nil), buf[:n]...))
			if err != nil {
				t.Fatalf("session %d: a datagram does not parse: %v", i, err)
			}
			if p.Body == nil {
				continue
			}
			for _, m := range p.Body.Messages {
				slot := session.EntitySlot(byte(m.Type))
				if slot < 1 {
					continue
				}
				channels++
				// a first send is against nothing: the value itself
				if got := binary.LittleEndian.Uint32(m.Data()[1:]); m.XORByte == 0 && got != entity(i, slot) {
					t.Fatalf("session %d, slot %d carries entity %d", i, slot, got)
				}
			}
		}
	}

	stop := make(chan struct{})
	var wg sync.WaitGroup
	wg.Add(1)
	go func() { // the reader's answers, and the world's writes from handlers
		defer wg.Done()
		for n := 0; ; n++ {
			select {
			case <-stop:
				return
			default:
			}
			i := n % sessions
			write(i, n%250+1)
			if data := rdp.PreparePacket(all[i]); data != nil {
				if err := rdp.SendPacket(all[i], data); err != nil {
					t.Error(err)
					return
				}
			}
			time.Sleep(50 * time.Microsecond)
		}
	}()
	got := make([]int, sessions)
	for range 5 {
		tickSessions(rdp, all)
		for i := range all {
			got[i] += read(i)
		}
	}
	close(stop)
	wg.Wait()
	for i, n := range got {
		if n == 0 {
			t.Fatalf("session %d was sent no channel", i)
		}
	}
}
