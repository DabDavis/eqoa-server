package entity

import (
	"math/rand"
	"strings"
	"testing"
	"time"
)

// autoRig is a raidRig with the queue open and its players' classes and levels set, all of
// them queued in order.
type autoRig struct {
	*raidRig
	now time.Time
}

type autoWho struct{ class, level int }

const (
	aWar, aRog, aCle, aWiz = 0, 6, 9, 13
)

func newAutoRig(t *testing.T, who ...autoWho) *autoRig {
	t.Helper()
	r := &autoRig{raidRig: newRaidRig(t, len(who), 10), now: time.Now()}
	r.w.SetAutoGroup(true)
	for i, x := range who {
		r.p[i].Class, r.p[i].Level = x.class, x.level
		r.queue(i)
	}
	r.drainAll()
	return r
}

func (r *autoRig) queue(i int) {
	r.t.Helper()
	r.w.SetLFG(r.sess[i], true)
	if !r.w.JoinAutoGroup(r.sess[i]) {
		r.t.Fatalf("%s could not queue", r.p[i].Name)
	}
	r.p[i].autoSince = r.now.Add(time.Duration(i-100) * time.Second)
}

func (r *autoRig) run(d time.Duration) {
	r.w.mu.Lock()
	defer r.w.mu.Unlock()
	r.now = r.now.Add(d)
	r.w.autoGroupNext = time.Time{}
	r.w.autoGroupSystem(r.now)
}

// boxes is each player's box up from the queue, by who it is from.
func (r *autoRig) boxes() map[string]string {
	out := map[string]string{}
	for to, set := range r.w.invites {
		for from, ask := range set {
			if ask.autoWaiting() {
				out[r.w.Players[to].Name] = r.w.Players[from].Name
			}
		}
	}
	return out
}

func (r *autoRig) wantBox(to, from int) {
	r.t.Helper()
	if b := r.boxes(); len(b) != 1 || b[r.p[to].Name] != r.p[from].Name {
		r.t.Fatalf("boxes %v, want only %s's from %s", b, r.p[to].Name, r.p[from].Name)
	}
}

func (r *autoRig) wantNone() {
	r.t.Helper()
	r.run(0)
	if b := r.boxes(); len(b) != 0 {
		r.t.Fatalf("boxes %v, want none", b)
	}
}

func (r *autoRig) start() {
	r.t.Helper()
	r.run(0)
	if b := r.boxes(); b["Ann"] != "Ann" { // those she has no place for may start one of their own
		r.t.Fatalf("boxes %v, want Ann's own", b)
	}
	r.accept(0, r.p[0])
}

func TestAutoGroupRoles(t *testing.T) {
	want := map[int]autoRole{0: autoTank, 2: autoTank, 3: autoTank, 7: autoHealer, 8: autoHealer, 9: autoHealer}
	for c := 0; c <= lastGameClass; c++ {
		r, ok := want[c]
		if !ok {
			r = autoDamage
		}
		if got := autoRoleOf(c); got != r {
			t.Errorf("class %d is a %s, want %s", c, autoRoleNames[got], autoRoleNames[r])
		}
	}
}

// Four who fit make one group of 1 tank, 1 healer and 2 damage dealers, one ordinary
// invitation at a time, the tank first; a second healer and a third damage dealer are left.
func TestAutoGroupFillsOneOfEach(t *testing.T) {
	r := newAutoRig(t, autoWho{aRog, 20}, autoWho{aCle, 20}, autoWho{aCle, 20}, autoWho{aWiz, 20}, autoWho{aWiz, 20}, autoWho{aWar, 20}, autoWho{aWar, 20})
	r.start()
	for _, i := range []int{5, 1, 3} {
		r.run(time.Second)
		if b := r.boxes(); b[r.p[i].Name] != "Ann" {
			t.Fatalf("boxes %v, want %s's from Ann", b, r.p[i].Name)
		}
		if got := r.boxFrom(i); got != "Ann" {
			t.Fatalf("%s's box: %q, want the group invite's", r.p[i].Name, got)
		}
		r.accept(i, r.p[0])
	}
	if g := r.raidOf(0); len(g.Members) != 4 || g.flagged {
		t.Fatalf("group %+v", g)
	}
	r.run(time.Second)
	for _, i := range []int{2, 4, 6} {
		if r.p[i].GroupID == r.p[0].GroupID || r.p[i].autoSince.IsZero() {
			t.Errorf("%s: group %d, queued %v", r.p[i].Name, r.p[i].GroupID, r.p[i].autoSince)
		}
	}
	if !r.p[5].autoSince.IsZero() {
		t.Error("one grouped is still queued")
	}
}

