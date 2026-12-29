package main

// movekeep.go — moving a running server to another machine with its players
// in the world (udp/forward.go, udp/link.go, tools/keep_move.sh). Two files
// beside the database steer it, and a server with neither starts as ever:
//
//	keep.move  on the old machine: the process a SIGUSR2 execs into holds the
//	           sessions for the new machine and then forwards to it
//	keep.moved keep.move once the new machine holds the sessions: every later
//	           start of the old machine's server only forwards, so a crash or
//	           a reboot never brings the world up twice
//	keep.link  on the new machine: its players may come through the old one;
//	           with keep-sessions.json there too, it takes that file's sessions.
//	           Moved on once more, this machine still takes the older one's
//	           players and passes them on with its own

import (
	"log"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/eqoa/server/internal/config"
	"github.com/eqoa/server/internal/network/tcp"
	"github.com/eqoa/server/internal/network/udp"
)

func besideDB(cfg *config.Config, name string) string {
	return filepath.Join(filepath.Dir(cfg.Server.DBPath), name)
}

// forwardMove becomes the forwarder when keep.move is there. It returns with
// no move to make. A move nobody claimed execs this server again on the same
// socket and snapshot, keep.move set aside: everyone resumes here.
func forwardMove(cfg *config.Config, conn *net.UDPConn, file string, beats int) {
	path := besideDB(cfg, "keep.move")
	move, err := udp.ReadMoveConfig(path)
	if err != nil {
		log.Printf("Forward: %v; no move, the sessions resume here", err)
		return
	}
	if move == nil {
		return
	}
	snap, err := udp.PeekSnapshot(file, time.Now())
	if err != nil {
		log.Printf("Forward: %v; no move", err)
		os.Rename(path, path+".failed")
		return
	}
	socket := oldLinks(cfg, conn)
	if lc, ok := socket.(*udp.LinkedConn); ok {
		lc.Linked(snap.Linked, snap.LinkedBy)
	}
	beats, err = udp.Forward(socket, snap, beats, move, func() error {
		return os.Rename(path, besideDB(cfg, "keep.moved"))
	})
	if !udp.NotClaimed(err) {
		log.Fatalf("Forward: %v", err)
	}
	log.Printf("Forward: %v: taking the sessions back", err)
	if err := os.Rename(path, path+".failed"); err != nil {
		log.Printf("Forward: %v", err)
		os.Remove(path)
	}
	fd, err := udp.KeepOpen(conn)
	if err != nil {
		log.Fatalf("Forward: the game socket: %v", err)
	}
	exe, err := os.Executable()
	if err != nil {
		log.Fatalf("Forward: %v", err)
	}
	env := append(os.Environ(),
		udp.KeepFDEnv+"="+strconv.Itoa(fd), udp.KeepFileEnv+"="+file, udp.KeepBeatsEnv+"="+strconv.Itoa(beats))
	log.Fatalf("Forward: %v", syscall.Exec(strings.TrimSuffix(exe, " (deleted)"), os.Args, env))
}

// forwardMoved only forwards, for good, when this server has moved.
func forwardMoved(cfg *config.Config, conn *net.UDPConn) {
	move, err := udp.ReadMoveConfig(besideDB(cfg, "keep.moved"))
	if err != nil {
		log.Fatalf("Forward: %v", err)
	}
	if move == nil {
		return
	}
	if conn == nil {
		if conn, err = udp.BindGame(cfg); err != nil {
			log.Fatalf("Forward: %v", err)
		}
	}
	log.Fatalf("Forward: %v", udp.ForwardOnly(oldLinks(cfg, conn), move))
}

// oldLinks is a forwarder's socket: conn, and the players an older machine
// still passes on to this one (keep.link). A keep.link that cannot be read
// costs those players only.
func oldLinks(cfg *config.Config, conn *net.UDPConn) udp.GameConn {
	link, err := udp.ReadLinkConfig(besideDB(cfg, "keep.link"))
	if err != nil {
		log.Printf("Forward: %v: players passed on to this machine are lost", err)
	}
	return linkSocket(cfg, link, conn)
}

// movedStart is what a server started with another machine's sessions holds
// until it claims them.
type movedStart struct {
	conn *net.UDPConn
	snap *udp.Snapshot
}

// linkedStart reads keep.link, and with keep-sessions.json beside it (and no
// socket of a restart's own) binds the game port and reads those sessions.
func linkedStart(cfg *config.Config, restarted bool) (*udp.LinkConfig, *movedStart) {
	link, err := udp.ReadLinkConfig(besideDB(cfg, "keep.link"))
	if err != nil {
		log.Fatalf("Link: %v", err)
	}
	if link == nil {
		return nil, nil
	}
	tcp.ForwardPeers = link.Peers()
	log.Printf("Link: players may also come through %v", link.Peers())
	file := besideDB(cfg, "keep-sessions.json")
	if _, err := os.Stat(file); restarted || err != nil {
		return link, nil
	}
	snap, err := udp.ReadMovedSnapshot(file, time.Now())
	if err != nil {
		log.Printf("Link: %v: nothing to claim, not serving", err)
		os.Exit(0) // not a failure: systemd must not start it with a database the old machine goes on from
	}
	conn, err := udp.BindGame(cfg)
	if err != nil {
		log.Printf("Link: %v: not serving", err)
		os.Exit(0)
	}
	log.Printf("Link: %d sessions of the old machine's to claim once the world is loaded", len(snap.Sessions))
	return link, &movedStart{conn, snap}
}

// linkSocket is the game's socket: conn, serving link's players too. A server
// with a link and no socket yet binds its own now.
func linkSocket(cfg *config.Config, link *udp.LinkConfig, conn *net.UDPConn) udp.GameConn {
	if link == nil {
		if conn == nil {
			return nil // not a nil *net.UDPConn in the interface
		}
		return conn
	}
	if conn == nil {
		var err error
		if conn, err = udp.BindGame(cfg); err != nil {
			log.Fatalf("Link: %v", err)
		}
	}
	lc, err := udp.NewLinkedConn(conn, link)
	if err != nil {
		log.Fatalf("Link: %v", err)
	}
	return lc
}

// claimMoved takes the sessions from the old machine, or ends this process
// with nothing served: they are the old machine's still.
func claimMoved(link *udp.LinkConfig, m *movedStart, socket udp.GameConn) {
	if err := udp.ClaimSessions(link, m.snap); err != nil {
		log.Printf("Link: the sessions were not claimed (%v): not serving", err)
		os.Exit(0)
	}
	var addrs []string
	for _, s := range m.snap.Sessions {
		addrs = append(addrs, s.Session.Addr)
	}
	socket.(*udp.LinkedConn).Linked(addrs, nil)
	log.Printf("Link: claimed %d sessions", len(addrs))
}
