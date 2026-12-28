package entity

import (
	"fmt"
	"log"
	"slices"
	"time"

	"github.com/eqoa/server/internal/session"
)

// The auto-group queue (Jibrish, 2026-12-25 and -26; world.auto_group, off unless set): a
// character registered in the group search (lfg.go) may also ask to be grouped. The one
// waiting longest starts a group, or a leader fills the group it has, and the server sends
// the ordinary group invitation for it, one at a time:
//
//   - at most one tank, one healer and two damage dealers, in the four places of a group;
//   - each within autoGroupLevels of the one who started it, AND in reach of a kill's
//     experience with every member (groupExpFloor): the levels are asked again at every
//     addition, so a 10 and a 14 never spread to 6 and 18;
//   - the missing tank first, the highest level that fits; the others by how long they have
//     waited, those not above the tank first;
//   - a no, or no answer in autoGroupAnswer, takes the one asked out of the queue with a
//     line, and the next is asked.
//
// CLIENT holds itself in a group only after its own invite or accept (raidflag.go's doc), so
// a starter in no group is asked in its own box first, as /invite's caller is.
//
// Players an earlier group is still to ask are kept for it (autoPlanLocked): four who fit
// make one group, not two pairs.

const (
	autoGroupLevels = 4
	autoGroupAnswer = 2 * time.Minute
	autoGroupEvery  = 2 * time.Second
	autoGroupWords  = "Auto group" // what a starter's own box is from
)

var autoGroupRGB = [3]byte{128, 128, 255} // the group search's blue

// The queue's lines.
const (
	autoStartLine    = "Auto-group found %s for your group. Accept the box within 2 minutes to start it."
	autoInviteLine   = "Auto-group found you a place as %s with %s. Accept the invite within 2 minutes."
	autoDeclinedLine = "You declined the group invite, so you have left the auto-group queue. /lfg auto joins it again."
	autoExpiredLine  = "You did not answer the group invite within 2 minutes, so you have left the auto-group queue. /lfg auto joins it again."
	autoBusyLine     = "Your game shows you in a group already, so you have left the auto-group queue. Leave that group, then /lfg auto joins it again."
	autoNoAnswerLine = "%s did not answer the group invite. Auto-group is looking for someone else."
	autoTakenLine    = "That place in the group is no longer open to you. You are still in the auto-group queue."
	autoLeftLine     = "You have left the auto-group queue. /lfg auto joins it again."
)

type autoRole int

const (
	autoTank autoRole = iota
	autoHealer
	autoDamage
)

var (
	autoRoleMost  = [...]int{autoTank: 1, autoHealer: 1, autoDamage: 2}
	autoRoleNames = [...]string{autoTank: "tank", autoHealer: "healer", autoDamage: "damage dealer"}
)

// autoRoleOf is a class's role; a class of classdefs has its like class's.
func autoRoleOf(class int) autoRole {
	switch LikeClass(class) {
	case 0, 2, 3: // Warrior, Paladin, Shadow Knight
		return autoTank
	case 7, 8, 9: // Druid, Shaman, Cleric
		return autoHealer
	}
	return autoDamage
}

// SetAutoGroup is world.auto_group.
func (w *World) SetAutoGroup(on bool) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.autoGroupOn = on
}

// AutoGroupOn reports the queue open on this server.
func (w *World) AutoGroupOn() bool {
	w.mu.RLock()
	defer w.mu.RUnlock()
	return w.autoGroupOn
}

// JoinAutoGroup puts the session's registered character in the queue (one in it keeps its
// place). It reports whether it is in it now: not one unregistered, nor a group's member
// who does not lead it.
func (w *World) JoinAutoGroup(sess *session.Session) bool {
	w.mu.Lock()
	defer w.mu.Unlock()
	p := w.sessionPlayerLocked(sess)
	if p == nil || !w.autoGroupOn || !p.LFG || !w.autoLeadsLocked(p) {
		return false
	}
	if p.autoSince.IsZero() {
		p.autoSince = time.Now()
		log.Printf("Auto-group: %s queues (level %d, %s)", p.Name, p.Level, autoRoleNames[autoRoleOf(p.Class)])
	}
	return true
}

