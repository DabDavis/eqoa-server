package gmweb

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/eqoa/server/internal/config"
	"github.com/eqoa/server/internal/database"
)

// The front (front.go): a panel with no world in front of its server's own.

// frontPair is Heirloom split: own is its game server's panel behind the front,
// front the panel GMs reach, on the same database, and live another shard.
func frontPair(t *testing.T) (front, own, live *fixture) {
	t.Helper()
	key := filepath.Join(t.TempDir(), "gm.key")
	if err := os.WriteFile(key, []byte(testShardKey+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	live = newFixtureWith(t, func(c *config.Config) {
		c.GM.ShardID, c.GM.ShardLabel, c.GM.ShardKeyFile = "live", "Live", key
	})
	mustExec(t, live.db, `UPDATE npcs SET npc_name = 'Live Guard' WHERE id = 500`)
	own = newFixtureWith(t, func(c *config.Config) { c.GM.ShardKeyFile = key })

	cfg := config.DefaultConfig()
	cfg.Server.DBPath = own.s.d.Config.Server.DBPath
	cfg.Auth.BCryptCost = 4
	cfg.GM.Port = 1
	cfg.GM.LogPath = filepath.Join(t.TempDir(), "panel.log")
	cfg.GM.OtherShards = []config.GMShardPanel{{Name: "live", Label: "Live", URL: live.ts.URL, KeyFile: key}}
	cfg.GM.Front = &config.GMFront{OwnURL: own.ts.URL, KeyFile: key}
	chars := database.NewSQLiteCharacterStore(own.db)
	s, err := New(Deps{Config: cfg, DB: own.db, Front: true, Characters: chars,
		Accounts: database.NewSQLiteAccountStore(own.db), NPCs: database.NewNPCStore(own.db)})
	if err != nil {
		t.Fatal(err)
	}
	ts := httptest.NewServer(s.Handler())
	t.Cleanup(ts.Close)
	return &fixture{t: t, s: s, db: own.db, ts: ts}, own, live
}

func TestAFrontHandsItsShardsCallsToItsServersPanel(t *testing.T) {
	front, own, _ := frontPair(t)
	c := front.browser()
	c.login("gm")
	key := map[string]any{"id": 500}
	for _, args := range []map[string]any{{"table": "npcs", "key": key}, {"table": "npcs", "key": key, "shard": "heirloom"}} {
		if code, out := c.op("get_row", args); code != 200 || npcName(out) != "Guard Dahvel" {
			t.Fatalf("here %v: %d %v", args, code, out)
		}
	}
	// a change applies to the game server's world, as only its panel can
	if code, out := c.op("update_row", map[string]any{"table": "npcs", "key": key, "values": map[string]any{"npc_level": 44}}); code != 200 {
		t.Fatalf("update: %d %v", code, out)
	}
	if n := own.world.NPCs[500]; n == nil || n.Level != 44 {
		t.Fatalf("the game server's world: %+v", n)
	}
	var via string
	if err := own.db.QueryRow(`SELECT via FROM gm_audit ORDER BY id DESC LIMIT 1`).Scan(&via); err != nil || via != "web via heirloom panel" {
		t.Fatalf("audited via %q (%v)", via, err)
	}
	if code, out := c.op("get_row", map[string]any{"table": "npcs", "key": key, "shard": "live"}); code != 200 || npcName(out) != "Live Guard" {
		t.Fatalf("shard live: %d %v", code, out)
	}
}

func TestAFrontStaysUpWhileItsServerIsDown(t *testing.T) {
	front, own, _ := frontPair(t)
	c := front.browser()
	c.login("gm")
	own.ts.Close()
	key := map[string]any{"id": 500}
	if code, out := c.op("get_row", map[string]any{"table": "npcs", "key": key}); code != http.StatusBadGateway ||
		!strings.Contains(out["error"].(string), "Heirloom shard's panel did not answer") {
		t.Fatalf("down: %d %v", code, out)
	}
	// the front's own: signed in, the work board; and the other shards
	if code, out := c.do("GET", "/api/auth/session", nil); code != 200 {
		t.Fatalf("session: %d %v", code, out)
	}
	if code, out := c.op("post_work", map[string]any{"title": "Heirloom is down"}); code != 200 {
		t.Fatalf("post_work: %d %v", code, out)
	}
	if code, out := c.op("get_row", map[string]any{"table": "npcs", "key": key, "shard": "live"}); code != 200 || npcName(out) != "Live Guard" {
		t.Fatalf("shard live: %d %v", code, out)
	}
}

func TestASessionItsServerEndsIsEndedOnTheFront(t *testing.T) {
	front, own, _ := frontPair(t)
	c := front.browser()
	c.login("gm")
	if code, _ := c.do("GET", "/api/auth/session", nil); code != 200 {
		t.Fatalf("signed in: %d", code)
	}
	// as a password reset handed to the game server's panel ends them
	own.s.sessions.endAccount(2, "")
	if code, out := c.do("GET", "/api/auth/session", nil); code != 401 {
		t.Fatalf("after the server's panel ended it: %d %v", code, out)
	}
}

func TestASnapshotLinkWorksThroughTheFront(t *testing.T) {
	front, _, _ := frontPair(t)
	boss := front.browser()
	boss.login("boss")
	code, out := boss.op("download_snapshot", nil)
	if code != 200 {
		t.Fatalf("download_snapshot: %d %v", code, out)
	}
	url, _ := out["url"].(string)
	file, _ := out["file"].(string)
	if !strings.HasPrefix(url, front.ts.URL+"/api/snapshot/snap_") {
		t.Fatalf("the link %q is not on the front %s", url, front.ts.URL)
	}
	if resp, _ := fetch(t, "HEAD", url); resp.StatusCode != 200 || resp.Header.Get("Content-Length") == "" {
		t.Fatalf("HEAD: %d", resp.StatusCode)
	}
	resp, gz := fetch(t, "GET", url)
	if resp.StatusCode != 200 || len(gz) == 0 || resp.Header.Get("Content-Disposition") != `attachment; filename="`+file+`"` {
		t.Fatalf("GET: %d, %d bytes, %q", resp.StatusCode, len(gz), resp.Header.Get("Content-Disposition"))
	}
	if resp, _ := fetch(t, "GET", url); resp.StatusCode != 404 {
		t.Fatalf("a second GET: %d, want 404 (once)", resp.StatusCode)
	}
}
