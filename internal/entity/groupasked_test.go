package entity

import "testing"

// A yes to an invite counts for the group it was made for. Bob, ejected from
// Ann's group and since in Cal's, asked Eve into Ann's: her yes joins no one.
// The control: Bob, ejected, leads a group of his own, and her yes joins it.
func TestAnInviteIsIntoTheGroupItWasMadeFor(t *testing.T) {
	for _, leads := range []bool{false, true} {
		r := newRaidRig(t, 6, 30)
		ann, bob, cal, eve, fay := 0, 1, 2, 4, 5
		invite := func(by, who int) { r.w.GroupInvite(r.sess[by], r.w.IDSeenBy(r.sess[by], r.p[who])) }
		yes := func(who, to int) { r.w.GroupAccept(r.sess[who], r.w.IDSeenBy(r.sess[who], r.p[to])) }
		r.join(ann, bob)
		r.join(ann, 3) // Dee, so the group goes on without Bob
		invite(bob, eve)
		r.w.GroupBoot(r.sess[ann], r.w.IDSeenBy(r.sess[ann], r.p[bob]))
		if r.p[bob].GroupID != 0 {
			t.Fatal("Bob was not ejected")
		}
		if leads {
			invite(bob, fay)
			yes(fay, bob)
		} else {
			invite(cal, bob)
			yes(bob, cal)
		}
		if r.p[bob].GroupID == 0 {
			t.Fatalf("leads %v: Bob is in no group", leads)
		}
		yes(eve, bob)
		if got := r.p[eve].GroupID == r.p[bob].GroupID; got != leads {
			t.Errorf("leads %v: Eve in Bob's group %v", leads, got)
		}
	}
}