// LeaveAutoGroup takes the session's character out of the queue, and reports whether it was
// in it.
func (w *World) LeaveAutoGroup(sess *session.Session) bool {
	w.mu.Lock()
	defer w.mu.Unlock()
	p := w.sessionPlayerLocked(sess)
	return p != nil && w.autoLeaveLocked(p, "")
}

// InAutoGroup reports the session's character in the queue.
func (w *World) InAutoGroup(sess *session.Session) bool {
	w.mu.RLock()
	defer w.mu.RUnlock()
	p := w.sessionPlayerLocked(sess)
	return p != nil && w.autoGroupOn && !p.autoSince.IsZero()
}

// autoLeaveLocked takes p out of the queue, its box with it, and tells it line ("" none).
// Must be called with the lock held.
func (w *World) autoLeaveLocked(p *Player, line string) bool {
	if p.autoSince.IsZero() {
		return false
	}
	p.autoSince = time.Time{}
	for to, set := range w.invites { // the boxes it was sent, and those sent for it
		if ask, ok := set[p.ServerID]; ok && ask.autoWaiting() {
			delete(set, p.ServerID)
			if t := w.Players[to]; t != nil && t != p {
				w.autoSayLocked(t, autoTakenLine)
			}
		}
	}
	for from, ask := range w.invites[p.ServerID] {
		if ask.autoWaiting() {
			delete(w.invites[p.ServerID], from)
		}
	}
	if line != "" {
		w.autoSayLocked(p, line)
	}
	log.Printf("Auto-group: %s leaves the queue", p.Name)
	return true
}

func (w *World) autoSayLocked(p *Player, line string) {
	if s := w.sessionOfLocked(p); s != nil {
		w.sendColoredLocked(s, line, autoGroupRGB)
	}
}

// autoWaiting reports the queue's own ask, still to be answered.
func (a groupAsk) autoWaiting() bool { return !a.autoUntil.IsZero() && a.declined.IsZero() }

// autoLeadsLocked reports p in no group, or leading one.
func (w *World) autoLeadsLocked(p *Player) bool {
	g := w.groups[p.GroupID]
	return p.GroupID == 0 || g == nil || (len(g.Members) > 0 && g.Members[0] == p.ServerID)
}

// autoAloneLocked reports p grouped with no other player: in no group, or one of it alone
// or with its mercs, which gives way to an invitation.
func (w *World) autoAloneLocked(p *Player) bool {
	g := w.groups[p.GroupID]
	return p.GroupID == 0 || g == nil || (!g.flagged && len(g.Members) == 1) || w.mercOnlyGroupLocked(p)
}

// autoReadyLocked reports p in the queue and able to be grouped now; one who is not keeps
// its place.
func (w *World) autoReadyLocked(p *Player, now time.Time) bool {
	return !p.autoSince.IsZero() && p.LFG && w.autoAbleLocked(p) && !w.unattendedLocked(p, now)
}

// autoAbleLocked reports p able to be put in a group now, or to start one: here, at its
// client, and in nothing else.
func (w *World) autoAbleLocked(p *Player) bool {
	return w.autoLeadsLocked(p) &&
		mercClientReady(w.sessionOfLocked(p)) && !p.groupRejoin && !p.GMHidden &&
		!p.IsDead() && !p.respawnPending() &&
		w.duelOnLocked(p.ServerID) == nil && w.ctfMatchOfLocked(p) == nil
}

// autoMembersLocked is the players grouped with p, p first (it leads them).
func (w *World) autoMembersLocked(p *Player) []*Player {
	out := []*Player{p}
	for _, id := range w.groups[p.GroupID].membersOrNone() {
		if m := w.Players[id]; m != nil && m != p {
			out = append(out, m)
		}
	}
	return out
}

