package entity

import (
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/eqoa/server/internal/database"
	"github.com/eqoa/server/internal/session"
)

// besideFixture is a dead player whose respawns run beside the tick, its hook the
// handlers' in small: it waits to be let go, then places the player at (900, 60, 900).
type besideFixture struct {
	*deathFixture
	began chan struct{} // the hook has begun
	let   chan struct{} // closed: the hook goes on
	ok    chan bool     // what PlaceRisen said
}

func newBesideFixture(t *testing.T) *besideFixture {
	f := &besideFixture{deathFixture: newDeathFixture(t), began: make(chan struct{}, 8), let: make(chan struct{}), ok: make(chan bool, 8)}
	f.w.SetWorkBesideTick(true)
	f.w.OnPlayerRespawn(func(sess *session.Session, p *Player) {
		f.began <- struct{}{}
		<-f.let
		_, _, ok := f.w.PlaceRisen(p.ServerID, 900, 60, 900, p.World, nil)
		f.ok <- ok
	})
	f.kill(t)
	return f
}

// player is the player as the lock shows it.
func (f *besideFixture) player(t *testing.T) Player {
	t.Helper()
	p, ok := f.w.PlayerSnapshot(f.p.ServerID)
	if !ok {
		t.Fatal("the player is not in the world")
	}
	return p
}

func (f *besideFixture) wait(t *testing.T) {
	t.Helper()
	if !f.w.WaitBesideTick(10 * time.Second) {
		t.Fatal("the work beside the tick did not end")
	}
}

// The tick does not wait for a respawn's work: it goes on while the hook is at it, and
// the player lies dead where it fell, due once however many ticks pass, until the hook
// has its place. There it rises whole, in one go: never alive where it died.
func TestARespawnDoesNotHoldTheTick(t *testing.T) {
	f := newBesideFixture(t)
	due := f.t0.Add(PlayerRespawnDelay)
	fell := f.player(t)
	for i := range 5 {
		done := make(chan struct{})
		go func() { f.w.Tick(due.Add(time.Duration(i) * 100 * time.Millisecond)); close(done) }()
		select {
		case <-done:
		case <-time.After(10 * time.Second):
			t.Fatal("the tick waited for the respawn hook")
		}
	}
	<-f.began
	if p := f.player(t); p.HP != 0 || !p.respawnPending() || p.X != fell.X || p.Z != fell.Z {
		t.Fatalf("while its hook works the player has %d HP at (%v, %v), dead %v; want it dead at (%v, %v)",
			p.HP, p.X, p.Z, p.respawnPending(), fell.X, fell.Z)
	}
	if f.w.WaitBesideTick(20 * time.Millisecond) {
		t.Error("the lanes say they are done with a respawn under way")
	}
	close(f.let)
	f.wait(t)
	if !<-f.ok {
		t.Fatal("the hook could not place the player")
	}
	p := f.player(t)
	if p.HP != p.MaxHPNow() || p.Power != p.MaxPowerNow() || p.respawnPending() || p.X != 900 || p.Z != 900 {
		t.Errorf("placed with %d/%d HP, %d/%d power at (%v, %v), dead %v; want it whole at (900, 900)",
			p.HP, p.MaxHPNow(), p.Power, p.MaxPowerNow(), p.X, p.Z, p.respawnPending())
	}
	f.w.Tick(due.Add(time.Second))
	f.wait(t)
	if len(f.began) != 0 {
		t.Error("one death respawned twice")
	}
}

