package gmweb

import (
	"net/http"
	"os"
	"path/filepath"
	"testing"

	"github.com/eqoa/server/internal/config"
	"github.com/eqoa/server/internal/shardchat"
	"github.com/eqoa/server/internal/shardpost"
)

// A third shard's panel is reached by its own name from the main one, its data
// its own; the main panel's mail partner stays Live, whatever the order of the
// list, and the third takes the chat's connection alone.
func TestAThirdShardIsReachedAndJoinsChatAlone(t *testing.T) {
	key := filepath.Join(t.TempDir(), "gm-shard.key")
	if err := os.WriteFile(key, []byte(testShardKey+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	shard := func(id string) *fixture {
		return newFixtureWith(t, func(c *config.Config) { c.GM.ShardID, c.GM.ShardLabel, c.GM.ShardKeyFile = id, id, key })
	}
	live, third := shard("live"), shard("progression")
	mustExec(t, third.db, `UPDATE npcs SET npc_name = 'Third Guard' WHERE id = 500`)
	heir := newFixtureWith(t, func(c *config.Config) {
		c.GM.OtherShards = []config.GMShardPanel{
			{Name: "progression", Label: "Progression", URL: third.ts.URL, KeyFile: key},
			{Name: "live", Label: "Live", URL: live.ts.URL, KeyFile: key}}
	})
	c := heir.browser()
	c.login("gm")
	row := map[string]any{"table": "npcs", "key": map[string]any{"id": 500}}
	for shard, want := range map[string]string{"progression": "Third Guard", "live": "Guard Dahvel", "heirloom": "Guard Dahvel"} {
		row["shard"] = shard
		if code, out := c.op("get_row", row); code != 200 || npcName(out) != want {
			t.Errorf("%s: %d %v, want %s", shard, code, out, want)
		}
	}
	mustExec(t, third.db, `INSERT INTO contentpacks (pack, title, locked) VALUES ('odus', 'Odus', 1)`)
	if code, out := c.op("set_content_pack", map[string]any{"pack": "odus", "locked": false, "shard": "progression"}); code != 200 || out["changed"] != true {
		t.Fatalf("unlock on the third: %d %v", code, out)
	}
	if code, _ := c.op("set_content_pack", map[string]any{"pack": "odus", "locked": false}); code != 400 {
		t.Errorf("the main shard has no such pack: %d", code)
	}

	for realm, id := range map[shardchat.Realm]string{shardchat.Vanilla: "live", shardchat.Slagbreath: "progression"} {
		if p := heir.s.chatPeer(realm, "test"); p == nil || p.id != id {
			t.Fatalf("%s's panel: %+v", realm.Title(), p)
		}
	}
	for _, id := range []string{"progression", "liveserver", "Slagbreath"} {
		if r := shardchat.FromConfig(id); r != shardchat.Slagbreath || r.Other() != "" {
			t.Fatalf("%s: realm %q, mail with %q", id, r, r.Other())
		}
	}
	third.s.d.Chat = shardchat.New(shardchat.Slagbreath, nil)
	third.s.d.Post = shardpost.New(shardchat.Slagbreath)
	third.s.pairShardPost()
	if third.s.d.Post.Paired() {
		t.Error("the third's mail is paired")
	}
	for path, want := range map[string]int{shardChatPath: http.StatusUpgradeRequired, shardPostPath: http.StatusNotFound} {
		req, _ := http.NewRequest(http.MethodGet, third.ts.URL+path, nil)
		req.Header.Set(chatKeyHeader, shardCredential(testShardKey, path))
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		res.Body.Close()
		if res.StatusCode != want {
			t.Errorf("%s on the third: %d, want %d", path, res.StatusCode, want)
		}
	}
}
