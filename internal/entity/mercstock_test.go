package entity

import (
	"strings"
	"testing"
	"time"
)

// Heirloom petition 4278 (the owner's yes, board 1627): a merc says when it runs low
// on the food, drink or potions it was given, once until it has more, and when it
// uses the last. The control: a use that leaves plenty says nothing.
func TestMercSaysItRunsLowOnWhatItWasGiven(t *testing.T) {
	r := newMercRig(t)
	ms := r.hire(r.kit(0, 0, 0), MercAssist)
	m := ms.npc
	r.run(0, time.Second)
	groupLines(r.sess)
	r.w.mu.Lock()
	ms.kit.Carried = []MercCarried{
		{ID: 5, PatternID: testMeal, Count: 3, Name: "Spiced Jerky", Food: true, HoT: 40},
		{ID: 6, PatternID: testMeal + 1, Count: 2, Name: "Bread", Food: true, HoT: 20},
		{ID: 7, PatternID: 777002, Count: 9, Name: "Elven Wine", Drink: true, PoT: 25},
	}
	eat := func(id int) []string {
		r.w.mu.Lock()
		r.w.mercUsedLocked(ms, id, false, 0)
		r.w.mu.Unlock()
		return groupLines(r.sess)
	}
	r.w.mu.Unlock()

	if got := eat(7); len(got) != 0 {
		t.Errorf("eight drinks left: it said %q", got)
	}
	if got := eat(5); len(got) != 0 { // 4 food left
		t.Errorf("four meals left: it said %q", got)
	}
	got := eat(5) // 3 left
	if len(got) != 1 || !strings.Contains(got[0], m.Name+" tells the group: I'm running low on food: 3 left.") {
		t.Fatalf("at three meals left it said %q", got)
	}
	if got := eat(6); len(got) != 0 {
		t.Errorf("it said it was low again before it had more: %q", got)
	}
	eat(6)
	got = eat(5) // the last
	if len(got) != 1 || !strings.Contains(got[0], "I'm out of food!") {
		t.Fatalf("at its last meal it said %q", got)
	}
	r.w.mu.Lock()
	n := len(ms.kit.Carried)
	r.w.mu.Unlock()
	if n != 1 {
		t.Errorf("%d carried entries left, want the wine alone", n)
	}
	// given more, it says so again when that runs low
	r.w.mu.Lock()
	ms.kit.Carried = append(ms.kit.Carried, MercCarried{ID: 8, PatternID: testMeal, Count: 4, Name: "Spiced Jerky", Food: true, HoT: 40})
	r.w.mu.Unlock()
	if got := eat(8); len(got) != 1 || !strings.Contains(got[0], "running low on food: 3 left") {
		t.Errorf("given more, at three left again it said %q", got)
	}
}
