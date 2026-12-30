package gmweb

import (
	"strings"
	"testing"
)

// A GM's npclevelrange row is stored by the name's key, read by the world at once, and refused
// with no name or a range that is no whole number of levels from 0 to 10.
func TestLevelRangeEditsAreLive(t *testing.T) {
	f := newFixture(t)
	c := f.browser()
	c.login("gm")
	code, out := c.op("insert_row", map[string]any{"table": "npclevelrange",
		"values": map[string]any{"name": "A Decaying Skeleton", "below": 2, "above": 1, "note": "the test's"}})
	if code != 200 {
		t.Fatalf("insert: %d %v", code, out)
	}
	if live, _ := out["live"].(string); !strings.Contains(live, "next return from a death") || !strings.Contains(live, "1 name(s)") {
		t.Errorf("live: %v", out["live"])
	}
	if code, out = c.op("get_row", map[string]any{"table": "npclevelrange", "key": map[string]any{"name": "a decaying skeleton"}}); code != 200 {
		t.Errorf("not stored by its key: %d %v", code, out)
	}
	for _, bad := range []map[string]any{{"name": "  ", "below": 1}, {"name": "a bat", "below": -1}, {"name": "a bat", "above": 11}, {"name": "a bat", "above": 1.5}} {
		if code, out := c.op("insert_row", map[string]any{"table": "npclevelrange", "values": bad}); code != 400 {
			t.Errorf("insert %v: %d %v, want refused", bad, code, out)
		}
	}
	code, out = c.op("delete_row", map[string]any{"table": "npclevelrange", "key": map[string]any{"name": "a decaying skeleton"}})
	if live, _ := out["live"].(string); code != 200 || !strings.Contains(live, "0 name(s)") {
		t.Errorf("delete: %d %v", code, out)
	}
}
