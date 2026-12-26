package handlers

import (
	"fmt"
	"log"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/eqoa/server/internal/entity"
	"github.com/eqoa/server/internal/session"
)

// playtime.go — /played, a character's whole time in the world, everyone's
// (Jibrish, 2026-12-25). The time is table charplaytime's
// (database/charplaytime.go), counted from a character's entry (a login, a
// takeover, a keep restart's resume) to its leaving, time away from the
// keyboard with it. It is written once a minute, as a character leaves and at
// SaveAll, so a crash loses a minute at most.
//
// Its spellings: "/played" and "#played" (chat.go, before the GMs' commands),
// and a PS2's "/t played"; "/t played" with a body is a tell.
const playedWord = "played"

const playedFailLine = "Your time played could not be read just now: try again."

// playTimeTick is how often the time of everyone in the world is written.
const playTimeTick = time.Minute

// playTimeStore is where the time is kept (database.SQLiteDB).
type playTimeStore interface {
	AddPlayTime(secs map[uint32]int64) error
	PlayTime(serverID uint32) (seconds, since int64, err error)
}

// PlayTime counts the characters' time in the world.
type PlayTime struct {
	store playTimeStore
	gw    *entity.World
	now   func() time.Time

	// mu is held over the writes too, so a count read is never between a
	// mark moved and its seconds written. The World is read under it in
	// countPresent alone, and never calls here with its own lock held.
	mu sync.Mutex
	// from is up to when each character in the world is written, by server id
	from map[uint32]time.Time
}

var playTime atomic.Pointer[PlayTime]

// NewPlayTime makes the count over store; Start sets it running.
func NewPlayTime(store playTimeStore, gw *entity.World) *PlayTime {
	return &PlayTime{store: store, gw: gw, now: time.Now, from: map[uint32]time.Time{}}
}

// Start makes this the running count, written each playTimeTick.
func (t *PlayTime) Start() {
	t.gw.OnPlayerLeaving(t.Left)
	playTime.Store(t)
	go func() {
		for range time.Tick(playTimeTick) {
			t.Tick()
		}
	}()
}

// playTimeEntered begins the running count of a player entering the world.
func playTimeEntered(p *entity.Player) {
	if t := playTime.Load(); t != nil && p != nil {
		t.Entered(p.CharServerID)
	}
}

// FlushPlayTime writes the running count up to now: SaveAll's, before a
// restart or a shutdown.
func FlushPlayTime() {
	if t := playTime.Load(); t != nil {
		t.Flush()
	}
}

// Entered begins a character's count, or lets one that runs go on (a takeover).
func (t *PlayTime) Entered(id uint32) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.enteredLocked(id)
}

func (t *PlayTime) enteredLocked(id uint32) {
	if _, ok := t.from[id]; !ok && id != 0 {
		t.from[id] = t.now()
	}
}

// Left writes the last of a character's time as it leaves (OnPlayerLeaving).
func (t *PlayTime) Left(p *entity.Player) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if _, ok := t.from[p.CharServerID]; !ok {
		return
	}
	t.writeLocked(p.CharServerID)
	delete(t.from, p.CharServerID)
}

// Tick writes everyone's time, and begins the count of any character in the
// world without one (a new login's, begun before its old session left).
func (t *PlayTime) Tick() {
	t.countPresent()
	t.Flush()
}

// countPresent begins the missing counts with the lock held from before the
// look at the World: a character seen there has not been told of its leaving
// yet (Left, which runs after it is gone), so none is counted again after it.
func (t *PlayTime) countPresent() {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.gw.ForEachPlayer(func(p *entity.Player) { t.enteredLocked(p.CharServerID) })
}

// Flush writes everyone's time up to now.
func (t *PlayTime) Flush() {
	t.mu.Lock()
	defer t.mu.Unlock()
	ids := make([]uint32, 0, len(t.from))
	for id := range t.from {
		ids = append(ids, id)
	}
	t.writeLocked(ids...)
}

// writeLocked writes the characters' whole seconds since their marks and moves
// the marks by them; on an error the marks stay, for the next write.
func (t *PlayTime) writeLocked(ids ...uint32) {
	now, secs := t.now(), map[uint32]int64{}
	for _, id := range ids {
		if s := int64(now.Sub(t.from[id]) / time.Second); s > 0 {
			secs[id] = s
		}
	}
	if err := t.store.AddPlayTime(secs); err != nil {
		log.Printf("PlayTime: %d characters' time not written: %v", len(secs), err)
		return
	}
	for id, s := range secs {
		t.from[id] = t.from[id].Add(time.Duration(s) * time.Second)
	}
}

// Of is a character's whole time in the world up to now, and the Unix time its
// count began (0: with the character).
func (t *PlayTime) Of(id uint32) (seconds, since int64, err error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	seconds, since, err = t.store.PlayTime(id)
	if at, ok := t.from[id]; ok && err == nil {
		seconds += int64(t.now().Sub(at) / time.Second)
	}
	return seconds, since, err
}

// playedCommand is /played: the player's own time, told to it alone.
func (h *ChatHandler) playedCommand(sess *session.Session, player *entity.Player) {
	if player == nil {
		return
	}
	t := playTime.Load()
	if t == nil || player.CharServerID == 0 {
		SendErrorMessage(sess, playedFailLine)
		return
	}
	secs, since, err := t.Of(player.CharServerID)
	if err != nil {
		log.Printf("PlayTime: '%s' (character %d): %v", player.Name, player.CharServerID, err)
		SendErrorMessage(sess, playedFailLine)
		return
	}
	SendColoredChat(sess, "Time played: "+playedWords(secs)+".", 255, 255, 0)
	if since > 0 {
		SendColoredChat(sess, "Counted since "+time.Unix(since, 0).UTC().Format("January 2, 2006")+
			". Time before that may be missing.", 255, 255, 0)
	}
}

// playedWords is a time in days, hours and minutes, as "3 days, 1 hour, 0 minutes".
func playedWords(secs int64) string {
	if secs < 60 {
		return "less than a minute"
	}
	var out []string
	add := func(n int64, unit string) {
		if n == 0 && len(out) == 0 {
			return
		}
		if n != 1 {
			unit += "s"
		}
		out = append(out, fmt.Sprintf("%d %s", n, unit))
	}
	add(secs/86400, "day")
	add(secs%86400/3600, "hour")
	add(secs%3600/60, "minute")
	return strings.Join(out, ", ")
}
