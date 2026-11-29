package gmweb

import "testing"

// The panel holds an npcswing row (Live petition 5712) to a key and each hand -1 or a type 0-10, one set at least.
func TestNPCSwingRowsAreChecked(t *testing.T) {
	for _, ok := range []map[string]any{
		{"npc": "orc warrior", "primary_type": 2, "secondary_type": -1},
		{"npc": "#5001", "primary_type": -1, "secondary_type": 7},
		{"primary_type": 4}, // an edit of one column
	} {
		if err := checkNPCSwingRow(ok); err != nil {
			t.Errorf("%v refused: %v", ok, err)
		}
	}
	for _, bad := range []map[string]any{
		{"npc": "", "primary_type": 2},
		{"npc": "#0", "primary_type": 2},
		{"npc": "orc", "primary_type": 11},
		{"npc": "orc", "secondary_type": -2},
		{"npc": "orc", "primary_type": -1, "secondary_type": -1},
	} {
		if err := checkNPCSwingRow(bad); err == nil {
			t.Errorf("%v taken", bad)
		}
	}
	if _, ok := catalog["npcswing"]; !ok {
		t.Error("no catalog entry for npcswing")
	}
}
