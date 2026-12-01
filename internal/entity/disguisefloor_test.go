package entity

import (
	"testing"
	"time"

	"github.com/eqoa/server/internal/database"
)

// Master of Disguise (Heirloom petition 3630, jibrish's yes, #539): while it is
// on, every city and village faction but Oggok's counts the rogue at least
// DisguiseFloor (1000), Forkwatch's included; a higher standing stays; its own
// standing does not change; other factions and Oggok's are as they were. No
// faction attacks it on sight, Oggok's included (as before the floor), and the
// undead a city counts as its own see its standing without the floor.
func TestMasterOfDisguiseCountsAtLeastAThousandWithTheCities(t *testing.T) {
	w := NewWorld()
	w.SetNPCFactions([]database.NPCFactionRow{
		{Name: "Basher Grunch", World: -1, Faction: "Da Bashers"},
		{Name: "Guard Renalt", World: -1, Faction: "Citizens of Forkwatch"},
		{Name: "mummified guardian", World: -1, Faction: "Citizens of Freeport"},
		{Name: "a freeport guard", World: -1, Faction: "Citizens of Freeport"},
	})
	p := &Player{ServerID: 4, Level: 30, Class: 6, Factions: map[string]int{
		"Citizens of Forkwatch": -500, "Citizens of Freeport": -700, "The Qeynos Guard": -900,
		"Citizens of Oggok": -800, "Da Bashers": -1000, "Orcs of Tunaria": -600, "Hazinak Temple": -500,
		"The Royal Guard": 1500,
	}}
	basher := &NPC{ServerID: 5, Name: "Basher Grunch", Level: 30, HP: 100, MaxHP: 100}
	guard := &NPC{ServerID: 6, Name: "Guard Renalt", Level: 30, HP: 100, MaxHP: 100}
	mummy := &NPC{ServerID: 7, Name: "Mummified Guardian", Level: 30, HP: 100, MaxHP: 100}
	fpguard := &NPC{ServerID: 8, Name: "a Freeport guard", Level: 30, HP: 100, MaxHP: 100}
	w.mu.Lock()
	defer w.mu.Unlock()
	p.Effects = []*ActiveEffect{{SpellID: 700756, Name: "Master of Disguise", Until: time.Now().Add(10 * time.Minute),
		Rules: EffectRules{Disguise: true}}}
	for f, want := range map[string]int{
		"Citizens of Forkwatch": DisguiseFloor, "Citizens of Freeport": DisguiseFloor, "The Qeynos Guard": DisguiseFloor,
		"Citizens of Oggok": -800, "Da Bashers": -1000, "Orcs of Tunaria": -600, "Hazinak Temple": DisguiseFloor,
		"The Royal Guard": 1500,
	} {
		if got := w.standingLocked(p, f); got != want {
			t.Errorf("disguised, %s counts %d, want %d", f, got, want)
		}
		if own := w.ownStandingLocked(p, f); own != p.Factions[f] {
			t.Errorf("disguised, its own standing with %s became %d", f, own)
		}
	}
	if w.threatensLocked(guard, p) {
		t.Error("disguised, Forkwatch's guard attacks on sight")
	}
	if w.threatensLocked(basher, p) {
		t.Error("disguised, Oggok's basher attacks on sight: Oggok gets no floor but attacks no disguise")
	}
	// the undead of a city: no floor for them, the city's living see it
	if got := w.npcStandingLocked(p, mummy, "Citizens of Freeport"); got != -700 {
		t.Errorf("disguised, the mummified guardian sees %d with Freeport, want its own -700", got)
	}
	if got := w.npcStandingLocked(p, fpguard, "Citizens of Freeport"); got != DisguiseFloor {
		t.Errorf("disguised, Freeport's guard sees %d, want %d", got, DisguiseFloor)
	}
	if w.threatensLocked(mummy, p) {
		t.Error("disguised, the mummified guardian attacks on sight: it did not before the floor")
	}
	if face := w.targetFaceLocked(p, mummy); face != max(StandingDisposition(-700), DispDubious) {
		t.Errorf("disguised, the mummified guardian's face %d, want its own standing's", face)
	}
	if face := w.targetFaceLocked(p, fpguard); face != max(StandingDisposition(DisguiseFloor), DispDubious) {
		t.Errorf("disguised, Freeport's guard's face %d, want the floor's %d", face, StandingDisposition(DisguiseFloor))
	}
	// the control: the disguise off, the standings are its own
	p.Effects = nil
	if got := w.standingLocked(p, "Citizens of Forkwatch"); got != -500 {
		t.Errorf("undisguised, Forkwatch counts %d, want -500", got)
	}
	if !w.threatensLocked(guard, p) {
		t.Error("the control: undisguised, Forkwatch's guard does not attack at -500")
	}
}

// Every undead a city counts as its own sees no disguise's floor (petition
// 3630: nine names); a living city creature still sees it.
func TestDisguiseFloorLeavesOutEveryCityUndead(t *testing.T) {
	for _, n := range []string{"mummified guardian", "skeletal guard", "the dead guardian", "decaying zombie",
		"ghoul servant", "mummified servant", "necorik the ghost", "skeletal minion", "Unsettled Bones "} {
		if !disguiseFloorExempt(n) {
			t.Errorf("%q sees the disguise's floor, want it left out", n)
		}
	}
	for _, n := range []string{"a freeport guard", "decaying watchdog", "skeleton"} {
		if disguiseFloorExempt(n) {
			t.Errorf("%q is left out of the floor, want it to see it", n)
		}
	}
}
