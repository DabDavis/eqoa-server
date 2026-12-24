package handlers

// gminvis.go — /gminvis (#gminvis), a GM out of every other client's view: no body,
// no name, no target, nothing to bump into (entity/gmvanish.go; the owner,
// 2026-12-22). A GM's whose account is one of world.gminvis_accounts, as /noclip's:
// any other GM is told it is not theirs, a player is answered as an unknown command.

import (
	"log"
	"strings"
	"sync"

	"github.com/eqoa/server/internal/entity"
	"github.com/eqoa/server/internal/session"
)

// What /gminvis answers, and its line in #help to one who may.
const (
	gmInvisOnLine   = "GM invisible: no one else can see you, target you or bump into you (/gminvis again to come back)."
	gmInvisOffLine  = "You are visible again."
	gmInvisNotYours = "/gminvis is for the server's own GMs alone."
	gmInvisHelp     = "  #gminvis - toggle: no other player can see you, target you or bump into you, nor see your pets"
)

var gmInvisAccounts struct {
	mu    sync.RWMutex
	names map[string]bool
}

// SetGMInvisAccounts sets world.gminvis_accounts: the accounts' usernames, any case.
func SetGMInvisAccounts(names []string) {
	m := make(map[string]bool, len(names))
	for _, n := range names {
		if n = strings.ToLower(strings.TrimSpace(n)); n != "" {
			m[n] = true
		}
	}
	gmInvisAccounts.mu.Lock()
	gmInvisAccounts.names = m
	gmInvisAccounts.mu.Unlock()
	if len(m) > 0 {
		log.Printf("GM invis: %d accounts may /gminvis (world.gminvis_accounts)", len(m))
	}
}

// mayGMInvis reports whether sess's account may /gminvis: a GM (handleGMCommand
// checked) of world.gminvis_accounts, read on each use.
func (h *ChatHandler) mayGMInvis(sess *session.Session) bool {
	u, ok := h.access.(usernames)
	if !ok || sess == nil || sess.AccountID() == 0 {
		return false
	}
	name, err := u.Username(sess.AccountID())
	if err != nil {
		return false
	}
	gmInvisAccounts.mu.RLock()
	defer gmInvisAccounts.mu.RUnlock()
	return gmInvisAccounts.names[strings.ToLower(strings.TrimSpace(name))]
}

// gmInvisCommand is /gminvis (a GM's: handleGMCommand gates it; the accounts here).
func (h *ChatHandler) gmInvisCommand(sess *session.Session, player *entity.Player) {
	if !h.mayGMInvis(sess) {
		h.gmReply(sess, gmInvisNotYours)
		return
	}
	on, ok := h.gameWorld.ToggleGMVanish(player.ServerID)
	if !ok {
		return
	}
	if on {
		h.gmReply(sess, gmInvisOnLine)
	} else {
		h.gmReply(sess, gmInvisOffLine)
	}
	log.Printf("GM: %s /gminvis %v", player.Name, on)
}
