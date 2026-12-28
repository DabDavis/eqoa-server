package entity

import (
	"log"
	"slices"
	"time"

	"github.com/eqoa/server/internal/session"
)

// The group search's register (lfg.go, Community > Group > Register) and the group finder,
// each showing who is on the other (jibrish, 2026-12-28: "if they register on the old tool,
// they show up on the new one without auto join so players can manually invite them").
//
//   - A player registered in the search and grouped with no one is among the finder's players
//     looking, without auto join. The leader of a group who registers has it listed, for
//     anyone, those who fit asking first.
//   - A player looking in the finder, and a group's leader who lists it, are found by a search.
//   - Off either is off both.
//   - Grouped, a player is off both, as off the finder's list: a registration does not wait
//     for the group's end to show it looking again. A leader's stands while its group is
//     listed, or while it is in the auto-group queue (autogroup.go), or while its client,
//     which has no finder, has no other way to be found.
//   - /lfg on and /lfg off are the finder's, for a client that has it.

const (
	finderNotOnLine = "You are not on the looking for group list."
	finderStillLine = "Your group is listed in the group finder already."
	finderOnLine    = "You are on the looking for group list already."
)

// finderRegisteredLocked reports p among the players looking by the search's register alone.
func (w *World) finderRegisteredLocked(p *Player) bool {
	return p.LFG && w.looking[p.ServerID] == nil && w.listings[p.ServerID] == nil && w.autoAloneLocked(p)
}

// finderSeeksLocked reports p on the finder's lists by the finder.
func (w *World) finderSeeksLocked(p *Player) bool {
	return w.looking[p.ServerID] != nil || w.listings[p.ServerID] != nil
}

// finderShownLocked is the players the finder shows looking: lookers, then those registered
// in the search; not a hidden GM, nor one with no client.
func (w *World) finderShownLocked(lookers []*Player) []*Player {
	n := len(lookers)
	for _, p := range w.Players {
		if w.finderRegisteredLocked(p) {
			lookers = append(lookers, p)
		}
	}
	slices.SortFunc(lookers[n:], func(a, b *Player) int { return int(int64(a.ServerID) - int64(b.ServerID)) })
	return slices.DeleteFunc(lookers, func(p *Player) bool { return p.GMHidden || w.sessionOfLocked(p) == nil })
}

// finderListAnyLocked lists p's group for anyone who asks, unless it is listed or may not be.
func (w *World) finderListAnyLocked(p *Player) {
	if w.listings[p.ServerID] != nil || w.finderMayNotListLocked(p) != "" {
		return
	}
	l := GroupListing{Min: 1, Max: 60}
	for i := range l.Seats {
		l.Seats[i] = finderAllClasses
	}
	w.listLocked(p, l)
	w.listings[p.ServerID].here.press()
	w.finderAsksOffLocked(p)
	delete(w.looking, p.ServerID)
	log.Printf("Group finder: %s's group is listed for anyone", p.Name)
}

// finderRegisterLocked is p registered in the search: its group is listed when it leads one
// and its client has the finder, which answers those who ask. It is why not, or "".
func (w *World) finderRegisterLocked(p *Player) string {
	if !w.autoAloneLocked(p) && w.finderReadyLocked(p) != nil {
		if why := w.finderMayNotListLocked(p); why != "" {
			return why
		}
		w.finderListAnyLocked(p)
	}
	p.LFG = true
	w.finderSoonLocked()
	return ""
}

// registerEndsLocked is p's registration ended with what it was for, unless the auto-group
// queue goes on filling its group.
func (w *World) registerEndsLocked(p *Player) {
	if p.autoSince.IsZero() {
		p.LFG = false
	}
}

// registerTendLocked ends the registrations of those grouped since.
func (w *World) registerTendLocked() {
	for _, p := range w.Players {
		if p.LFG && w.listings[p.ServerID] == nil && !w.autoAloneLocked(p) && (!w.autoLeadsLocked(p) || w.finderReadyLocked(p) != nil) {
			w.registerEndsLocked(p)
		}
	}
}

// seekOffLocked takes p off the search's register and the finder's lists, and reports whether
// it was on any.
func (w *World) seekOffLocked(p *Player) bool {
	was := p.LFG || w.finderSeeksLocked(p)
	p.LFG = false
	w.autoLeaveLocked(p, autoLeftLine) // autogroup.go
	delete(w.looking, p.ServerID)
	w.unlistLocked(p, "")
	if was {
		w.finderSoonLocked()
	}
	return was
}

// FinderOn is /lfg on: the session's player on the looking for group list, or the group it
// leads listed. What it is on already stands, its auto join with it.
func (w *World) FinderOn(sess *session.Session) {
	w.mu.Lock()
	defer w.mu.Unlock()
	p := w.finderPlayerLocked(sess)
	if p == nil {
		return
	}
	switch {
	case w.listings[p.ServerID] != nil:
		w.finderSayLocked(p, finderStillLine)
	case !w.autoAloneLocked(p):
		if why := w.finderMayNotListLocked(p); why != "" {
			w.finderRefuseLocked(sess, why)
			return
		}
		w.finderListAnyLocked(p)
		w.finderSayLocked(p, finderListedLine)
	case w.looking[p.ServerID] != nil:
		w.finderSayLocked(p, finderOnLine)
	default:
		w.lookLocked(p, FinderLook{Since: time.Now()})
		w.looking[p.ServerID].here.press()
		w.finderSayLocked(p, finderLookLine)
		log.Printf("Group finder: %s looks for a group (level %d %s), by /lfg", p.Name, p.Level, ClassName(p.Class))
	}
	w.finderSoonLocked()
}

// FinderOff is /lfg off.
func (w *World) FinderOff(sess *session.Session) {
	w.mu.Lock()
	defer w.mu.Unlock()
	p := w.finderPlayerLocked(sess)
	if p == nil {
		return
	}
	line := finderLookOffLine
	if w.listings[p.ServerID] != nil {
		line = finderOffLine
	}
	if !w.seekOffLocked(p) {
		line = finderNotOnLine
	}
	w.finderSayLocked(p, line)
}
