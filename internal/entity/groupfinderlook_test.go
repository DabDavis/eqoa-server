package entity

import (
	"bytes"
	"encoding/binary"
	"encoding/hex"
	"fmt"
	"log"
	"math/rand"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/eqoa/server/internal/database"
	"github.com/eqoa/server/internal/protocol"
)

func (r *finderRig) look(i int, auto bool) { r.w.FinderLook(r.sess[i], auto) }
func (r *finderRig) looks(i int) bool      { return r.w.looking[r.p[i].ServerID] != nil }

// Auto join: a player with it goes into a group with it that wants it. The controls: either
// without it, a class or a level not wanted, or a level that would share no experience, and
// it waits on the list.
func TestFinderAutoJoin(t *testing.T) {
	for _, c := range []struct {
		name          string
		group, player bool
		class, level  int
		in            bool
	}{
		{"both", true, true, 9, 20, true},
		{"the group without", false, true, 9, 20, false},
		{"the player without", true, false, 9, 20, false},
		{"a class not wanted", true, true, 6, 20, false},
		{"a level not wanted", true, true, 9, 31, false},
		{"no experience shared", true, true, 9, 12, false},
	} {
		for _, first := range []bool{true, false} { // whichever came first
			r := newFinderRig(t, 0, c.class)
			r.p[1].Level = c.level
			if first {
				r.look(1, c.player)
			}
			r.list(0, c.group, fHealer, fNec)
			if !first {
				r.look(1, c.player)
			}
			r.pass()
			if r.with(0, 1) != c.in || r.looks(1) == c.in {
				t.Errorf("%s (looking first %v): in the group %v, on the list %v", c.name, first, r.with(0, 1), r.looks(1))
			}
		}
	}
}

// The group listed longest takes the one looking longest, and one seat takes one player.
// One who leaves is not put straight back, but may join again by hand; one dead is left be.
func TestFinderAutoJoinOrder(t *testing.T) {
	r := newFinderRig(t, 0, 3, 9, 7)
	now := time.Now()
	r.list(0, true, fHealer, fNec)
	r.list(1, true, fHealer, fNec)
	r.look(2, true)
	r.look(3, true)
	r.w.listings[r.p[1].ServerID].since = now.Add(-time.Minute)
	r.w.looking[r.p[3].ServerID].Since = now.Add(-time.Minute)
	r.pass()
	if !r.with(1, 3) || !r.with(0, 2) {
		t.Fatalf("groups %d %d %d %d", r.p[0].GroupID, r.p[1].GroupID, r.p[2].GroupID, r.p[3].GroupID)
	}
	r.w.GroupLeave(r.sess[3])
	r.look(3, true)
	r.pass()
	if r.p[3].GroupID != 0 {
		t.Error("put straight back in the group it left")
	}
	r.w.FinderJoin(r.sess[3], r.id(1))
	if !r.with(1, 3) {
		t.Error("could not join it by hand")
	}

	r = newFinderRig(t, 0, 9)
	r.list(0, true, fHealer)
	r.look(1, true)
	hp := r.p[1].HP
	r.p[1].HP = 0
	dead := r.p[1].IsDead()
	r.pass()
	if !dead || r.p[1].GroupID != 0 || !r.looks(1) {
		t.Errorf("dead %v, grouped %v, on the list %v", dead, r.p[1].GroupID != 0, r.looks(1))
	}
	r.p[1].HP = hp
	r.pass()
	if !r.with(0, 1) {
		t.Error("the control: alive, not put in")
	}
}

// Auto join turned on for a group lets in those asking it already, while there are seats.
func TestFinderAutoJoinLetsAskersIn(t *testing.T) {
	r := newFinderRig(t, 0, 9, 7, 11)
	r.list(0, false, fHealer, fNec)
	for i := 1; i < 4; i++ {
		r.w.FinderJoin(r.sess[i], r.id(0))
	}
	r.list(0, true, fHealer, fNec)
	if !r.with(0, 1) || r.p[2].GroupID != 0 || !r.with(0, 3) || r.listed(0) {
		t.Errorf("in: %v %v %v, listed %v", r.with(0, 1), r.with(0, 2), r.with(0, 3), r.listed(0))
	}
}

