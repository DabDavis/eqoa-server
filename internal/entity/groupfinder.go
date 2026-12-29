package entity

import (
	"encoding/binary"
	"fmt"
	"log"
	"math"
	"math/bits"
	"slices"
	"strings"
	"time"

	"github.com/eqoa/server/internal/protocol"
	"github.com/eqoa/server/internal/session"
)

// The group finder (jibrish, 2026-12-27: "Groups need to be able to list themselves, so
// people can select them and join"). handlers/groupfinder.go takes a client's asks,
// protocol.OpcodeGroupFinderData has the messages.
//
//   - A player in no group, or one who leads its group, lists it: three wanted seats beside
//     its own (each a set of classes, any, or closed), the levels it takes, a note, and
//     whether those who fit join at once or ask first.
//   - Each player of the group takes the seat that wants its class; what is left is open. A
//     member leaving opens its seat again.
//   - A listing goes when the player logs out, takes it off, leaves its group, leads it no
//     more or raises a raid, and when no seat is open. A keep restart keeps it.
//   - Joining forms the group when there is none, and never asks a box of anyone.
//
// Players looking for a group, and auto join: groupfinderlook.go. Who is on the
// group search's register (lfg.go): groupfindercross.go. It is apart from the auto-group queue
// (autogroup.go).

// FinderSeats is how many seats a listing wants: the group's, but its leader's.
const FinderSeats = GroupWindowSize - 1

const (
	// finderAsksMost is how many may wait on one listing, finderAskedMost how many
	// groups one player may wait on.
	finderAsksMost  = 20
	finderAskedMost = 5
	// finderTurnedDown is how long one turned down may not ask the same listing again.
	finderTurnedDown = 5 * time.Minute
	// finderEvery is how often the clients are looked over for what changed, finderSoon
	// how soon after one did something.
	finderEvery = time.Second
	finderSoon  = 250 * time.Millisecond
	// finderAwayAfter is how long one may stand still and say nothing before auto join
	// leaves it, or its group, be.
	finderAwayAfter = 30 * time.Minute
	// finderGoneAfter is how long one with no client keeps its place on a list, finderBehind
	// how many messages a client may have waiting and still be sent the lists.
	finderGoneAfter = time.Minute
	finderBehind    = 100
	// finderPartBytes is the most of one part of the list, never cut in pieces
	// (session.MaxFragmentSize).
	finderPartBytes = 1100
	// finderAllClasses is a seat for anyone.
	finderAllClasses = 1<<15 - 1
)

const (
	finderListedLine  = "Your group is listed in the group finder."
	finderOffLine     = "Your group is off the group finder."
	finderFullLine    = "Your group is full and off the group finder."
	finderLeftLine    = "You left the group: its listing is off the group finder."
	finderLedLine     = "Your listing is off the group finder: only a group's leader can list it."
	finderGoneLine    = "That group is no longer listed."
	finderNoFitLine   = "That group is not looking for your class and level."
	finderGroupedLine = "Leave your group before joining another."
	finderAskGoneLine = "That player is no longer asking to join."
	finderBusyLine    = "That group has too many players asking to join. Try again soon."
	finderAskedLine   = "You are asking to join %d groups already: take one back first."
	finderAgainLine   = "That group turned you down. You can ask it again in a few minutes."
	finderCannotLine  = "Only a group's leader, or a player in no group, can list a group."
	finderRaidLine    = "A raid can't be listed in the group finder."
	finderNoSeatLine  = "Choose at least one seat to fill."
)

var finderRGB = [3]byte{150, 200, 255}

// GroupListing is what a player lists its group with.
type GroupListing struct {
	AtOnce   bool                `json:"at_once,omitempty"` // those who fit join without asking
	Min, Max int                 // the levels taken
	Seats    [FinderSeats]uint32 // 1 << class each, 0 closed
	Note     string              `json:",omitempty"`
}

type groupListing struct {
	GroupListing
	since  time.Time
	asking []EntityID // those asking to join, the first first
	here   finderHere
}

