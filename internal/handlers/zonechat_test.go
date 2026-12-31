package handlers

import (
	"fmt"
	"io"
	"log"
	"math"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/eqoa/server/internal/database"
	"github.com/eqoa/server/internal/entity"
	"github.com/eqoa/server/internal/protocol"
	"github.com/eqoa/server/internal/session"
	"github.com/eqoa/server/internal/shardchat"
)

func zonePacket(text string) line {
	return line{op: protocol.OpcodeColoredChat, text: text, rgb: zoneRGB}
}

// /zone, by each of its spellings, reaches the whole of the speaker's zone and
// a zone's radius over its lines, and answers come back; none past that, in
// another world or on a linked shard.
func TestZoneChatReach(t *testing.T) {
	c, twin := newChatWorld(t), newChatWorld(t)
	linkChatWorlds(t, c, twin)
	// the speaker near the east line of the zone from (4000, 4000) to (6000, 6000)
	s, _ := c.join(1, "Speaker", 5900, 4100, 0)
	corner, _ := c.join(2, "Corner", 4001, 5999, 0) // its own zone, 2,685 away
	over, _ := c.join(3, "Over", 6899, 4100, 0)     // over the line, 999 away
	south, _ := c.join(4, "South", 5900, 3101, 0)   // over another line
	past, _ := c.join(5, "Past", 6901, 4100, 0)     // over the line, 1,001 away
	world, _ := c.join(6, "World", 5900, 4100, 1)
	v, _ := twin.join(1, "Twin", 5900, 4100, 0)
	for _, typed := range []string{"/zone hi all", "/zone   hi all", "/ZONE hi all", "#zone hi all", "/t zone hi all", "/tell Zone hi all"} {
		c.say(s, typed)
		fenceShardChat(t, c.h.shards)
		wantShardLines(t, s, zonePacket("Speaker tells the zone: hi all"))
		wantShardLines(t, corner, zonePacket("Speaker tells the zone: hi all"))
		wantShardLines(t, over, zonePacket("Speaker tells the zone: hi all"))
		wantShardLines(t, south, zonePacket("Speaker tells the zone: hi all"))
		wantShardLines(t, past)
		wantShardLines(t, world)
		wantShardLines(t, v)
	}
	c.say(over, "/zone hello")
	wantShardLines(t, s, zonePacket("Over tells the zone: hello"))
	wantShardLines(t, corner)
	drainAll(s, corner, over, south, past, world, v)
	c.say(s, "/zone")
	wantShardLines(t, corner)
	if got := texts(heard(t, s)); len(got) != 1 || got[0] != zoneUsageLine {
		t.Fatalf("/zone alone: %q", got)
	}
}

// /zone off ignores it for that character alone, over a restart, its shouts
// still heard; it may not talk in it meanwhile; /zone on hears it again.
func TestZoneChatIgnored(t *testing.T) {
	db, _ := newSafeDB(t)
	c := newChatWorld(t)
	c.h.SetZoneClosedStore(db)
	c.h.SetLFGClosedStore(db)
	a, _ := c.join(1, "Speaker", 5000, 5000, 0)
	b, _ := c.join(2, "Closer", 5000, 5000, 0)
	d, _ := c.join(3, "Third", 5000, 5000, 0)
	for _, typed := range []string{"/zone OFF", "/t zone off", "#zone off"} {
		c.say(b, typed)
		if got := texts(heard(t, b)); len(got) != 1 || got[0] != zoneClosedLine {
			t.Fatalf("%s: %q", typed, got)
		}
		drainAll(b)
	}
	wantShardLines(t, d)
	c.h.zone.closed = nil
	c.h.SetZoneClosedStore(db) // as a restart reads it
	c.say(a, "/zone anyone?")
	wantShardLines(t, b)
	wantShardLines(t, d, zonePacket("Speaker tells the zone: anyone?"))
	c.say(a, "/l tank?")
	if !heardText(t, b, "Speaker tells LFG: tank?") {
		t.Fatal("/zone off closed LFG")
	}
	shout0C01(c, a, "still heard")
	if !heardText(t, b, "Speaker shouts: still heard") {
		t.Fatal("/zone off stopped a shout")
	}
	drainAll(a, b, d)
	c.mode(b, ChatModeZone)
	c.say(b, "me")
	c.say(b, "/zone me")
	wantShardLines(t, b, line{op: protocol.OpcodeErrorMessage, text: zoneShutLine}, line{op: protocol.OpcodeErrorMessage, text: zoneShutLine})
	wantShardLines(t, a)
	c.say(b, "/zone on")
	drainAll(b)
	c.say(a, "/zone again")
	wantShardLines(t, b, zonePacket("Speaker tells the zone: again"))
}

