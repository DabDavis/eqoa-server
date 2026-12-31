package gmweb

import "testing"

func TestCrapsTableRowChecked(t *testing.T) {
	if err := checkRow("crapstables", map[string]any{"npc": "Sevens Marlowe", "open": 1, "stakes": "", "most_win": 100000}); err != nil {
		t.Error(err)
	}
	for _, bad := range []map[string]any{{"npc": ""}, {"npc": "A", "open": 2}, {"npc": "A", "stakes": "0"}, {"npc": "A", "most_win": 1000001},
		{"npc": "A", "most_win": 0}, {"npc": "A", "most_win": 1e300}, {"npc": "A", "most_win": 99999.5}, {"npc": "A", "most_win": "abc"}, {"npc": "A", "most_win": nil}, {"npc": "A", "open": nil}, {"npc": "A", "bank": 1000001}, {"npc": "A", "bank": -1}, {"npc": "A", "bank": 1.5}, {"npc": "A", "stakes": "60000"}} {
		if err := checkRow("crapstables", bad); err == nil {
			t.Errorf("%v taken", bad)
		}
	}
	if err := checkRow("crapsrounds", map[string]any{"serverid": 5, "bet": "pass", "stake": 5000, "point": 6}); err != nil {
		t.Error(err)
	}
	for _, bad := range []map[string]any{{"bet": "pass", "stake": 40000000, "point": 4}, {"bet": "pass", "stake": 10, "point": 7}, {"bet": "field", "stake": 10, "point": 4}, {"bet": "pass", "stake": -1, "point": 4}} {
		if err := checkRow("crapsrounds", bad); err == nil {
			t.Errorf("%v taken", bad)
		}
	}
	if err := checkRow("crapsbanks", map[string]any{"npc": "A", "held": 5000}); err != nil {
		t.Error(err)
	}
	for _, bad := range []any{-1, 1000001, "x", 0.5} {
		if err := checkRow("crapsbanks", map[string]any{"npc": "A", "held": bad}); err == nil {
			t.Errorf("held %v taken", bad)
		}
	}
}
