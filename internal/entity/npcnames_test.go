package entity

import "testing"

// NPCNamesInWorld answers each name as NPCByName does (any case, a "#n" row, never
// a temporary copy), for many names in one pass.
func TestNPCNamesInWorldAnswersAsNPCByName(t *testing.T) {
	w := NewWorld()
	w.NPCs[101] = &NPC{ServerID: 101, Name: "a decaying skeleton"}
	w.NPCs[102] = &NPC{ServerID: 102, Name: "a decaying skeleton", Dead: true}
	w.NPCs[103] = &NPC{ServerID: 103, Name: "Lady Vox"}
	w.NPCs[104] = &NPC{ServerID: 104, Name: "a GM's copy", Temporary: true}
	names := []string{"A Decaying Skeleton", "lady vox", "Lady Vox", "a GM's copy", "Nobody Here", "#103", "#104", "#999", "Lady Vox"}
	got := w.NPCNamesInWorld(names)
	for _, name := range names {
		_, _, _, _, _, want := w.NPCByName(name)
		if got[name] != want {
			t.Errorf("%q: NPCNamesInWorld %v, NPCByName %v", name, got[name], want)
		}
	}
	if len(got) != 8 {
		t.Errorf("%d names answered, want the 8 asked: %v", len(got), got)
	}
	if len(w.NPCNamesInWorld(nil)) != 0 {
		t.Error("no names asked, some answered")
	}
}