// What takes a player off the list: its word, a group of its own listed, any group it comes
// to be in, a logout. One in a group cannot be put on it.
func TestFinderLookEnds(t *testing.T) {
	r := newFinderRig(t, 0, 9, 7, 6)
	r.look(0, false)
	r.w.FinderLookOff(r.sess[0])
	if r.looks(0) {
		t.Error("on it after its word")
	}
	r.look(0, false)
	r.list(0, false, finderAllClasses)
	if r.looks(0) || !r.listed(0) {
		t.Error("looking and listed at once")
	}
	r.look(0, false)
	if !r.looks(0) || r.listed(0) {
		t.Error("listed and looking at once")
	}
	r.join(1, 0)
	r.pass()
	if r.looks(0) {
		t.Error("on it in a group")
	}
	r.look(0, true)
	if r.looks(0) {
		t.Error("put on it in a group")
	}
	r.look(2, false)
	r.w.RemovePlayerBySession(r.sess[2])
	if len(r.w.looking) != 0 {
		t.Error("on it after a logout")
	}
}

// An invitation from the list is the ordinary one, by its box, auto join or not: a yes makes
// the group. The controls: one not on the list, and one ignoring the inviter, get none.
func TestFinderInvite(t *testing.T) {
	r := newFinderRig(t, 0, 9, 7, 6)
	asked := func(i int) bool { return r.w.finderInvitedLocked(r.p[0], r.p[i]) }
	r.w.FinderInvite(r.sess[0], r.id(1))
	if asked(1) {
		t.Fatal("one not on the list was invited")
	}
	r.look(1, true)
	r.look(2, false)
	r.w.social.deaf = map[uint32]map[string]bool{r.p[2].CharServerID: {ignoreKey(r.p[0].Name): true}}
	r.w.FinderInvite(r.sess[0], r.id(2))
	if asked(2) {
		t.Error("one ignoring it was invited")
	}
	r.w.FinderInvite(r.sess[0], r.id(1))
	if !asked(1) || r.p[1].GroupID != 0 {
		t.Fatalf("invited %v, grouped %v", asked(1), r.p[1].GroupID != 0)
	}
	r.w.GroupAccept(r.sess[1], r.w.IDSeenBy(r.sess[1], r.p[0]))
	r.pass()
	if !r.with(0, 1) || r.looks(1) {
		t.Errorf("in %v, on the list still %v", r.with(0, 1), r.looks(1))
	}
	r.look(3, false)
	r.w.FinderInvite(r.sess[1], r.id(3)) // a member, not its leader
	if r.w.finderInvitedLocked(r.p[1], r.p[3]) {
		t.Error("a member who does not lead invited")
	}
}

// A keep restart keeps a player on the list, its auto join and its place.
func TestFinderLookKept(t *testing.T) {
	r := newFinderRig(t, 9)
	r.look(0, true)
	k, ok := r.w.KeepPlayer(r.sess[0], time.Now())
	r2 := newFinderRig(t, 9)
	r2.w.RestoreKeptPlayer(r2.sess[0], k, time.Now())
	if l := r2.w.looking[r2.p[0].ServerID]; !ok || l == nil || !l.Auto || !l.Since.Equal(r.w.looking[r.p[0].ServerID].Since) {
		t.Errorf("kept %v, put back %+v", ok, l)
	}
}

