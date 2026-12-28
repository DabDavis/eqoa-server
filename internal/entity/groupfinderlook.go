package entity

import (
	"encoding/binary"
	"fmt"
	"log"
	"runtime/debug"
	"slices"
	"strings"
	"time"

	"github.com/eqoa/server/internal/protocol"
	"github.com/eqoa/server/internal/session"
)

// The group finder's players looking for a group, and its auto join (jibrish, 2026-12-27:
// "a 'Look for group' options that players can throw on to be LFG in a quick, clean
// viewable list. They, and groups posted, should be able to turn on auto join").
//
//   - A player grouped with no one puts itself on the list, by its class and level. It is
//     off it when it is in a group, lists its own, takes itself off or logs out. A keep
//     restart keeps it.
//   - One who may list a group may invite any of them: the ordinary invitation, its box.
//   - Those with auto join whom no listed group takes are grouped with each other
//     (finderFormLocked; jibrish, the same day: "Yes, form groups"), by the auto-group
//     queue's limits (autogroup.go: a tank, a healer, two damage dealers, close in level).
//     Who has looked longest leads and the others are taken in the order they came
//     ("who registered first gets priority for a group they qualify for"). The group is listed with auto join for the roles it
//     lacks, so it goes on filling.
//   - Auto join, off unless each turns it on: a player with it goes into a listed group with
//     it (GroupListing.AtOnce) that wants its class and level, the one listed longest
//     first, and is asked nothing. A group without it, or a player without it, is asked.
//
// A player is not put in a group while it, or the group's leader, is dead, duelling, in an
// arena match (autoAbleLocked) or away (finderHere, and is told), nor where the lowest level
// would share no experience with the highest, nor again in one it left within
// finderTurnedDown: those it may still join by hand, but one that kicked it or turned it
// down.

// FinderLook is a player on the list.
type FinderLook struct {
	Auto  bool `json:",omitempty"`
	Since time.Time
	here  finderHere
}

// finderHere is whether one with auto join is there: when it last pressed something in the
// window, and whether it was told that auto join waits for it.
type finderHere struct {
	at   time.Time
	told bool
	gone time.Time // since when it has no client
}

// finderPlayerLocked is the session's player, nil one the world has let go of (a session
// ends a moment after its player).
func (w *World) finderPlayerLocked(sess *session.Session) *Player {
	if p := w.sessionPlayerLocked(sess); p != nil && w.Players[p.ServerID] == p {
		return p
	}
	return nil
}

// finderReadyLocked is p's session while it can be put in a group: in the world, its client
// up and one that has the finder (another takes no group it did not ask for: a character
// taken over by a PS2), or nil.
func (w *World) finderReadyLocked(p *Player) *session.Session {
	if p == nil || w.Players[p.ServerID] != p {
		return nil
	}
	s := w.sessionOfLocked(p)
	if !mercClientReady(s) {
		return nil
	}
	if has, _ := s.GroupFinder(); !has {
		return nil
	}
	return s
}

// finderGoneFromLocked reports p without a client for finderGoneAfter.
func (w *World) finderGoneFromLocked(p *Player, h *finderHere) bool {
	switch {
	case w.sessionOfLocked(p) != nil:
		h.gone = time.Time{}
	case h.gone.IsZero():
		h.gone = time.Now()
	}
	return !h.gone.IsZero() && time.Since(h.gone) >= finderGoneAfter
}

func (h *finderHere) press() { h.at, h.told = time.Now(), false }

// finderAwayLocked reports p away: it has stood still, said nothing and pressed nothing for
// finderAwayAfter. It is told once.
func (w *World) finderAwayLocked(p *Player, h *finderHere, now time.Time) bool {
	last := p.attend.since
	if h.at.After(last) {
		last = h.at
	}
	if last.IsZero() || now.Sub(last) < finderAwayAfter {
		h.told = false
		return false
	}
	if !h.told {
		h.told = true
		w.finderSayLocked(p, finderAwayLine)
	}
	return true
}

