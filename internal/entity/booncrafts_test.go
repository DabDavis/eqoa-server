package entity

import (
	"strings"
	"testing"
	"time"
)

// A server's first make of a recipe (world.craft_first_make_xp) reaches the
// tradeskills' view, 0 until it is set.
func TestCraftFirstMakeXPInTheView(t *testing.T) {
	k := newKillWorld(t, 30)
	for _, c := range []struct{ set, want int }{{0, 0}, {2, 2}, {1, 1}, {-3, 0}} {
		k.w.SetCraftFirstMakeXP(c.set)
		if v, ok := k.w.CraftView(k.sess[0]); !ok || v.FirstMakeXP != c.want {
			t.Fatalf("set %d: %d (%v), want %d", c.set, v.FirstMakeXP, ok, c.want)
		}
	}
}

// A server whose boon is not for tradeskills: a kill's experience is still
// the boon's, a craft's is not, and the other bonuses count for both.
func TestBoonLeftOutOfTradeskills(t *testing.T) {
	k := newKillWorld(t, 30)
	p, sess := k.players[0], k.sess[0]
	k.w.SetBoon(Boon{Percent: 400, Duration: 4 * time.Hour})
	if _, ok := k.w.GiveBoon(sess, "Freeport", time.Now()); !ok {
		t.Fatal("no boon")
	}
	craft := func() (int, string) {
		v, ok := k.w.CraftView(sess)
		if !ok {
			t.Fatal("no view")
		}
		return v.XPPct, v.XPTag
	}
	if pct, _ := craft(); pct != 400 {
		t.Fatalf("unless told not to, a craft's share is %d, want 400", pct)
	}
	k.w.SetBoonTradeskills(false)
	if pct, tag := craft(); pct != 100 || tag != "" {
		t.Fatalf("a craft's share is %d (%q), want 100 and no word of the boon", pct, tag)
	}
	kill := func() int {
		k.w.mu.Lock()
		defer k.w.mu.Unlock()
		pct, _ := k.w.xpPctLocked(p)
		return pct
	}
	if got := kill(); got != 400 {
		t.Fatalf("a kill's share is %d, want 400", got)
	}
	if _, _, _, ok := k.w.GiveRewardXP(sess, "GM", time.Now()); !ok {
		t.Fatal("no reward")
	}
	if pct, tag := craft(); pct != RewardXPPct || strings.Contains(tag, "boon") {
		t.Fatalf("with a GM's reward a craft's share is %d (%q), want %d", pct, tag, RewardXPPct)
	}
	if got := kill(); got != 440 {
		t.Fatalf("with a GM's reward a kill's share is %d, want 440", got)
	}
}
