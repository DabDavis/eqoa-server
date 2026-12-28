package entity

import (
	"strings"
	"testing"
)

// shown is the players the finder shows i, a name's flags after it.
func (r *finderRig) shown(i int) map[string]byte {
	r.w.mu.Lock()
	defer r.w.mu.Unlock()
	out := map[string]byte{}
	lookers := r.w.finderShownLocked(r.w.finderLookersLocked())
	body := ""
	for _, b := range r.w.finderPlayerPartsLocked(r.p[i], lookers) {
		body += string(b)
	}
	for _, p := range lookers {
		if at := strings.Index(body, p.Name); at >= 0 {
			out[p.Name] = body[at+len(p.Name)+2] // class, level, flags
		}
	}
	return out
}

func (r *finderRig) found(i int) string {
	rows, _ := r.w.LFGSearch(r.sess[i], LFGQuery{Classes: ^uint32(0), Races: ^uint32(0), MinLevel: 1, MaxLevel: 60})
	var names []string
	for _, row := range rows {
		names = append(names, row.Name)
	}
	return strings.Join(names, ",")
}

// One registered in the search is shown looking in the finder, without auto join, is never
// auto joined, and can be invited. Off it, or in a group, it is not. The control: one on
// neither.
func TestFinderShowsTheRegistered(t *testing.T) {
	r := newFinderRig(t, 0, 9, 7)
	r.sess[1].SetGroupFinder(false) // an older client's player too
	r.list(0, true, fHealer, fNec)
	name := r.p[1].Name
	if len(r.shown(0)) != 0 {
		t.Fatal("the control: shown before it registered")
	}
	r.w.SetLFG(r.sess[1], true)
	r.w.SetLFG(r.sess[2], true)
	r.pass()
	if got, ok := r.shown(0)[name]; !ok || got != 0 {
		t.Fatalf("shown %v with flags %d, want 0", ok, got)
	}
	if r.p[1].GroupID != 0 || r.p[2].GroupID != 0 {
		t.Fatal("auto join took one registered in the search")
	}
	r.w.mu.Lock()
	standing := r.w.finderStandingLocked(r.p[2])[2]
	r.w.mu.Unlock()
	if standing&(8|16) != 8 {
		t.Errorf("its own standing %#x: on the list, without auto join", standing)
	}
	r.w.FinderInvite(r.sess[0], r.id(1))
	if got := r.shown(0)[name]; got != 2 {
		t.Errorf("invited: flags %d", got)
	}
	r.w.GroupAccept(r.sess[1], r.w.IDSeenBy(r.sess[1], r.p[0]))
	r.pass()
	if _, ok := r.shown(0)[name]; !r.with(0, 1) || ok {
		t.Errorf("in the group %v, shown still %v", r.with(0, 1), ok)
	}
	r.w.FinderLookOff(r.sess[2]) // Stop looking
	if _, ok := r.shown(0)[r.p[2].Name]; ok || r.p[2].LFG {
		t.Error("off the finder, and registered still")
	}
}

// A search finds those the finder lists; off either is off both. The control: one on
// neither is not found.
func TestSearchFindsTheFinders(t *testing.T) {
	r := newFinderRig(t, 0, 9, 7, 6)
	r.look(1, true)
	r.list(2, false, fHealer)
	a, b := r.p[1].Name, r.p[2].Name
	if got := r.found(0); got != a+","+b {
		t.Fatalf("found %q, want %s and %s", got, a, b)
	}
	r.p[1].GMHidden = true
	if got := r.found(0); got != b {
		t.Errorf("a hidden GM: %q", got)
	}
	r.p[1].GMHidden = false
	for i := 1; i < 3; i++ {
		if _, was := r.w.SetLFG(r.sess[i], false); !was {
			t.Error("it was on none")
		}
	}
	if got := r.found(0); got != "" || r.looks(1) || r.listed(2) {
		t.Errorf("after Unregister: found %q, looks %v, listed %v", got, r.looks(1), r.listed(2))
	}
	if _, was := r.w.SetLFG(r.sess[3], false); was {
		t.Error("the control: it was on one")
	}
}

// The leader of a group who registers has it listed, for anyone who asks; its own listing
// stands. Unlisted, it is not registered.
func TestFinderListsTheRegisteredGroup(t *testing.T) {
	r := newFinderRig(t, 0, 9, 7, 6)
	r.list(0, true, fHealer, finderAllClasses)
	r.look(1, true)
	r.pass()
	if !r.with(0, 1) {
		t.Fatal("no group")
	}
	r.w.SetLFG(r.sess[0], true)
	if l := r.w.listings[r.p[0].ServerID]; l == nil || !l.AtOnce || l.Note != "Guk" {
		t.Fatalf("its own listing did not stand: %+v", l)
	}
	r.w.FinderUnlist(r.sess[0])
	if r.p[0].LFG {
		t.Error("unlisted, and registered still")
	}
	r.drainAll()
	r.w.SetLFG(r.sess[0], true)
	l := r.w.listings[r.p[0].ServerID]
	if l == nil || l.AtOnce || l.Min != 1 || l.Max != 60 || r.w.finderOpenLocked(r.p[0], l) != 2 {
		t.Fatalf("listed %+v", l)
	}
	if status, _ := r.w.SetLFG(r.sess[1], true); status != LFGNotLeader || r.p[1].LFG {
		t.Error("a member registered")
	}
	if r.said(0, finderListedLine) != 0 {
		t.Error("told twice: the search's own line says it")
	}
	r.w.FinderJoin(r.sess[2], r.id(0))
	if r.with(0, 2) {
		t.Error("in without asking")
	}
	r.w.FinderAnswer(r.sess[0], r.id(2), true)
	if !r.with(0, 2) {
		t.Error("not let in")
	}
}

