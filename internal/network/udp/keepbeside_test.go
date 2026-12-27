package udp

import (
	"net"
	"testing"
	"time"

	"github.com/eqoa/server/internal/entity"
	"github.com/eqoa/server/internal/session"
)

// A restart that keeps the sessions waits for the respawns the last ticks handed on
// (entity/beside.go): Pause says so while one is under way, and once it returns the
// player stands where its respawn put it, nothing left to run into the snapshot.
func TestAPauseWaitsForARespawnUnderWay(t *testing.T) {
	l, sm, _ := keepListener(t)
	w := l.gameWorld
	w.SessionManager = sm
	w.SetWorkBesideTick(true)
	sess := sm.CreateSession(&net.UDPAddr{IP: net.IPv4(198, 51, 100, 9), Port: 6000}, 1, 1, 1, 2, true)
	sess.SetPlayerObjectID(500000001)
	sess.SetCharacterInWorld(true)
	died := time.Now().Add(-entity.PlayerRespawnDelay)
	p := &entity.Player{ServerID: 9001, CharServerID: 42, Name: "Fumble", Level: 1, MaxHP: 49, MaxPower: 10, X: 5, DiedAt: died}
	w.Players[p.ServerID] = p
	sess.SetECSEntity(p)

	began, let := make(chan struct{}), make(chan struct{})
	w.OnPlayerRespawn(func(_ *session.Session, p *entity.Player) {
		close(began)
		<-let
		w.PlaceRisen(p.ServerID, 900, 60, 900, 0, nil)
	})
	w.Tick(time.Now())
	select {
	case <-began:
	case <-time.After(10 * time.Second):
		t.Fatal("the respawn did not begin")
	}
	if err := l.Pause(100 * time.Millisecond); err == nil {
		t.Error("Pause returned with a respawn under way")
	}
	l.Unpause()
	time.AfterFunc(50*time.Millisecond, func() { close(let) })
	if err := l.Pause(10 * time.Second); err != nil {
		t.Fatalf("Pause: %v", err)
	}
	if got, ok := w.PlayerSnapshot(p.ServerID); !ok || got.HP != got.MaxHP || got.X != 900 {
		t.Errorf("after the pause the player has %d/%d HP at %v; want it risen at 900", got.HP, got.MaxHP, got.X)
	}
	l.Unpause()
}
