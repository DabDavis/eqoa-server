package entity

import (
	"testing"
	"time"
)

// jib's board #435 (Heirloom petitions 3493, 3504): an Ultimate Windblade's proc calls Gust
// beside the creature: its 250 nuke at once, then four hits of 25-100 a gustEvery apart, its
// figures its wielder's, and then it goes. While one is out a second proc calls none. The
// controls: over the chance nothing comes; the Windmace and the Rod read the same proc; a
// creature dead ends it at once.
func TestTheGustComesNukesHitsFourTimesAndGoes(t *testing.T) {
	for _, name := range []string{"Ultimate Windmace", "Ultimate Rod"} {
		wp, ok := WeaponProcOf(9002, name, "")
		if !ok || wp.Kind != ProcGuardian || wp.Damage != GustNuke || wp.Chance != 2 {
			t.Errorf("%s: %+v", name, wp)
		}
	}
	r := weaponRig(t, "Ultimate Windblade", "")
	r.npc.HP, r.npc.MaxHP = 100000, 100000
	defer func(f func(int) int) { procIntn = f }(procIntn)
	procIntn = dice(99, 99) // over the chance
	r.hit()
	if len(r.w.gusts) != 0 {
		t.Fatal("over the chance: a Gust came")
	}
	figures(r.fsess)
	procIntn = dice(0, 99) // under the chance, over the resist; each hit 25 + 75 = 100
	r.hit()
	g := r.w.gusts[r.friend.ServerID]
	if g == nil || r.w.NPCs[g.npc.ServerID] != g.npc || g.npc.Name != "Gust" || g.npc.ModelID != int64(GustBody) || g.npc.Level != GustLevel {
		t.Fatalf("no Gust out: %+v", g)
	}
	if f := figures(r.fsess); len(f) != 2 || f[1] != -GustNuke {
		t.Fatalf("the melee and the nuke: %v", f)
	}
	first := g.npc.ServerID
	r.hit() // a second proc while it is out: no other Gust
	if r.w.gusts[r.friend.ServerID] != g {
		t.Fatal("a second Gust took its place")
	}
	if f := figures(r.fsess); len(f) != 1 {
		t.Errorf("a second proc with one out: %v", f)
	}
	now := time.Now()
	hits := 0
	for i := 1; i <= 6; i++ {
		r.w.mu.Lock()
		r.w.gustSystem(now.Add(time.Duration(i) * gustEvery))
		r.w.mu.Unlock()
		for _, f := range figures(r.fsess) {
			if -f < GustHitFrom || -f > GustHitTo {
				t.Errorf("a hit of %d", -f)
			}
			hits++
		}
	}
	if hits != gustHits {
		t.Errorf("%d hits, want %d", hits, gustHits)
	}
	if len(r.w.gusts) != 0 || r.w.NPCs[first] != nil {
		t.Error("the Gust stays after its last hit")
	}
	// a creature dead: the Gust goes at once
	procIntn = dice(0, 99)
	r.hit()
	if len(r.w.gusts) != 1 {
		t.Fatal("no second Gust")
	}
	r.npc.Dead = true
	r.w.mu.Lock()
	r.w.gustSystem(now.Add(time.Minute))
	r.w.mu.Unlock()
	if len(r.w.gusts) != 0 {
		t.Error("the control: its creature dead, the Gust stays")
	}
}
