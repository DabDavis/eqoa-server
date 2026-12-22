package entity

import (
	"testing"
	"time"

	"github.com/eqoa/server/internal/content"
)

// Races of our own a locked pack names are not offered, whatever the config opens,
// and nobody wears the body of one; opened, both are. The Kerran, whose row the
// pack does not name, is the control.
func TestALockedRaceOfOursIsNeitherOfferedNorWorn(t *testing.T) {
	withCreation(t, CreationRules{Races: true, AllClasses: true})
	ids := func(account int64) (out []int) {
		for _, c := range OpenCreationRaces(account) {
			out = append(out, c.ID)
		}
		return out
	}
	w := NewWorld()
	p := &Player{ServerID: 1, CharServerID: 7, Name: "Hero", Level: 50, HP: 100, MaxHP: 100}
	w.Players[1] = p
	wears := func(body uint32) bool {
		w.mu.Lock()
		defer w.mu.Unlock()
		w.addEffectLocked(p, &ActiveEffect{SpellID: 55, Name: "Illusion", Form: body, Until: time.Now().Add(time.Hour)}, time.Now())
		return w.removeEffectLocked(p, 55)
	}
	giant, frog := uint32(0xFFB1EA2C), uint32(FroglokBody)
	if len(ids(1)) != 4 || !wears(giant) || !wears(frog) {
		t.Fatalf("the control: %v", ids(1))
	}
	lock(t, content.Lock{Kind: content.Race, Ref: 10}, content.Lock{Kind: content.Race, Ref: 11}, content.Lock{Kind: content.Race, Ref: 13})
	if got := ids(1); len(got) != 1 || got[0] != 12 {
		t.Fatalf("locked, offered %v", got)
	}
	if wears(giant) || wears(frog) || !wears(0x22176258) {
		t.Error("locked: a locked race's body is worn, or the control's is not")
	}
	content.SetBypass(9, 5, true)
	defer content.SetBypass(9, 5, false)
	if got := ids(5); len(got) != 4 {
		t.Errorf("the bypassed account is offered %v", got)
	}
}