// finderPast is what passed between a group's leader and another player, each until when it
// counts: turned down or kicked, left the group, was said to ask or to have joined, or
// refused the leader's invitation.
type finderPast struct{ turned, parted, asked, joined, refused time.Time }

func (p *finderPast) over(now time.Time) bool {
	return !slices.ContainsFunc([]time.Time{p.turned, p.parted, p.asked, p.joined, p.refused}, now.Before)
}

// finderPastLocked is what passed between leader and c, to read or to set.
func (w *World) finderPastLocked(leader, c *Player) *finderPast {
	k := [2]EntityID{leader.ServerID, c.ServerID}
	past := w.finderPast[k]
	if past == nil {
		if w.finderPast == nil {
			w.finderPast = map[[2]EntityID]*finderPast{}
		}
		past = &finderPast{}
		w.finderPast[k] = past
	}
	return past
}

// finderSoonLocked has the clients told within finderSoon.
func (w *World) finderSoonLocked() {
	if t := time.Now().Add(finderSoon); w.finderNext.After(t) {
		w.finderNext = t
	}
}

// finderPlaceLocked is where p is, as the bestiary names its zone, or "".
func (w *World) finderPlaceLocked(p *Player) string {
	if w.bestiary.zoner == nil || w.dungeonWorldLocked(p.World) {
		return ""
	}
	return strings.TrimSpace(w.bestiary.zoner(p.World, p.X, p.Z))
}

const (
	finderLookLine      = "You are on the looking for group list."
	finderLookAutoLine  = "Auto join is on: you go straight into a group that fits you, or start one with others looking."
	finderFormedLine    = "Auto join started a group and you lead it. It is listed, so more players can join."
	finderLookOffLine   = "You are off the looking for group list."
	finderLookGroupLine = "You are in a group already."
	finderLookGoneLine  = "That player is no longer looking for a group."
	finderLookNoLine    = "%s said no to your invitation. You can invite them again in a few minutes."
	finderAwayLine      = "Auto join is paused: you have been still for a while. Move or say something to turn it back on."
)

// lookLocked puts p on the list, its place kept when it was on it.
func (w *World) lookLocked(p *Player, l FinderLook) {
	if w.looking == nil {
		w.looking = map[EntityID]*FinderLook{}
	}
	if old := w.looking[p.ServerID]; old != nil {
		l.Since = old.Since
	}
	w.looking[p.ServerID] = &l
}

// FinderLook puts the session's player on the list, or turns its auto join on or off.
func (w *World) FinderLook(sess *session.Session, auto bool) {
	w.mu.Lock()
	defer w.mu.Unlock()
	p := w.finderPlayerLocked(sess)
	if p == nil {
		return
	}
	if !w.autoAloneLocked(p) {
		w.finderRefuseLocked(sess, finderLookGroupLine)
		return
	}
	old := w.looking[p.ServerID]
	w.unlistLocked(p, finderOffLine)
	w.lookLocked(p, FinderLook{Auto: auto, Since: time.Now()})
	w.looking[p.ServerID].here.press()
	if old == nil {
		w.finderSayLocked(p, finderLookLine)
	}
	if auto && (old == nil || !old.Auto) {
		w.finderSayLocked(p, finderLookAutoLine)
	}
	log.Printf("Group finder: %s looks for a group (level %d %s), auto join %v", p.Name, p.Level, ClassName(p.Class), auto)
	w.finderSoonLocked()
}

// FinderLookOff takes the session's player off the list.
func (w *World) FinderLookOff(sess *session.Session) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if p := w.finderPlayerLocked(sess); p != nil && (w.looking[p.ServerID] != nil || w.finderRegisteredLocked(p)) {
		w.seekOffLocked(p) // the search's register too (groupfindercross.go)
		w.finderSayLocked(p, finderLookOffLine)
	}
}

