package entity

import (
	"testing"

	"github.com/eqoa/server/internal/database"
)

// A GM's npcswing rule (Live petition 5712, Garrak: "e.g. 2 for a 2-handed swing style"): a level 40 orc warrior with
// a one-handed sword in its primary (type 1) swings as a one-hander, Attack4; given 2 its channel's primary byte says 2
// and its round is a two-hander's, as GetSwing swings two hands. The controls: a creature of no rule is as it was, a
// row's rule wins over its name's, a rule's -1 leaves that hand, and a creature put in the world after the rules read
// takes its own at once.
func TestAnNPCSwingRuleSetsItsHands(t *testing.T) {
	w := NewWorld()
	orc := &NPC{ServerID: 5001, Name: "orc warrior", Level: 40, Class: 0, PrimaryWeapon: 0x1234, PrimaryType: 1, SecondaryType: 0}
	other := &NPC{ServerID: 5002, Name: "orc pawn", Level: 40, Class: 0, PrimaryWeapon: 0x1234, PrimaryType: 1}
	w.mu.Lock()
	w.putNPCLocked(orc)
	w.putNPCLocked(other)
	w.mu.Unlock()
	one := npcSwingKind(orc)
	var worn [21]bool
	worn[14] = true
	if one != GetSwing(0, 40, worn) {
		t.Fatalf("its own swing %d, want GetSwing's for a one-hander", one)
	}
	w.SetNPCSwing(database.NPCSwingRules{ByName: map[string]database.NPCSwingRule{"orc warrior": {Primary: 2, Secondary: -1}}})
	buf := SerializeNPCUpdate(1, orc)
	if buf[91] != 2 || buf[92] != 0 {
		t.Fatalf("its channel's hands %d, %d, want 2 and its own 0", buf[91], buf[92])
	}
	var two [21]bool
	two[16] = true
	if got, want := npcSwingKind(orc), GetSwing(0, 40, two); got != want || got == one {
		t.Fatalf("its round's swing %d, want a two-hander's %d (not the one-hander's %d)", got, want, one)
	}
	if orc.PrimaryType != 1 {
		t.Errorf("its own type was overwritten: %d", orc.PrimaryType)
	}
	// the controls
	if b := SerializeNPCUpdate(1, other); b[91] != 1 || npcSwingKind(other) != one {
		t.Errorf("a creature of no rule: hand %d, swing %d", b[91], npcSwingKind(other))
	}
	w.SetNPCSwing(database.NPCSwingRules{ByName: map[string]database.NPCSwingRule{"orc warrior": {Primary: 2, Secondary: -1}},
		ByRow: map[int64]database.NPCSwingRule{5001: {Primary: 3, Secondary: 7}}})
	if b := SerializeNPCUpdate(1, orc); b[91] != 3 || b[92] != 7 || npcSwingKind(orc) != one {
		t.Errorf("its row's rule: hands %d, %d, swing %d (want 3, 7 and a one-hander's)", b[91], b[92], npcSwingKind(orc))
	}
	late := &NPC{ServerID: 5003, Name: "Orc Warrior", Level: 40, PrimaryWeapon: 0x1234, PrimaryType: 1}
	w.mu.Lock()
	w.putNPCLocked(late)
	w.mu.Unlock()
	if b := SerializeNPCUpdate(1, late); b[91] != 2 {
		t.Errorf("a creature put in the world after: hand %d, want its name's 2", b[91])
	}
	w.SetNPCSwing(database.NPCSwingRules{})
	if b := SerializeNPCUpdate(1, orc); b[91] != 1 || npcSwingKind(orc) != one {
		t.Errorf("the rules gone: hand %d, swing %d", b[91], npcSwingKind(orc))
	}
}
