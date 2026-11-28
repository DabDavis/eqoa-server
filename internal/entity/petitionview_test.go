package entity

import "testing"

// A petition's view names a target's npcs row (Row: its ServerID), which a camp report from it takes
// (Heirloom 3510, 3543); a GM's spawn of no row names none, and npcid stays the row's npc_id.
func TestPetitionViewNamesTheTargetsRow(t *testing.T) {
	w := NewWorld()
	p := &Player{ServerID: 1001, Name: "Lany"}
	snake := &NPC{ServerID: 2933, Name: "moss snake", NPCID: 0}
	spawn := &NPC{ServerID: 0x6E000001, Name: "moss snake", NPCID: 7, Temporary: true}
	w.mu.Lock()
	a, _ := w.petitionEntityLocked(snake, p)
	b, _ := w.petitionEntityLocked(spawn, p)
	w.mu.Unlock()
	if a.Row != 2933 || a.NPCID != 0 || b.Row != 0 || b.NPCID != 7 {
		t.Errorf("the row's %+v, the spawn's %+v", a, b)
	}
}
