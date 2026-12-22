package handlers

import (
	"fmt"
	"math/rand/v2"
	"net"
	"slices"
	"testing"

	"github.com/eqoa/server/internal/entity"
	"github.com/eqoa/server/internal/session"
)

// sessionsOfCharacterBefore is SessionOfCharacter's loop as it was before it
// asked whose character a session has first, up to most answers of it: the
// first is the one it gave.
func sessionsOfCharacterBefore(gw *entity.World, sm *session.Manager, serverID uint32, most int) (found []*session.Session) {
	sm.ForEach(func(sess *session.Session) bool {
		if !sess.CharacterInWorld() {
			return true
		}
		if _, replaced := sess.ReplacedFor(); replaced || sess.PendingTermination() {
			return true
		}
		p := gw.SessionPlayer(sess)
		if p == nil || p.CharServerID != serverID || !gw.IsLivePlayer(p) {
			return true
		}
		found = append(found, sess)
		return len(found) < most
	})
	return found
}

// addSession files one more session at the manager.
func addSession(sm *session.Manager, n int) *session.Session {
	return sm.CreateSession(&net.UDPAddr{IP: net.IPv4(198, 51, 100, byte(n%250)), Port: 7000 + n}, uint32(n+1), uint32(n+1), 1, 2, true)
}

// A character's session is found as before, whatever its sessions are: at
// character select, in the world, replaced, ending, with no player or a thing
// that is not one, with the player of an earlier login, or two with one player.
func TestSessionOfCharacterAsBefore(t *testing.T) {
	r := rand.New(rand.NewPCG(20261222, 3))
	one, two, none := 0, 0, 0
	for round := range 300 {
		w, sm := entity.NewWorld(), session.NewManager()
		w.SessionManager = sm
		var players []*entity.Player
		for n := range 24 {
			sess := addSession(sm, n)
			switch k := r.IntN(12); {
			case k == 0: // no player yet
			case k == 1:
				sess.SetECSEntity("not a player")
			case k <= 3 && len(players) > 0: // the player of another session
				sess.SetECSEntity(players[r.IntN(len(players))])
			default:
				id := entity.EntityID(1 + r.IntN(16))
				p := &entity.Player{ServerID: id, CharServerID: uint32(id), Name: fmt.Sprint("P", n)}
				if r.IntN(8) == 0 {
					p.ServerID += 1000 // on a free id: its own was taken
				}
				if r.IntN(8) != 0 {
					w.Players[p.ServerID] = p // else an earlier login's
				}
				players = append(players, p)
				sess.SetECSEntity(p)
			}
			sess.SetCharacterInWorld(r.IntN(6) != 0)
			if r.IntN(8) == 0 {
				sess.MarkReplaced()
			}
			sess.SetPendingTermination(r.IntN(8) == 0)
		}
		for id := range uint32(18) {
			before, now := sessionsOfCharacterBefore(w, sm, id, 100), SessionOfCharacter(w, sm, id)
			switch len(before) {
			case 0:
				none++
				if now != nil {
					t.Fatalf("round %d: character %d has a session, before none", round, id)
				}
				continue
			case 1:
				one++
			default:
				two++
			}
			if !slices.Contains(before, now) {
				t.Fatalf("round %d: character %d's session is not one of the %d before", round, id, len(before))
			}
		}
	}
	if one < 500 || two < 50 || none < 500 {
		t.Errorf("the rounds were too plain: %d of one session, %d of more, %d of none", one, two, none)
	}
	t.Logf("%d characters of one session, %d of more, %d of none", one, two, none)
	if SessionOfCharacter(nil, session.NewManager(), 1) != nil || SessionOfCharacter(entity.NewWorld(), nil, 1) != nil {
		t.Error("a session with no world or no manager")
	}
}

// BenchmarkSessionOfCharacter asks for each of 70 characters' sessions.
func BenchmarkSessionOfCharacter(b *testing.B) {
	w, sm := entity.NewWorld(), session.NewManager()
	w.SessionManager = sm
	for n := range 70 {
		p := &entity.Player{ServerID: entity.EntityID(n + 1), CharServerID: uint32(n + 1)}
		w.Players[p.ServerID] = p
		sess := addSession(sm, n)
		sess.SetECSEntity(p)
		sess.SetCharacterInWorld(true)
	}
	for _, how := range []struct {
		name string
		ask  func(id uint32) bool
	}{
		{"now", func(id uint32) bool { return SessionOfCharacter(w, sm, id) != nil }},
		{"before", func(id uint32) bool { return sessionsOfCharacterBefore(w, sm, id, 1) != nil }},
	} {
		b.Run(how.name, func(b *testing.B) {
			for i := range b.N {
				if !how.ask(uint32(i%70 + 1)) {
					b.Fatal("no session")
				}
			}
		})
	}
}
