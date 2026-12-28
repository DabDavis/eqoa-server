package entity

import (
	"sort"

	"github.com/eqoa/server/internal/session"
)

// The group search of SOE's live client (VIWndGroupSearch, Community > Group >
// Search; handlers/lfg.go has the wire, the live-client research's
// livediff/specs/lfg.md the client, outside this repository): a character registers as looking (0x0801 sub 2, or
// /lfg on), and a search lists the registered characters a group could use or
// the groups a character could join. The client keeps no registration state;
// the flag is the Player's, so a logout ends it (the next login is a new
// Player).
//
// What a search returns (a GM's petition 1582, 2026-11-11: "When
// players register with group by hitting community > group > register, the
// search menu should display them on the list"): every registered character
// the query's classes, races and levels take, of either type (the window's
// type 0 is a group's leader looking for players, type 1 a character in no
// group looking for one; the window's title is always "Search for Player"),
// but the searcher, its own group, a member of a group it does not lead
// (registered before it joined: a member cannot register) and the leader of a
// full group (one more is a raid group). Until then a type 0 search left out
// every registered group leader (petition 1476's rule, inferred: no capture of
// SOE's server holds a search).
//
// The levels are a filter whoever set them. The window opens with the range its
// searcher hunts with (LevelRange, the live client's 0x012EC0C0: a level 60
// searcher's is 45-60, a level 4 one's 1-10), and petition 1582's first build
// took every level for a search with that range: on a full server a level 4
// character's window said 1-10 and listed eleven of level 29 to 60 (Live
// petition 7884). What it was for, that a searcher sees somebody is registered
// though out of its range, is LFGSearch's second answer: how many the levels
// alone left out, which the handler says when nobody is found.

// LFGMaxRows is the most rows a search returns (ours: the client allocates 56
// bytes a row and shows ten at a time).
const LFGMaxRows = 50

// LFGQuery is a search: 0x0801 sub 4.
type LFGQuery struct {
	Type       byte   // 0 players for a group, 1 groups for a player
	Classes    uint32 // 1 << class; all bits: any (the picker's ANY is -1)
	Races      uint32 // 1 << race
	MinLevel   int
	MaxLevel   int
	MaxResults int // 0: LFGMaxRows
}

// LFGRow is one player a search found, as 0x0840 sub 0x40 carries it.
type LFGRow struct {
	Name    string
	Level   int
	Class   int
	Race    int
	X, Y, Z float32
	World   uint8
	ID      uint32 // the id the searcher knows it by: what 0x0625 (invite) takes
}

// LFGStatus is what a registration did.
type LFGStatus int

const (
	LFGNoPlayer  LFGStatus = iota // the session has no player
	LFGNotLeader                  // in a group and not its leader: refused (live word 1848)
	LFGSolo                       // registered or not, in no group
	LFGLeader                     // registered or not, as its group's leader
	LFGCannot                     // leads a group the finder may not list (full, a raid): refused, and told why
)

// SetLFG registers (on) or unregisters the session's character as looking
// for a group, or its group as looking for members when it leads one. A
// member of a group who does not lead it is refused, as the live client
// refuses before it sends (word 1848). It reports the player's standing and
// whether it was registered before.
func (w *World) SetLFG(sess *session.Session, on bool) (status LFGStatus, was bool) {
	w.mu.Lock()
	defer w.mu.Unlock()
	p := w.sessionPlayerLocked(sess)
	if p == nil {
		return LFGNoPlayer, false
	}
	was = p.LFG
	switch g := w.groups[p.GroupID]; {
	case p.GroupID == 0 || g == nil:
		status = LFGSolo
	case len(g.Members) > 0 && g.Members[0] == p.ServerID:
		status = LFGLeader
	default:
		return LFGNotLeader, was
	}
	// the group finder shows it too, and is left with it (groupfindercross.go)
	if on {
		if why := w.finderRegisterLocked(p); why != "" {
			w.finderRefuseLocked(sess, why)
			return LFGCannot, was
		}
	} else {
		was = w.seekOffLocked(p)
	}
	return status, was
}

// LFGStanding is the session's character's registration and standing, for
// /lfg's status line.
func (w *World) LFGStanding(sess *session.Session) (status LFGStatus, registered bool) {
	w.mu.RLock()
	defer w.mu.RUnlock()
	p := w.sessionPlayerLocked(sess)
	if p == nil {
		return LFGNoPlayer, false
	}
	switch g := w.groups[p.GroupID]; {
	case p.GroupID == 0 || g == nil:
		return LFGSolo, p.LFG || w.finderSeeksLocked(p)
	case len(g.Members) > 0 && g.Members[0] == p.ServerID:
		return LFGLeader, p.LFG || w.finderSeeksLocked(p)
	}
	return LFGNotLeader, p.LFG
}