// autoFitsLocked reports c a member party (its starter first) may add: a place and its role
// open, its level in both ranges, and no one of the party it cannot be grouped with.
func (w *World) autoFitsLocked(party []*Player, c *Player) bool {
	if len(party) >= GroupWindowSize || max(party[0].Level-c.Level, c.Level-party[0].Level) > autoGroupLevels {
		return false
	}
	role, same := autoRoleOf(c.Class), 0
	lo, hi := c.Level, c.Level
	for _, m := range party {
		if m == c || !SamePlace(m, c) || w.finderApartLocked(m, c) {
			return false
		}
		if autoRoleOf(m.Class) == role {
			same++
		}
		lo, hi = min(lo, m.Level), max(hi, m.Level)
	}
	return same < autoRoleMost[role] && lo >= groupExpFloor(hi)
}

// autoPickLocked is whom party asks next of pool, or nil (the file's doc).
func (w *World) autoPickLocked(party, pool []*Player) *Player {
	// the others are taken from under the tank, or, none yet, from under the group's
	// highest: a tank to come is then at the top
	under := 0
	for _, m := range party {
		if autoRoleOf(m.Class) == autoTank {
			under = m.Level
			break
		}
		under = max(under, m.Level)
	}
	var best *Player
	better := func(c *Player) bool {
		if best == nil {
			return true
		}
		cr, br := autoRoleOf(c.Class), autoRoleOf(best.Class)
		if cr != br {
			return cr < br
		}
		if cr == autoTank && c.Level != best.Level {
			return c.Level > best.Level
		}
		if cu, bu := c.Level <= under, best.Level <= under; cr != autoTank && cu != bu {
			return cu
		}
		return autoEarlier(c, best) < 0
	}
	for _, c := range pool {
		if w.autoFitsLocked(party, c) && better(c) {
			best = c
		}
	}
	return best
}

// autoEarlier orders the queue: the longest wait first.
func autoEarlier(a, b *Player) int {
	if c := a.autoSince.Compare(b.autoSince); c != 0 {
		return c
	}
	return int(int64(a.ServerID) - int64(b.ServerID))
}

// autoAskedLocked is whom starter's invitation is up for, or nil.
func (w *World) autoAskedLocked(starter *Player) *Player {
	for to, set := range w.invites {
		if ask, ok := set[starter.ServerID]; ok && to != starter.ServerID && ask.autoWaiting() {
			return w.Players[to]
		}
	}
	return nil
}

// autoGroupSystem runs the queue: the boxes past their time, then each group's next
// invitation. Must be called with the lock held.
func (w *World) autoGroupSystem(now time.Time) {
	if !w.autoGroupOn || now.Before(w.autoGroupNext) {
		return
	}
	w.autoGroupNext = now.Add(autoGroupEvery)
	w.autoExpireLocked(now)

	var queue []*Player
	for _, p := range w.Players {
		if w.autoReadyLocked(p, now) {
			queue = append(queue, p)
		}
	}
	slices.SortFunc(queue, func(a, b *Player) int {
		if aa, ba := w.autoAloneLocked(a), w.autoAloneLocked(b); aa != ba { // the groups there are, first
			if ba {
				return -1
			}
			return 1
		}
		return autoEarlier(a, b)
	})
	// one with a box of the queue's up is asked nothing more: another's, it is that one's;
	// its own, it starts a group
	free, asked := []*Player{}, map[*Player]bool{}
	for _, p := range queue {
		boxed := false
		for from, ask := range w.invites[p.ServerID] {
			if ask.autoWaiting() {
				boxed = true
				asked[p] = asked[p] || from != p.ServerID
			}
		}
		if !boxed && w.autoAloneLocked(p) {
			free = append(free, p)
		}
	}
	taken := map[*Player]bool{}
	for _, s := range queue {
		if taken[s] || asked[s] {
			continue
		}
		if g := w.groups[s.GroupID]; g != nil && (g.flagged || g.isRaid() || w.groupFullForPlayerLocked(g)) {
			continue
		}
		taken[s] = true
		party := w.autoMembersLocked(s)
		waiting := w.autoAskedLocked(s)
		if waiting != nil {
			party = append(party, waiting)
		}
		next := w.autoPlanLocked(party, free, taken)
		if own, up := w.invites[s.ServerID][s.ServerID]; next != nil && waiting == nil && !(up && own.declined.IsZero()) {
			w.autoAskLocked(s, next, now)
		}
	}
}