// /lfg on and off.
func TestFinderOnAndOff(t *testing.T) {
	r := newFinderRig(t, 0, 9)
	r.w.FinderOn(r.sess[0])
	if !r.looks(0) || r.w.looking[r.p[0].ServerID].Auto || r.p[0].LFG || r.said(0, finderLookLine) != 1 {
		t.Fatal("/lfg on did not put it on the list, without auto join")
	}
	r.look(0, true)
	r.w.FinderOn(r.sess[0])
	if !r.w.looking[r.p[0].ServerID].Auto || r.said(0, finderOnLine) != 1 {
		t.Error("on again: auto join turned off, or nothing said")
	}
	r.p[0].LFG = true
	r.w.FinderOff(r.sess[0])
	if r.looks(0) || r.p[0].LFG || r.said(0, finderLookOffLine) != 1 {
		t.Error("/lfg off left it on one")
	}
	r.w.FinderOff(r.sess[0])
	if r.said(0, finderNotOnLine) != 1 {
		t.Error("off again")
	}
	r.list(0, true, fHealer, finderAllClasses)
	r.w.FinderOn(r.sess[0])
	if !r.listed(0) || r.looks(0) {
		t.Error("on took its own listing off")
	}
	r.look(1, true)
	r.pass()
	r.w.FinderOn(r.sess[1]) // a member
	if !r.with(0, 1) || r.looks(1) || r.listed(1) {
		t.Error("a member was put on a list")
	}
	r.w.FinderOff(r.sess[0])
	r.w.FinderOn(r.sess[0])
	if l := r.w.listings[r.p[0].ServerID]; l == nil || l.AtOnce {
		t.Errorf("its leader's /lfg on: %+v", l)
	}
}

// A registration ends when its player is grouped, however, and when its group's listing
// ends: neither shows it looking once the group is over. The controls: one still alone, and
// a leader whose client has no finder, stay registered.
func TestRegistrationEndsWithTheGroup(t *testing.T) {
	invite := func(r *finderRig, a, b int) {
		r.w.GroupInvite(r.sess[a], r.w.IDSeenBy(r.sess[a], r.p[b]))
		r.w.GroupAccept(r.sess[b], r.w.IDSeenBy(r.sess[b], r.p[a]))
	}
	for _, finder := range []bool{true, false} {
		r := newFinderRig(t, 0, 9, 7, 6, 11, 3)
		r.sess[0].SetGroupFinder(finder)
		for i := range 3 {
			r.w.SetLFG(r.sess[i], true)
		}
		invite(r, 0, 1) // both registered
		r.pass()
		if !r.with(0, 1) || r.p[1].LFG || r.p[0].LFG == finder || !r.p[2].LFG {
			t.Fatalf("finder %v: leader %v, member %v, alone %v", finder, r.p[0].LFG, r.p[1].LFG, r.p[2].LFG)
		}
		r.w.GroupDisband(r.sess[0])
		r.pass()
		if _, ok := r.shown(2)[r.p[1].Name]; ok {
			t.Error("the group over, a member is shown looking again")
		}
	}

	r := newFinderRig(t, 0, 9, 7, 6, 11)
	invite(r, 0, 1)
	r.w.SetLFG(r.sess[0], true)
	r.w.GroupDisband(r.sess[0])
	r.pass()
	if r.p[0].LFG || r.listed(0) || len(r.shown(2)) != 0 {
		t.Error("a registered group disbanded: its leader is looking")
	}
	invite(r, 0, 1)
	r.w.SetLFG(r.sess[0], true)
	invite(r, 0, 2)
	invite(r, 0, 3)
	r.pass()
	if r.listed(0) || r.p[0].LFG {
		t.Error("full, and on one still")
	}
	r.drainAll()
	if status, _ := r.w.SetLFG(r.sess[0], true); status != LFGCannot || r.p[0].LFG || r.said(0, "Your group is full.") != 1 {
		t.Errorf("a full group registered: %v", status)
	}
	r.w.GroupLeave(r.sess[3])
	r.pass()
	if r.found(4) != "" || r.listed(0) {
		t.Error("a member left, and the group is on one of the two")
	}
}

// The search hides who the finder hides, however they came on it. The control: before.
func TestSearchHidesHiddenAndIgnoring(t *testing.T) {
	r := newFinderRig(t, 0, 9, 7)
	r.w.SetLFG(r.sess[1], true)
	r.w.SetLFG(r.sess[2], true)
	if got := r.found(0); got != r.p[1].Name+","+r.p[2].Name {
		t.Fatalf("the control: %q", got)
	}
	r.p[1].GMHidden = true
	r.w.social.deaf = map[uint32]map[string]bool{r.p[2].CharServerID: {ignoreKey(r.p[0].Name): true}}
	if got := r.found(0); got != "" {
		t.Errorf("found %q", got)
	}
}
