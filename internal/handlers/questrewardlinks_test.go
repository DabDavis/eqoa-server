package handlers

import (
	"encoding/binary"
	"fmt"
	"slices"
	"strings"
	"testing"
	"unicode/utf16"

	"github.com/eqoa/pkg/pkg/buffer"
	"github.com/eqoa/server/internal/entity"
	"github.com/eqoa/server/internal/protocol"
	"github.com/eqoa/server/internal/session"
)

// colouredLines is every coloured chat line waiting for s, each link line's links as [name] around the names it
// marks; the other messages are dropped.
func colouredLines(t *testing.T, s *session.Session) []string {
	t.Helper()
	var out []string
	for _, m := range s.Queue().GetPending() {
		d := m.Data()
		op := protocol.GameOpcode(binary.LittleEndian.Uint16(d))
		type span struct{ at, n int }
		var spans []span
		if op == protocol.OpcodeItemLinkLine {
			r := buffer.NewReader(d[2:])
			c, _ := r.ReadByte()
			for range int(c) {
				at, _ := r.ReadUint16()
				n, _ := r.ReadUint16()
				r.ReadUint32()
				spans = append(spans, span{int(at), int(n)})
			}
			d = d[2+1+8*int(c):]
			op = protocol.GameOpcode(binary.LittleEndian.Uint16(d))
		}
		if op != protocol.OpcodeColoredChat {
			continue
		}
		r := buffer.NewReader(d[2:])
		n, _ := r.ReadUint32()
		u := make([]uint16, n)
		for i := range u {
			u[i], _ = r.ReadUint16()
		}
		for _, sp := range slices.Backward(spans) {
			u = slices.Insert(u, sp.at+sp.n, ']')
			u = slices.Insert(u, sp.at, '[')
		}
		out = append(out, string(utf16.Decode(u)))
	}
	return out
}

// A reward pick names each option's items before its box, in the box's order: as links to a client that takes them,
// with their figures to one that does not, and nothing for an option of no items.
func TestARewardPickNamesItsItems(t *testing.T) {
	f := newQuestFixture(t)
	cog := f.tw.add(3, &entity.NPC{ServerID: 703, Name: "Cogwhisker", SpawnX: 25404, SpawnY: 54.1, SpawnZ: 15726})
	mighty, shifting := f.pattern("Ring of Mighty Sands", 1), f.pattern("Ring of Shifting Sands", 1)
	potion := f.pattern("Sand Draught", 20)
	f.exec(`UPDATE itempattern SET levelreq = 25, AC = 4, str = 10 WHERE patternid = ?`, mighty)
	f.exec(`INSERT INTO quests (questid, name, enabled, giver, minlevel, maxlevel) VALUES (10040, 'Sands', 1, 'Malsis', 1, 60)`)
	f.exec(`INSERT INTO queststeps (questid, step, kind, target, journal, choices) VALUES (10040, 1, 'talk', 'Cogwhisker', 'Pick.', ?)`,
		fmt.Sprintf(`{"ask":"Take one of these.","options":[{"answer":"The Ring of Mighty Sands","items":"%d"},`+
			`{"answer":"The Ring of Shifting Sands","items":"%d,%d*5"},{"answer":"Nothing"}]}`, mighty, shifting, potion))
	f.qe.links = NewItemLinks()
	f.qe.ReloadQuests()
	if msg, err := f.qe.SetCharacterQuest(f.sid, 10040, QuestGive, 0); err != nil {
		t.Fatalf("%s %v", msg, err)
	}
	f.msgs()

	f.tw.talk(cog)
	ps2 := colouredLines(t, f.tw.s)
	want := []string{"Choice 1: Ring of Mighty Sands (level 25, AC +4, STR +10)", "Choice 2: Ring of Shifting Sands",
		"Choice 2: 5 Sand Draught"}
	if !slices.Equal(ps2, want) {
		t.Errorf("a PS2 was told %q, want %q", ps2, want)
	}

	f.tw.s.SetItemLinks(true)
	f.tw.talk(cog)
	linked := colouredLines(t, f.tw.s)
	want = []string{"Choice 1: [Ring of Mighty Sands]", "Choice 2: [Ring of Shifting Sands], 5 [Sand Draught]"}
	if !slices.Equal(linked, want) {
		t.Errorf("a linking client was told %q, want %q", linked, want)
	}
	if n := f.qe.links.Len(); n != 3 {
		t.Errorf("%d links made, want 3", n)
	}
	if s := strings.Join(linked, " "); strings.Contains(s, "Nothing") {
		t.Errorf("an option of no items was named: %q", s)
	}
}
