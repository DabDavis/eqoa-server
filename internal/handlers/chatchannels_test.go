package handlers

import (
	"fmt"
	"sync"
	"testing"
	"time"

	"github.com/eqoa/server/internal/session"
	"github.com/eqoa/server/internal/shardchat"
)

// wideRoutes is every way a player's line reaches more than those near it, by
// channel: a shout, LFG and Zone, each typed as the Rust client and a PS2 do,
// and in its own chat mode.
var wideRoutes = []struct {
	channel, route string
	send           func(c *chatWorld, s *session.Session, text string)
}{
	{"shout", "0x0C01", shout0C01},
	{"shout", "mode", inMode(ChatModeShout)},
	{"lfg", "/l", byWord("/l ")},
	{"lfg", "#l", byWord("#l ")},
	{"lfg", "/t l", byWord("/t l ")},
	{"lfg", "mode", inMode(ChatModeLFG)},
	{"zone", "/zone", byWord("/zone ")},
	{"zone", "#zone", byWord("#zone ")},
	{"zone", "/t zone", byWord("/t zone ")},
	{"zone", "mode", inMode(ChatModeZone)},
}

func byWord(word string) func(*chatWorld, *session.Session, string) {
	return func(c *chatWorld, s *session.Session, text string) { c.say(s, word+text) }
}

func inMode(mode byte) func(*chatWorld, *session.Session, string) {
	return func(c *chatWorld, s *session.Session, text string) {
		c.mode(s, mode)
		c.say(s, text)
		c.mode(s, 0)
	}
}

// Each GM mute stops a shout, LFG and Zone by every way in, tells the speaker,
// ends at its time, and is lifted by 0 and by #unmute.
func TestEveryMuteStopsEveryWideChannel(t *testing.T) {
	for _, cmd := range []string{"#mute", "#hardmute", "#muteall"} {
		for _, r := range wideRoutes {
			t.Run(cmd+" "+r.channel+" "+r.route, func(t *testing.T) {
				c, clk, gs, ps, by := muteWorld(t)
				hears := func(when string, want bool) {
					t.Helper()
					drainAll(gs, ps, by)
					r.send(c, ps, when)
					if got := heardText(t, by, when); got != want {
						t.Fatalf("%s: heard %v, want %v", when, got, want)
					}
					if told := heardText(t, ps, "You are muted from "); told == want {
						t.Fatalf("%s: told of a mute %v", when, told)
					}
				}
				hears("before", true)
				c.say(gs, cmd+" Player 1h")
				hears("muted", false)
				clk.at = clk.at.Add(59 * time.Minute)
				hears("still", false)
				clk.at = clk.at.Add(2 * time.Minute)
				hears("ended", true)
				c.say(gs, cmd+" Player 1h")
				c.say(gs, cmd+" Player 0")
				hears("zeroed", true)
				c.say(gs, cmd+" Player 1h")
				c.say(gs, "#unmute Player")
				hears("unmuted", true)
			})
		}
	}
}

// Slagbreath's limit holds each channel by every way in, all ways of one
// together and each channel apart; a line a mute stops costs nothing, nor does
// an empty one.
func TestTheLimitHoldsEveryWideChannel(t *testing.T) {
	for _, r := range wideRoutes {
		t.Run(r.channel+" "+r.route, func(t *testing.T) {
			c, clk, gs, ps, by := muteWorld(t)
			c.h.shards = shardchat.New(shardchat.Slagbreath, c.h.receiveShardChat)
			burst := func(when string, want int) {
				t.Helper()
				drainAll(gs, ps, by)
				for range 5 {
					r.send(c, ps, when)
				}
				if got := len(heard(t, by)); got != want {
					t.Fatalf("%s: %d of 5 heard, want %d", when, got, want)
				}
			}
			c.say(gs, "#mute Player 1h")
			burst("muted", 0)
			c.say(gs, "#unmute Player")
			for range 5 {
				r.send(c, ps, " ")
			}
			burst("fresh", 3)
			for _, o := range wideRoutes { // the channel's other ways are spent too, the other channels are not
				drainAll(gs, ps, by)
				o.send(c, ps, "other way")
				if got := heardText(t, by, "other way"); o.channel == r.channel && got {
					t.Fatalf("%s %s: heard past the limit", o.channel, o.route)
				}
			}
			clk.at = clk.at.Add(20 * time.Second)
			burst("one back", 1)
			clk.at = clk.at.Add(time.Minute)
			burst("all back", 3)
		})
	}
}

// An account's characters share its limit, and lines sent at once get no more.
func TestTheLimitIsTheAccounts(t *testing.T) {
	c, _, gs, ps, by := muteWorld(t)
	c.h.shards = shardchat.New(shardchat.Slagbreath, c.h.receiveShardChat)
	alt, _ := c.join(4, "Alt", 25030, 15030, 0)
	alt.SetAccountID(2)
	drainAll(gs, ps, by, alt)
	for i := range 3 {
		shout0C01(c, []*session.Session{ps, alt}[i%2], fmt.Sprint("line", i))
	}
	shout0C01(c, alt, "past")
	shout0C01(c, ps, "past")
	if got := heard(t, by); len(got) != 3 {
		t.Fatalf("%d heard of the account's 5, want 3", len(got))
	}

	var l shoutLimits
	var wg sync.WaitGroup
	var mu sync.Mutex
	passed, now := 0, time.Now()
	for range 200 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if l.take(7, now) <= 0 {
				mu.Lock()
				passed++
				mu.Unlock()
			}
		}()
	}
	wg.Wait()
	if passed != 3 {
		t.Fatalf("%d of 200 at once passed, want 3", passed)
	}
}
