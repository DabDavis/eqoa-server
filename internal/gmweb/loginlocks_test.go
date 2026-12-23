package gmweb

import (
	"strings"
	"testing"
	"time"

	"github.com/eqoa/server/internal/auth"
)

// A GM sees who is locked out and unlocks them, audited; not an account at
// their own level, nor on a shard whose accounts are a copy.
func TestAGMUnlocksALogin(t *testing.T) {
	f := newFixture(t)
	now := time.Now()
	if err := f.db.SetLoginFails("login", []auth.Tries{
		{Name: "player", Fails: auth.FailsPerName, Last: now, Until: now.Add(9 * time.Minute)},
		{Name: "gm", Fails: 1, Last: now},
		{Name: "a-stray-password", Fails: 1, Last: now},
	}); err != nil {
		t.Fatal(err)
	}
	gm := f.browser()
	gm.login("gm")
	code, out := gm.op("login_locks", map[string]any{})
	if code != 200 {
		t.Fatalf("login_locks: %d %v", code, out)
	}
	l := out["accounts"].([]any)
	if len(l) != 2 || strings.Contains(asText(out), "stray") {
		t.Fatalf("listed %v", out)
	}
	first := l[0].(map[string]any)
	if first["username"] != "player" || first["locked"] != true || first["minutes"] != float64(9) || l[1].(map[string]any)["locked"] != false {
		t.Fatalf("the locked first, with its minutes: %v", l)
	}
	if _, out := gm.op("login_locks", map[string]any{"account": "gm"}); len(out["accounts"].([]any)) != 1 {
		t.Fatalf("one account's: %v", out)
	}
	if code, out := gm.op("login_unlock", map[string]any{"account": "player", "reason": "a saved password"}); code != 200 {
		t.Fatalf("login_unlock: %d %v", code, out)
	}
	names, last, err := f.db.LoginUnlocksAfter(0)
	if err != nil || len(names) != 1 || names[0] != "player" || last == 0 {
		t.Fatalf("the unlock asked for: %v %d %v", names, last, err)
	}
	var n int
	f.db.QueryRow(`SELECT COUNT(*) FROM gm_audit WHERE detail = 'unlocked the login of player: a saved password'`).Scan(&n)
	if n != 1 {
		t.Fatalf("%d audit lines", n)
	}
	if code, _ := gm.op("login_unlock", map[string]any{"account": "boss"}); code == 200 {
		t.Fatal("a GM unlocked an account above their level")
	}
	f.s.d.AccountsShared = true
	f.s.holdSharedAccounts()
	if code, out := gm.op("login_unlock", map[string]any{"account": "player"}); code == 200 {
		t.Fatalf("unlocked on a copy of the accounts: %v", out)
	}
}