// A crowd with auto join: no group past four, no one on the list who is grouped or lists,
// and no pair left that auto join should have put together.
func TestFinderLookCrowd(t *testing.T) {
	joined := 0
	for seed := int64(0); seed < 40; seed++ {
		rnd := rand.New(rand.NewSource(seed))
		who := make([]int, 12)
		for i := range who {
			who[i] = rnd.Intn(15)
		}
		r := newFinderRig(t, who...)
		r.sess[11].SetFinderOpen(true)
		for i := range who {
			r.p[i].Level = 12 + rnd.Intn(16)
		}
		masks := []uint32{0, finderAllClasses, fTank, fHealer, fNec | fEnc}
		for step := 0; step < 200; step++ {
			a, b := rnd.Intn(12), rnd.Intn(12)
			switch rnd.Intn(8) {
			case 0, 1:
				r.list(a, rnd.Intn(3) > 0, masks[rnd.Intn(5)], masks[rnd.Intn(5)], masks[rnd.Intn(5)])
			case 2, 3:
				r.look(a, rnd.Intn(3) > 0)
			case 4:
				r.w.FinderInvite(r.sess[a], r.id(b))
			case 5:
				r.w.GroupAccept(r.sess[a], r.w.IDSeenBy(r.sess[a], r.p[b]))
			case 6:
				r.w.GroupLeave(r.sess[a])
			case 7:
				r.w.FinderLookOff(r.sess[a])
			}
			r.pass()
			r.pass() // one a group formed in the first leaves over goes in it in the next
			now := time.Now()
			for id, look := range r.w.looking {
				c := r.w.Players[id]
				if !r.w.autoAloneLocked(c) || r.w.listings[id] != nil {
					t.Fatalf("seed %d step %d: %s is on the list, grouped or listed", seed, step, c.Name)
				}
				for lid, l := range r.w.listings {
					p := r.w.Players[lid]
					if look.Auto && l.AtOnce && !r.w.finderPartedFromLocked(p, c, now) && r.w.finderFitsLocked(p, l, c) && r.w.finderShareLocked(p, c) {
						t.Fatalf("seed %d step %d: %s not put with %s", seed, step, c.Name, p.Name)
					}
				}
			}
			for a, la := range r.w.looking {
				for b, lb := range r.w.looking {
					p, c := r.w.Players[a], r.w.Players[b]
					if a != b && la.Auto && lb.Auto && r.w.autoFitsLocked([]*Player{p}, c) && !r.w.finderPartedFromLocked(p, c, now) {
						t.Fatalf("seed %d step %d: %s and %s look on, each alone", seed, step, p.Name, c.Name)
					}
				}
			}
			for _, g := range r.w.groups {
				if len(g.Members) > GroupWindowSize {
					t.Fatalf("seed %d step %d: a group of %d", seed, step, len(g.Members))
				}
				if len(g.Members) > 1 {
					joined++
				}
			}
			r.drainAll()
		}
	}
	if joined == 0 {
		t.Error("no one was ever grouped")
	}
}

// The bytes of the players looking and of a standing on the list, as the client's own test
// reads them (groupfinder.rs: the_servers_own_bytes).
func TestFinderLookWire(t *testing.T) {
	const (
		standing = "0101" + "1c" + "0000" + "000000000000000000000000" + "00000000" + "0000"
		players  = "01040302" + "d207000003000000426f62091401" + "d30700000300000043616c0b1402"
	)
	r := newFinderRig(t, 0, 9, 11)
	r.look(1, true)
	r.look(2, false)
	r.w.looking[r.p[1].ServerID].Since = time.Now().Add(-time.Minute)
	r.w.FinderInvite(r.sess[0], r.id(2))
	r.w.mu.Lock()
	defer r.w.mu.Unlock()
	if got := hex.EncodeToString(r.w.finderStandingLocked(r.p[1])); got != standing {
		t.Errorf("standing %s", got)
	}
	if got := hex.EncodeToString(r.w.finderPlayerPartsLocked(r.p[0], r.w.finderLookersLocked())[0]); got != players {
		t.Errorf("players %s", got)
	}
}

// Auto join filling a group's last seat while others have the window open: its listing goes
// in the middle of the pass that tells them.
func TestFinderAutoJoinFillsWhileWatched(t *testing.T) {
	r := newFinderRig(t, 0, 9, 7)
	r.sess[2].SetFinderOpen(true)
	r.list(0, true, fHealer)
	r.look(1, true)
	r.pass()
	if !r.with(0, 1) || r.listed(0) {
		t.Errorf("in %v, listed %v", r.with(0, 1), r.listed(0))
	}
}

// said is how many of player i's chat lines hold text, the queue emptied.
func (r *finderRig) said(i int, text string) (n int) {
	wide := make([]byte, 0, 2*len(text))
	for _, c := range []byte(text) {
		wide = append(wide, c, 0)
	}
	for _, m := range r.sess[i].Queue().GetPending() {
		if bytes.Contains(m.Data(), wide) {
			n++
		}
	}
	return n
}

