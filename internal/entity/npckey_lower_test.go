package entity

import (
	"strings"
	"testing"

	"github.com/eqoa/server/internal/database"
)

// lowerName is the lowered, trimmed name of any NPC, its class key kept, not kept
// or of another name.
func TestLowerName(t *testing.T) {
	for _, name := range []string{"", " ", "a", "orc", "Smithy Morin", " Smithy Morin", "Smithy Morin ", "Merchant$", "Merchant $", "Merchant$ ", "$",
		"$100", "Teir`Dal", "ELÄIN", "eläin", "Ω Beast", "tab\t", "\u00a0Odd\u00a0", "Barrow  Cultist"} {
		want := strings.ToLower(strings.TrimSpace(name))
		for _, kept := range []npcKey{{}, {name: name, key: database.NPCClassKey(name), ok: true}, {name: "Other", key: "other", ok: true}} {
			n := &NPC{Name: name, key: kept}
			if got := n.lowerName(); got != want {
				t.Errorf("%q (key %+v): %q, want %q", name, kept, got, want)
			}
		}
	}
	n := &NPC{Name: "Smithy Morin"}
	n.classKey()
	if a := testing.AllocsPerRun(100, func() { n.lowerName() }); a != 0 {
		t.Errorf("%v allocations with its key kept", a)
	}
	n.key = npcKey{}
	if a := testing.AllocsPerRun(100, func() { n.lowerName() }); a != 0 {
		t.Errorf("%v allocations with none kept", a)
	}
}