// LFGSearch is a search from the session's character: the registered
// characters in the world the query's type, classes, races and levels take,
// by name, at most MaxResults, and those on the group finder's lists
// (groupfindercross.go); never the searcher, nor its own group. The
// second answer is how many more it would take but for their levels.
func (w *World) LFGSearch(sess *session.Session, q LFGQuery) (rows []LFGRow, otherLevels int) {
	w.mu.RLock()
	defer w.mu.RUnlock()
	me := w.sessionPlayerLocked(sess)
	if me == nil {
		return nil, 0
	}
	limit := q.MaxResults
	if limit <= 0 || limit > LFGMaxRows {
		limit = LFGMaxRows
	}
	// only players a session holds in the world (one being made, or whose
	// session is gone, is no one to invite)
	inWorld := map[*Player]bool{}
	if w.SessionManager != nil {
		w.SessionManager.ForEach(func(s *session.Session) bool {
			if p := w.sessionPlayerLocked(s); p != nil && s.CharacterInWorld() {
				inWorld[p] = true
			}
			return true
		})
	}
	var found []*Player
	for _, p := range w.Players {
		if p == me || !inWorld[p] || !(p.LFG || w.finderSeeksLocked(p)) || p.GMHidden || w.finderShutLocked(p, me) {
			continue
		}
		if me.GroupID != 0 && p.GroupID == me.GroupID {
			continue
		}
		if HardcoreMismatch(me, p) { // Hardcore finds Hardcore alone (hcrules.go)
			continue
		}
		if q.Type != 0 && q.Type != 1 { // the window sends no other
			continue
		}
		// one registered before it joined a group it does not lead looks
		// for none now (a member cannot register: SetLFG)
		if g := w.groups[p.GroupID]; p.GroupID != 0 && g != nil && len(g.Members) > 0 && g.Members[0] != p.ServerID {
			continue
		}
		// nor a full group's leader: one more and a group of four is a raid
		// group (raid.go); a plain group's mercs make way for a player
		// (mercbench.go), and one of its own and its mercs alone gives way to
		// an invite (mercgroup.go)
		if g := w.groups[p.GroupID]; p.GroupID != 0 && g != nil && w.groupFullForPlayerLocked(g) && !w.mercOnlyGroupLocked(p) {
			continue
		}
		if !lfgBit(q.Classes, WireClass(p.Class)) || !lfgBit(q.Races, WireRace(p.Race)) {
			continue
		}
		if p.Level < q.MinLevel || p.Level > q.MaxLevel {
			otherLevels++
			continue
		}
		found = append(found, p)
	}
	sort.Slice(found, func(i, j int) bool {
		if found[i].Name != found[j].Name {
			return found[i].Name < found[j].Name
		}
		return found[i].ServerID < found[j].ServerID
	})
	if len(found) > limit {
		found = found[:limit]
	}
	rows = make([]LFGRow, 0, len(found))
	for _, p := range found {
		rows = append(rows, LFGRow{Name: p.Name, Level: p.Level, Class: p.Class, Race: p.Race,
			X: p.X, Y: p.Y, Z: p.Z, World: p.World, ID: w.idSeenByLocked(sess, p)})
	}
	return rows, otherLevels
}

// lfgBit is whether a picker's mask takes an id: its bit (1 << id); a mask
// of -1 (ANY) takes every id, 0 (CLEAR) none.
func lfgBit(mask uint32, id int) bool {
	return id >= 0 && id < 32 && mask&(1<<uint(id)) != 0
}

// SetGroupChatShown is the Group menu's Show Chat (true) or Hide Chat
// (false): the disc's 0x0B01 {1, show}, the live client's 0x0801 sub 1. A
// player who hid it is not sent its group's chat (handlers/chat.go's
// groupChat) until it shows it again or logs in again.
func (w *World) SetGroupChatShown(sess *session.Session, show bool) bool {
	w.mu.Lock()
	defer w.mu.Unlock()
	p := w.sessionPlayerLocked(sess)
	if p == nil {
		return false
	}
	p.GroupChatHidden = !show
	return true
}

// GroupChatHearers is who hears p's group chat: its group's members who have
// not hidden it, and p itself whatever it chose (its own line comes back to
// it), the leader first; none out of a group.
func (w *World) GroupChatHearers(p *Player) []*Player {
	w.mu.RLock()
	defer w.mu.RUnlock()
	g := w.groups[p.GroupID]
	if p.GroupID == 0 || g == nil {
		return nil
	}
	out := make([]*Player, 0, len(g.Members))
	for _, id := range g.Members {
		if m := w.Players[id]; m != nil && (m == p || m.ServerID == p.ServerID || !m.GroupChatHidden) {
			out = append(out, m)
		}
	}
	return out
}