// One kicked is not back in the group by auto join, nor by asking; the control is one who
// left, who may join by hand.
func TestFinderKickedStaysOut(t *testing.T) {
	r := newFinderRig(t, 0, 9, 7)
	r.list(0, true, fHealer, fHealer, fTank)
	r.w.FinderJoin(r.sess[1], r.id(0))
	r.w.FinderJoin(r.sess[2], r.id(0))
	r.w.mu.Lock()
	r.w.bootLocked(r.w.groups[r.p[0].GroupID], r.p[1])
	r.w.mu.Unlock()
	r.look(1, true)
	r.pass()
	r.w.FinderJoin(r.sess[1], r.id(0))
	if r.p[1].GroupID != 0 {
		t.Error("the one kicked is back")
	}
	r.w.GroupLeave(r.sess[2])
	r.w.FinderJoin(r.sess[2], r.id(0))
	if !r.with(0, 2) {
		t.Error("the control: the one who left could not join")
	}
	// the leader's stop and start does not let it back either
	r.w.FinderUnlist(r.sess[0])
	r.list(0, true, fHealer, fHealer, fTank)
	r.w.FinderJoin(r.sess[1], r.id(0))
	if r.p[1].GroupID != 0 {
		t.Error("back once the group was listed again")
	}
}

// Asking, taking it back and asking again tells the leader once; one who said no to an
// invitation is not asked again from the list.
func TestFinderIsNoNuisance(t *testing.T) {
	r := newFinderRig(t, 0, 9, 7)
	r.list(0, false, fHealer)
	r.drainAll()
	for range 10 {
		r.w.FinderJoin(r.sess[1], r.id(0))
		r.w.FinderTakeBack(r.sess[1], r.id(0))
	}
	if n := r.said(0, "asks to join"); n != 1 {
		t.Errorf("told %d times", n)
	}
	r.look(2, false)
	r.w.FinderInvite(r.sess[0], r.id(2))
	r.w.GroupDecline(r.sess[2], r.w.IDSeenBy(r.sess[2], r.p[0]), 1)
	r.w.FinderInvite(r.sess[0], r.id(2))
	if r.w.finderInvitedLocked(r.p[0], r.p[2]) {
		t.Error("invited again after its no")
	}
	if n := r.said(0, "said no to your invitation"); n != 1 {
		t.Errorf("the leader was told of its no %d times", n)
	}
}

// Auto join leaves one who has been still for long, and a group whose leader has, and tells
// it once; a step, or a press in the window, brings it back.
func TestFinderAutoJoinWaitsForTheAway(t *testing.T) {
	for _, away := range []int{0, 1} {
		r := newFinderRig(t, 0, 9)
		r.list(0, true, fHealer)
		r.look(1, true)
		long := time.Now().Add(-time.Hour)
		r.p[away].attend.since = long
		r.w.looking[r.p[1].ServerID].here.at = long
		r.w.listings[r.p[0].ServerID].here.at = long
		r.p[1-away].attend.since = time.Now()
		r.drainAll()
		r.pass()
		r.pass()
		if n := r.said(away, "Auto join is paused"); r.with(0, 1) || n != 1 {
			t.Errorf("player %d away: together %v, told %d times", away, r.with(0, 1), n)
		}
		r.p[away].attended(time.Now())
		r.pass()
		if !r.with(0, 1) {
			t.Errorf("player %d back: not put together", away)
		}
	}
}