// autoPlanLocked is whom party asks next, everyone it would go on to ask taken from the
// later groups.
func (w *World) autoPlanLocked(party, free []*Player, taken map[*Player]bool) (first *Player) {
	for {
		c := w.autoPickLocked(party, slices.DeleteFunc(slices.Clone(free), func(p *Player) bool { return taken[p] }))
		if c == nil {
			return first
		}
		taken[c] = true
		party = append(party, c)
		if first == nil {
			first = c
		}
	}
}

// autoAskLocked asks next into s's group, or s first when it is in none.
func (w *World) autoAskLocked(s, next *Player, now time.Time) {
	ss, ns := w.sessionOfLocked(s), w.sessionOfLocked(next)
	ask := groupAsk{autoUntil: now.Add(autoGroupAnswer)}
	role := autoRoleNames[autoRoleOf(next.Class)]
	if s.GroupID == 0 || w.groups[s.GroupID] == nil {
		w.askLocked(s, s, ss, ask, autoGroupWords)
		w.autoSayLocked(s, fmt.Sprintf(autoStartLine, "a "+role))
		log.Printf("Auto-group: %s asked to start a group (%s fits)", s.Name, next.Name)
		return
	}
	w.mercGivesWayLocked(next)
	if g := w.groups[next.GroupID]; next.GroupID != 0 && g != nil { // of it alone
		delete(w.groups, g.ID)
		next.GroupID = 0
		w.sendGroupRemoved(next, 8) // CLIENT's case with no word
	}
	w.askLocked(next, s, ns, ask, s.Name)
	w.autoSayLocked(next, fmt.Sprintf(autoInviteLine, role, s.Name))
	log.Printf("Auto-group: %s invites %s (level %d, %s)", s.Name, next.Name, next.Level, role)
}

// autoExpireLocked ends the queue's boxes no one answered in time, and those whose asker or
// asked is gone or grouped since.
func (w *World) autoExpireLocked(now time.Time) {
	for to, set := range w.invites {
		p := w.Players[to]
		for from, ask := range set {
			if !ask.autoWaiting() {
				continue
			}
			by := w.Players[from]
			if p == nil || by == nil || p.GroupID != 0 {
				delete(set, from)
				continue
			}
			if now.Before(ask.autoUntil) {
				continue
			}
			delete(set, from)
			w.autoLeaveLocked(p, autoExpiredLine)
			if by != p {
				w.autoSayLocked(by, fmt.Sprintf(autoNoAnswerLine, p.Name))
			}
		}
	}
}

// autoDeclinedLocked is p's answer other than yes to the queue's box.
func (w *World) autoDeclinedLocked(p *Player, why byte) {
	line := autoDeclinedLine
	if why == 2 {
		line = autoBusyLine
	}
	w.autoLeaveLocked(p, line)
	w.autoGroupNext = time.Time{}
}

// autoYesRefusedLocked reports p's yes to the queue's invitation of g too late: the group
// changed since, and p no longer fits. p keeps its place in the queue.
func (w *World) autoYesRefusedLocked(p *Player, g *Group) bool {
	if leader := w.leaderOfLocked(g); leader != nil && w.autoFitsLocked(w.autoMembersLocked(leader), p) {
		return false
	}
	w.sendGroupRemoved(p, 8)
	w.autoSayLocked(p, autoTakenLine)
	return true
}

// autoGroupedLocked is p in another's group, whoever asked it: its wait is over.
func (w *World) autoGroupedLocked(p *Player) {
	w.autoLeaveLocked(p, "")
	w.autoGroupNext = time.Time{}
}