// FinderInvite is the session's invitation of a player on the list: /invite's, by its box.
func (w *World) FinderInvite(sess *session.Session, player uint32) {
	w.mu.Lock()
	defer w.mu.Unlock()
	p, c := w.finderPlayerLocked(sess), w.Players[EntityID(player)]
	if p == nil {
		return
	}
	if c == nil || c == p || (w.looking[c.ServerID] == nil && !w.finderRegisteredLocked(c)) || !w.autoAloneLocked(c) || w.finderShutLocked(p, c) || !mercClientReady(w.sessionOfLocked(c)) {
		w.finderRefuseLocked(sess, finderLookGoneLine)
		return
	}
	if why := w.finderMayNotListLocked(p); why != "" {
		w.finderRefuseLocked(sess, why)
		return
	}
	if w.finderInvitedLocked(p, c) {
		return
	}
	if w.finderPastLocked(p, c).refused.After(time.Now()) {
		w.finderRefuseLocked(sess, fmt.Sprintf(finderLookNoLine, c.Name))
		return
	}
	if g := w.groups[c.GroupID]; g != nil && !w.mercOnlyGroupLocked(c) { // of it alone
		delete(w.groups, g.ID)
		c.GroupID = 0
		w.sendGroupRemoved(c, 8) // CLIENT's case with no word
	}
	w.groupInviteLocked(sess, p, c)
	if w.finderInvitedLocked(p, c) {
		// its client is in a group from its own invitation on, as CLIENT is
		queueOurs(sess, protocol.OpcodeGroupFinderData, []byte{1, 3})
		w.finderSoonLocked()
		w.finderSayLocked(p, fmt.Sprintf("You invited %s to your group.", c.Name))
	}
}

// finderInvitedLocked reports p's invitation up for c.
func (w *World) finderInvitedLocked(p, c *Player) bool {
	ask, up := w.invites[c.ServerID][p.ServerID]
	return up && ask.declined.IsZero()
}

// finderKickedLocked is m kicked from g: it may not ask or join the group for a while.
func (w *World) finderKickedLocked(g *Group, m *Player) {
	if leader := w.leaderOfLocked(g); leader != nil && leader != m {
		w.finderPastLocked(leader, m).turned = time.Now().Add(finderTurnedDown)
	}
}

// finderRefusedLocked is c's no to inviter's box: it is not asked again from the list for a
// while.
func (w *World) finderRefusedLocked(inviter, c *Player) {
	if w.looking[c.ServerID] != nil || w.finderRegisteredLocked(c) {
		w.finderPastLocked(inviter, c).refused = time.Now().Add(finderTurnedDown)
		w.finderSoonLocked()
	}
}

// finderPartedLocked is p leaving g: the group's auto join does not take it straight back.
func (w *World) finderPartedLocked(p *Player, g *Group) {
	leader := w.leaderOfLocked(g)
	if leader == nil {
		return
	}
	if leader != p {
		w.finderPastLocked(leader, p).parted = time.Now().Add(finderTurnedDown)
		return
	}
	for _, id := range g.Members { // p may be out of it already
		if m := w.Players[id]; m != nil && m != p {
			w.finderPastLocked(p, m).parted = time.Now().Add(finderTurnedDown)
		}
	}
}

// finderShareLocked reports c and p's group near enough in level that a kill gives each
// experience.
func (w *World) finderShareLocked(p, c *Player) bool {
	lo, hi := c.Level, c.Level
	for _, m := range w.autoMembersLocked(p) {
		lo, hi = min(lo, m.Level), max(hi, m.Level)
	}
	return lo >= groupExpFloor(hi)
}

