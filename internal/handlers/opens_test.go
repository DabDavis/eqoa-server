package handlers

import (
	"testing"
	"time"

	"github.com/eqoa/server/internal/config"
	"gopkg.in/yaml.v3"
)

// A shard with opens is listed closed (CLIENT's all-ones address) to all but
// its early accounts until then, and auth.gm_only_until ends the GM gate.
func TestAShardOpensAtItsTime(t *testing.T) {
	var cfg struct {
		Shards []config.ShardConfig `yaml:"shards"`
		Auth   config.AuthConfig    `yaml:"auth"`
	}
	in := "auth:\n  gm_only: true\n  gm_only_until: 2026-12-22T23:00:00Z\nshards:\n  - name: \"Slag\"\n    port: 10072\n    opens: 2026-12-22T23:00:00Z\n    open_early: [1, 10]\n"
	if err := yaml.Unmarshal([]byte(in), &cfg); err != nil {
		t.Fatal(err)
	}
	want := time.Date(2026, 12, 22, 23, 0, 0, 0, time.UTC)
	if !cfg.Auth.GMOnlyUntil.Equal(want) || len(cfg.Shards) != 1 || !cfg.Shards[0].Opens.Equal(want) {
		t.Fatalf("parsed %v %+v", cfg.Auth.GMOnlyUntil, cfg.Shards)
	}
	list, bad := ShardList(cfg.Shards, "127.0.0.1", 10070)
	if len(bad) > 0 || len(list) != 1 {
		t.Fatal(list, bad)
	}
	h := &ServerHandler{isGM: func(id int) bool { return id == 5 }}
	later := list[0]
	later.Opens = time.Now().Add(time.Hour)
	for id, closed := range map[int]bool{0: true, 1: false, 10: false, 5: true, 99: true} {
		if got := h.closedTo(later, id); got != closed {
			t.Errorf("before it opens, account %d closed %v, want %v", id, got, closed)
		}
	}
	gmsOnly := later
	gmsOnly.OpenEarly = nil
	if h.closedTo(gmsOnly, 5) || !h.closedTo(gmsOnly, 99) {
		t.Error("with no open_early, GMs alone are early")
	}
	past := later
	past.Opens = time.Now().Add(-time.Second)
	if h.closedTo(past, 99) || h.closedTo(ServerInfo{}, 99) {
		t.Error("an entry that opened, or never closed, is open")
	}
	gm := func(id int) bool { return id == 5 }
	shut := OpenFrom(gm, time.Now().Add(time.Hour))
	open := OpenFrom(gm, time.Now().Add(-time.Second))
	never := OpenFrom(gm, time.Time{})
	if shut(99) || !shut(5) || !open(99) || open(0) || never(99) || !never(5) {
		t.Error("the gate's opening is wrong")
	}
}
