package handlers

import (
	"errors"
	"log"
	"slices"
	"time"

	"github.com/eqoa/server/internal/database"
	"github.com/eqoa/server/internal/protocol"
	"github.com/eqoa/server/internal/session"
)

// A shard that is the GMs' alone (auth.gm_only): one not open yet. Its entry in
// the server list is left out for everyone else (shards' gm_only,
// ServerHandler.listFor), but a list is no gate: a client may name any address.
// The gate is here, asked of the account by the shard itself: at both sign-ins
// (0x0904, 0x0001) before the session has an account, at a creation and at the
// choice of a character, of each session a keep restart carries over
// (udp.Listener.GMOnly), and every few seconds of those playing
// (GMOnlySweep), so a GM level taken away ends the play too.

// GMOnlyRefusal is what a refused account's client is told: word 620, "Server
// not ready, please try again later." CLIENT has no line of ours at its login.
const GMOnlyRefusal = protocol.OpcodeServerNotReadyDC

// gmOnlyRefused refuses the session when the server is the GMs' alone and the
// account is no GM's. isGM nil is a server anyone may play on.
func gmOnlyRefused(isGM func(accountID int) bool, sess *session.Session, stage string, accountID int) bool {
	if isGM == nil || accountID > 0 && isGM(accountID) {
		return false
	}
	log.Printf("%s: REFUSED account %d from %s: this server is the GMs' alone (auth.gm_only); told the client (0x%04X)",
		stage, accountID, sess.RemoteAddr(), uint16(GMOnlyRefusal))
	SendDisconnect(sess, GMOnlyRefusal)
	return true
}

// GMAccounts is whose accounts are GMs' by their access level (acctlevel 1 or
// more); one that cannot be read is no GM's.
func GMAccounts(level func(accountID int) (int, error)) func(accountID int) bool {
	return func(accountID int) bool {
		if accountID <= 0 {
			return false
		}
		n, err := level(accountID)
		return err == nil && n >= 1
	}
}

// AllowToo is isGM widened by the accounts let in by id (auth.gm_only_allow),
// for the gate and the server list alone: each stays a player with no GM rights.
func AllowToo(isGM func(accountID int) bool, allow []int) func(accountID int) bool {
	if len(allow) == 0 {
		return isGM
	}
	return func(accountID int) bool {
		return accountID > 0 && slices.Contains(allow, accountID) || isGM(accountID)
	}
}

// OpenFrom is isGM until at, and every account from then on: a server or a
// list entry that opens at a time (auth.gm_only_until). A zero at never opens.
func OpenFrom(isGM func(accountID int) bool, at time.Time) func(accountID int) bool {
	if at.IsZero() {
		return isGM
	}
	return func(accountID int) bool {
		return accountID > 0 && !time.Now().Before(at) || isGM(accountID)
	}
}

// GMOnlySweep sends out each account signed in that is no GM's (any more) and
// is not in allow. A level that cannot be read sends no one out: that is the
// database's trouble, and the gates above refuse on it. It returns how many
// sessions went.
func GMOnlySweep(sm *session.Manager, level func(accountID int) (int, error), allow ...int) int {
	if sm == nil {
		return 0
	}
	accounts := map[int]bool{}
	sm.ForEach(func(sess *session.Session) bool {
		if id := int(sess.AccountID()); id > 0 {
			accounts[id] = true
		}
		return true
	})
	n := 0
	for id := range accounts {
		if l, err := level(id); err == nil && l < 1 && !slices.Contains(allow, id) || errors.Is(err, database.ErrAccountNotFound) {
			n += EjectAccount(sm, id)
		}
	}
	return n
}
