package udp

import (
	"context"
	"testing"
	"time"
)

// A character's saves at its logout wait for the database beside the tick
// (entity/beside.go): with the game's one connection taken, as hundreds of
// players' handlers take it, the tick that meets the ended session returns and
// so do those after it, each leaving the session to the one end it has; the
// character stands in the world until it is saved, at the place it has by then,
// and then the session and it are gone. The control: with the work beside the
// tick off, as the world stood still until 2026-12-27, the tick waits with it.
func TestALogoutsSavesDoNotHoldTheTick(t *testing.T) {
	for _, beside := range []bool{true, false} {
		r := newLockoutRig(t)
		r.w.SetWorkBesideTick(beside)
		sess := r.login()
		p := r.w.SessionPlayer(sess)
		r.w.UpdatePosition(p.ServerID, 25300, 54, 15700, 1)
		sess.SetPendingTermination(true)

		held, err := r.db.Conn(context.Background())
		if err != nil {
			t.Fatal(err)
		}
		ticked := make(chan struct{})
		go func() {
			defer close(ticked)
			for range 3 {
				r.l.tickAllSessions()
			}
		}()
		returned := false
		select {
		case <-ticked:
			returned = true
		case <-time.After(700 * time.Millisecond):
		}
		if returned != beside {
			t.Errorf("work beside the tick %v: the tick returned with the connection taken: %v", beside, returned)
		}
		if beside {
			if !sess.Ending() || r.sm.GetSession(sess.Key()) == nil || !r.w.IsLivePlayer(p) {
				t.Errorf("the character left before its saves: ending %v, in the world %v", sess.Ending(), r.w.IsLivePlayer(p))
			}
			r.w.UpdatePosition(p.ServerID, 25400, 54, 15800, 1) // moved while it waits
		}
		held.Close()
		<-ticked
		if !r.w.WaitBesideTick(10 * time.Second) {
			t.Fatal("the logout did not end")
		}
		if r.sm.GetSession(sess.Key()) != nil || r.w.IsLivePlayer(p) || r.w.PlayerCount() != 0 {
			t.Errorf("work beside the tick %v: the session or its character is still there", beside)
		}
		rec, err := r.store.GetByServerID(r.rec.ServerID)
		if err != nil {
			t.Fatal(err)
		}
		want := float32(25300)
		if beside {
			want = 25400
		}
		if rec.X != want {
			t.Errorf("work beside the tick %v: saved at x %v, want %v", beside, rec.X, want)
		}
		if sess.BeginEnding() {
			t.Error("the ended session began to end again")
		}
	}
}

// A character that comes back while its old session's end waits for the database
// plays on: the old end neither writes the old place over it nor takes it away.
func TestALoginWhileTheLogoutWaitsPlaysOn(t *testing.T) {
	r := newLockoutRig(t)
	r.w.SetWorkBesideTick(true)
	first := r.login()
	old := r.w.SessionPlayer(first)
	r.w.UpdatePosition(old.ServerID, 25300, 54, 15700, 1)
	began, let := make(chan struct{}), make(chan struct{})
	r.w.LogoutBeside(func() { close(began); <-let }) // the lane's work before it: another's logout
	<-began
	first.SetPendingTermination(true)
	r.l.tickAllSessions()
	second := r.login()
	p := r.w.SessionPlayer(second)
	r.w.UpdatePosition(p.ServerID, 25500, 54, 15900, 1)
	close(let)
	if !r.w.WaitBesideTick(10 * time.Second) {
		t.Fatal("the logout did not end")
	}
	if !r.w.IsLivePlayer(p) || r.w.SessionPlayer(second) != p || r.sm.GetSession(second.Key()) == nil {
		t.Fatal("the old session's end took the new one's character")
	}
	if r.sm.GetSession(first.Key()) != nil {
		t.Error("the old session is still there")
	}
	if got, _ := r.w.PlayerSnapshot(p.ServerID); got.X != 25500 {
		t.Errorf("the character stands at x %v, want 25500", got.X)
	}
}
