package handlers

import "testing"

// A server with gm.admin_level 1 (its panel's) keeps level 1 GMs off the owners' list.
func TestEnforcementOwnersNeverLevelOne(t *testing.T) {
	enforcers.mu.Lock()
	names, owner := enforcers.names, enforcers.owner
	enforcers.mu.Unlock()
	defer func() {
		enforcers.mu.Lock()
		enforcers.names, enforcers.owner = names, owner
		enforcers.mu.Unlock()
	}()
	SetEnforcementAccounts(nil, 1)
	enforcers.mu.RLock()
	defer enforcers.mu.RUnlock()
	if enforcers.owner != 2 {
		t.Fatalf("owners' level %d with admin_level 1, want 2", enforcers.owner)
	}
}