// A rez's Yes while the respawn waits takes the player: the respawn's hook then places
// nothing, and the player stays where the rez put it.
func TestARezBeatsAWaitingRespawn(t *testing.T) {
	f := newBesideFixture(t)
	f.w.Tick(f.t0.Add(PlayerRespawnDelay))
	<-f.began
	f.w.mu.Lock()
	f.w.endDeathLocked(f.p) // as TakeRezReturn does
	f.p.setRezVitals()
	hp := f.p.HP
	f.w.mu.Unlock()
	at := f.player(t)
	close(f.let)
	f.wait(t)
	if <-f.ok {
		t.Error("the respawn placed a player a rez had brought back")
	}
	if p := f.player(t); p.HP != hp || p.X != at.X || p.Z != at.Z || !p.rising.IsZero() {
		t.Errorf("after the rez: %d HP at (%v, %v), want %d where the rez left it (%v, %v)", p.HP, p.X, p.Z, hp, at.X, at.Z)
	}

	// and one that comes before the hook has begun is no respawn at all
	g := newBesideFixture(t)
	close(g.let)
	g.w.beside.hand(besideRespawns, false, func() { // the lane is busy while the rez comes
		g.w.mu.Lock()
		defer g.w.mu.Unlock()
		for g.p.rising.IsZero() {
			g.w.mu.Unlock()
			time.Sleep(time.Millisecond)
			g.w.mu.Lock()
		}
		g.w.endDeathLocked(g.p)
		g.p.setRezVitals()
	})
	g.w.Tick(g.t0.Add(PlayerRespawnDelay))
	g.wait(t)
	if len(g.began) != 0 {
		t.Error("the hook ran for a player already brought back")
	}
}

// A respawn the hook does not place (no home, a world that is locked), one with no hook
// and one with no client: the player rises where it lies, as it does on the tick.
func TestAnUnplacedRespawnRisesWhereItLies(t *testing.T) {
	for _, c := range []struct {
		name string
		hook RespawnFunc
		sess bool
	}{
		{"the hook places nothing", func(*session.Session, *Player) {}, true},
		{"no hook", nil, true},
		{"no client", func(*session.Session, *Player) { t.Error("the hook ran with no client") }, false},
	} {
		t.Run(c.name, func(t *testing.T) {
			f := newDeathFixture(t)
			f.w.SetWorkBesideTick(true)
			f.w.OnPlayerRespawn(c.hook)
			f.kill(t)
			if !c.sess {
				f.w.SessionManager = nil
			}
			x, z := f.p.X, f.p.Z
			f.w.Tick(f.t0.Add(PlayerRespawnDelay))
			if !f.w.WaitBesideTick(10 * time.Second) {
				t.Fatal("the respawn did not end")
			}
			if p, _ := f.w.PlayerSnapshot(f.p.ServerID); p.HP != p.MaxHPNow() || p.respawnPending() || p.X != x || p.Z != z {
				t.Errorf("%d/%d HP at (%v, %v), dead %v; want it whole at (%v, %v)", p.HP, p.MaxHPNow(), p.X, p.Z, p.respawnPending(), x, z)
			}
		})
	}
}

// Something else that moves a dead player while its respawn waits (a GM) leaves it dead:
// only the respawn's own hook ends a death, with the dump that ends it on the client.
func TestMovingAWaitingPlayerDoesNotRaiseIt(t *testing.T) {
	f := newBesideFixture(t)
	f.w.Tick(f.t0.Add(PlayerRespawnDelay))
	<-f.began
	if _, _, ok := f.w.PlaceRespawn(f.p.ServerID, 100, 60, 100, f.p.World); !ok {
		t.Fatal("the player could not be moved")
	}
	if p := f.player(t); p.HP != 0 || !p.respawnPending() {
		t.Errorf("a move gave a waiting player %d HP, dead %v; want it still dead", p.HP, p.respawnPending())
	}
	close(f.let)
	f.wait(t)
	if p := f.player(t); !<-f.ok || p.HP == 0 || p.X != 900 {
		t.Errorf("after its hook: %d HP at %v; want it risen at 900", p.HP, p.X)
	}
}