// Put in a group by the finder as it says yes to another's box: the server has it in one
// group, and its client is told that one's roster and not that it is out.
func TestFinderYesCrossesAutoJoin(t *testing.T) {
	r := newFinderRig(t, 0, 9, 3)
	r.look(1, true)
	r.w.FinderInvite(r.sess[2], r.id(1))
	r.list(0, true, fHealer)
	r.pass()
	if !r.with(0, 1) {
		t.Fatal("not put in")
	}
	r.drainAll()
	r.w.GroupAccept(r.sess[1], r.w.IDSeenBy(r.sess[1], r.p[2]))
	var roster bool
	for _, m := range r.sess[1].Queue().GetPending() {
		switch protocol.GameOpcode(binary.LittleEndian.Uint16(m.Data())) {
		case protocol.OpcodeCreateGroup:
			roster = true
		case protocol.OpcodeRemoveGroupMember:
			t.Error("told it is out of the group")
		}
	}
	if !roster || !r.with(0, 1) || r.with(1, 2) {
		t.Errorf("roster %v, with the finder's %v, with the other's %v", roster, r.with(0, 1), r.with(1, 2))
	}
}

// A leader whose client knows of no group (back from a crash, its group of one kept) is told
// it is in one before the roster.
func TestFinderTellsTheLeaderToo(t *testing.T) {
	r := newFinderRig(t, 0, 9)
	r.w.mu.Lock()
	r.w.formGroupLocked(r.p[0])
	r.w.mu.Unlock()
	r.list(0, true, fHealer)
	r.drainAll()
	r.w.FinderJoin(r.sess[1], r.id(0))
	for _, m := range r.sess[0].Queue().GetPending() {
		d := m.Data()
		switch protocol.GameOpcode(binary.LittleEndian.Uint16(d)) {
		case protocol.OpcodeGroupFinderData:
			if d[3] == 3 {
				return
			}
		case protocol.OpcodeCreateGroup:
			t.Fatal("the roster came first")
		}
	}
	t.Error("not told")
}

// Players with auto join and no group listed are grouped with each other: who has looked
// longest leads, a tank, a healer and two damage dealers at most, the group listed for the
// roles it lacks, which fill it. The controls: one without auto join, a second tank, and one
// five levels off are left looking.
func TestFinderFormsGroups(t *testing.T) {
	r := newFinderRig(t, 6, 0, 9, 11, 3, 7, 1, 4)
	r.p[6].Level = 25
	r.look(0, true)
	r.look(1, true)
	r.look(4, true)
	r.look(5, false)
	r.look(6, true)
	for i := range r.p {
		if l := r.w.looking[r.p[i].ServerID]; l != nil {
			l.Since = time.Now().Add(time.Duration(i-60) * time.Second)
		}
	}
	r.drainAll()
	r.pass()
	if !r.with(0, 1) || r.p[4].GroupID != 0 || r.p[5].GroupID != 0 || r.p[6].GroupID != 0 {
		t.Fatalf("groups %d %d %d %d %d", r.p[0].GroupID, r.p[1].GroupID, r.p[4].GroupID, r.p[5].GroupID, r.p[6].GroupID)
	}
	if !r.w.autoLeadsLocked(r.p[0]) || !r.listed(0) || r.said(0, "you lead it") != 1 {
		t.Error("the one who looked longest does not lead a group that is listed")
	}
	r.look(2, true)
	r.look(3, true)
	r.pass()
	if !r.with(0, 2) || !r.with(0, 3) || r.listed(0) {
		t.Errorf("the healer %v and the necromancer %v in, listed still %v", r.with(0, 2), r.with(0, 3), r.listed(0))
	}

	// four at once make one group, not two pairs
	r = newFinderRig(t, 6, 11, 9, 0)
	for i := range r.p {
		r.look(i, true)
	}
	r.pass()
	if !r.with(0, 1) || !r.with(0, 2) || !r.with(0, 3) {
		t.Errorf("groups %d %d %d %d", r.p[0].GroupID, r.p[1].GroupID, r.p[2].GroupID, r.p[3].GroupID)
	}
}

