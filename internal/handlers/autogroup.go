package handlers

import (
	"sync/atomic"

	"github.com/eqoa/server/internal/entity"
	"github.com/eqoa/server/internal/session"
)

// autogroup.go: the auto-group queue's question and words (entity/autogroup.go has its
// rules). Registering in the group search asks it, where world.auto_group is on; /lfg auto
// joins and /lfg auto off leaves, on every client.

const autoGroupBoxMark = 0x50000000

const (
	autoGroupAskAlone  = "Join the auto-group queue? You'll be invited to a group near your level that needs your role."
	autoGroupAskLeader = "Join the auto-group queue? It invites players near your level for the roles your group is missing."
	autoGroupYes       = "Yes, find me a group"
	autoGroupYesLeader = "Yes, fill my group"
	autoGroupNo        = "No, just list me"

	autoGroupInLine      = "You are in the auto-group queue. Group invites will come to you. Type /lfg auto off to leave it."
	autoGroupOutLine     = "You are not in the auto-group queue. Type /lfg auto to join it."
	autoGroupRefusedLine = "Only a registered player who leads their group, or is in none, can join the auto-group queue."
)

var autoGroupSeq atomic.Uint32

// askAutoGroup asks a character just registered whether to join the queue, unless it is in
// it or the queue is closed.
func askAutoGroup(gw *entity.World, sess *session.Session, leader bool) {
	if !gw.AutoGroupOn() || gw.InAutoGroup(sess) {
		return
	}
	ask, yes := autoGroupAskAlone, autoGroupYes
	if leader {
		ask, yes = autoGroupAskLeader, autoGroupYesLeader
	}
	SendQuestPopupMulti(sess, autoGroupBoxMark|autoGroupSeq.Add(1)&0xFFFFFF, ask, []string{yes, autoGroupNo})
}

// answerAutoGroup is HandleDialogueOption's question for the queue's box. It reports
// whether the box was its.
func answerAutoGroup(gw *entity.World, sess *session.Session, box uint32, option byte) bool {
	if box&0xFF000000 != autoGroupBoxMark {
		return false
	}
	if option == 0 && gw != nil && gw.AutoGroupOn() {
		joinAutoGroup(gw, sess)
	}
	return true
}

func joinAutoGroup(gw *entity.World, sess *session.Session) {
	line := autoGroupInLine
	if !gw.JoinAutoGroup(sess) {
		line = autoGroupRefusedLine
	}
	SendColoredChat(sess, line, lfgBlue[0], lfgBlue[1], lfgBlue[2])
}

// autoGroupCommand is /lfg auto (registering the character too) and /lfg auto off, which
// leaves the group search's registration as it is.
func autoGroupCommand(gw *entity.World, sess *session.Session, on bool) {
	if on {
		if status, _ := gw.SetLFG(sess, true); status == entity.LFGNotLeader {
			SendErrorMessage(sess, lfgNotLeader)
			return
		} else if status == entity.LFGCannot { // told why
			return
		}
		joinAutoGroup(gw, sess)
		return
	}
	gw.LeaveAutoGroup(sess)
	SendColoredChat(sess, autoGroupOutLine, lfgBlue[0], lfgBlue[1], lfgBlue[2])
}

// sayAutoGroup is /lfg's line for the queue.
func sayAutoGroup(gw *entity.World, sess *session.Session) {
	line := autoGroupOutLine
	if gw.InAutoGroup(sess) {
		line = autoGroupInLine
	}
	SendColoredChat(sess, line, lfgBlue[0], lfgBlue[1], lfgBlue[2])
}
