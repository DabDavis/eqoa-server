package gmweb

import "testing"

// The chat filter's list is an admin's to edit and used at once; its hits are
// read, never written, on the panel.
func TestTheChatFilterTablesOnThePanel(t *testing.T) {
	if n, ok := catalog["chatfilter"]; !ok || n.Write != writeAdmin || n.Live == "" || n.Label == "" {
		t.Errorf("chatfilter: %+v", n)
	}
	if n, ok := catalog["chatfilterhits"]; !ok || n.Write != writeNone || n.Hidden {
		t.Errorf("chatfilterhits: %+v", n)
	}
}
