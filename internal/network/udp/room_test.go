//go:build unix

package udp

import (
	"net"
	"strconv"
	"testing"

	"github.com/eqoa/server/internal/config"
)

// The game's socket has the room the system will give it, whether it was bound
// here or handed over by the last program, which may have asked for less (a
// kept restart keeps the socket, and with it the size it had).
func TestTheGameSocketHasRoom(t *testing.T) {
	cfg := &config.Config{}
	cfg.Server.BindAddress = "127.0.0.1"
	bound, err := BindGame(cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer bound.Close()
	in, out, ok := roomOf(bound)
	if !ok {
		t.Skip("the system does not say how much room a socket has")
	}

	old, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1)})
	if err != nil {
		t.Fatal(err)
	}
	defer old.Close()
	old.SetReadBuffer(1 << 15)
	old.SetWriteBuffer(1 << 15)
	if i, o, _ := roomOf(old); i >= in || o >= out {
		t.Fatalf("the control: a socket that asked for little has %d in, %d out; the game's %d and %d", i, o, in, out)
	}
	fd, err := KeepOpen(old)
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv(KeepFDEnv, strconv.Itoa(fd))
	handed, err := InheritedConn()
	if err != nil || handed == nil {
		t.Fatalf("InheritedConn: %v %v", handed, err)
	}
	defer handed.Close()
	if i, o, _ := roomOf(handed); i != in || o != out {
		t.Errorf("handed over, it has %d in and %d out; bound here %d and %d", i, o, in, out)
	}
	// it is the same socket still
	if i, o, _ := roomOf(old); i != in || o != out {
		t.Errorf("the last program's end of it has %d in and %d out", i, o)
	}
}
