package entity

import (
	"testing"
	"unsafe"
)

// The NPC's first two 64-byte lines hold what a view reads of it, its place and
// whether it is in the world in the first (npc.go).
func TestNPCFirstLines(t *testing.T) {
	var n NPC
	for _, f := range []struct {
		name string
		end  uintptr
		most uintptr
	}{
		{"X", unsafe.Offsetof(n.X) + unsafe.Sizeof(n.X), 64},
		{"Z", unsafe.Offsetof(n.Z) + unsafe.Sizeof(n.Z), 64},
		{"Owner", unsafe.Offsetof(n.Owner) + unsafe.Sizeof(n.Owner), 64},
		{"World", unsafe.Offsetof(n.World) + 1, 64},
		{"Dead", unsafe.Offsetof(n.Dead) + 1, 64},
		{"SpawnOnly", unsafe.Offsetof(n.SpawnOnly) + 1, 64},
		{"offHours", unsafe.Offsetof(n.offHours) + 1, 64},
		{"gukProp", unsafe.Offsetof(n.gukProp) + unsafe.Sizeof(n.gukProp), 64},
		{"HiddenUntil's time", unsafe.Offsetof(n.HiddenUntil) + 16, 64}, // its place on the clock's zone is not read
		{"Name", unsafe.Offsetof(n.Name) + unsafe.Sizeof(n.Name), 128},
		{"Title", unsafe.Offsetof(n.Title) + unsafe.Sizeof(n.Title), 128},
		{"ModelID", unsafe.Offsetof(n.ModelID) + unsafe.Sizeof(n.ModelID), 128},
		{"NPCType", unsafe.Offsetof(n.NPCType) + unsafe.Sizeof(n.NPCType), 128},
	} {
		if f.end > f.most {
			t.Errorf("%s ends at byte %d of an NPC, past %d", f.name, f.end, f.most)
		}
	}
}