// finderLookersLocked is the players on the list, the longest there first; one gone or
// grouped since is off it.
func (w *World) finderLookersLocked() []*Player {
	out := make([]*Player, 0, len(w.looking))
	for id, look := range w.looking {
		if p := w.Players[id]; p != nil && w.autoAloneLocked(p) && !w.finderGoneFromLocked(p, &look.here) {
			out = append(out, p)
		} else {
			delete(w.looking, id)
		}
	}
	slices.SortFunc(out, func(a, b *Player) int {
		if c := w.looking[a.ServerID].Since.Compare(w.looking[b.ServerID].Since); c != 0 {
			return c
		}
		return int(int64(a.ServerID) - int64(b.ServerID))
	})
	return out
}

// finderCrashedLocked keeps a fault of the finder's own to the finder: it is logged and the
// lists are dropped, where it would end the server, whose tick recovers from nothing. To be
// deferred.
func (w *World) finderCrashedLocked() {
	if err := recover(); err != nil {
		log.Printf("Group finder: FAULT, its lists dropped: %v\n%s", err, debug.Stack())
		w.listings, w.looking, w.finderPast = nil, nil, nil
	}
}

// finderAutoLocked puts the players with auto join in the groups with it. ids is the
// listings, the newest first.
func (w *World) finderAutoLocked(ids []EntityID, now time.Time) {
	// the listings with it, the first listed first, and the classes each wants, worked out
	// again only once one is seated
	type open struct {
		p     *Player
		l     *groupListing
		wants uint32
	}
	var groups []*open
	for _, id := range slices.Backward(ids) {
		p, l := w.Players[id], w.listings[id]
		if p != nil && l != nil && l.AtOnce && w.finderReadyLocked(p) != nil && w.autoAbleLocked(p) && !w.finderAwayLocked(p, &l.here, now) && w.finderMayNotListLocked(p) == "" {
			groups = append(groups, &open{p, l, w.finderWantsLocked(p, l)})
		}
	}
	if len(groups) == 0 {
		return
	}
	for _, c := range w.finderLookersLocked() {
		look := w.looking[c.ServerID]
		if look == nil || !look.Auto || w.finderReadyLocked(c) == nil || !w.autoAbleLocked(c) || w.finderAwayLocked(c, &look.here, now) {
			continue
		}
		for _, g := range groups {
			if !g.l.takes(g.wants, c) || g.p == c || w.finderShutLocked(g.p, c) || !w.finderShareLocked(g.p, c) || w.finderPartedFromLocked(g.p, c, now) {
				continue
			}
			log.Printf("Group finder: auto join puts %s with %s", c.Name, g.p.Name)
			if w.finderSeatLocked(g.p, c) {
				g.wants = 0
				if w.listings[g.p.ServerID] == g.l {
					g.wants = w.finderWantsLocked(g.p, g.l)
				}
			}
			break
		}
	}
}

// finderPartedFromLocked reports a having turned down or kicked b, or either having left the
// other's group, a short while ago.
func (w *World) finderPartedFromLocked(a, b *Player, now time.Time) bool {
	for _, k := range [2][2]EntityID{{a.ServerID, b.ServerID}, {b.ServerID, a.ServerID}} {
		if past := w.finderPast[k]; past != nil && (now.Before(past.turned) || now.Before(past.parted)) {
			return true
		}
	}
	return false
}

// The seats a group formed by auto join wants, by role.
var finderRoleClasses = [...]uint32{
	autoTank:   1<<0 | 1<<2 | 1<<3,
	autoHealer: 1<<7 | 1<<8 | 1<<9,
	autoDamage: finderAllClasses &^ (1<<0 | 1<<2 | 1<<3 | 1<<7 | 1<<8 | 1<<9),
}