// The saves run beside the tick too, all of them and in order, and one that is slow
// leaves one run waiting behind it, not one a tick.
func TestSavesDoNotHoldTheTick(t *testing.T) {
	w := NewWorld()
	w.SetWorkBesideTick(true)
	began, let := make(chan struct{}, 64), make(chan struct{})
	var wrote []string
	w.OnBestiary(func(notes []database.BestiaryNote) {
		began <- struct{}{}
		<-let
		for _, n := range notes {
			wrote = append(wrote, n.Kind)
		}
	})
	now := time.Now()
	note := func(kind string) {
		w.mu.Lock()
		w.queueBestiaryLocked(database.BestiaryNote{ServerID: 1, Kind: kind, At: now})
		w.mu.Unlock()
	}
	note("a")
	w.Tick(now)
	<-began
	for i := range 20 {
		note(string(rune('b' + i)))
		w.Tick(now.Add(time.Duration(i+1) * 100 * time.Millisecond))
	}
	w.beside.mu.Lock()
	waiting := len(w.beside.lanes[besideSaves].jobs)
	w.beside.mu.Unlock()
	if waiting != 1 {
		t.Errorf("%d runs wait behind the slow save, want 1", waiting)
	}
	close(let)
	if !w.WaitBesideTick(10 * time.Second) {
		t.Fatal("the saves did not end")
	}
	if got := strings.Join(wrote, ""); got != "abcdefghijklmnopqrstu" {
		t.Errorf("wrote %q, want every note in order", got)
	}
}

// The corpses' hooks take the loot's lock, which a corpse's opening may keep for as long as
// the database takes: the tick does not wait for them, and they hear every corpse in order,
// the ones left to lie before the ones gone.
func TestCorpsesDoNotHoldTheTick(t *testing.T) {
	for _, beside := range []bool{true, false} {
		w := NewWorld()
		w.SetWorkBesideTick(beside)
		began, let := make(chan struct{}, 64), make(chan struct{})
		var heard []EntityID // the lane's alone, read once it is done
		w.OnCorpseLeft(func(left []CorpseLeft) {
			began <- struct{}{}
			<-let
			for _, l := range left {
				heard = append(heard, l.From)
			}
		})
		w.OnCorpseGone(func(ids []EntityID) { heard = append(heard, ids...) })
		if !beside {
			close(let) // in the tick: it is told all before the tick ends
		}
		now := time.Now()
		for i := range 5 {
			w.mu.Lock()
			w.corpsesLeft = append(w.corpsesLeft, CorpseLeft{From: EntityID(10*i + 1), To: EntityID(10*i + 5)})
			w.dungeons.raidCorpses = append(w.dungeons.raidCorpses, EntityID(10*i+2), EntityID(10*i+3))
			w.mu.Unlock()
			w.Tick(now.Add(time.Duration(i) * 100 * time.Millisecond))
			if n := len(began); !beside && n != i+1 {
				t.Fatalf("in the tick: %d told after %d ticks", n, i+1)
			}
		}
		if beside {
			<-began // the lane is at the first, all five ticks done
			w.beside.mu.Lock()
			waiting := len(w.beside.lanes[besideCorpses].jobs)
			w.beside.mu.Unlock()
			if waiting != 4 {
				t.Errorf("%d turns' corpses wait behind the first, want 4", waiting)
			}
			close(let)
			if !w.WaitBesideTick(10 * time.Second) {
				t.Fatal("the corpses were not told")
			}
		}
		want := []EntityID{1, 2, 3, 11, 12, 13, 21, 22, 23, 31, 32, 33, 41, 42, 43}
		if !slices.Equal(heard, want) {
			t.Errorf("beside %v: heard %v, want %v", beside, heard, want)
		}
	}
}

// The minute line tells what the lanes did, once.
func TestTheMinuteLineTellsTheWorkBesideTheTick(t *testing.T) {
	w := NewWorld()
	if got := w.beside.report(); got != "" {
		t.Errorf("a report of no work: %q", got)
	}
	w.beside.hand(besideRespawns, false, func() { time.Sleep(5 * time.Millisecond) })
	w.beside.hand(besideRespawns, false, func() {})
	if !w.WaitBesideTick(10 * time.Second) {
		t.Fatal("the jobs did not end")
	}
	if got := w.beside.report(); !strings.Contains(got, "2 respawns ") || strings.Contains(got, "saves") {
		t.Errorf("the report is %q, want the two respawns", got)
	}
	if got := w.beside.report(); got != "" {
		t.Errorf("the next report tells them again: %q", got)
	}
}