// Two players who hear each other do so whichever speaks, at every distance.
func TestZoneChatReadsTheSameBothWays(t *testing.T) {
	a := &entity.Player{X: 5300, Z: 4700}
	for x := float32(-500); x < 9000; x += 130 {
		for z := float32(-500); z < 9000; z += 130 {
			b := &entity.Player{X: x, Z: z}
			if inZoneChat(a, b) != inZoneChat(b, a) {
				t.Fatalf("(%v, %v) hears one way only", x, z)
			}
		}
	}
}

// A player of the name is told, not the zone.
func TestATellToSomeoneNamedZone(t *testing.T) {
	c := newChatWorld(t)
	s, _ := c.join(1, "Speaker", 5000, 5000, 0)
	z, _ := c.join(2, "Zone", 5000, 5000, 0)
	by, _ := c.join(3, "Other", 5000, 5000, 0)
	c.say(s, "/t zone hi")
	if !heardText(t, z, "Speaker tells you: hi") {
		t.Fatal("Zone is not told")
	}
	wantShardLines(t, by)
}

// A shout mute and /ignore stop it, and Slagbreath counts it to three a
// minute, apart from the shouts.
func TestZoneChatLimits(t *testing.T) {
	if !muteStops(database.ChatMuteShout, zoneKind) || !muteStops(database.ChatMuteHard, zoneKind) {
		t.Fatal("a mute lets it by")
	}
	c, clk, gs, ps, by := muteWorld(t)
	c.h.shards = shardchat.New(shardchat.Slagbreath, c.h.receiveShardChat)
	drainAll(gs, ps, by)
	for range 4 {
		c.say(ps, "/zone one")
	}
	if got := heard(t, by); len(got) != 3 {
		t.Fatalf("heard %d of 4, want 3: %+v", len(got), got)
	}
	if !heardText(t, ps, "You can talk to the zone 3 times a minute. Try again in 60 seconds.") {
		t.Fatal("the fourth is not answered")
	}
	shout0C01(c, ps, "a shout")
	if !heardText(t, by, "a shout") {
		t.Fatal("its lines were counted as shouts")
	}
	clk.at = clk.at.Add(time.Minute)
	c.say(ps, "/zone five")
	if !heardText(t, by, "five") {
		t.Fatal("a minute later it is still stopped")
	}
}

// In its mode plain text goes to the zone; a silenced player's does not.
func TestZoneAsTheChatMode(t *testing.T) {
	c, _, gs, ps, by := muteWorld(t)
	drainAll(gs, ps, by)
	name := c.gw.SessionPlayer(ps).Name
	c.mode(ps, ChatModeZone)
	c.say(ps, "anyone here?")
	wantShardLines(t, by, zonePacket(name+" tells the zone: anyone here?"))
	drainAll(gs, ps, by)
	c.h.silenceChar(c.gw.SessionPlayer(ps).CharServerID)
	c.say(ps, "hello?")
	c.say(ps, "/zone hello?")
	wantShardLines(t, by)
}

// An item link in a /zone line reaches a hearer who takes links, on the item's
// name, and one who does not is sent the plain line.
func TestZoneChatCarriesItemLinks(t *testing.T) {
	w := newLinkWorld(t)
	a, _ := w.join(1, "Alice", 5000, 5000, 0)
	b, _ := w.join(2, "Bob", 5100, 5000, 0)
	d, _ := w.join(3, "Carl", 5200, 5000, 0)
	for _, s := range []*session.Session{a, b} {
		if err := w.h.HandleItemLinksAnswer(s, incoming(protocol.OpcodeItemLinksOffer, []byte{1})); err != nil {
			t.Fatal(err)
		}
	}
	w.own(1, w.item("Rusty Sword", 1, 100, 5), 1, 100, 0)
	w.lists(a, 1)
	drainAll(a, b, d)
	const text = "/zone wts Rusty Sword, cheap"
	w.linkSay(a, 0, noTarget, text, linkOn(text, "Rusty Sword", 0, 0))
	spans, lines := linksTo(t, b)
	if len(spans) != 1 || len(lines) != 1 || lines[0] != "Alice tells the zone: wts Rusty Sword, cheap" ||
		lines[0][spans[0].at:spans[0].at+spans[0].n] != "Rusty Sword" {
		t.Fatalf("Bob: %+v %q", spans, lines)
	}
	wantShardLines(t, d, zonePacket("Alice tells the zone: wts Rusty Sword, cheap"))
}