// finderSeating puts the players of a group (their classes) in a listing's seats, each its
// own: the most that fit, the choosiest seats first. It is each player's seat (-1: more
// players than seats), and how many sit in one that does not want them.
func finderSeating(seats [FinderSeats]uint32, classes []int) (at []int, misfits int) {
	if len(classes) > FinderSeats {
		classes = classes[:FinderSeats]
	}
	best := math.MaxInt
	cur := make([]int, len(classes))
	var try func(i, used, cost, bad int)
	try = func(i, used, cost, bad int) {
		if i == len(classes) {
			if cost < best {
				best, misfits, at = cost, bad, slices.Clone(cur)
			}
			return
		}
		for s, mask := range seats {
			if used&(1<<s) != 0 {
				continue
			}
			cur[i] = s
			if lfgBit(mask, classes[i]) {
				try(i+1, used|1<<s, cost+bits.OnesCount32(mask), bad)
			} else { // a closed seat first, then the one that wants the most
				n := bits.OnesCount32(mask)
				if n == 0 {
					n = 32
				}
				try(i+1, used|1<<s, cost+1000+32-n, bad+1)
			}
		}
	}
	try(0, 0, 0, 0)
	return at, misfits
}

// finderPlayersLocked is the players grouped with p, but p.
func (w *World) finderPlayersLocked(p *Player) []*Player { return w.autoMembersLocked(p)[1:] }

func finderClasses(ps []*Player) []int {
	out := make([]int, len(ps))
	for i, p := range ps {
		out[i] = WireClass(p.Class)
	}
	return out
}

// finderOpenLocked is how many of a listing's seats are still open.
func (w *World) finderOpenLocked(p *Player, l *groupListing) int {
	members := w.finderPlayersLocked(p)
	if len(members) >= FinderSeats {
		return 0
	}
	at, _ := finderSeating(l.Seats, finderClasses(members))
	n := 0
	for s, mask := range l.Seats {
		if mask != 0 && !slices.Contains(at, s) {
			n++
		}
	}
	return n
}

// finderWantsLocked is the classes p's listing wants: those with a seat that takes none from
// a member who fits one.
func (w *World) finderWantsLocked(p *Player, l *groupListing) (wants uint32) {
	if w.finderOpenLocked(p, l) == 0 {
		return 0
	}
	classes := finderClasses(w.finderPlayersLocked(p))
	_, before := finderSeating(l.Seats, classes)
	for c := range 15 {
		if _, after := finderSeating(l.Seats, append(classes, c)); after == before {
			wants |= 1 << c
		}
	}
	return wants
}

// takes reports c's level and class taken by a listing that wants these classes.
func (l *groupListing) takes(wants uint32, c *Player) bool {
	return c.Level >= l.Min && c.Level <= l.Max && lfgBit(wants, WireClass(c.Class))
}

// finderFitsLocked reports c wanted by p's listing.
func (w *World) finderFitsLocked(p *Player, l *groupListing, c *Player) bool {
	return l.takes(w.finderWantsLocked(p, l), c)
}

// finderApartLocked reports two players who may not be grouped: Hardcore with not, or one
// ignoring the other.
func (w *World) finderApartLocked(a, b *Player) bool {
	// most ignore no one: asked first, for every pair of a crowd
	da, db := w.social.deaf[a.CharServerID], w.social.deaf[b.CharServerID]
	return HardcoreMismatch(a, b) || len(da) > 0 && da[ignoreKey(b.Name)] || len(db) > 0 && db[ignoreKey(a.Name)]
}

// finderShutLocked reports c kept from p's group by anyone in it.
func (w *World) finderShutLocked(p, c *Player) bool {
	return slices.ContainsFunc(w.autoMembersLocked(p), func(m *Player) bool { return m != c && w.finderApartLocked(m, c) })
}

func (w *World) finderSayLocked(p *Player, line string) {
	if s := w.sessionOfLocked(p); s != nil && line != "" {
		w.sendColoredLocked(s, line, finderRGB)
	}
}

func (w *World) finderRefuseLocked(sess *session.Session, line string) {
	w.sendColoredLocked(sess, line, castRefusalRGB)
}

// listLocked keeps p's listing l, those asking kept when it had one.
func (w *World) listLocked(p *Player, l GroupListing) {
	if w.listings == nil {
		w.listings = map[EntityID]*groupListing{}
	}
	if old := w.listings[p.ServerID]; old != nil {
		old.GroupListing = l
		return
	}
	w.listings[p.ServerID] = &groupListing{GroupListing: l, since: time.Now()}
}

