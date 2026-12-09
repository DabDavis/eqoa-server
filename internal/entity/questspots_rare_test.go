package entity

import "testing"

// A quest's creature that only comes as a placeholder's other kind (a camp's,
// or a rare's) still has a spot for the quest marks: its placeholder's, out of
// the world (SpawnOnly), so the map points at where it comes (petition 4331).
func TestNPCSpotsNamedHasAPlaceholdersKinds(t *testing.T) {
	db := phDB(t, []campRow{
		{campMixed, "wolf", 2700, 2000, 32, creatureModel, 20},
		{campPariah, "pariah of Xrag", 2800, 2000, 0, pariahModel, 33},
	}, campMixed, "wolf, pariah of Xrag", "80, 20")
	w := campProcess(t, db)
	w.mu.Lock()
	w.NPCs[campPariah].SpawnOnly = true
	w.mu.Unlock()
	got := w.NPCSpotsNamed(map[string]bool{"pariah of xrag": true, "wolf": true})
	var ph bool
	for _, s := range got["pariah of xrag"] {
		if s.ID == campMixed {
			ph = true
			if !s.SpawnOnly || s.X != 2700 || s.Z != 2000 {
				t.Fatalf("the placeholder's spot: %+v", s)
			}
		}
	}
	if !ph {
		t.Fatalf("no spot at the placeholder for its kind: %+v", got["pariah of xrag"])
	}
	n := 0
	for _, s := range got["wolf"] {
		if s.ID == campMixed {
			n++
		}
	}
	if n != 1 {
		t.Fatalf("the placeholder standing as a wolf counted %d times: %+v", n, got["wolf"])
	}

	rdb := rareDB(t, 40)
	rw := rareProcess(t, rdb)
	spots := rw.NPCSpotsNamed(map[string]bool{"lord koreshaa": true})["lord koreshaa"]
	at := map[EntityID]bool{}
	for _, s := range spots {
		at[s.ID] = true
	}
	if !at[rarePH1] || !at[rarePH2] || at[rarePlain] {
		t.Fatalf("a rare's spots: %+v", spots)
	}
}
