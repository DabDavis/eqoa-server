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
	if f := figures(r.fsess); len(f) != 2 || f[0] != -GustNuke { // the nuke first, at its round's start (roundprocs.go)
		t.Fatalf("the nuke and the melee: %v", f)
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

// Heirloom petition 4809 (the owner, 2026-12-17: "yes build the spear's wolf pet proc"): the
// Spear of the White Howler's proc calls The Howler, a level 40 white wolf, beside the
// creature: no nuke, six bites of 40-120 a gustEvery apart, its wielder's figures, then it
// goes. The controls: the Windblade's Gust keeps its own name, body and nuke; over the
// chance nothing comes.
func TestTheHowlerComesBitesSixTimesAndGoes(t *testing.T) {
	wp, ok := WeaponProcOf(767604, "Spear of the White Howler", "")
	if !ok || wp.Kind != ProcGuardian || wp.Chance != 3 || wp.Damage != 0 {
		t.Fatalf("its proc: %+v", wp)
	}
	if s := wp.String(); s != "The Howler, a level 40 guardian: 6 hits of 40-120 at 3% a hit" {
		t.Errorf("#stats: %q", s)
	}
	if g, _ := WeaponProcOf(9002, "Ultimate Windblade", ""); g.guard().name != "Gust" || g.guard().body != GustBody {
		t.Errorf("the control: the Windblade's guardian %+v", g.guard())
	}
	r := weaponRig(t, "Spear of the White Howler", "")
	r.npc.HP, r.npc.MaxHP = 100000, 100000
	defer func(f func(int) int) { procIntn = f }(procIntn)
	procIntn = dice(99, 99) // over the chance
	r.hit()
	if len(r.w.gusts) != 0 {
		t.Fatal("over the chance: The Howler came")
	}
	figures(r.fsess)
	procIntn = dice(0, 99) // under the chance; each bite 40 + 80 = 120
	r.hit()
	g := r.w.gusts[r.friend.ServerID]
	if g == nil || g.npc.Name != "The Howler" || g.npc.ModelID != int64(HowlerBody) || g.npc.Level != 40 {
		t.Fatalf("no Howler out: %+v", g)
	}
	if f := figures(r.fsess); len(f) != 1 {
		t.Fatalf("the melee alone, no nuke: %v", f)
	}
	first := g.npc.ServerID
	now := time.Now()
	bites := 0
	for i := 1; i <= 9; i++ {
		r.w.mu.Lock()
		r.w.gustSystem(now.Add(time.Duration(i) * gustEvery))
		r.w.mu.Unlock()
		for _, f := range figures(r.fsess) {
			if -f < 40 || -f > 120 {
				t.Errorf("a bite of %d", -f)
			}
			bites++
		}
	}
	if bites != 6 {
		t.Errorf("%d bites, want 6", bites)
	}
	if len(r.w.gusts) != 0 || r.w.NPCs[first] != nil {
		t.Error("The Howler stays after its last bite")
	}
}
