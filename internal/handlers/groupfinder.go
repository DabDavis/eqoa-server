package handlers

import (
	"encoding/binary"
	"log"
	"runtime/debug"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/eqoa/pkg/pkg/buffer"
	"github.com/eqoa/server/internal/entity"
	"github.com/eqoa/server/internal/playertext"
	"github.com/eqoa/server/internal/protocol"
	"github.com/eqoa/server/internal/session"
)

// groupfinder.go: the group finder's window (jibrish, 2026-12-27), its offer and its asks;
// entity/groupfinder.go has the rules, protocol/opcodes_groupfinder.go the messages.
//
// A listing's note is at most groupNoteMost characters and held to the strictest word
// filter there is (RefusedLabel, a guild's name's) for everyone, whatever a player's own
// profanity setting: "a short note for the group, 50 characters max, that our strongest
// word filter is on by default for". One with a refused word is not listed, and its player
// is told; a GM's Silence and the mutes that stop the LFG channel refuse it too.

// groupNoteMost is the longest note, in characters.
const groupNoteMost = 50

const (
	groupNoteLongLine = "Keep the note to 50 characters."
	groupNoteWordLine = "The note has a word that isn't allowed. Change it and list your group again."
)

// What a client's window asks (protocol.OpcodeGroupFinderData): its first byte.
const (
	groupFinderOpen = iota + 1
	groupFinderList
	groupFinderUnlist
	groupFinderJoin
	groupFinderTakeBack
	groupFinderLetIn
	groupFinderTurnDown
	groupFinderLook
	groupFinderLookOff
	groupFinderInvite
)

// SendGroupFinderOffer offers the session's client the group finder.
func SendGroupFinderOffer(sess *session.Session) {
	queueReliable(sess, protocol.OpcodeGroupFinder, build(protocol.OpcodeGroupFinder, 6, func(w *buffer.Writer) { w.WriteUint32(1) }))
}

// GroupFinderHandler takes the answer to the offer and the window's asks.
type GroupFinderHandler struct {
	world *entity.World
	// gate is a note's check, as a chat line's (ChatHandler.gmChatGate)
	gate func(sess *session.Session, p *entity.Player, kind, text string) bool
}

// NewGroupFinderHandler creates the group finder's handler.
func NewGroupFinderHandler(w *entity.World, gate func(*session.Session, *entity.Player, string, string) bool) *GroupFinderHandler {
	return &GroupFinderHandler{world: w, gate: gate}
}

// RegisterHandlers registers the answer and the asks.
func (h *GroupFinderHandler) RegisterHandlers(r *Registry) {
	r.Register(protocol.OpcodeGroupFinder, h.HandleAnswer)
	r.Register(protocol.OpcodeGroupFinderData, h.HandleAsk)
}

// HandleAnswer is the client's answer to the offer: a u32, nonzero for the window.
func (h *GroupFinderHandler) HandleAnswer(sess *session.Session, msg *protocol.Message) error {
	if data := msg.Data(); len(data) >= 4 {
		sess.SetGroupFinder(binary.LittleEndian.Uint32(data) != 0)
	}
	return nil
}