// A listed group takes a player before one is formed; and those whose group ended, however
// it did, are not put straight back together.
func TestFinderFormsGroupsLast(t *testing.T) {
	r := newFinderRig(t, 0, 9, 6)
	r.list(0, true, fHealer)
	r.look(1, true)
	r.look(2, true)
	r.pass()
	if !r.with(0, 1) || r.p[2].GroupID != 0 {
		t.Fatal("the listed group did not take the healer")
	}
	for name, end := range map[string]func(r *finderRig){
		"its leader leaving": func(r *finderRig) { r.w.GroupLeave(r.sess[0]) },
		"its member leaving": func(r *finderRig) { r.w.GroupLeave(r.sess[1]) },
		"disbanded":          func(r *finderRig) { r.w.GroupDisband(r.sess[0]) },
		"the member kicked": func(r *finderRig) {
			r.w.mu.Lock()
			defer r.w.mu.Unlock()
			r.w.bootLocked(r.w.groups[r.p[0].GroupID], r.p[1])
		},
	} {
		r := newFinderRig(t, 0, 9, 7)
		r.look(0, true)
		r.look(1, true)
		r.pass()
		if !r.with(0, 1) {
			t.Fatalf("%s: never grouped", name)
		}
		end(r)
		r.look(0, true)
		r.look(1, true)
		r.pass()
		if r.with(0, 1) {
			t.Errorf("%s: put straight back together", name)
		}
		r.look(2, true)
		r.pass()
		if !r.with(0, 2) {
			t.Errorf("%s: the control: another healer was not", name)
		}
	}
}

// Who registered first has the place, whatever the others' levels: of three tanks the first,
// not the highest, in a group formed and in one listed.
func TestFinderFirstComeFirstServed(t *testing.T) {
	for _, listed := range []bool{false, true} {
		r := newFinderRig(t, 9, 0, 3, 2)
		for i, level := range []int{20, 18, 24, 22} {
			r.p[i].Level = level
		}
		if listed {
			r.list(0, true, fTank)
		} else {
			r.look(0, true)
		}
		for i := 3; i > 0; i-- { // the last to press is the first on the list below
			r.look(i, true)
		}
		for i, ago := range []int{90, 60, 30, 10} {
			if l := r.w.looking[r.p[i].ServerID]; l != nil {
				l.Since = time.Now().Add(-time.Duration(ago) * time.Second)
			}
		}
		r.pass()
		if !r.with(0, 1) || r.with(0, 2) || r.with(0, 3) {
			t.Errorf("listed %v: in %v %v %v", listed, r.with(0, 1), r.with(0, 2), r.with(0, 3))
		}
	}
}

// A fault in a pass is the finder's alone: the server goes on, the lists empty, and it works
// again.
func TestFinderFaultIsItsOwn(t *testing.T) {
	r := newFinderRig(t, 0, 9)
	r.list(0, true, fHealer)
	r.look(1, true)
	r.w.looking[r.p[1].ServerID] = nil // what no code leaves
	r.pass()
	if len(r.w.listings)+len(r.w.looking) != 0 {
		t.Fatal("the control: no fault")
	}
	r.list(0, true, fHealer)
	r.look(1, true)
	r.pass()
	if !r.with(0, 1) {
		t.Error("it does not work after")
	}
}