// unlistLocked takes p's listing off, telling it line and those asking that it is gone. It
// reports whether there was one. Must be called with the lock held.
func (w *World) unlistLocked(p *Player, line string) bool {
	l := w.listings[p.ServerID]
	if l == nil {
		return false
	}
	delete(w.listings, p.ServerID)
	w.registerEndsLocked(p) // groupfindercross.go
	w.finderSayLocked(p, line)
	for _, id := range l.asking {
		if c := w.Players[id]; c != nil && c != p {
			w.finderSayLocked(c, p.Name+"'s group is no longer listed.")
		}
	}
	log.Printf("Group finder: %s's listing is off", p.Name)
	return true
}

// finderGoneLocked is p out of the world: its listing and what it asked go.
func (w *World) finderGoneLocked(p *Player) {
	w.unlistLocked(p, "")
	w.finderAsksOffLocked(p)
	delete(w.looking, p.ServerID)
}

// finderAsksOffLocked takes back all p asks to join.
func (w *World) finderAsksOffLocked(p *Player) {
	for _, l := range w.listings {
		l.asking = slices.DeleteFunc(l.asking, func(id EntityID) bool { return id == p.ServerID })
	}
}

// finderMayNotListLocked is why p may not list a group, or "".
func (w *World) finderMayNotListLocked(p *Player) string {
	g := w.groups[p.GroupID]
	switch {
	case !w.autoLeadsLocked(p):
		return finderCannotLine
	case g != nil && (g.flagged || g.isRaid() || raidingLocked(g)):
		return finderRaidLine
	case len(w.finderPlayersLocked(p)) >= FinderSeats:
		return "Your group is full."
	}
	return ""
}

// FinderList lists the session's group, or changes its listing. The note is as it may be
// shown (handlers/groupfinder.go holds it to the word filter).
func (w *World) FinderList(sess *session.Session, l GroupListing) {
	w.mu.Lock()
	defer w.mu.Unlock()
	p := w.finderPlayerLocked(sess)
	if p == nil {
		return
	}
	if why := w.finderMayNotListLocked(p); why != "" {
		w.finderRefuseLocked(sess, why)
		return
	}
	l.Min, l.Max = min(max(l.Min, 1), 60), min(max(l.Max, 1), 60)
	if l.Min > l.Max {
		l.Min, l.Max = l.Max, l.Min
	}
	for i := range l.Seats {
		l.Seats[i] &= finderAllClasses
	}
	l.Note = strings.ToValidUTF8(l.Note, "")
	if w.finderOpenLocked(p, &groupListing{GroupListing: l}) == 0 {
		w.finderRefuseLocked(sess, finderNoSeatLine)
		return
	}
	new := w.listings[p.ServerID] == nil
	w.listLocked(p, l)
	w.listings[p.ServerID].here.press()
	w.finderAsksOffLocked(p) // it fills its own now
	delete(w.looking, p.ServerID)
	if new {
		w.finderSayLocked(p, finderListedLine)
	}
	log.Printf("Group finder: %s lists seats %x, levels %d-%d, at once %v: %q", p.Name, l.Seats, l.Min, l.Max, l.AtOnce, l.Note)
	if l.AtOnce {
		w.finderSeatAskingLocked(p)
	}
	w.finderSoonLocked()
}

// FinderUnlist takes the session's listing off.
func (w *World) FinderUnlist(sess *session.Session) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if p := w.finderPlayerLocked(sess); p != nil && w.unlistLocked(p, finderOffLine) {
		w.seekOffLocked(p) // the search's register too (groupfindercross.go)
		w.finderSoonLocked()
	}
}

