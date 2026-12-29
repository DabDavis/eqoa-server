package udp

// room.go — how much the game's socket holds: for its reader, and for the wire.

import (
	"log"
	"net"
)

// SocketRoom is what the game's socket asks the system for in each direction.
// What has arrived waits there while a turn or a restart (keep.go) keeps the
// program from reading, and a turn's packets to everyone wait there to go out.
// 450 characters send some 1,200 packets a second and are sent ten times that.
//
// Linux gives no more than net.core.rmem_max and net.core.wmem_max, 208 KB as
// it comes. The megabyte asked for before was cut down to that without a word,
// some 0.2 s of arrivals: the production server dropped 2,618 packets and put
// off 7,700 sends within two hours of 2026-12-29. Hence giveRoom's line.
const SocketRoom = 8 << 20

// giveRoom asks for SocketRoom both ways, or as much of it as the system takes
// (macOS refuses a size past its limit, where Linux gives the limit), and says
// so when it was given less. A socket the last program handed over is asked for
// it again: it keeps the size it had (InheritedConn).
func giveRoom(c *net.UDPConn) {
	ask := func(what string, set func(int) error) {
		var err error
		for n := SocketRoom; n >= 1<<17; n /= 2 {
			if err = set(n); err == nil {
				return
			}
		}
		log.Printf("Warning: failed to set %s buffer size: %v", what, err)
	}
	ask("read", c.SetReadBuffer)
	ask("write", c.SetWriteBuffer)
	if in, out, ok := roomOf(c); ok && min(in, out) < SocketRoom {
		log.Printf("Warning: the UDP socket has room for %d KB in and %d KB out, of the %d KB asked for: a burst past it is dropped (on Linux raise net.core.rmem_max and net.core.wmem_max)", in>>10, out>>10, SocketRoom>>10)
	}
}
