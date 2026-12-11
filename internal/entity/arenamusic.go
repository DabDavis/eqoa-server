package entity

import (
	"encoding/binary"

	"github.com/eqoa/server/internal/protocol"
	"github.com/eqoa/server/internal/session"
)

// A dungeon given a track (world.dungeons.music: its recipe key to a track name the client carries, such as
// "xmasboss") plays it from each player's own intro start, or on entry if no intro plays for them,
// until its encounter is won (encounterDone) or the player leaves. The client plays
// it on the battle music's slot in place of the battle music, in or out of a fight, under its Music Volume.
//
// The intro channel carries a preload hint at arm time and the track selection at playback time.
// The dungeon tick reconciles that selection for late arrivals, reconnects, keep restarts and exits.

const (
	// arenaMusicKind is OpcodeCutscene's kind for the arena's music: kind, u32 instance, u32 serial (never 0), u8
	// world, u8 length and the track's name (length 0: stop).
	arenaMusicKind = 6
	// arenaMusicPreloadKind uses the same layout, with the intro ticket in place of the music serial.
	arenaMusicPreloadKind = 9
	// ArenaMusicMaxName is the longest track name sent.
	ArenaMusicMaxName = 32
)

// ValidArenaMusic reports a track name the channel carries: 1-32 of a-z, 0-9, '_' and '-'.
func ValidArenaMusic(name string) bool {
	if name == "" || len(name) > ArenaMusicMaxName {
		return false
	}
	for _, c := range []byte(name) {
		if !(c >= 'a' && c <= 'z' || c >= '0' && c <= '9' || c == '_' || c == '-') {
			return false
		}
	}
	return true
}

// arenaMusicSent is what a connection was last told: the instance and world its track stands in, and the track
// ("" none).
type arenaMusicSent struct {
	inst  uint32
	world uint8
	track string
}

// arenaMusicWantLocked is the track p, on s, should hear now: in an instance of a dungeon with music, in its world,
// with its intro playing or absent, and the instance's encounter not yet won.
func (w *World) arenaMusicWantLocked(p *Player, s *session.Session) arenaMusicSent {
	if s == nil || !s.Cutscenes() || p.Instance == 0 {
		return arenaMusicSent{}
	}
	in := w.dungeons.insts[p.Instance]
	if in == nil {
		return arenaMusicSent{}
	}
	d := &w.dungeons.defs[in.def]
	if d.Music == "" || d.World != p.World || in.encounterDone() {
		return arenaMusicSent{}
	}
	if v, viewing := in.intro.Viewers[p.CharServerID]; viewing && v.Phase != 3 {
		return arenaMusicSent{}
	}
	return arenaMusicSent{inst: in.id, world: d.World, track: d.Music}
}

// arenaMusicLocked sends each connection whose wanted track changed its new one (or a stop), and forgets the
// connections no player stands on any more (a new connection starts from nothing, as its client does).
func (w *World) arenaMusicLocked() {
	if len(w.dungeons.music) == 0 && !w.dungeonsHaveMusicLocked() {
		return
	}
	live := make(map[*session.Session]bool, len(w.dungeons.music))
	w.SessionManager.ForEach(func(s *session.Session) bool {
		p := w.sessionPlayerLocked(s)
		if p == nil || !s.CharacterInWorld() || w.Players[p.ServerID] != p {
			return true
		}
		live[s] = true
		w.syncArenaMusicLocked(p, s)
		return true
	})
	for s := range w.dungeons.music {
		if !live[s] {
			delete(w.dungeons.music, s)
		}
	}
}

func (w *World) syncArenaMusicLocked(p *Player, s *session.Session) {
	want, had := w.arenaMusicWantLocked(p, s), w.dungeons.music[s]
	switch {
	case want == had:
	case want.track == "":
		w.sendArenaMusicLocked(s, had.inst, had.world, "")
		delete(w.dungeons.music, s)
	default:
		if w.dungeons.music == nil {
			w.dungeons.music = map[*session.Session]arenaMusicSent{}
		}
		w.sendArenaMusicLocked(s, want.inst, want.world, want.track)
		w.dungeons.music[s] = want
	}
}

func (w *World) dungeonsHaveMusicLocked() bool {
	for i := range w.dungeons.defs {
		if w.dungeons.defs[i].Music != "" {
			return true
		}
	}
	return false
}

func (w *World) sendArenaMusicLocked(s *session.Session, inst uint32, world uint8, track string) {
	w.dungeons.musicSerial++
	if w.dungeons.musicSerial == 0 {
		w.dungeons.musicSerial++
	}
	if inst == 0 {
		inst = 1 // the channel's ids are never 0
	}
	sendArenaMusic(s, arenaMusicKind, inst, w.dungeons.musicSerial, world, track)
}

func sendArenaMusic(s *session.Session, kind byte, inst, serial uint32, world uint8, track string) {
	b := binary.LittleEndian.AppendUint16(nil, uint16(protocol.OpcodeCutscene))
	b = append(b, kind)
	b = binary.LittleEndian.AppendUint32(b, inst)
	b = binary.LittleEndian.AppendUint32(b, serial)
	b = append(b, world, byte(len(track)))
	b = append(b, track...)
	m := protocol.NewMessage(protocol.MessageTypeReliable, protocol.OpcodeCutscene)
	m.SetData(b)
	s.Queue().AddWithSequence(m)
}