// FinderJoin joins the group leader listed, or asks to.
func (w *World) FinderJoin(sess *session.Session, leader uint32) {
	w.mu.Lock()
	defer w.mu.Unlock()
	c, p := w.finderPlayerLocked(sess), w.Players[EntityID(leader)]
	if c == nil {
		return
	}
	l := w.listings[EntityID(leader)]
	if p == nil || p == c || l == nil || w.finderReadyLocked(p) == nil || w.finderMayNotListLocked(p) != "" || w.finderShutLocked(p, c) {
		w.finderRefuseLocked(sess, finderGoneLine)
		return
	}
	if !w.autoAloneLocked(c) {
		w.finderRefuseLocked(sess, finderGroupedLine)
		return
	}
	if !w.finderFitsLocked(p, l, c) {
		w.finderRefuseLocked(sess, finderNoFitLine)
		return
	}
	if w.finderPastLocked(p, c).turned.After(time.Now()) {
		w.finderRefuseLocked(sess, finderAgainLine)
		return
	}
	if l.AtOnce {
		w.finderSeatLocked(p, c)
		return
	}
	if slices.Contains(l.asking, c.ServerID) {
		return
	}
	asked := 0
	for _, o := range w.listings {
		if slices.Contains(o.asking, c.ServerID) {
			asked++
		}
	}
	switch {
	case asked >= finderAskedMost:
		w.finderRefuseLocked(sess, fmt.Sprintf(finderAskedLine, asked))
		return
	case len(l.asking) >= finderAsksMost:
		w.finderRefuseLocked(sess, finderBusyLine)
		return
	}
	l.asking = append(l.asking, c.ServerID)
	// asked, taken back and asked again, it is said once
	if past := w.finderPastLocked(p, c); !past.asked.After(time.Now()) {
		past.asked = time.Now().Add(finderTurnedDown)
		w.finderSayLocked(p, fmt.Sprintf("%s (level %d %s) asks to join your group. Open the group finder to answer.", c.Name, c.Level, ClassName(c.Class)))
	}
	w.finderSoonLocked()
	w.finderSayLocked(c, fmt.Sprintf("You asked to join %s's group.", p.Name))
	log.Printf("Group finder: %s asks to join %s", c.Name, p.Name)
}

// FinderTakeBack takes back the session's asking of leader's group.
func (w *World) FinderTakeBack(sess *session.Session, leader uint32) {
	w.mu.Lock()
	defer w.mu.Unlock()
	c, l := w.finderPlayerLocked(sess), w.listings[EntityID(leader)]
	if c == nil || l == nil {
		return
	}
	l.asking = slices.DeleteFunc(l.asking, func(id EntityID) bool { return id == c.ServerID })
	w.finderSoonLocked()
}

// FinderAnswer is the session's answer to one asking to join its group.
func (w *World) FinderAnswer(sess *session.Session, player uint32, yes bool) {
	w.mu.Lock()
	defer w.mu.Unlock()
	p, id := w.finderPlayerLocked(sess), EntityID(player)
	if p == nil {
		return
	}
	w.finderSoonLocked()
	l, c := w.listings[p.ServerID], w.Players[id]
	if l == nil || c == nil || !slices.Contains(l.asking, id) {
		w.finderRefuseLocked(sess, finderAskGoneLine)
		return
	}
	l.here.press()
	drop := func() { l.asking = slices.DeleteFunc(l.asking, func(a EntityID) bool { return a == id }) }
	if !yes {
		drop()
		w.finderPastLocked(p, c).turned = time.Now().Add(finderTurnedDown)
		w.finderSayLocked(c, p.Name+"'s group turned you down.")
		return
	}
	switch why := w.finderMayNotListLocked(p); {
	case why != "":
		w.finderRefuseLocked(sess, why)
	case !w.autoAloneLocked(c) || w.finderShutLocked(p, c) || w.finderReadyLocked(c) == nil:
		drop()
		w.finderRefuseLocked(sess, c.Name+" can't join your group now.")
	case !w.finderFitsLocked(p, l, c):
		// the leader changed its mind on the seats since, or they are taken: it says
		w.finderRefuseLocked(sess, fmt.Sprintf("No open seat takes %s, a level %d %s.", c.Name, c.Level, ClassName(c.Class)))
	default:
		w.finderSeatLocked(p, c)
	}
}

// FinderJoinedAt is when the group finder put p in the group it is in, zero when it came in
// any other way: what the group killed before is not its to loot (handlers/lootrights.go).
func (w *World) FinderJoinedAt(p *Player) time.Time {
	w.mu.RLock()
	defer w.mu.RUnlock()
	return p.finderJoined
}

