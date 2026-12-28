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

// What the channels' pass and the wander read of a creature lies on the lines they
// ask for ahead (npctouch.go's lookLines, restLine and roamLines), so that none is
// waited for alone.
func TestNPCLines(t *testing.T) {
	var n NPC
	const rest = unsafe.Offsetof(n.Loco) / npcLine
	if headEnd > (rest+1)*npcLine || rest != 8 {
		t.Errorf("an NPC's head ends at byte %d, its Loco's line is %d", headEnd, rest)
	}
	roam := unsafe.Offsetof(n.roam)
	for _, f := range []struct {
		name     string
		from, to uintptr // of what is read
	}{
		{"VelX", unsafe.Offsetof(n.VelX), 4},
		{"Loco", unsafe.Offsetof(n.Loco), 1},
		{"petPaired", unsafe.Offsetof(n.petPaired), 1},
		{"ownsPets", unsafe.Offsetof(n.ownsPets), 1},
		{"inWorld", unsafe.Offsetof(n.inWorld), 1},
		{"roam.walking", roam + unsafe.Offsetof(n.roam.walking), 1},
		{"roam.last's time", roam + unsafe.Offsetof(n.roam.last), 16},
		{"roam.restUntil's time", roam + unsafe.Offsetof(n.roam.restUntil), 16}, // its zone is not read
	} {
		if f.from/npcLine != rest || (f.from+f.to-1)/npcLine != rest {
			t.Errorf("%s (bytes %d to %d) is off the line a resting creature is told by, %d", f.name, f.from, f.from+f.to-1, rest)
		}
	}
	// a word of each line lookLines asks for, and of each roamLines does
	lines := func(at ...uintptr) map[uintptr]bool {
		m := map[uintptr]bool{}
		for _, a := range at {
			m[a/npcLine] = true
		}
		return m
	}
	look := lines(unsafe.Offsetof(n.World), unsafe.Offsetof(n.NPCType), unsafe.Offsetof(n.reachOverride), unsafe.Offsetof(n.Level), unsafe.Offsetof(n.merc),
		unsafe.Offsetof(n.Shield), unsafe.Offsetof(n.Face), unsafe.Offsetof(n.Dummy), unsafe.Offsetof(n.Loco))
	for l := uintptr(0); l < headEnd/npcLine+1; l++ {
		if !look[l] {
			t.Errorf("line %d of an NPC's head is not asked for", l)
		}
	}
	walk := lines(unsafe.Offsetof(n.World), unsafe.Offsetof(n.NPCType), unsafe.Offsetof(n.CurrentEnemy), unsafe.Offsetof(n.Level), unsafe.Offsetof(n.merc),
		unsafe.Offsetof(n.Dummy), unsafe.Offsetof(n.Loco), unsafe.Offsetof(n.SpawnFacing), unsafe.Offsetof(n.moveKind)+unsafe.Offsetof(n.moveKind.id),
		unsafe.Offsetof(n.roamPass), unsafe.Offsetof(n.gmCompanionOf))
	for _, f := range []struct {
		name string
		at   uintptr
	}{
		{"X", unsafe.Offsetof(n.X)}, {"HiddenUntil", unsafe.Offsetof(n.HiddenUntil)}, {"ModelID", unsafe.Offsetof(n.ModelID)},
		{"CurrentEnemy", unsafe.Offsetof(n.CurrentEnemy)}, {"Effects", unsafe.Offsetof(n.Effects)}, {"tfight", unsafe.Offsetof(n.tfight)},
		{"add", unsafe.Offsetof(n.add)}, {"gukProtected", unsafe.Offsetof(n.gukProtected)}, {"roam.toX", roam + unsafe.Offsetof(n.roam.toX)},
		{"SpawnX", unsafe.Offsetof(n.SpawnX)}, {"moveKind", unsafe.Offsetof(n.moveKind)}, {"dice", unsafe.Offsetof(n.dice)},
		{"RoamRadius", unsafe.Offsetof(n.RoamRadius)}, {"onGround", unsafe.Offsetof(n.onGround)}, {"spawnFloor", unsafe.Offsetof(n.spawnFloor)},
	} {
		if !walk[f.at/npcLine] {
			t.Errorf("%s (byte %d) is on a line the wander does not ask for", f.name, f.at)
		}
	}
	// and a world's NPCs, loaded together, begin each on a line of the processor's
	for i := range npcSlab(50) {
		if at := uintptr(unsafe.Pointer(&heldSlab[i].NPC)) % npcLine; at != 0 {
			t.Fatalf("NPC %d of a world's begins %d bytes into a line", i, at)
		}
	}
}

// heldSlab keeps npcSlab's on the heap.
var heldSlab []npcCell

func npcSlab(n int) []npcCell {
	heldSlab = make([]npcCell, n)
	return heldSlab
}

// What most of a pass asks of an entity's kept part (its claim, its version, its
// creature's sums, whether a viewer writes on it) is one line of the processor's,
// with the allocator's own word before it.
func TestChanKeptLine(t *testing.T) {
	const word = 8 // a heap object's header
	k := new(chanKept)
	if end := word + unsafe.Offsetof(k.tables) + unsafe.Sizeof(k.tables); end > npcLine {
		t.Errorf("a kept part's first words end at byte %d of a line", end)
	}
	for i := 0; i < 50; i++ {
		heldKept = new(chanKept)
		if at := uintptr(unsafe.Pointer(heldKept)) % npcLine; at != 0 && at != word {
			t.Fatalf("a kept part begins %d bytes into a line", at)
		}
	}
}

// heldKept keeps TestChanKeptLine's on the heap.
var heldKept *chanKept
