package entity

import (
	"strings"
	"testing"

	"github.com/eqoa/server/internal/session"
)

// The owner, 2026-12-28: "Add a line when you join group that says what loot mode is on such as FFA, need before
// greed, master loot." The first to join a group is told its rule, and the leader with it; a later one is told alone
// (the control: those in it already are not told again), the rule as the leader has set it; a raid's, with its master
// looter's name.
func TestJoiningAGroupSaysItsLootRule(t *testing.T) {
	r := newRaidRig(t, 6, 30)
	said := func(i int) string {
		var out []string
		for _, l := range r.heard(i) {
			if strings.Contains(l, "loot rule is") {
				out = append(out, l)
			}
		}
		return strings.Join(out, "|")
	}
	want := func(when string, i int, line string) {
		t.Helper()
		if got := said(i); got != line {
			t.Errorf("%s: player %d heard %q, want %q", when, i, got, line)
		}
	}
	r.join(0, 1)
	want("the first join", 1, "Your group's loot rule is need before greed.")
	want("the first join", 0, "Your group's loot rule is need before greed.")
	r.w.GroupLootRule(r.sess[0], "ffa")
	r.drainAll()
	r.join(0, 2)
	want("free for all", 2, "Your group's loot rule is free for all.")
	want("free for all", 0, "")
	want("free for all", 1, "")
	r.w.mu.Lock()
	g := r.w.groups[r.p[0].GroupID]
	g.flagged = true
	r.w.mu.Unlock()
	r.w.RaidLootRule(r.sess[0], "master")
	r.drainAll()
	r.join(0, 3)
	want("a raid", 3, "Your raid's loot rule is master looter ("+r.p[0].Name+").")
	want("a raid", 1, "")
}

// lootLines is where in lines the loot rule's stand.
func lootLines(lines []string) (at []int) {
	for i, l := range lines {
		if strings.Contains(l, "loot rule is") {
			at = append(at, i)
		}
	}
	return at
}

// The other ways in: the group finder's join says it once to each, after who joined whom; a raid flag's, the raid's
// words; past four, to the newcomer alone.
func TestTheFinderAndTheFlagSayTheLootRule(t *testing.T) {
	f := newFinderRig(t, 0, 9)
	f.list(0, true, fHealer)
	f.look(1, true)
	f.drainAll()
	f.pass()
	if !f.with(0, 1) {
		t.Fatal("not joined")
	}
	for i := range 2 {
		lines := f.heard(i)
		if at := lootLines(lines); len(at) != 1 || at[0] == 0 || !strings.Contains(lines[at[0]-1], "joined") {
			t.Errorf("the finder: player %d heard %q", i, lines)
		}
	}

	r := newRaidRig(t, 6, 30)
	r.form(4)
	r.drainAll()
	for i := 4; i < 6; i++ {
		r.join(0, i)
		lines := r.heard(i)
		if at := lootLines(lines); len(at) != 1 || lines[at[0]] != "Your raid's loot rule is need before greed." {
			t.Errorf("the flag: player %d heard %q", i, lines)
		}
		for k := range i {
			if lines := r.heard(k); len(lootLines(lines)) != 0 {
				t.Errorf("player %d, in it already, heard %q", k, lines)
			}
		}
	}
}

// A player with its merc alone is told nothing; the first player to join them tells both, the merc not counted; the
// next is told alone.
func TestALootRuleWithAMercInTheGroup(t *testing.T) {
	r := newBenchRig(t)
	r.hireAt(r.sess, r.p, 1, "AnnOne")
	r.w.GroupAccept(r.sess, r.sess.PlayerObjectID())
	if g := r.w.groups[r.p.GroupID]; g == nil || len(g.Members) != 2 {
		t.Fatal("no group of the owner and its merc")
	}
	n := func(s *session.Session) int { return len(lootLines(linesOf(drain(s)))) }
	if n(r.sess) != 0 {
		t.Error("told of loot in a group of its merc alone")
	}
	csess, c := r.player("Cato", 9, 0)
	r.w.GroupInvite(r.sess, r.w.IDSeenBy(r.sess, c))
	r.w.GroupAccept(csess, r.w.IDSeenBy(csess, r.p))
	if a, b := n(r.sess), n(csess); a != 1 || b != 1 {
		t.Errorf("the first to join: the owner told %d times, it %d, want 1 and 1", a, b)
	}
	dsess, d := r.player("Dara", 5, 0)
	r.w.GroupInvite(r.sess, r.w.IDSeenBy(r.sess, d))
	r.w.GroupAccept(dsess, r.w.IDSeenBy(dsess, r.p))
	if a, b, e := n(r.sess), n(csess), n(dsess); a != 0 || b != 0 || e != 1 {
		t.Errorf("the second: %d %d %d, want 0 0 1", a, b, e)
	}
}
