package entity

import (
	"encoding/binary"
	"log"

	"github.com/eqoa/server/internal/database"
	"github.com/eqoa/server/internal/protocol"
	"github.com/eqoa/server/internal/session"
)

// classlabels.go — what a client that can shows for a character of a class of
// classdefs (protocol.OpcodeClassLabels, handlers/classlabels.go): racelabels.go
// for a class. A character of such a class passes as a class of CLIENT's on every
// wire site (class.go); a client that says it can is told, by name, which
// characters read differently and what their class's words are, and shows those
// in place of the wire class's: on the target's details, the trainer's summary,
// the who list, the guild roster, the buddy list, the group search, the duel
// window and, as the list is a session's and goes before the world too,
// character select. A PS2 is sent only the offer, which it ignores, and reads the
// wire class's word with the class's name on the target box's title line
// (TargetInfoLines).

// encodeClassLabels is OpcodeClassLabelsData's body: a u8 count of classes, then
// each class's u8 id and u8 wire class, its name and short name, a u16 count of
// its characters and each one's name (each string a u8 byte count and UTF-8). A
// class with no character is left out.
func encodeClassLabels(defs []ClassDef, chars []database.ClassCharacter) []byte {
	body := []byte{0}
	str := func(s string) {
		if len(s) > 255 {
			s = s[:255]
		}
		body = append(body, byte(len(s)))
		body = append(body, s...)
	}
	for _, d := range defs {
		var names []string
		for _, c := range chars {
			if c.Class == d.ID {
				names = append(names, ShownNamesOf(c.Name, c.GM, c.Sub, c.OG, c.HC)...)
			}
		}
		if len(names) == 0 || body[0] == 255 {
			continue
		}
		if len(names) > 65535 {
			names = names[:65535]
		}
		body[0]++
		body = append(body, byte(d.ID), byte(d.Wire))
		str(d.Name)
		str(d.Short)
		body = binary.LittleEndian.AppendUint16(body, uint16(len(names)))
		for _, n := range names {
			str(n)
		}
	}
	return body
}

// ClassLabelsMessage is OpcodeClassLabelsData with body, a message of its own
// size (a long list comes fragmented).
func ClassLabelsMessage(body []byte) *protocol.Message {
	msg := protocol.NewMessage(protocol.MessageTypeReliable, protocol.OpcodeClassLabelsData)
	msg.SetData(append(binary.LittleEndian.AppendUint16(make([]byte, 0, 2+len(body)), uint16(protocol.OpcodeClassLabelsData)), body...))
	return msg
}

// ClassLabelsBody is the list as the database holds it now; ok false on a
// read's error (logged).
func ClassLabelsBody(db *database.SQLiteDB) ([]byte, bool) {
	defs := ClassDefs()
	chars, err := db.CharactersOfClasses(CustomClassIDs())
	if err != nil {
		log.Printf("ClassLabels: the characters: %v", err)
		return nil, false
	}
	return encodeClassLabels(defs, chars), true
}

// RefreshClassLabels sends the list to each session whose client asked and was
// last sent another (only), before the world or in it: at an answer, a login of
// such a character, a GM's edit, a keep restart's resume. A server with no
// classdefs row sends none and reads nothing. It reports how many were sent.
// Call it without the lock held.
func (w *World) RefreshClassLabels(db *database.SQLiteDB) int {
	if db == nil || w.SessionManager == nil || len(ClassDefs()) == 0 {
		return 0
	}
	body, ok := ClassLabelsBody(db)
	if !ok {
		return 0
	}
	sent := 0
	w.SessionManager.ForEach(func(s *session.Session) bool {
		if s.TakeClassLabels(string(body)) {
			s.Queue().AddWithSequence(ClassLabelsMessage(body))
			sent++
		}
		return true
	})
	if sent > 0 {
		log.Printf("ClassLabels: %d bytes to %d clients", len(body), sent)
	}
	return sent
}