// HandleAsk is the window's asks; one cut short does nothing.
func (h *GroupFinderHandler) HandleAsk(sess *session.Session, msg *protocol.Message) error {
	// a fault of the finder's own is no reason to end the server
	defer func() {
		if err := recover(); err != nil {
			log.Printf("Group finder: FAULT in an ask (%x): %v\n%s", msg.Data(), err, debug.Stack())
		}
	}()
	data := msg.Data()
	if has, _ := sess.GroupFinder(); !has || len(data) < 1 || h.world == nil {
		return nil
	}
	ask, body := data[0], data[1:]
	switch ask {
	case groupFinderOpen:
		if len(body) >= 1 {
			sess.SetFinderOpen(body[0] != 0)
		}
	case groupFinderList:
		h.list(sess, body)
		sess.ForgetFinderStanding() // refused, its window shows what stands
	case groupFinderUnlist:
		h.world.FinderUnlist(sess)
	case groupFinderLook:
		if len(body) >= 1 {
			h.world.FinderLook(sess, body[0] != 0)
			sess.ForgetFinderStanding()
		}
	case groupFinderLookOff:
		h.world.FinderLookOff(sess)
	case groupFinderJoin, groupFinderTakeBack, groupFinderLetIn, groupFinderTurnDown, groupFinderInvite:
		if len(body) < 4 {
			return nil
		}
		id := binary.LittleEndian.Uint32(body)
		switch ask {
		case groupFinderJoin:
			h.world.FinderJoin(sess, id)
		case groupFinderTakeBack:
			h.world.FinderTakeBack(sess, id)
		case groupFinderInvite:
			h.world.FinderInvite(sess, id)
		default:
			h.world.FinderAnswer(sess, id, ask == groupFinderLetIn)
		}
	}
	return nil
}

func (h *GroupFinderHandler) list(sess *session.Session, body []byte) {
	if len(body) < 3+4*entity.FinderSeats {
		return
	}
	p := h.world.SessionPlayer(sess)
	if p == nil {
		return
	}
	l := entity.GroupListing{AtOnce: body[0] != 0, Min: int(body[1]), Max: int(body[2])}
	for i := range l.Seats {
		l.Seats[i] = binary.LittleEndian.Uint32(body[3+4*i:])
	}
	note, ok := readWide(buffer.NewReader(body[3+4*entity.FinderSeats:]))
	if !ok {
		return
	}
	if l.Note, ok = h.note(sess, p, note); ok {
		h.world.FinderList(sess, l)
	}
}

// note is a listing's note as it is shown, and whether it may be: its player is told why
// not.
func (h *GroupFinderHandler) note(sess *session.Session, p *entity.Player, text string) (string, bool) {
	text = strings.Join(strings.Fields(chatLine(text, len(text))), " ")
	if text == "" {
		return "", true
	}
	if utf8.RuneCountInString(text) > groupNoteMost {
		SendErrorMessage(sess, groupNoteLongLine)
		return "", false
	}
	if h.gate != nil && !h.gate(sess, p, lfgKind, text) {
		return "", false
	}
	// a slur is kept for the GMs as one said in chat is
	if hateFilteredText(sess, p, "group note", text) != text || refusedNote(text) {
		SendErrorMessage(sess, groupNoteWordLine)
		return "", false
	}
	return text, true
}

// refusedNote is whether a note carries a refused word: its words as a name's are read
// (RefusedLabel), whatever stands between them, an accent left off, and once more with the
// signs typed for letters read as those. A number a word begins with is a number, not its
// digits typed for letters ("45-55", "45s only"), but for a digit alone.
func refusedNote(text string) bool {
	plain := []rune(strings.Map(func(c rune) rune {
		if c < 0x80 {
			return c
		}
		return playertext.PS2(c)
	}, text))
	signs := slices.Clone(plain)
	letter := func(i int) bool { return i >= 0 && i < len(plain) && unicode.IsLetter(plain[i]) }
	for i, c := range plain {
		switch {
		case c == '@':
			signs[i] = 'a'
		case c == '$':
			signs[i] = 's'
		case c == '!' && letter(i-1) && letter(i+1): // not one that ends a word
			signs[i] = 'i'
		}
	}
	words := func(r []rune) string {
		out := strings.FieldsFunc(string(r), func(c rune) bool { return !unicode.IsLetter(c) && !unicode.IsDigit(c) && c != '\'' })
		for i, w := range out {
			if rest := strings.TrimLeft(w, "0123456789"); len(w)-len(rest) >= 2 {
				out[i] = rest
			}
		}
		return strings.Join(out, " ")
	}
	return RefusedLabel(words(plain)) || RefusedLabel(words(signs))
}
