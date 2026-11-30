package handlers

// tauntaddcmd.go — /tauntadd (and #tauntadd), this server's taunt rule (entity/tauntadd.go,
// internal/tauntadd):
//
//   - /tauntadd: the value now (any GM);
//   - /tauntadd <n>: n is 0 (taunts raise to the top and hold, as before) or 100 to 300 (a taunt
//     adds that percent of its hate, nothing more); an admin's (gm.admin_level), at once, kept over
//     a restart (config.yaml), audited and told to this server's GMs. Only this server changes.

import (
	"fmt"
	"strconv"
	"sync"

	"github.com/eqoa/server/internal/session"
	"github.com/eqoa/server/internal/tauntadd"
)

var tauntAddCtl struct {
	mu    sync.RWMutex
	c     *tauntadd.Control
	level int
}

// SetTauntAddControl gives /tauntadd its switch and the acctlevel a change needs (gm.admin_level).
func SetTauntAddControl(c *tauntadd.Control, adminLevel int) {
	tauntAddCtl.mu.Lock()
	tauntAddCtl.c, tauntAddCtl.level = c, adminLevel
	tauntAddCtl.mu.Unlock()
}

const tauntAddUsage = "Usage: /tauntadd (the value now) | /tauntadd 0 (taunts raise and hold) | /tauntadd <100-300> (the percent a taunt adds)"

// tauntAddCommand is /tauntadd (a GM's: handleGMCommand gates it; a change an admin's).
func (h *ChatHandler) tauntAddCommand(sess *session.Session, args []string) {
	tauntAddCtl.mu.RLock()
	c, level := tauntAddCtl.c, tauntAddCtl.level
	tauntAddCtl.mu.RUnlock()
	if c == nil {
		h.gmReply(sess, "Taunts: this server has no taunt setting")
		return
	}
	if len(args) == 0 {
		h.gmReply(sess, fmt.Sprintf("Taunts on %s: %s", c.Server(), tauntadd.Words(c.Get())))
		h.gmReply(sess, tauntAddUsage)
		return
	}
	pct, err := strconv.Atoi(args[0])
	if err != nil || len(args) > 1 {
		h.gmReply(sess, tauntAddUsage)
		return
	}
	if have, err := h.access.AccessLevel(sess.AccountID()); err != nil || have < level {
		h.gmReply(sess, fmt.Sprintf("Taunts: a change is an admin's (acctlevel %d)", level))
		return
	}
	line, err := c.Set(pct, gmEditOf(sess))
	if err != nil {
		h.gmReply(sess, "Taunts: not changed: "+err.Error())
		return
	}
	h.gmReply(sess, line)
}
