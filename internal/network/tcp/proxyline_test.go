package tcp

import (
	"io"
	"net"
	"net/netip"
	"testing"
)

// The old machine's connections carry their player's address, and what the
// player sent is whole; anyone else's PROXY line is only their bytes.
func TestOnlyTheOldMachineNamesAnotherAddress(t *testing.T) {
	const sent = "PROXY TCP4 198.51.100.7 203.0.113.1 4321 9735\r\nhello"
	for _, c := range []struct{ peer, addr, data string }{
		{"127.0.0.1", "198.51.100.7:4321", "hello"},
		{"10.7.0.9", "", sent},
	} {
		ForwardPeers = []netip.Addr{netip.MustParseAddr("192.0.2.1"), netip.MustParseAddr(c.peer)}
		ln, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		l := withForwarded(ln)
		ForwardPeers = nil
		out, err := net.Dial("tcp", ln.Addr().String())
		if err != nil {
			t.Fatal(err)
		}
		out.Write([]byte(sent))
		out.Close()
		in, err := l.Accept()
		if err != nil {
			t.Fatal(err)
		}
		if c.addr == "" {
			c.addr = out.LocalAddr().String()
		}
		got, _ := io.ReadAll(in)
		if in.RemoteAddr().String() != c.addr || string(got) != c.data {
			t.Fatalf("peer %s: %q from %s", c.peer, got, in.RemoteAddr())
		}
		in.Close()
		ln.Close()
	}
	if ln, _ := net.Listen("tcp", "127.0.0.1:0"); ln != nil {
		defer ln.Close()
		if withForwarded(ln) != ln {
			t.Fatal("a server that never moved has its listener changed")
		}
	}
}