// finderFormLocked groups the players with auto join no listed group took: each who has
// looked longest with those who fit it and each other, the first to look first, the group
// listed for the rest.
func (w *World) finderFormLocked(now time.Time) {
	var free []*Player // the longest looking first
	for _, p := range w.finderLookersLocked() {
		if look := w.looking[p.ServerID]; look.Auto && w.finderReadyLocked(p) != nil && w.autoAbleLocked(p) && !w.finderAwayLocked(p, &look.here, now) {
			free = append(free, p)
		}
	}
	for len(free) > 1 {
		s := free[0]
		free = free[1:]
		if w.finderMayNotListLocked(s) != "" {
			continue
		}
		party := []*Player{s}
		for _, c := range free { // who registered first is asked first
			if w.autoFitsLocked(party, c) && !slices.ContainsFunc(party, func(m *Player) bool { return w.finderPartedFromLocked(m, c, now) }) {
				party = append(party, c)
			}
		}
		if len(party) == 1 {
			continue
		}
		free = slices.DeleteFunc(free, func(p *Player) bool { return slices.Contains(party, p) })
		l := GroupListing{AtOnce: true, Min: max(s.Level-autoGroupLevels, 1), Max: min(s.Level+autoGroupLevels, 60)}
		i := 0
		for role, most := range autoRoleMost {
			if autoRole(role) == autoRoleOf(s.Class) {
				most--
			}
			for range most {
				l.Seats[i] = finderRoleClasses[role]
				i++
			}
		}
		here := w.looking[s.ServerID].here
		w.finderAsksOffLocked(s)
		w.listLocked(s, l)
		w.listings[s.ServerID].here = here
		log.Printf("Group finder: auto join starts a group of %d for %s", len(party), s.Name)
		seated := false
		for _, c := range party[1:] {
			seated = w.autoAbleLocked(c) && w.finderSeatLocked(s, c) || seated
		}
		if !seated { // gone in the meantime: s looks on
			w.unlistLocked(s, "")
			continue
		}
		w.finderSayLocked(s, finderFormedLine)
	}
}

// finderSeatAskingLocked lets in those asking p's group, which has auto join now.
func (w *World) finderSeatAskingLocked(p *Player) {
	l := w.listings[p.ServerID]
	for _, id := range slices.Clone(l.asking) {
		c := w.Players[id]
		if w.listings[p.ServerID] != l {
			return // full
		}
		if c != nil && w.autoAloneLocked(c) && !w.finderShutLocked(p, c) && w.finderFitsLocked(p, l, c) {
			w.finderSeatLocked(p, c)
		}
	}
}

// finderPlayerPartsLocked is OpcodeGroupFinderData's kind 4 for p: the players of lookers
// (finderShownLocked's) it may see, but itself.
func (w *World) finderPlayerPartsLocked(p *Player, lookers []*Player) [][]byte {
	parts := [][]byte{{1, 4, 1, 0}}
	members := w.autoMembersLocked(p) // finderShutLocked's, read once for them all
	apart := func(c *Player) bool {
		return slices.ContainsFunc(members, func(m *Player) bool { return m != c && w.finderApartLocked(m, c) })
	}
	var row []byte // used again: finderAddRow copies it
	for _, c := range lookers {
		if c == p || apart(c) {
			continue
		}
		var flags byte
		if look := w.looking[c.ServerID]; look != nil && look.Auto { // nil: the search's register
			flags |= 1
		}
		if w.finderInvitedLocked(p, c) {
			flags |= 2
		}
		if past := w.finderPast[[2]EntityID{p.ServerID, c.ServerID}]; past != nil && past.refused.After(time.Now()) {
			flags |= 4
		}
		row = finderString(binary.LittleEndian.AppendUint32(row[:0], uint32(c.ServerID)), c.Name)
		row = append(row, byte(WireClass(c.Class)), byte(c.Level), flags)
		parts = finderAddRow(parts, 4, row)
	}
	parts[len(parts)-1][2] |= 2
	return parts
}

// finderAddRow puts row in the last of a list's parts, or a new one when it has no room.
func finderAddRow(parts [][]byte, kind byte, row []byte) [][]byte {
	if last := parts[len(parts)-1]; len(last)+len(row) > finderPartBytes || last[3] == 255 {
		parts = append(parts, []byte{1, kind, 0, 0})
	}
	last := &parts[len(parts)-1]
	*last = append(*last, row...)
	(*last)[3]++
	return parts
}