// The levels: within 4 of the starter, and every member in range of the others' experience.
func TestAutoGroupLevels(t *testing.T) {
	for _, tc := range []struct {
		starter, second, third int
		ok                     bool
	}{
		{10, 14, 6, false}, // in 4 of the 10, no experience beside the 14
		{10, 14, 7, false},
		{10, 14, 8, true},
		{10, 14, 15, false},
		{10, 14, 18, false},
		{10, 10, 6, true},
		{10, 10, 5, false},
		{50, 54, 46, true},
		{50, 54, 45, false},
	} {
		r := newAutoRig(t, autoWho{aRog, tc.starter}, autoWho{aWar, tc.second}, autoWho{aCle, tc.third})
		r.w.mu.Lock()
		got := r.w.autoFitsLocked(r.p[:2], r.p[2])
		r.w.mu.Unlock()
		if got != tc.ok {
			t.Errorf("%d and %d with a %d: %v, want %v", tc.starter, tc.second, tc.third, got, tc.ok)
		}
		// what fits is just what GroupExp pays: a kill at the top's own level
		if got && groupExp(max(tc.starter, tc.second, tc.third), min(tc.starter, tc.second, tc.third), []int{tc.starter, tc.second, tc.third}) == 0 {
			t.Errorf("%d, %d, %d fit and earn nothing", tc.starter, tc.second, tc.third)
		}
	}
	// played through: the 6 is never asked once the 14 is in
	r := newAutoRig(t, autoWho{aRog, 10}, autoWho{aWar, 14}, autoWho{aCle, 6})
	r.start()
	r.run(time.Second)
	r.wantBox(1, 0)
	r.accept(1, r.p[0])
	r.wantNone()
}

// The tank is the highest level that fits, and the others are taken from under it.
func TestAutoGroupPrefersATankOnTop(t *testing.T) {
	r := newAutoRig(t, autoWho{aRog, 30}, autoWho{aWar, 28}, autoWho{aWar, 33}, autoWho{aWar, 35}, autoWho{aCle, 34}, autoWho{aCle, 31})
	r.start()
	r.run(time.Second)
	if b := r.boxes(); b["Cal"] != "Ann" {
		t.Fatalf("boxes %v, want the 33 warrior's from Ann", b)
	}
	r.accept(2, r.p[0])
	r.run(time.Second)
	if b := r.boxes(); b["Fay"] != "Ann" {
		t.Fatalf("boxes %v, want the 31 cleric's from Ann (the 34 is over the tank)", b)
	}
}

// A no: out of the queue with the line, still registered, and the next asked.
func TestAutoGroupDecline(t *testing.T) {
	r := newAutoRig(t, autoWho{aRog, 20}, autoWho{aCle, 20}, autoWho{aCle, 20})
	r.start()
	r.run(time.Second)
	r.wantBox(1, 0)
	r.drainAll()
	r.w.GroupDecline(r.sess[1], r.w.IDSeenBy(r.sess[1], r.p[0]), 1)
	if !saidPart(r.heard(1), autoDeclinedLine) || !r.p[1].autoSince.IsZero() || !r.p[1].LFG {
		t.Fatalf("after a no: queued %v, registered %v", r.p[1].autoSince, r.p[1].LFG)
	}
	r.run(time.Second)
	r.wantBox(2, 0)
	// a manual invitation declined costs no place in the queue
	r.w.GroupDecline(r.sess[2], r.w.IDSeenBy(r.sess[2], r.p[0]), 1)
	r.queue(2)
	r.w.GroupInvite(r.sess[1], r.w.IDSeenBy(r.sess[1], r.p[2]))
	r.w.GroupDecline(r.sess[2], r.w.IDSeenBy(r.sess[2], r.p[1]), 1)
	if r.p[2].autoSince.IsZero() {
		t.Error("a no to a player's own invitation left the queue")
	}
}

// No answer in 2 minutes: out with the line, the next asked, and a late yes joins nothing.
func TestAutoGroupNoAnswer(t *testing.T) {
	r := newAutoRig(t, autoWho{aRog, 20}, autoWho{aCle, 20}, autoWho{aCle, 20})
	r.start()
	r.run(time.Second)
	r.run(autoGroupAnswer - time.Second)
	r.wantBox(1, 0)
	r.drainAll()
	r.run(time.Second)
	r.wantBox(2, 0)
	if !saidPart(r.heard(1), autoExpiredLine) || !r.p[1].autoSince.IsZero() {
		t.Fatal("one who did not answer is still queued")
	}
	if !saidPart(r.heard(0), "Bob did not answer") {
		t.Error("the starter was not told")
	}
	r.accept(1, r.p[0])
	if r.p[1].GroupID != 0 {
		t.Error("a late yes joined")
	}
	// the starter's own box runs out the same way
	q := newAutoRig(t, autoWho{aRog, 20}, autoWho{aCle, 20})
	q.run(0)
	q.wantBox(0, 0)
	q.run(autoGroupAnswer)
	if !q.p[0].autoSince.IsZero() || !saidPart(q.heard(0), autoExpiredLine) || len(q.boxes()) != 0 {
		t.Error("the starter's box did not run out")
	}
}

