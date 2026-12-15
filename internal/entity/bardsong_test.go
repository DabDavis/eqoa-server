package entity

import "testing"

// A bard's group song goes past the group's pets, his own group's players and
// another class's group spell as before (Heirloom petition 4678).
func TestABardsGroupSongPassesPets(t *testing.T) {
	song := wbSpell(9893, 2, 0, "Test Song", `{"v":1,"scope":"group","target_type":"Friendly","harmful":false,"duration_s":45,"stack":2,"level":3,
		"effects":[{"id":"0097","type":"Statistic Change","kind":"stat","stat":"str","amount":5}]}`)
	song.Scope = 2
	for _, class := range []int{5, 8} { // a bard's, a shaman's
		for _, area := range []bool{false, true} {
			r := newMercRig(t)
			w := r.w
			w.mu.Lock()
			r.p.Class = class
			pet := &NPC{ServerID: 940301, Name: "Test Pet", Level: 60, Owner: r.p.ServerID, World: r.p.World, HP: 500, MaxHP: 500,
				X: r.p.X + 2, Y: r.p.Y, Z: r.p.Z}
			w.putNPCLocked(pet)
			s := song
			if area {
				s.Scope, s.Area = 0, SpellArea{Centre: AreaOnCaster, Radius: 30}
			}
			cs := &castState{spell: s, caster: r.p.ServerID, targets: []EntityID{r.p.ServerID}}
			if area {
				cs.others = []EntityID{pet.ServerID}
			} else {
				cs.targets = append(cs.targets, pet.ServerID)
			}
			w.landLocked(cs, r.p, r.at(0))
			got, want := len(pet.Effects) > 0, class != 5
			w.mu.Unlock()
			if got != want {
				t.Errorf("class %d, area %v: the pet has the song %v, want %v", class, area, got, want)
			}
			if len(r.p.Effects) == 0 {
				t.Errorf("class %d, area %v: the singer has nothing", class, area)
			}
		}
	}
	// a mercenary is a member
	m := &NPC{Owner: 1, merc: &mercState{}}
	if songPassesPet(&castState{spell: song}, &Player{Class: 5}, m) {
		t.Error("the song passes a mercenary")
	}
}