// finderSeatLocked puts c, who fits, in p's group, formed when there is none. Each client
// is told it is in a group before its roster (OpcodeGroupFinderData's 3). Either's client
// gone since it was looked at (a session ends outside the world's lock), nothing is done and
// it reports false.
func (w *World) finderSeatLocked(p, c *Player) bool {
	ps, cs := w.finderReadyLocked(p), w.finderReadyLocked(c)
	if ps == nil || cs == nil {
		return false
	}
	in := func(s *session.Session) { queueOurs(s, protocol.OpcodeGroupFinderData, []byte{1, 3}) }
	w.unlistLocked(c, "")
	w.finderAsksOffLocked(c)
	delete(w.looking, c.ServerID)
	delete(w.looking, p.ServerID)
	w.mercGivesWayLocked(c)
	if g := w.groups[c.GroupID]; c.GroupID != 0 && g != nil { // of it alone
		delete(w.groups, g.ID)
		w.sendGroupRemoved(c, 8) // CLIENT's case with no word
	}
	c.GroupID = 0
	// said to one in a group already too: a leader back from a crash, its group of one kept,
	// has a client that knows of none
	in(ps)
	g := w.groups[p.GroupID]
	if g == nil {
		g = w.formGroupLocked(p)
	}
	in(cs)
	log.Printf("Group finder: %s joins %s", c.Name, p.Name)
	w.joinGroupLocked(cs, c, g, p.Name)
	c.finderJoined = time.Now()
	if past := w.finderPastLocked(p, c); !past.joined.After(time.Now()) {
		past.joined = time.Now().Add(finderTurnedDown)
		w.finderSayLocked(p, fmt.Sprintf("%s (level %d %s) joined your group.", c.Name, c.Level, ClassName(c.Class)))
	}
	line := fmt.Sprintf("You joined %s's group.", p.Name)
	if at := w.finderPlaceLocked(p); at != "" {
		line = fmt.Sprintf("You joined %s's group. %s is in %s.", p.Name, p.Name, at)
	}
	w.finderSayLocked(c, line)
	w.lootRuleOnJoinLocked(g, c) // grouploot.go
	w.finderTendLocked(p)
	return true
}

// finderTendLocked takes p's listing off when it no longer stands, and drops those asking
// who are gone or grouped since.
func (w *World) finderTendLocked(p *Player) {
	l := w.listings[p.ServerID]
	if l == nil {
		return
	}
	g := w.groups[p.GroupID]
	switch {
	case w.finderGoneFromLocked(p, &l.here):
		w.unlistLocked(p, "")
	case !w.autoLeadsLocked(p):
		w.unlistLocked(p, finderLedLine)
	case g != nil && (g.flagged || g.isRaid() || raidingLocked(g)):
		w.unlistLocked(p, finderRaidLine)
	case w.finderOpenLocked(p, l) == 0:
		w.unlistLocked(p, finderFullLine)
	}
	l.asking = slices.DeleteFunc(l.asking, func(id EntityID) bool {
		c := w.Players[id]
		return c == nil || !w.autoAloneLocked(c)
	})
}

// groupFinderSystem tends the listings and tells each client with the window what changed.
// Must be called with the lock held.
func (w *World) groupFinderSystem(now time.Time) {
	if w.SessionManager == nil || now.Before(w.finderNext) {
		return
	}
	w.finderNext = now.Add(finderEvery)
	defer w.finderCrashedLocked()
	for k, past := range w.finderPast {
		if past.over(now) {
			delete(w.finderPast, k)
		}
	}
	ids := make([]EntityID, 0, len(w.listings))
	for id := range w.listings {
		ids = append(ids, id)
	}
	for _, id := range ids {
		if p := w.Players[id]; p != nil {
			w.finderTendLocked(p)
		} else {
			delete(w.listings, id)
		}
	}
	ids = slices.DeleteFunc(ids, func(id EntityID) bool { return w.listings[id] == nil })
	slices.SortFunc(ids, func(a, b EntityID) int { // the newest first
		if c := w.listings[b].since.Compare(w.listings[a].since); c != 0 {
			return c
		}
		return int(int64(a) - int64(b))
	})
	w.finderAutoLocked(ids, now)
	w.finderFormLocked(now)
	w.registerTendLocked()
	lookers, rows := w.finderShownLocked(w.finderLookersLocked()), w.finderRowsLocked(ids) // some are full now
	w.SessionManager.ForEach(func(s *session.Session) bool {
		has, open := s.GroupFinder()
		if !has || !s.CharacterInWorld() {
			return true
		}
		p := w.sessionPlayerLocked(s)
		if p == nil {
			return true
		}
		if body := w.finderStandingLocked(p); s.TakeFinderStanding(string(body)) {
			queueOurs(s, protocol.OpcodeGroupFinderData, body)
		}
		if open && s.Queue().PendingCount() < finderBehind { // one behind gets the newest later
			parts := append(w.finderListPartsLocked(p, rows), w.finderPlayerPartsLocked(p, lookers)...)
			var whole strings.Builder
			for _, b := range parts {
				whole.Write(b)
			}
			if s.TakeFinderList(whole.String()) {
				for _, b := range parts {
					queueOurs(s, protocol.OpcodeGroupFinderData, b)
				}
			}
		}
		return true
	})
}

