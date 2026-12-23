//go:build unix

package udp

import (
	"bytes"
	"net"
	"testing"
	"time"
)

// A direct send reaches its address whole, from a socket of either family, an
// IPv4 address on an IPv6 one mapped, and a LinkedConn's own players too.
func TestDirectSendsArrive(t *testing.T) {
	for _, c := range []struct{ name, network, from, to string }{
		{"IPv4", "udp4", "127.0.0.1:0", "127.0.0.1:0"},
		{"IPv4 from a socket of both", "udp", "0.0.0.0:0", "127.0.0.1:0"},
		{"IPv6", "udp", "[::1]:0", "[::1]:0"},
	} {
		t.Run(c.name, func(t *testing.T) {
			src, err := net.ResolveUDPAddr(c.network, c.from)
			if err != nil {
				t.Fatal(err)
			}
			srv, err := net.ListenUDP(c.network, src)
			if err != nil {
				t.Skip(err) // no IPv6 here
			}
			defer srv.Close()
			dst, _ := net.ResolveUDPAddr("udp", c.to)
			cli, err := net.ListenUDP("udp", dst)
			if err != nil {
				t.Skip(err)
			}
			defer cli.Close()
			d := directOf(srv)
			if d == nil {
				t.Fatal("no direct sender")
			}
			want := []byte("one datagram, whole")
			if !d.write(want, cli.LocalAddr().(*net.UDPAddr).AddrPort()) {
				t.Fatal("not sent")
			}
			cli.SetReadDeadline(time.Now().Add(time.Second))
			buf := make([]byte, 100)
			n, _, err := cli.ReadFromUDP(buf)
			if err != nil || !bytes.Equal(buf[:n], want) {
				t.Fatalf("got %q, %v", buf[:n], err)
			}
		})
	}
	var none *direct
	if none.write([]byte("x"), (&net.UDPAddr{IP: net.IPv4(127, 0, 0, 1), Port: 9}).AddrPort()) {
		t.Fatal("a nil direct sent")
	}
}