// Anything players and the world do to each other, in any order, windows open: no fault, no
// one in a group that does not hold it, none in two, no group past four, and nothing kept
// for one who is gone.
func TestFinderChaos(t *testing.T) {
	var out bytes.Buffer
	log.SetOutput(&out)
	defer log.SetOutput(os.Stderr)
	formed := false
	for seed := range int64(60) {
		rnd := rand.New(rand.NewSource(seed))
		who := make([]int, 12)
		for i := range who {
			who[i] = rnd.Intn(15)
		}
		out.Reset()
		r := newFinderRig(t, who...)
		in := make([]bool, 12)
		for i := range in {
			in[i] = true
			r.p[i].Level = 16 + rnd.Intn(8)
			r.sess[i].SetFinderOpen(rnd.Intn(2) == 0)
		}
		masks := []uint32{0, finderAllClasses, fTank, fHealer, fNec | fEnc}
		for step := range 300 {
			a, b := rnd.Intn(12), rnd.Intn(12)
			op := rnd.Intn(20)
			if !in[a] && op != 0 {
				continue
			}
			switch op {
			case 0: // out, or in again
				if in[a] {
					r.w.RemovePlayerBySession(r.sess[a])
				} else {
					r.p[a] = r.w.CreatePlayer(r.sess[a], r.record(a, 16+rnd.Intn(8)))
					r.p[a].Class, r.p[a].HP, r.p[a].MaxHP = who[a], 500, 500
				}
				in[a] = !in[a]
			case 1, 2, 3:
				r.look(a, rnd.Intn(4) > 0)
			case 4, 5:
				r.list(a, rnd.Intn(2) == 0, masks[rnd.Intn(5)], masks[rnd.Intn(5)], masks[rnd.Intn(5)])
			case 6:
				r.w.FinderJoin(r.sess[a], r.id(b))
			case 7:
				r.w.FinderAnswer(r.sess[a], r.id(b), rnd.Intn(3) > 0)
			case 8:
				r.w.FinderInvite(r.sess[a], r.id(b))
			case 9:
				if in[b] {
					r.w.GroupAccept(r.sess[a], r.w.IDSeenBy(r.sess[a], r.p[b]))
				}
			case 10:
				if in[b] {
					r.w.GroupDecline(r.sess[a], r.w.IDSeenBy(r.sess[a], r.p[b]), 1)
				}
			case 11:
				r.w.GroupLeave(r.sess[a])
			case 12:
				r.w.GroupDisband(r.sess[a])
			case 13:
				if in[b] {
					r.w.GroupBoot(r.sess[a], r.w.IDSeenBy(r.sess[a], r.p[b]))
				}
			case 14:
				r.p[a].HP = []int{0, 500}[rnd.Intn(2)]
			case 15:
				r.p[a].Level = 1 + rnd.Intn(60)
			case 16:
				r.w.FinderUnlist(r.sess[a])
				r.w.FinderLookOff(r.sess[a])
			case 17:
				r.w.SetLFG(r.sess[a], rnd.Intn(4) > 0)
			case 18:
				if rnd.Intn(4) > 0 {
					r.w.FinderOn(r.sess[a])
				} else {
					r.w.FinderOff(r.sess[a])
				}
			case 19:
				r.found(a)
			}
			r.pass()
			held := map[EntityID]uint32{}
			for id, g := range r.w.groups {
				if len(g.Members) > GroupWindowSize {
					t.Fatalf("seed %d step %d: a group of %d", seed, step, len(g.Members))
				}
				for _, m := range g.Members {
					if held[m] != 0 {
						t.Fatalf("seed %d step %d: %d in two groups", seed, step, m)
					}
					held[m] = id
				}
			}
			for id, p := range r.w.Players {
				if p.GroupID != held[id] {
					t.Fatalf("seed %d step %d op %d: %s says group %d, and %d holds it", seed, step, op, p.Name, p.GroupID, held[id])
				}
			}
			for id := range r.w.listings {
				if r.w.Players[id] == nil || r.w.looking[id] != nil {
					t.Fatalf("seed %d step %d: a listing of one gone or looking", seed, step)
				}
			}
			for i := range r.sess {
				r.sess[i].Queue().GetPending()
			}
		}
		if i := strings.Index(out.String(), "FAULT"); i >= 0 {
			t.Fatalf("seed %d: %s", seed, out.String()[i:min(i+1200, out.Len())])
		}
		formed = formed || strings.Contains(out.String(), "auto join starts a group")
	}
	if !formed {
		t.Error("the control: auto join never started a group")
	}
}

