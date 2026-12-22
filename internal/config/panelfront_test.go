package config

import "testing"

func TestTheGameServersPanelBehindAFront(t *testing.T) {
	c := GMConfig{Port: 8081, Bind: "127.0.0.1", PublicURL: "https://gm.example", ShardID: "heirloom",
		Wiki: GMWikiConfig{Enabled: true, Port: 8083}, Front: &GMFront{OwnURL: "http://127.0.0.1:8086", KeyFile: "k"}}
	b, err := c.Behind()
	if err != nil {
		t.Fatal(err)
	}
	if b.Port != 8086 || b.Bind != "127.0.0.1" || b.PublicURL != "" || b.ShardKeyFile != "k" || b.Wiki.Enabled || b.Front != nil || b.ShardID != "heirloom" {
		t.Fatalf("behind: %+v", b)
	}
	if c.Port != 8081 || c.Front == nil || !c.Wiki.Enabled {
		t.Fatalf("the front's own settings changed: %+v", c)
	}
	for _, bad := range []GMFront{
		{OwnURL: "http://10.5.0.1:8086", KeyFile: "k"},    // not this machine's own
		{OwnURL: "https://127.0.0.1:8086", KeyFile: "k"},  // not http
		{OwnURL: "http://127.0.0.1:8081", KeyFile: "k"},   // the front's port
		{OwnURL: "http://127.0.0.1", KeyFile: "k"},        // no port
		{OwnURL: "http://127.0.0.1:8086/x", KeyFile: "k"}, // a path
		{OwnURL: "http://127.0.0.1:8086"},                 // no key
	} {
		c.Front = &bad
		if _, err := c.Behind(); err == nil {
			t.Errorf("%+v was taken", bad)
		}
	}
}
