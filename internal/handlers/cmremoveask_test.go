package handlers

import (
	"strings"
	"testing"
)

// The window's removal is asked a second time (jib board #1564): its request
// is answered Recv02 (the wait ended, nothing removed) and a question box that
// says the points are not refunded; No keeps the rank, Yes removes it with the
// window's Recv06 and points, the spent ones fewer and the unspent the same. A
// removal the rules refuse is refused at once, with no box. The control: an old
// box's answer does nothing.
func TestCMRemovalIsAskedAgain(t *testing.T) {
	c := newCMTest(t, 0, 0, 60)
	c.p.Mastery.Points = 1000
	if rs, red := c.send(cmBuy, 20); len(red) != 0 || rs[0][0] != cmRespBought {
		t.Fatalf("buying Destroyer 1: % x %v", rs, red)
	}
	paid := c.p.CMs[20]
	before := c.p.Mastery

	rs, red := c.sendRaw(cmRemove, 20)
	if len(red) != 0 || len(rs) != 1 || rs[0][0] != cmRespDone {
		t.Fatalf("the removal's request: replies % x, red %v; want Recv02 alone", rs, red)
	}
	box, q, ok := c.removeBox()
	if !ok {
		t.Fatal("no second confirmation")
	}
	if !strings.Contains(q, "Destroyer 1") || !strings.Contains(q, "NOT be refunded") || len([]rune(q)) > questAskChars {
		t.Errorf("the question %q", q)
	}
	if _, owned := c.p.CMs[20]; !owned || c.p.Mastery != before {
		t.Fatal("removed before the answer")
	}

	// No: kept
	if rs, red := c.answerRemove(box, 1); len(rs) != 0 || len(red) != 0 {
		t.Errorf("No: replies % x, red %v", rs, red)
	}
	if _, owned := c.p.CMs[20]; !owned || c.p.Mastery != before {
		t.Fatal("No removed it")
	}
	// the same box again: old, nothing
	if rs, _ := c.answerRemove(box, 0); len(rs) != 0 {
		t.Fatal("an old box's Yes removed it")
	}
	if _, owned := c.p.CMs[20]; !owned {
		t.Fatal("an old box's Yes removed it")
	}

	// asked again, Yes: removed, nothing given back
	c.sendRaw(cmRemove, 20)
	box, _, _ = c.removeBox()
	rs, red = c.answerRemove(box, 0)
	if len(red) != 0 || len(rs) != 2 || rs[0][0] != cmRespRemoved || rs[1][0] != cmRespPoints {
		t.Fatalf("Yes: replies % x, red %v", rs, red)
	}
	if _, owned := c.p.CMs[20]; owned || c.p.Mastery.Points != before.Points || c.p.Mastery.Spent != before.Spent-paid {
		t.Fatalf("after Yes: owned %v, points %+v (before %+v, paid %d)", owned, c.p.Mastery, before, paid)
	}

	// refused by the rules: at once, no box
	if rs, red := c.sendRaw(cmRemove, 20); len(red) != 1 || len(rs) != 1 || rs[0][0] != cmRespDone {
		t.Fatalf("a rank not held: replies % x, red %v", rs, red)
	}
	if _, _, ok := c.removeBox(); ok {
		t.Error("a refused removal asked")
	}
}
