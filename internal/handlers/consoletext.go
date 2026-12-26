package handlers

import (
	"strings"

	"github.com/eqoa/server/internal/playertext"
	"github.com/eqoa/server/internal/session"
)

// consoletext.go: what one player's text may be when it goes to another. A
// PS2's edit box types letters, digits, a space and ! " % ' ( ) * + , - . / : ;
// = ? @ _ ~ (VIWndEdit::OnKeyDown and its sKeys), and CLIENT draws what comes to
// it on those terms. Its text box takes `|x` for a button's glyph, with no width,
// so a line of them never wraps, and VIUIWindow::TextBox writes its terminator
// past its 256 characters and over its own stack: a gram of 360 characters of
// `|+` killed the game as the gram was opened (the tracer, 2026-11-07, through
// VIWndReadGram's CountLines; 340 survived, and 511 periods or letters do). No
// PS2's keyboard can type that. Both chat and other player text reject the
// formatting bar, even if a client sends one.
//
// A client with the game's languages types their letters too
// (playertext.Letter), in what is said and written: chat, mail, a guild's
// charter, an away message. They are kept as written, and each session that is a
// PS2's is sent its own form of the text (ps2Chat, shownTo). A name, and a line
// a prompt waits for, is a console's alphabet still.

// The most of each a PS2 can type, less the terminator, off CLIENT: the chat
// line's editor (VIWndGame, SetMaxLength(128)), and the gram's subject and text
// as the read window keeps them (m_subject[64], m_text[512]; the compose window's
// subject is shorter, a reply's "Re:" comes on top of it).
const (
	chatLineMost    = 127
	gramSubjectMost = 63
	gramTextMost    = 511
)

// consoleTypable is whether a PS2's own line can hold c (playertext.Console).
func consoleTypable(c rune) bool { return playertext.Console(c) }

// consoleLine is s as one line of at most most characters: a line end or a tab a
// space (a Windows line end one), whatever else a PS2's keyboard cannot type left
// out. It may come back empty: the caller relays nothing then.
func consoleLine(s string, most int) string {
	return filterText(s, most, false, consoleTypable)
}

// consoleBlock is consoleLine keeping its line ends, for what a PS2 types over
// several lines (a gram's text, a guild's charter).
func consoleBlock(s string, most int) string {
	return filterText(s, most, true, consoleTypable)
}

// chatLine keeps the native and browser editors' printable ASCII and their
// languages' letters (playertext.Letter) for relay, including to the other
// shard. Only the final recipient needs a PS2 fallback.
func chatLine(s string, most int) string {
	return filterText(playertext.Spaces(s), most, false, func(c rune) bool {
		return c >= ' ' && c <= '~' && c != '|' || playertext.Letter(c)
	})
}

// writtenLine is consoleLine with the languages' letters too, for what a player
// writes that is not chat: a mail's subject, an away message. Whoever sends it on
// passes it through shownTo.
func writtenLine(s string, most int) string {
	return filterText(playertext.Spaces(s), most, false, writtenTypable)
}

// writtenBlock is writtenLine keeping its line ends (a mail's text, a guild's
// charter).
func writtenBlock(s string, most int) string {
	return filterText(playertext.Spaces(s), most, true, writtenTypable)
}

func writtenTypable(c rune) bool { return consoleTypable(c) || playertext.Letter(c) }

// ps2Chat replaces one character for one, preserving positions in a clean line:
// a letter with an accent by the letter, the rest a console cannot type by '?'.
func ps2Chat(s string) string {
	return strings.Map(func(c rune) rune {
		switch {
		case consoleTypable(c):
			return c
		case c < 0x80:
			return '?'
		}
		return playertext.PS2(c)
	}, s)
}

// shownTo is text a player wrote (writtenLine, writtenBlock) as sess's client can
// draw it: a PS2 gets no letter past ASCII. What is ASCII stays, the server's own
// words and line ends among it.
func shownTo(sess *session.Session, s string) string {
	if sess.AckMasks() { // one of ours, as chatText.forSession has it
		return s
	}
	return playertext.PS2Text(s)
}

func filterText(s string, most int, lines bool, allowed func(rune) bool) string {
	clean := len(s) <= most
	if clean {
		for _, c := range s {
			if !allowed(c) && !(lines && c == '\n') {
				clean = false
				break
			}
		}
	}
	if clean {
		return s
	}
	var b strings.Builder
	n := 0
	cr := false
	for _, c := range s {
		was := cr
		cr = c == '\r'
		switch {
		case n >= most:
			return b.String()
		case c == '\n' && was:
			continue
		case c == '\n' || c == '\r':
			if lines {
				c = '\n'
			} else {
				c = ' '
			}
		case c == '\t':
			c = ' '
		case !allowed(c):
			continue
		}
		b.WriteRune(c)
		n++
	}
	return b.String()
}
