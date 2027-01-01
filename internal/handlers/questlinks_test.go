package handlers

import (
	"bytes"
	"encoding/binary"
	"testing"
	"unicode/utf16"

	"github.com/eqoa/server/internal/entity"
	"github.com/eqoa/server/internal/protocol"
	"github.com/eqoa/server/internal/session"
)

// A journal line linked by its checksum becomes the quest's name, is sent
// with its link only to a client that takes quest links, opens to the quest's
// level, giver and line, and goes through a keep restart (petition 8916).
func TestQuestLinkedFromTheJournal(t *testing.T) {
	f := newQuestFixture(t)
	was := questEngine.Load()
	questEngine.Store(f.qe)
	t.Cleanup(func() { questEngine.Store(was) })
	malsis := f.tw.add(1, &entity.NPC{ServerID: 701, Name: "Malsis", SpawnX: 25403.5, SpawnY: 54.1, SpawnZ: 15725.5})
	f.tw.talk(malsis)
	f.tw.pick(boxID(f.msgs()), 0)
	f.msgs()
	_, lines := f.journal()
	if len(lines) != 1 {
		t.Fatalf("the journal: %q", lines)
	}

	h := NewChatHandler(f.tw.mgr)
	h.SetGameWorld(f.tw.w)
	say := func(key uint32) chatText {
		return h.linkedLine(f.tw.s, f.tw.p, utf16.Encode([]rune("see [q] now")), []askedLink{{start: 4, length: 3, list: itemLinkListQuest, key: key}})
	}
	if got := say(questLineKey("Some other line.")); got.text != "see [q] now" || len(got.links) != 0 {
		t.Errorf("a line no quest has: %q %d links", got.text, len(got.links))
	}
	line := say(questLineKey(lines[0])).made()
	if line.text != "see The pincers now" || len(line.links) != 1 || !line.links[0].quest || line.links[0].id == 0 {
		t.Fatalf("linked %q, links %+v", line.text, line.links)
	}

	takes, items := entitySlotsSession(), entitySlotsSession()
	takes.SetItemLinks(true)
	takes.SetQuestLinks(true)
	items.SetItemLinks(true) // an older build: item links alone
	sentOp := func(s *session.Session) protocol.GameOpcode {
		relayTo(s, protocol.OpcodeClientMessage, clientMessagePayload(line.text), line, line.text, wideLineMost)
		m := drain(s)
		if len(m) != 1 {
			t.Fatalf("%d messages", len(m))
		}
		return protocol.GameOpcode(binary.LittleEndian.Uint16(m[0]))
	}
	if op := sentOp(takes); op != protocol.OpcodeItemLinkLine {
		t.Errorf("a client with quest links: %v", op)
	}
	if op := sentOp(items); op != protocol.OpcodeClientMessage {
		t.Errorf("a client without them: %v", op)
	}

	id := line.links[0].id
	l, ok := h.links.get(id)
	if !ok || l.name != "The pincers" || l.detail != "Level 1 quest from Malsis. "+lines[0] {
		t.Fatalf("the link: %v %q %q", ok, l.name, l.detail)
	}
	want := buildQuestLinkRecord(id, l.name, l.detail)
	if want[6] != 2 || binary.LittleEndian.Uint32(want[7:]) != uint32(len("The pincers")) {
		t.Errorf("the record: % x", want[:12])
	}
	kept := h.links.keep()
	back := NewItemLinks()
	if n := back.restore(kept); n != 1 {
		t.Fatalf("restored %d", n)
	}
	if r, ok := back.get(id); !ok || !bytes.Equal(buildQuestLinkRecord(id, r.name, r.detail), want) || r.row.quest != 10010 {
		t.Errorf("after a restart: %v %+v", ok, r.row)
	}
}
