package handlers

import (
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/eqoa/server/internal/database"
	"github.com/eqoa/server/internal/session"
)

func newPlayTimeTest(t *testing.T) (*chatWorld, *database.SQLiteDB, *PlayTime, *time.Time) {
	t.Helper()
	db, _ := newSafeDB(t)
	c := newChatWorld(t)
	pt := NewPlayTime(db, c.gw)
	now := time.Unix(1_800_000_000, 0)
	pt.now = func() time.Time { return now }
	c.gw.OnPlayerLeaving(pt.Left)
	playTime.Store(pt)
	t.Cleanup(func() { playTime.Store(nil) })
	return c, db, pt, &now
}

// /played, #played and a PS2's "/t played" tell the player alone its whole
// time, the minutes not yet written with it; "/t played hello" is a tell, and
// /help and "/pla ?" name it.
func TestPlayedCommand(t *testing.T) {
	c, db, _, now := newPlayTimeTest(t)
	s, p := c.join(5, "Plain", 100, 100, 0)
	other, _ := c.join(6, "Near", 101, 100, 0)
	if err := db.AddPlayTime(map[uint32]int64{p.CharServerID: 2*86400 + 3600}); err != nil {
		t.Fatal(err)
	}
	playTimeEntered(p)
	*now = now.Add(5*time.Minute + 20*time.Second)
	for _, word := range []string{"/played", "#played", "/t played", "/Played "} {
		c.say(s, word)
		if got := texts(heard(t, s)); len(got) != 1 || got[0] != "Time played: 2 days, 1 hour, 5 minutes." {
			t.Fatalf("%s: told %q", word, got)
		}
		if got := heard(t, other); len(got) != 0 {
			t.Fatalf("%s reached another player: %q", word, texts(got))
		}
		s.Queue().GetPending()
	}
	c.say(s, "/t played hello there")
	if got := texts(heard(t, s)); len(got) != 1 || got[0] != "played is not connected." {
		t.Fatalf("a tell read as /played: %q", got)
	}
	s.Queue().GetPending()
	// a character older than the count is told when it began
	if _, err := db.Exec(`UPDATE charplaytime SET since = 1798243200`); err != nil {
		t.Fatal(err)
	}
	c.say(s, "/played")
	if got := texts(heard(t, s)); len(got) != 2 || got[1] != "Counted since December 26, 2026. Time before that may be missing." {
		t.Fatalf("an older character: told %q", got)
	}
	if !strings.Contains(strings.Join(commandsBeginning("/pla", false), "\n"), "/played") {
		t.Error("/pla ? does not find /played")
	}
}

type failingPlayTime struct {
	playTimeStore
	fail bool
}

func (f *failingPlayTime) AddPlayTime(s map[uint32]int64) error {
	if f.fail {
		return errors.New("locked")
	}
	return f.playTimeStore.AddPlayTime(s)
}

// The count: written by the tick, the save and the leaving, no second twice or
// lost, a failed write's kept for the next; a takeover goes on with it, time
// out of the world is none, and a character with no count gets one at the tick.
func TestPlayTimeCounts(t *testing.T) {
	c, db, pt, now := newPlayTimeTest(t)
	fs := &failingPlayTime{playTimeStore: db}
	pt.store = fs
	s, p := c.join(5, "Plain", 100, 100, 0)
	id := p.CharServerID
	wrote := func(want int64) {
		t.Helper()
		if got, _, err := db.PlayTime(id); err != nil || got != want {
			t.Fatalf("%d seconds written (%v), want %d", got, err, want)
		}
	}
	playTimeEntered(p)
	*now = now.Add(60*time.Second + 600*time.Millisecond)
	pt.Tick()
	wrote(60)
	*now = now.Add(600 * time.Millisecond) // the two parts of a second make one
	FlushPlayTime()
	wrote(61)
	fs.fail = true
	*now = now.Add(time.Minute)
	pt.Tick()
	wrote(61)
	if got, _, _ := pt.Of(id); got != 121 {
		t.Fatalf("%d seconds after a failed write, want 121", got)
	}
	fs.fail = false
	playTimeEntered(p) // a takeover
	*now = now.Add(9 * time.Second)
	c.gw.RemovePlayerBySession(s)
	wrote(130)
	*now = now.Add(time.Hour) // out of the world
	pt.Tick()
	wrote(130)
	c.join(5, "Plain", 100, 100, 0) // in with no count begun
	pt.Tick()
	*now = now.Add(30 * time.Second)
	pt.Tick()
	wrote(160)
}

func TestPlayedWords(t *testing.T) {
	for secs, want := range map[int64]string{0: "less than a minute", 59: "less than a minute", 60: "1 minute",
		3600: "1 hour, 0 minutes", 7325: "2 hours, 2 minutes", 86400: "1 day, 0 hours, 0 minutes",
		90061: "1 day, 1 hour, 1 minute", 400 * 86400: "400 days, 0 hours, 0 minutes"} {
		if got := playedWords(secs); got != want {
			t.Errorf("%d: %q, want %q", secs, got, want)
		}
	}
}

// A character that leaves while the tick is looking at the World is not counted
// again afterwards: its time out of the world would be written as played.
func TestPlayTimeLeftDuringTick(t *testing.T) {
	c, _, pt, _ := newPlayTimeTest(t)
	for round := 0; round < 40; round++ {
		var in []*session.Session
		for i := 0; i < 100; i++ {
			s, p := c.join(100+i, "Plain", 100, 100, 0)
			playTimeEntered(p)
			in = append(in, s)
		}
		done := make(chan struct{})
		go func() {
			defer close(done)
			for i := 0; i < 4; i++ {
				pt.Tick()
			}
		}()
		for _, s := range in {
			c.gw.RemovePlayerBySession(s)
		}
		<-done
		pt.mu.Lock()
		n := len(pt.from)
		pt.mu.Unlock()
		if n != 0 {
			t.Fatalf("round %d: %d characters gone from the world are still counted", round, n)
		}
	}
}