// Lines and places no client should send: nothing panics, nothing empty is
// said, and a speaker nowhere sane still hears itself.
func TestZoneChatOddInput(t *testing.T) {
	c := newChatWorld(t)
	s, p := c.join(1, "Speaker", 5000, 5000, 0)
	b, _ := c.join(2, "Other", 5000, 5000, 0)
	for _, typed := range []string{"/zone \x00\x01\x02", "/zone      ", "#zone", "/t zone", "/t zone  "} {
		c.say(s, typed)
		wantShardLines(t, b)
	}
	c.say(s, "/zone "+strings.Repeat("\u00e9", 900))
	if got := heard(t, b); len(got) != 1 || len([]rune(got[0].text)) > chatLineMost+len("Speaker"+zoneSays) {
		t.Fatalf("a long line: %d heard", len(got))
	}
	nan, inf := float32(math.NaN()), float32(math.Inf(1))
	for _, at := range [][2]float32{{nan, nan}, {inf, -inf}, {-1e30, 1e30}, {-5, -5}, {0, 0}} {
		p.X, p.Z = at[0], at[1]
		drainAll(s, b)
		c.say(s, "/zone hi")
		wantShardLines(t, s, zonePacket("Speaker tells the zone: hi"))
	}
}

// Everyone talks while players come, go and are told of, and the world ticks:
// no deadlock, no panic.
func TestZoneChatUnderLoad(t *testing.T) {
	c := newChatWorld(t)
	var ss []*session.Session
	for i := 1; i <= 40; i++ {
		s, _ := c.join(i, fmt.Sprintf("P%c%c", 'a'+i/26, 'a'+i%26), float32(4000+i*150), 5000, 0)
		ss = append(ss, s)
	}
	stop, done := time.Now().Add(3*time.Second), make(chan struct{})
	var wg sync.WaitGroup
	run := func(f func(i int)) {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := 0; time.Now().Before(stop); i++ {
				f(i)
			}
		}()
	}
	for k := range 6 {
		run(func(i int) {
			body := wide([]string{"/zone hi", "hi", "/t zone hi", "/zone off", "/zone on"}[i%5], 0xFFFFFFFF)
			_ = c.h.HandleSayChat(ss[(i*7+k)%20], incoming(protocol.OpcodeClientSayChat, body))
			_ = c.h.HandleChangeChatMode(ss[(i+k)%20], incoming(protocol.OpcodeChangeChatMode, []byte{byte(i % 8)}))
		})
	}
	run(func(i int) { // the far half leave and come back
		s := ss[20+i%20]
		if p := c.gw.SessionPlayer(s); p != nil {
			rec := &database.CharacterRecord{ServerID: p.CharServerID, CharName: p.Name, X: 5000, Y: 50, Z: 5000}
			c.gw.RemovePlayerBySession(s)
			c.gw.CreatePlayer(s, rec)
		}
	})
	run(func(int) { drainAll(ss...); time.Sleep(time.Millisecond) })
	run(func(int) { c.gw.Tick(time.Now()); time.Sleep(5 * time.Millisecond) })
	go func() { wg.Wait(); close(done) }()
	select {
	case <-done:
	case <-time.After(30 * time.Second):
		t.Fatal("deadlocked")
	}
}

func BenchmarkZoneChat400(b *testing.B) {
	benchChat400(b, "/zone hi")
}

func BenchmarkShoutLike400(b *testing.B) {
	benchChat400(b, "/l hi")
}

func benchChat400(b *testing.B, typed string) {
	log.SetOutput(io.Discard)
	c := newChatWorld(&testing.T{})
	var ss []*session.Session
	for i := 1; i <= 400; i++ {
		s, _ := c.join(i, fmt.Sprintf("P%c%c%c", 'a'+i/676, 'a'+i/26%26, 'a'+i%26), 5000, 5000, 0)
		ss = append(ss, s)
	}
	body := wide(typed, 0xFFFFFFFF)
	for i := 0; b.Loop(); i++ {
		_ = c.h.HandleSayChat(ss[0], incoming(protocol.OpcodeClientSayChat, body))
		if i%50 == 49 {
			b.StopTimer()
			drainAll(ss...)
			b.StartTimer()
		}
	}
}
