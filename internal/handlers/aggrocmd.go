package handlers

import (
	"strings"

	"github.com/eqoa/server/internal/session"
)

// aggroCommand is #aggro (a GM's): with no word, whether creatures attack the
// GM's character on sight (entity/aggro.go); `off` leaves it alone until
// `#aggro on`, kept over logouts and restarts (gmnoaggro.go), for a GM looking
// round hostile ground; a fight already on goes on.
func (h *ChatHandler) aggroCommand(sess *session.Session, args []string) {
	const usage = "Usage: #aggro [on|off]"
	if len(args) > 0 {
		var ignore bool
		switch strings.ToLower(args[0]) {
		case "off":
			ignore = true
		case "on":
		default:
			h.gmReply(sess, usage)
			return
		}
		if !h.setGMNoAggro(sess, ignore) {
			return
		}
		if ignore {
			h.gmReply(sess, "Creatures leave you alone until #aggro on, over logouts and restarts; a fight already on goes on")
		} else {
			h.gmReply(sess, "Creatures attack you on sight again")
		}
		return
	}
	ignored, _, ok := h.gameWorld.AggroIgnored(sess)
	switch {
	case !ok:
	case ignored:
		h.gmReply(sess, "Creatures leave you alone (#aggro on undoes it)")
	default:
		h.gmReply(sess, "Creatures attack you on sight (#aggro off leaves you alone)")
	}
}

// safeModeCommand is #safemode [on|off] (the owner, 2026-11-20: "make /safemode
// for GMs same as the ingame GM menu works also for sub GMs"): the TEST menu's
// Safe Mode (gmchannel.go's gmSubSafeMode), #aggro off's flag, kept over
// logouts and restarts; a GM's alone since 2026-12-01 (devcmds.go's subGMCommands). Alone it turns over; on and off set it.
func (h *ChatHandler) safeModeCommand(sess *session.Session, args []string) {
	ignored, _, ok := h.gameWorld.AggroIgnored(sess)
	if !ok {
		return
	}
	on := !ignored
	if len(args) > 0 {
		switch strings.ToLower(args[0]) {
		case "on":
			on = true
		case "off":
			on = false
		default:
			h.gmReply(sess, "Usage: #safemode [on|off]")
			return
		}
	}
	if !h.setGMNoAggro(sess, on) {
		return
	}
	if on {
		h.gmReply(sess, "Safe Mode on: creatures leave you alone (as #aggro off); a fight already on goes on")
	} else {
		h.gmReply(sess, "Safe Mode off: creatures attack you on sight again")
	}
}
