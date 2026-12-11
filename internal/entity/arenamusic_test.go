package entity

import (
	"encoding/binary"
	"fmt"
	"net"
	"slices"
	"testing"
	"time"

	"github.com/eqoa/server/internal/cutscene"
	"github.com/eqoa/server/internal/protocol"
	"github.com/eqoa/server/internal/session"
)

// arenaTracks is every arena music message queued for s, in order: the world and track of each ("" a stop).
func arenaTracks(t *testing.T, s *session.Session) []string {
	t.Helper()
	var out []string
	for _, m := range s.Queue().PeekPending() {
		d := m.Data()
		if len(d) < 3 || protocol.GameOpcode(binary.LittleEndian.Uint16(d)) != protocol.OpcodeCutscene || d[2] != arenaMusicKind {
			continue
		}
		if len(d) < 13 || binary.LittleEndian.Uint32(d[3:]) == 0 || binary.LittleEndian.Uint32(d[7:]) == 0 || int(d[12]) != len(d)-13 {
			t.Fatalf("malformed arena music message % x", d)
		}
		out = append(out, fmt.Sprintf("%d:%s", d[11], d[13:]))
	}
	return out
}

func musicTick(w *World) {
	w.mu.Lock()
	w.arenaMusicLocked()
	w.mu.Unlock()
}

func TestArenaMusicStartsWithEachIntroAndStopsWithTheKing(t *testing.T) {
	r := newDungeons(t, 3)
	w := r.w
	d := namedKingRecipe(t)
	d.Music = "xmasboss"
	d.Intro = &cutscene.Scene{Version: 1, Title: "The Named King", TitleAt: 400, Frames: []cutscene.Frame{
		{Eye: cutscene.Point{8916, 60, 4124}, Look: cutscene.Point{8916, 55, 4090}},
		{At: 1000, Eye: cutscene.Point{8916, 60, 4100}, Look: cutscene.Point{8916, 57, 4028}},
	}}
	w.SetDungeons(true, 20, []DungeonDef{d}, DungeonSettings{})
	w.dungeons.clock = func() time.Time { return r.now }
	t.Cleanup(func() { SetInstancedWorld(20, false); dungeonWorlds[20].Store(false) })
	r.group(r.ps[0], r.ps[1], r.ps[2])
	r.ss[0].AcceptCutscenes()
	r.ss[1].AcceptCutscenes()
	for _, s := range r.ss {
		s.SetServerWorlds([]uint8{20})
		if why, ok := w.DungeonEnterVia(s, d.Key, d.Via, r.now); !ok {
			t.Fatal(why)
		}
	}
	r.land()
	for _, s := range r.ss {
		w.ArmDungeonIntro(s)
	}
	in := w.dungeons.insts[r.ps[0].Instance]
	if in == nil || r.ps[1].Instance != in.id || r.ps[2].Instance != in.id || len(in.intro.Viewers) != 2 {
		t.Fatal("the party should share one instance and both capable clients view its intro")
	}
	musicTick(w)
	for i, s := range r.ss {
		if got := arenaTracks(t, s); len(got) != 0 {
			t.Fatalf("player %d heard %v before the intro started", i, got)
		}
	}
	a := in.intro.Viewers[r.ps[0].CharServerID]
	w.DungeonIntroReply(r.ss[0], 2, in.id, a.Ticket, r.now)
	if got := arenaTracks(t, r.ss[0]); !slices.Equal(got, []string{"20:xmasboss"}) {
		t.Fatalf("the first viewer heard %v at the intro start, want the track once", got)
	}
	var cues []byte
	for _, m := range r.ss[0].Queue().PeekPending() {
		d := m.Data()
		if len(d) >= 3 && protocol.GameOpcode(binary.LittleEndian.Uint16(d)) == protocol.OpcodeCutscene {
			cues = append(cues, d[2])
		}
	}
	if !slices.Equal(cues, []byte{arenaMusicPreloadKind, 1, arenaMusicKind, 3}) {
		t.Fatalf("cutscene messages were queued in order %v, want preload, arm, track, start", cues)
	}
	musicTick(w)
	if got := arenaTracks(t, r.ss[1]); len(got) != 0 {
		t.Fatalf("a player still loading heard %v", got)
	}
	b := in.intro.Viewers[r.ps[1].CharServerID]
	w.DungeonIntroReply(r.ss[1], 2, in.id, b.Ticket, r.now)
	if got := arenaTracks(t, r.ss[1]); !slices.Equal(got, []string{"20:xmasboss"}) {
		t.Fatalf("the second viewer heard %v at the intro start", got)
	}
	w.DungeonIntroReply(r.ss[0], 4, in.id, a.Ticket, r.now.Add(time.Millisecond))
	w.DungeonIntroReply(r.ss[1], 4, in.id, b.Ticket, r.now.Add(time.Second))
	musicTick(w)
	for i := range 2 {
		if got := arenaTracks(t, r.ss[i]); !slices.Equal(got, []string{"20:xmasboss"}) {
			t.Fatalf("player %d's track changed when the intro ended: %v", i, got)
		}
	}
	w.mu.Lock()
	king := w.NPCs[in.icetomb.boss]
	king.HP = 0
	w.killNPC(king)
	w.stepIcetombLocked(in, r.now)
	w.mu.Unlock()
	musicTick(w)
	musicTick(w)
	for i := range 2 {
		if got := arenaTracks(t, r.ss[i]); !slices.Equal(got, []string{"20:xmasboss", "20:"}) {
			t.Fatalf("player %d heard %v after the King died, want one stop", i, got)
		}
	}
	if got := arenaTracks(t, r.ss[2]); len(got) != 0 {
		t.Fatalf("a client without the intros was sent %v", got)
	}
}

