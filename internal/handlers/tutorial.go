package handlers

import (
	"encoding/binary"
	"strings"
	"time"

	"github.com/eqoa/pkg/pkg/buffer"
	"github.com/eqoa/server/internal/protocol"
	"github.com/eqoa/server/internal/session"
)

// tutorial.go: a client with a tutorial of its own for new characters says so
// (protocol.OpcodeTutorial), and while this character's is on the server's own
// welcomes stay off: the day's guide box (welcome.go; its day is not taken, so
// a later day asks) and a new character's city boxes and controls question
// (cityintro.go). Whom to see first is still said, as a line of chat.
// /tutorial, which the player types, shows the guide as ever.

// SendTutorialOffer offers the session's client to say whether its tutorial is on.
func SendTutorialOffer(sess *session.Session) {
	sess.SetTutorialOffered()
	queueReliable(sess, protocol.OpcodeTutorial, build(protocol.OpcodeTutorial, 6, func(w *buffer.Writer) { w.WriteUint32(1) }))
}

// HandleTutorial is the client's answer: a u32, nonzero while the tutorial is on.
func HandleTutorial(sess *session.Session, msg *protocol.Message) error {
	if data := msg.Data(); len(data) >= 4 {
		sess.SetTutorial(binary.LittleEndian.Uint32(data) != 0)
	}
	return nil
}

// tutorialSettle is how long after a client has taken the question its answer is
// waited for: a PS2's never comes.
const tutorialSettle = time.Second

// tutorialWait is whether a welcome box waits to hear of the client's tutorial.
// A client reads nothing until its first world is loaded (17 s on a slow PC), so
// no time counted from the entry will do: the box waits until the question is
// acknowledged, then tutorialSettle for the answer. read is when that was first
// seen, the caller's to keep.
func tutorialWait(sess *session.Session, read *time.Time, now time.Time) bool {
	unanswered, unread := sess.TutorialUnanswered()
	if !unanswered {
		return false
	}
	if unread {
		*read = time.Time{}
		return true
	}
	if read.IsZero() {
		*read = now
	}
	return now.Sub(*read) < tutorialSettle
}

// introFirstStep is a row's No line without the words that answer the
// question ("Then you are ready to move on to your first quest."): from
// "Speak to" on, the whole line where it has none.
func introFirstStep(noLast string) string {
	if i := strings.Index(noLast, "Speak to "); i > 0 {
		return noLast[i:]
	}
	return noLast
}