func finderString(b []byte, s string) []byte {
	return append(binary.LittleEndian.AppendUint32(b, uint32(len(s))), s...)
}

// finderStandingLocked is OpcodeGroupFinderData's kind 1 for p.
func (w *World) finderStandingLocked(p *Player) []byte {
	var flags byte
	var l groupListing
	if kept := w.listings[p.ServerID]; kept != nil {
		l, flags = *kept, 1
		if l.AtOnce {
			flags |= 2
		}
	}
	if w.finderMayNotListLocked(p) == "" {
		flags |= 4
	}
	if look := w.looking[p.ServerID]; look != nil {
		flags |= 8
		if look.Auto {
			flags |= 16
		}
	} else if w.finderRegisteredLocked(p) {
		flags |= 8
	}
	b := []byte{1, 1, flags, byte(l.Min), byte(l.Max)}
	for _, s := range l.Seats {
		b = binary.LittleEndian.AppendUint32(b, s)
	}
	b = finderString(b, l.Note)
	members := w.finderPlayersLocked(p)
	members = members[:min(len(members), FinderSeats)]
	at, _ := finderSeating(l.Seats, finderClasses(members))
	b = append(b, byte(len(members)))
	for i, m := range members {
		b = append(finderString(b, m.Name), byte(WireClass(m.Class)), byte(m.Level), byte(at[i]))
	}
	n := len(b)
	b = append(b, 0)
	for _, id := range l.asking {
		if c := w.Players[id]; c != nil {
			b = binary.LittleEndian.AppendUint32(b, uint32(id))
			b = append(finderString(b, c.Name), byte(WireClass(c.Class)), byte(c.Level))
			b[n]++
		}
	}
	return b
}

// finderRow is a listing as every client is sent it, but for its flags: made once a pass.
type finderRow struct {
	id         EntityID
	p          *Player
	l          *groupListing
	wants      uint32
	head, note []byte
}

// finderRowsLocked is the rows of the listings of ids that still stand.
func (w *World) finderRowsLocked(ids []EntityID) []finderRow {
	out := make([]finderRow, 0, len(ids))
	for _, id := range ids {
		p, l := w.Players[id], w.listings[id]
		if p == nil || l == nil || p.GMHidden || w.sessionOfLocked(p) == nil {
			continue
		}
		head := finderString(binary.LittleEndian.AppendUint32(nil, uint32(id)), p.Name)
		out = append(out, finderRow{id, p, l, w.finderWantsLocked(p, l), append(head, byte(l.Min), byte(l.Max)), finderString(nil, l.Note)})
	}
	return out
}

// finderListPartsLocked is OpcodeGroupFinderData's kind 2 for p, the listings it may see:
// not its own, nor one it is kept from.
func (w *World) finderListPartsLocked(p *Player, rows []finderRow) [][]byte {
	parts := [][]byte{{1, 2, 1, 0}}
	for _, o := range rows {
		if o.p == p || (p.GroupID != 0 && o.p.GroupID == p.GroupID) || w.finderShutLocked(o.p, p) {
			continue
		}
		var flags byte
		if o.l.AtOnce {
			flags |= 1
		}
		if slices.Contains(o.l.asking, p.ServerID) {
			flags |= 2
		}
		if o.l.takes(o.wants, p) {
			flags |= 4
		}
		parts = finderAddRow(parts, 2, slices.Concat(o.head, []byte{flags}, o.note))
	}
	parts[len(parts)-1][2] |= 2
	return parts
}