// A client gone or changed under the finder: nothing half done, no fault, and the rest as it
// was. The control: the same with the clients there.
func TestFinderClientGone(t *testing.T) {
	for name, lose := range map[string]func(r *finderRig, i int){
		"its session ended": func(r *finderRig, i int) { r.sm.RemoveSession(r.sess[i]) },
		"no finder now":     func(r *finderRig, i int) { r.sess[i].SetGroupFinder(false) },
		"none":              func(*finderRig, int) {},
	} {
		for i := range 2 {
			r := newFinderRig(t, 0, 9, 11, 6)
			r.p[2].Level = 40 // another's group, which must stand
			r.list(2, true, fTank)
			r.look(0, true)
			r.look(1, true)
			lose(r, i)
			r.pass()
			if r.with(0, 1) != (name == "none") || !r.listed(2) {
				t.Errorf("%s, player %d: together %v, the other's listing %v", name, i, r.with(0, 1), r.listed(2))
			}
			if name != "none" && (r.listed(0) || r.p[0].GroupID != 0 || r.p[1].GroupID != 0 || !r.looks(1-i)) {
				t.Errorf("%s, player %d: half done", name, i)
			}
			// seated by hand, gone since it was looked at
			r.w.mu.Lock()
			seated := r.w.finderSeatLocked(r.p[i], r.p[3])
			r.w.mu.Unlock()
			if seated != (name == "none") || (r.p[3].GroupID != 0) != seated {
				t.Errorf("%s, player %d: seated %v, in group %d", name, i, seated, r.p[3].GroupID)
			}
		}
	}
	// one with no client for a minute is off the lists
	r := newFinderRig(t, 0, 9)
	r.list(0, false, fHealer)
	r.look(1, false)
	for i := range 2 {
		r.sm.RemoveSession(r.sess[i])
	}
	r.pass()
	if !r.listed(0) || !r.looks(1) {
		t.Fatal("off at once")
	}
	r.w.listings[r.p[0].ServerID].here.gone = time.Now().Add(-2 * time.Minute)
	r.w.looking[r.p[1].ServerID].here.gone = time.Now().Add(-2 * time.Minute)
	r.pass()
	if r.listed(0) || r.looks(1) {
		t.Error("on still")
	}
}

// When the finder put a player in its group comes through a keep restart, and goes with the
// group: one invited after has none.
func TestFinderJoinedAtIsKept(t *testing.T) {
	r := newFinderRig(t, 0, 9)
	r.look(0, true)
	r.look(1, true)
	r.pass()
	at := r.w.FinderJoinedAt(r.p[1])
	if !r.with(0, 1) || at.IsZero() || !r.w.FinderJoinedAt(r.p[0]).IsZero() {
		t.Fatalf("together %v, joined %v, the leader %v", r.with(0, 1), at, r.w.FinderJoinedAt(r.p[0]))
	}
	k, ok := r.w.KeepPlayer(r.sess[1], time.Now())
	if !ok {
		t.Fatal("not kept")
	}
	r2 := newFinderRig(t, 0, 9)
	r2.w.RestoreKeptPlayer(r2.sess[1], k, time.Now())
	if got := r2.w.FinderJoinedAt(r2.p[1]); !got.Equal(at) {
		t.Errorf("restored %v, want %v", got, at)
	}
	r.w.GroupLeave(r.sess[1])
	r.w.GroupInvite(r.sess[0], r.w.IDSeenBy(r.sess[0], r.p[1]))
	r.w.GroupAccept(r.sess[1], r.w.IDSeenBy(r.sess[1], r.p[0]))
	if !r.with(0, 1) || !r.w.FinderJoinedAt(r.p[1]).IsZero() {
		t.Errorf("invited: together %v, joined %v", r.with(0, 1), r.w.FinderJoinedAt(r.p[1]))
	}
}

// BenchmarkFinderPass is a pass with 200 groups listed, 200 players looking and 200 windows
// open.
func BenchmarkFinderPass(b *testing.B) {
	t := &testing.T{}
	r := &finderRig{newRaidRig(t, 0, 20)}
	for i := range 600 {
		sess := r.open(i)
		c := &database.CharacterRecord{ServerID: raidID(i), CharName: fmt.Sprintf("Crowd%d", i), AccountID: 7 + i, Level: 20, X: 1000, Y: 10, Z: 1000}
		r.sess, r.p = append(r.sess, sess), append(r.p, r.w.CreatePlayer(sess, c))
		r.p[i].Class = i % 15
		r.sess[i].SetGroupFinder(true)
		switch i % 3 {
		case 0:
			r.list(i, false, fHealer, fTank, finderAllClasses)
		case 1:
			r.p[i].Class = 0 // all tanks: each is held against all, and none grouped
			r.look(i, true)
		case 2:
			r.sess[i].SetFinderOpen(true)
		}
	}
	r.drainAll()
	b.ResetTimer()
	for i := range b.N {
		r.p[0].Level = 19 + i%2 // a change: the list goes out to all
		r.pass()
		b.StopTimer()
		r.drainAll()
		b.StartTimer()
	}
}
