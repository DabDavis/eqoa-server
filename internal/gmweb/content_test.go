package gmweb

import (
	"testing"

	"github.com/eqoa/server/internal/content"
)

// A GM locks and unlocks a pack, and puts a lock in and takes it out, in force
// at once and audited; a revert is in force at once too. A tester may not.
func TestContentPacksInThePanel(t *testing.T) {
	f := newFixture(t)
	t.Cleanup(func() { content.Use(nil) })
	if _, err := f.db.Exec(`INSERT INTO contentpacks (pack, title, locked) VALUES ('odus', 'Odus', 0)`); err != nil {
		t.Fatal(err)
	}
	c := f.browser()
	c.login("gm")
	locked := func() bool { _, on := content.Locked(content.World, 2); return on }

	if code, out := c.op("set_content_lock", map[string]any{"pack": "odus", "kind": "world", "ref": 2, "on": true}); code != 200 || out["changed"] != true {
		t.Fatalf("the lock added: %d %v", code, out)
	}
	if locked() {
		t.Fatal("an open pack locks")
	}
	code, out := c.op("set_content_pack", map[string]any{"pack": "odus", "locked": true})
	if code != 200 || !locked() {
		t.Fatalf("locked: %d %v, in force %v", code, out, locked())
	}
	audit := out["audit"]
	if code, out := c.op("revert_change", map[string]any{"id": audit}); code != 200 || locked() {
		t.Fatalf("reverted: %d %v, in force %v", code, out, locked())
	}
	c.op("set_content_pack", map[string]any{"pack": "odus", "locked": true})
	if !locked() {
		t.Fatal("locked again: not in force")
	}
	if code, out := c.op("list_content_packs", map[string]any{"pack": "odus"}); code != 200 || out["total"] != float64(1) {
		t.Fatalf("list: %d %v", code, out)
	}
	if code, _ := c.op("set_content_lock", map[string]any{"pack": "odus", "kind": "mastery", "ref": 2, "on": true}); code != 400 {
		t.Errorf("a mastery locked: %d", code)
	}
	if code, _ := c.op("set_content_pack", map[string]any{"pack": "none", "locked": true}); code != 400 {
		t.Errorf("a pack of no row: %d", code)
	}
	if code, out := c.op("set_content_lock", map[string]any{"pack": "odus", "kind": "world", "ref": 2, "on": false}); code != 200 || locked() {
		t.Fatalf("the lock taken out: %d %v, in force %v", code, out, locked())
	}

	f.newTester()
	tc := f.browser()
	tc.login("tess")
	if code, _ := tc.op("set_content_pack", map[string]any{"pack": "odus", "locked": false}); code != 403 {
		t.Errorf("a tester set it: %d", code)
	}
}

// A character is not made one of a locked race or class by the panel; another
// column of one that is stays editable.
func TestThePanelGivesNoLockedRace(t *testing.T) {
	t.Cleanup(func() { content.Use(nil) })
	lock := func() {
		content.Use(content.Make([]content.Pack{{Name: "own", Title: "Ours", Locked: true}},
			[]content.Lock{{Pack: "own", Kind: content.Race, Ref: 11}, {Pack: "own", Kind: content.Class, Ref: 14}}))
	}
	if err := checkGMColumns("characters", map[string]any{"race": 11}); err != nil {
		t.Fatalf("the control: %v", err)
	}
	lock()
	for _, v := range []map[string]any{{"race": 11}, {"race": "11"}, {"race": float64(11)}, {"tclass": int64(14)}} {
		if checkGMColumns("characters", v) == nil {
			t.Errorf("%v is taken", v)
		}
	}
	if err := checkGMColumns("characters", map[string]any{"race": 5, "level": 11}); err != nil {
		t.Errorf("an open race: %v", err)
	}
}