// A player who has seen the intro hears the track at once on coming back, a new connection (a reconnect) is sent it
// again, and leaving the instance stops it; another party's instance is its own.
func TestArenaMusicFollowsReentryReconnectAndLeaving(t *testing.T) {
	r := newDungeons(t, 2)
	w := r.w
	d := namedKingRecipe(t)
	d.Music = "xmasboss"
	w.SetDungeons(true, 20, []DungeonDef{d}, DungeonSettings{})
	t.Cleanup(func() { SetInstancedWorld(20, false); dungeonWorlds[20].Store(false) })
	for _, s := range r.ss {
		s.AcceptCutscenes()
		s.SetServerWorlds([]uint8{20})
		if why, ok := w.DungeonEnterVia(s, d.Key, d.Via, r.now); !ok {
			t.Fatal(why)
		}
	}
	r.land()
	musicTick(w) // no intro configured: straight to the music
	p, q := r.ps[0], r.ps[1]
	if p.Instance == q.Instance {
		t.Fatal("two parties share an instance")
	}
	for i, s := range r.ss {
		if got := arenaTracks(t, s); !slices.Equal(got, []string{"20:xmasboss"}) {
			t.Fatalf("player %d heard %v", i, got)
		}
	}
	mgr := w.SessionManager
	fresh := mgr.CreateSession(&net.UDPAddr{IP: net.IPv4(10, 3, 9, 1), Port: 7399}, 399, 399, 1, 2, true)
	fresh.SetECSEntity(p)
	fresh.SetCharacterInWorld(true)
	fresh.AcceptCutscenes()
	r.ss[0].SetCharacterInWorld(false)
	musicTick(w)
	if got := arenaTracks(t, fresh); !slices.Equal(got, []string{"20:xmasboss"}) {
		t.Fatalf("a reconnect heard %v", got)
	}
	w.mu.Lock()
	inst := q.Instance
	q.Instance, q.World, q.X, q.Z = 0, 0, 5000, 5000
	w.mu.Unlock()
	musicTick(w)
	if got := arenaTracks(t, r.ss[1]); !slices.Equal(got, []string{"20:xmasboss", "20:"}) {
		t.Fatalf("leaving the instance heard %v, want a stop", got)
	}
	if got := arenaTracks(t, fresh); len(got) != 1 {
		t.Fatalf("another party's leaving reached this one: %v", got)
	}
	w.mu.Lock()
	q.Instance, q.World = inst, 20
	w.mu.Unlock()
	musicTick(w)
	if got := arenaTracks(t, r.ss[1]); !slices.Equal(got, []string{"20:xmasboss", "20:", "20:xmasboss"}) {
		t.Fatalf("coming back heard %v, want the track again", got)
	}
}

func TestArenaMusicNames(t *testing.T) {
	for name, ok := range map[string]bool{"xmasboss": true, "ice_king-2": true, "": false, "XmasBoss": false,
		"a b": false, "../x": false, "abcdefghijklmnopqrstuvwxyz0123456": false} {
		if ValidArenaMusic(name) != ok {
			t.Errorf("ValidArenaMusic(%q) = %v", name, !ok)
		}
	}
}
