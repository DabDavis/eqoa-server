package gmweb

import (
	"testing"

	"github.com/eqoa/server/internal/config"
)

// Where another shard copies this server's accounts, gm.account_staff says who
// may change one: any other GM changes their own password and no one else's.
func TestAccountStaffAloneChangeAccounts(t *testing.T) {
	f := newFixtureWith(t, func(c *config.Config) { c.GM.AccountStaff = []int{1} })
	gm := f.browser()
	gm.login("gm")
	for _, tc := range []struct {
		op   string
		args map[string]any
	}{
		{"set_account_password", map[string]any{"account": "player", "password": "taken-over"}},
		{"create_account", map[string]any{"username": "another", "password": "longenough"}},
		{"update_row", map[string]any{"table": "accountinfo", "key": map[string]any{"accountid": 3},
			"values": map[string]any{"username": "renamed"}}},
		{"login_unlock", map[string]any{"account": "player"}},
	} {
		if code, out := gm.op(tc.op, tc.args); code != 403 {
			t.Errorf("%s by a GM not of the account staff: %d %v, want 403", tc.op, code, out)
		}
	}
	boss := f.browser()
	boss.login("boss")
	if code, out := boss.op("set_account_password", map[string]any{"account": "player", "password": "longenough"}); code != 200 {
		t.Fatalf("account staff: %d %v", code, out)
	}
	if code, out := gm.op("set_account_password", map[string]any{"account": "gm", "password": "my-own-new-one"}); code != 200 {
		t.Fatalf("a GM's own password: %d %v", code, out)
	}

	// with none named, as before: a GM sets a player's password
	free := newFixture(t)
	g := free.browser()
	g.login("gm")
	if code, out := g.op("set_account_password", map[string]any{"account": "player", "password": "longenough"}); code != 200 {
		t.Fatalf("no account staff named: %d %v", code, out)
	}
}