// Two each left alone in a group of one still find each other; one the starter invites by
// hand while the box is up closes the seat, and the late yes keeps its place in the queue.
func TestAutoGroupOfOneAndASeatFilled(t *testing.T) {
	r := newAutoRig(t, autoWho{aRog, 20}, autoWho{aCle, 20}, autoWho{aCle, 20})
	r.w.mu.Lock()
	r.w.formGroupLocked(r.p[0])
	r.w.formGroupLocked(r.p[1])
	r.w.mu.Unlock()
	r.run(0)
	r.wantBox(1, 0)
	r.join(0, 2)
	r.drainAll()
	r.accept(1, r.p[0])
	if r.p[1].GroupID != 0 || r.p[1].autoSince.IsZero() || !saidPart(r.heard(1), autoTakenLine) {
		t.Fatalf("a second healer: group %d, queued %v", r.p[1].GroupID, r.p[1].autoSince)
	}
}

// Nothing is asked with the queue closed, of players apart, ignoring one another or
// Hardcore beside not, dead, or unregistered.
func TestAutoGroupLeavesAlone(t *testing.T) {
	for name, f := range map[string]func(r *autoRig){
		"closed":  func(r *autoRig) { r.w.SetAutoGroup(false) },
		"world":   func(r *autoRig) { r.p[1].World = 3 },
		"dead":    func(r *autoRig) { r.p[1].HP = 0 },
		"ignored": func(r *autoRig) { r.w.social.deaf = map[uint32]map[string]bool{r.p[1].CharServerID: {"ann": true}} },
		"left":    func(r *autoRig) { r.w.SetLFG(r.sess[1], false) },
	} {
		r := newAutoRig(t, autoWho{aRog, 20}, autoWho{aCle, 20})
		f(r)
		r.run(0)
		if b := r.boxes(); len(b) != 0 {
			t.Errorf("%s: boxes %v", name, b)
		}
	}
}

// Leaving the group leaves the queue; the wait is kept over a restart.
func TestAutoGroupLeaveAndKeep(t *testing.T) {
	r := newAutoRig(t, autoWho{aRog, 20}, autoWho{aCle, 20})
	r.start()
	r.run(time.Second)
	r.accept(1, r.p[0])
	kp, ok := r.w.KeepPlayer(r.sess[0], r.now)
	if !ok || kp.AutoGroup != r.p[0].autoSince.UnixMilli() {
		t.Fatalf("kept %d, want %d", kp.AutoGroup, r.p[0].autoSince.UnixMilli())
	}
	r.drainAll()
	r.w.GroupLeave(r.sess[0])
	if !r.p[0].autoSince.IsZero() || !strings.Contains(strings.Join(r.heard(0), "\n"), "left the auto-group queue") {
		t.Error("one who left its group is still queued")
	}
}

// A crowd of every class and level answering as it likes: no group the queue makes ever
// breaks the seats, the levels or the experience range, and no one has two of its boxes.
func TestAutoGroupCrowd(t *testing.T) {
	names := raidNames
	defer func() { raidNames = names }()
	raidNames = nil
	for i := range 60 {
		raidNames = append(raidNames, "P"+string(rune('a'+i/26))+string(rune('a'+i%26)))
	}
	made, full := 0, 0
	for seed := range int64(8) {
		rnd := rand.New(rand.NewSource(seed))
		who := make([]autoWho, len(raidNames))
		for i := range who {
			who[i] = autoWho{rnd.Intn(15), 5 + rnd.Intn(26)}
		}
		r := newAutoRig(t, who...)
		for range 150 {
			r.run(time.Duration(5+rnd.Intn(20)) * time.Second)
			for i, p := range r.p {
				n, from := 0, (*Player)(nil)
				for id, ask := range r.w.invites[p.ServerID] {
					if ask.autoWaiting() {
						n, from = n+1, r.w.Players[id]
					}
				}
				if n > 1 {
					t.Fatalf("%s has %d boxes", p.Name, n)
				}
				switch x := rnd.Intn(10); {
				case n == 0 && p.autoSince.IsZero() && p.GroupID == 0 && x == 0:
					r.queue(i)
				case n == 0:
				case x < 4:
					r.accept(i, from)
				case x == 4:
					r.w.GroupDecline(r.sess[i], r.w.IDSeenBy(r.sess[i], from), 1)
				}
			}
			for _, g := range r.w.groups {
				seats, lo, hi := [3]int{}, 99, 0
				lead := r.w.Players[g.Members[0]]
				for _, id := range g.Members {
					m := r.w.Players[id]
					seats[autoRoleOf(m.Class)]++
					lo, hi = min(lo, m.Level), max(hi, m.Level)
					if max(m.Level-lead.Level, lead.Level-m.Level) > autoGroupLevels {
						t.Fatalf("a %d in a %d's group", m.Level, lead.Level)
					}
				}
				if seats[0] > 1 || seats[1] > 1 || seats[2] > 2 || lo < groupExpFloor(hi) {
					t.Fatalf("a group of %v, levels %d-%d", seats, lo, hi)
				}
			}
		}
		for _, g := range r.w.groups {
			if len(g.Members) > 1 {
				made++
			}
			if len(g.Members) == 4 {
				full++
			}
		}
	}
	if made == 0 || full == 0 {
		t.Fatalf("%d groups, %d full: the crowd proved nothing", made, full)
	}
	t.Logf("%d groups of two or more, %d full", made, full)
}
