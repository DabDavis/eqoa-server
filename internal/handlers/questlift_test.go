package handlers

import (
	"math"
	"net"
	"testing"
	"time"

	"github.com/eqoa/server/internal/entity"
	"github.com/eqoa/server/internal/protocol"
	"github.com/eqoa/server/internal/session"
)

// A quest's lift into a place (Tarlin's Floating Tower): its reach takes the
// player and the group mates standing with them up, not one far off; standing
// where it lands does nothing more; and coming back under it, the step still
// theirs, lifts again (a player who died up there had no way back). Live
// petition 8501: "teleport gem should port the whole group", "I cant use the
// gem to go back up there after dying".
func TestAQuestsLiftTakesTheGroupAndWorksAgain(t *testing.T) {
	f := newQuestFixture(t)
	f.qe.Stop()
	f.tw.p.HP, f.tw.p.MaxHP = 100, 100 // a dead player stands nowhere

	mate := &entity.Player{ServerID: 2009, CharServerID: f.sid + 1000, Name: "Mate", Y: 54, HP: 100, MaxHP: 100}
	far := &entity.Player{ServerID: 3009, CharServerID: f.sid + 2000, Name: "Far", X: 300, Y: 54, Z: 200, HP: 100, MaxHP: 100}
	ms := f.tw.mgr.CreateSession(&net.UDPAddr{IP: net.IPv4(10, 0, 0, 10), Port: 7010}, 10, 1, 1, 2, true)
	ms.SetECSEntity(mate)
	ms.SetCharacterInWorld(true)
	ms.SetDiscVersion(protocol.GameVersionEQOAVanilla)
	f.tw.w.Players[mate.ServerID], f.tw.w.Players[far.ServerID] = mate, far
	f.qe.mates = func(*entity.Player) []*entity.Player { return []*entity.Player{f.tw.p, mate, far} }
	f.qe.sessionOf = func(id uint32) *session.Session {
		switch id {
		case f.sid:
			return f.tw.s
		case mate.CharServerID:
			return ms
		}
		return nil
	}

	lift := `{"do":"teleport","world":0,"x":102.5,"y":94.1,"z":208,"group":true`
	f.exec(`INSERT INTO quests (questid, name, enabled, giver) VALUES (92, 'Floating Tower', 1, 'Daresh')`)
	f.exec(`INSERT INTO queststeps (questid, step, kind, target, world, x, y, z, radius, height, journal, events) VALUES
		(92, 1, 'reach', '', 0, 100, 94, 200, 40, 0, 'Use the gem under the tower.', '[` + `{"on":"done",` + lift[1:] + `}]'),
		(92, 2, 'kill', 'guard', 0, 100, 54, 200, 40, 25, 'Kill the guard.', '[` + `{"on":"near",` + lift[1:] + `}]')`)
	if err := f.qe.Reload(); err != nil {
		t.Fatal(err)
	}
	if _, err := f.qe.SetCharacterQuest(f.sid, 92, QuestGive, 0); err != nil {
		t.Fatal(err)
	}

	up := func(p *entity.Player) bool { return math.Abs(float64(p.Y-94.1)) < 1 && math.Hypot(float64(p.X-102.5), float64(p.Z-208)) < 12 }
	down := func(p *entity.Player, x, z float32) { p.X, p.Y, p.Z = x, 54, z }

	down(mate, 108, 196)
	f.at(100, 195)
	f.qe.checkReach()
	if s, _ := f.progress(92); s != 2 {
		t.Fatalf("under the tower, the quest is at step %d, want 2", s)
	}
	if !up(f.tw.p) || !up(mate) {
		t.Fatalf("lifted: player (%.1f %.1f %.1f), mate (%.1f %.1f %.1f)", f.tw.p.X, f.tw.p.Y, f.tw.p.Z, mate.X, mate.Y, mate.Z)
	}
	if far.X != 300 || far.Y != 54 {
		t.Fatalf("the one far off was taken: (%.1f %.1f %.1f)", far.X, far.Y, far.Z)
	}

	// up there: nothing more
	f.tw.p.X, f.tw.p.Z = 101, 201
	f.qe.checkNear(time.Now())
	if f.tw.p.X != 101 || f.tw.p.Y != 94.1 {
		t.Fatalf("lifted again while up there: (%.1f %.1f %.1f)", f.tw.p.X, f.tw.p.Y, f.tw.p.Z)
	}

	// died, went home, came back under the tower: lifted again, the mate with them
	down(f.tw.p, 1000, 1000)
	down(mate, 1000, 1000)
	f.qe.checkNear(time.Now())
	down(f.tw.p, 100, 200)
	down(mate, 96, 204)
	f.qe.checkNear(time.Now())
	if !up(f.tw.p) || !up(mate) {
		t.Fatalf("not lifted on coming back: player (%.1f %.1f %.1f), mate (%.1f %.1f %.1f)", f.tw.p.X, f.tw.p.Y, f.tw.p.Z, mate.X, mate.Y, mate.Z)
	}
}
