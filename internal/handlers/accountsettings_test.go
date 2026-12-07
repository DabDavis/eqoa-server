package handlers

import (
	"bytes"
	"encoding/binary"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/eqoa/server/internal/database"
	"github.com/eqoa/server/internal/protocol"
	"github.com/eqoa/server/internal/session"
)

// --- the client's side: its requests, and its reads of the server's messages ---

// settingsAsk is a client's list (1), get (2) or delete (4): the sub-op and,
// but for a list, the name.
func settingsAsk(sub byte, name string) []byte {
	if sub == settingsList {
		return []byte{sub}
	}
	return append([]byte{sub, byte(len(name))}, name...)
}

// settingsSaveAsk is a client's save: name, count, bytes.
func settingsSaveAsk(name string, data []byte) []byte {
	b := binary.LittleEndian.AppendUint32(settingsAsk(settingsSave, name), uint32(len(data)))
	return append(b, data...)
}

// settingsWire reads a server message as the client does, failing on a short one.
type settingsWire struct {
	t *testing.T
	b []byte
}

func (r *settingsWire) take(n int) []byte {
	r.t.Helper()
	if len(r.b) < n {
		r.t.Fatalf("short by %d bytes", n-len(r.b))
	}
	out := r.b[:n]
	r.b = r.b[n:]
	return out
}
func (r *settingsWire) u8() byte    { return r.take(1)[0] }
func (r *settingsWire) u32() uint32 { return binary.LittleEndian.Uint32(r.take(4)) }
func (r *settingsWire) str8() string {
	return string(r.take(int(r.u8())))
}
func (r *settingsWire) done() {
	r.t.Helper()
	if len(r.b) != 0 {
		r.t.Fatalf("%d bytes left over", len(r.b))
	}
}

// settingsEntry is a set as the list names it.
type settingsEntry struct {
	name        string
	size, saved uint32
}

// readSettingsList reads a list (after the opcode).
func readSettingsList(t *testing.T, b []byte) []settingsEntry {
	t.Helper()
	r := &settingsWire{t, b}
	if sub := r.u8(); sub != 1 {
		t.Fatalf("a list's sub-op %d", sub)
	}
	out := []settingsEntry{}
	for n := r.u8(); n > 0; n-- {
		out = append(out, settingsEntry{r.str8(), r.u32(), r.u32()})
	}
	r.done()
	return out
}

// readSettingsSet reads a set (after the opcode).
func readSettingsSet(t *testing.T, b []byte) (string, []byte) {
	t.Helper()
	r := &settingsWire{t, b}
	if sub := r.u8(); sub != 2 {
		t.Fatalf("a set's sub-op %d", sub)
	}
	name := r.str8()
	data := r.take(int(r.u32()))
	r.done()
	return name, data
}

// settingsOutcome is a result as read.
type settingsOutcome struct {
	sub    byte
	name   string
	status byte
}

// readSettingsResult reads a result (after the opcode).
func readSettingsResult(t *testing.T, b []byte) settingsOutcome {
	t.Helper()
	r := &settingsWire{t, b}
	if sub := r.u8(); sub != 3 {
		t.Fatalf("a result's sub-op %d", sub)
	}
	out := settingsOutcome{r.u8(), r.str8(), r.u8()}
	r.done()
	return out
}

// settingsSent is each OpcodeAccountSettings s was sent since its queue was
// last emptied, whole (a long one's pieces put back together), after the
// opcode; the queue is emptied.
func settingsSent(s *session.Session) [][]byte {
	var out [][]byte
	var whole []byte
	for _, m := range s.Queue().GetPending() {
		whole = append(whole, m.Data()...)
		if m.Type == protocol.MessageTypeSegmentReliable {
			continue
		}
		if len(whole) >= 2 && opcode(whole) == protocol.OpcodeAccountSettings {
			out = append(out, whole[2:])
		}
		whole = nil
	}
	return out
}

// settingsSend handles body from s and gives back what s was sent for it.
func settingsSend(t *testing.T, h *SupportHandler, s *session.Session, body []byte) [][]byte {
	t.Helper()
	s.Queue().GetPending()
	if err := h.handleAccountSettings(s, incoming(protocol.OpcodeAccountSettings, body)); err != nil {
		t.Fatal(err)
	}
	return settingsSent(s)
}

// settingsWrote is a save's or a delete's answer: its result, then the list.
func settingsWrote(t *testing.T, h *SupportHandler, s *session.Session, body []byte) (settingsOutcome, []settingsEntry) {
	t.Helper()
	got := settingsSend(t, h, s, body)
	if len(got) != 2 {
		t.Fatalf("answered with %d messages, want the result and the list", len(got))
	}
	return readSettingsResult(t, got[0]), readSettingsList(t, got[1])
}

// settingsListed is the list s is answered with.
func settingsListed(t *testing.T, h *SupportHandler, s *session.Session) []settingsEntry {
	t.Helper()
	got := settingsSend(t, h, s, settingsAsk(settingsList, ""))
	if len(got) != 1 {
		t.Fatalf("a list answered with %d messages", len(got))
	}
	return readSettingsList(t, got[0])
}

// settingsGot is the set s is answered with for name.
func settingsGot(t *testing.T, h *SupportHandler, s *session.Session, name string) []byte {
	t.Helper()
	got := settingsSend(t, h, s, settingsAsk(settingsGet, name))
	if len(got) != 1 {
		t.Fatalf("a get answered with %d messages", len(got))
	}
	n, data := readSettingsSet(t, got[0])
	if n != name {
		t.Fatalf("asked for %q, sent %q", name, n)
	}
	return data
}

// entryNames is the names of a list, in its order.
func entryNames(l []settingsEntry) []string {
	var out []string
	for _, e := range l {
		out = append(out, e.name)
	}
	return out
}

// pattern is n bytes of every value in turn.
func pattern(n int, seed byte) []byte {
	b := make([]byte, n)
	for i := range b {
		b[i] = byte(i) + seed
	}
	return b
}

// --- the tests ---

// The offer: sub-op 0, version 1, the most bytes of a set (12000) and the
// most sets kept (4).
func TestAccountSettingsOffer(t *testing.T) {
	want := []byte{0xB8, 0x7E, 0, 1, 0xE0, 0x2E, 0, 0, 4}
	if b := buildAccountSettingsOffer(); !bytes.Equal(b, want) {
		t.Fatalf("offer % x, want % x", b, want)
	}
	if protocol.OpcodeAccountSettings != 0x7EB8 || protocol.OpcodeAccountSettings.String() != "AccountSettings" {
		t.Fatalf("the opcode: %#x %s", uint16(protocol.OpcodeAccountSettings), protocol.OpcodeAccountSettings)
	}
}

// Every world entry offers it once, as it offers the crash reports; a shard
// with world.vanilla_ui too (it is no quality-of-life addition of the game's).
func TestAccountSettingsOfferedAtWorldEntry(t *testing.T) {
	entry := func() [][]byte {
		h := &CharacterHandler{}
		in := protocol.NewMessage(protocol.MessageTypeReliable, protocol.OpcodeCharacterInWorld)
		sess := entitySlotsSession()
		for range 2 {
			if err := h.HandleCharacterInWorld(sess, in); err != nil {
				t.Fatal(err)
			}
		}
		var out [][]byte
		for _, m := range sess.Queue().PeekPending() {
			if d := m.Data(); len(d) >= 2 && opcode(d) == protocol.OpcodeAccountSettings {
				out = append(out, d)
			}
		}
		if !slices.Contains(queuedOps(sess), protocol.OpcodeCrashReportOffer) {
			t.Fatal("the control: no crash report offer")
		}
		return out
	}
	if got := entry(); len(got) != 1 || !bytes.Equal(got[0], buildAccountSettingsOffer()) {
		t.Fatalf("a world entry sent % x", got)
	}
	vanillaUISwitch(t)
	if got := entry(); len(got) != 1 {
		t.Fatalf("world.vanilla_ui on: sent % x", got)
	}
}

// The server's messages read back as the client reads them: a list (empty,
// and newest first as given), a set (empty, and long), a result; a name past
// 255 bytes is cut to its count's most.
func TestAccountSettingsWire(t *testing.T) {
	if l := readSettingsList(t, buildAccountSettingsList(nil)[2:]); len(l) != 0 {
		t.Errorf("an empty list read %v", l)
	}
	sets := []database.AccountSetting{{Name: "touch", Size: 4096, SavedAt: 1_800_000_300},
		{Name: "pc", Size: 12000, SavedAt: 1_800_000_200}, {Name: "a-b_9", Size: 1, SavedAt: 1_800_000_100}}
	want := []settingsEntry{{"touch", 4096, 1_800_000_300}, {"pc", 12000, 1_800_000_200}, {"a-b_9", 1, 1_800_000_100}}
	if l := readSettingsList(t, buildAccountSettingsList(sets)[2:]); !slices.Equal(l, want) {
		t.Errorf("a list read %v", l)
	}
	if b := buildAccountSettingsList(sets[2:]); !bytes.Equal(b, []byte{0xB8, 0x7E, 1, 1, 5, 'a', '-', 'b', '_', '9',
		1, 0, 0, 0, 0x64, 0xD2, 0x49, 0x6B}) {
		t.Errorf("a one-set list % x", b)
	}
	for _, data := range [][]byte{nil, pattern(database.AccountSettingsMost, 3)} {
		b := buildAccountSettingsSet("pad", data)
		if opcode(b) != protocol.OpcodeAccountSettings {
			t.Fatalf("a set's opcode % x", b[:2])
		}
		if name, got := readSettingsSet(t, b[2:]); name != "pad" || !bytes.Equal(got, data) {
			t.Errorf("a set of %d bytes read %q, %d bytes", len(data), name, len(got))
		}
	}
	if b := buildAccountSettingsResult(settingsDelete, "pc", settingsNotKept); !bytes.Equal(b, []byte{0xB8, 0x7E, 3, 4, 2, 'p', 'c', 5}) {
		t.Errorf("a result % x", b)
	}
	long := strings.Repeat("x", 300)
	if r := readSettingsResult(t, buildAccountSettingsResult(settingsSave, long, settingsBadName)[2:]); r.name != long[:255] || r.status != settingsBadName {
		t.Errorf("a long name's result %d bytes, status %d", len(r.name), r.status)
	}
}

// A save is answered done and the list; a get gives the bytes back whole (a
// set of the most bytes in pieces too); the list is newest first; a name not
// kept is got empty; another account sees none of them; a delete is answered
// done and the list, a second delete of the name not kept.
func TestAccountSettingsSaveGetListDelete(t *testing.T) {
	_, h, db, as, bs := bugWorld(t) // Ann account 2, Bob account 1
	if l := settingsListed(t, h, as); len(l) != 0 {
		t.Fatalf("a new account lists %v", l)
	}
	pc := pattern(3000, 1)
	before := time.Now().Unix()
	res, l := settingsWrote(t, h, as, settingsSaveAsk("pc", pc))
	if res != (settingsOutcome{settingsSave, "pc", settingsDone}) || len(l) != 1 || l[0].name != "pc" || l[0].size != 3000 ||
		int64(l[0].saved) < before || int64(l[0].saved) > time.Now().Unix() {
		t.Fatalf("saved pc: %+v, %+v", res, l)
	}
	if got := settingsGot(t, h, as, "pc"); !bytes.Equal(got, pc) {
		t.Fatalf("pc got back %d bytes", len(got))
	}
	pad := pattern(database.AccountSettingsMost, 7)
	if res, _ := settingsWrote(t, h, as, settingsSaveAsk("pad", pad)); res.status != settingsDone {
		t.Fatalf("saved pad: %+v", res)
	}
	if got := settingsGot(t, h, as, "pad"); !bytes.Equal(got, pad) {
		t.Fatalf("pad got back %d bytes", len(got))
	}
	if res, _ := settingsWrote(t, h, as, settingsSaveAsk("touch", []byte("t"))); res.status != settingsDone {
		t.Fatalf("saved touch: %+v", res)
	}
	for name, at := range map[string]int{"pc": 1_800_000_100, "pad": 1_800_000_300, "touch": 1_800_000_200} {
		if _, err := db.Exec(`UPDATE account_settings SET saved_at = ? WHERE accountid = 2 AND name = ?`, at, name); err != nil {
			t.Fatal(err)
		}
	}
	want := []settingsEntry{{"pad", 12000, 1_800_000_300}, {"touch", 1, 1_800_000_200}, {"pc", 3000, 1_800_000_100}}
	if l := settingsListed(t, h, as); !slices.Equal(l, want) {
		t.Fatalf("listed %+v", l)
	}
	if got := settingsGot(t, h, as, "nope"); len(got) != 0 {
		t.Fatalf("a name not kept got %d bytes", len(got))
	}
	if l := settingsListed(t, h, bs); len(l) != 0 {
		t.Fatalf("Bob's account lists %v", l)
	}
	if got := settingsGot(t, h, bs, "pc"); len(got) != 0 {
		t.Fatalf("Bob got Ann's pc: %d bytes", len(got))
	}

	res, l = settingsWrote(t, h, as, settingsAsk(settingsDelete, "pc"))
	if res != (settingsOutcome{settingsDelete, "pc", settingsDone}) || !slices.Equal(entryNames(l), []string{"pad", "touch"}) {
		t.Fatalf("deleted pc: %+v, %v", res, l)
	}
	res, l = settingsWrote(t, h, as, settingsAsk(settingsDelete, "pc"))
	if res != (settingsOutcome{settingsDelete, "pc", settingsNotKept}) || len(l) != 2 {
		t.Fatalf("deleted pc again: %+v, %v", res, l)
	}
}

// An account keeps four sets: a fifth name is refused (2), overwriting one of
// the four is not, and a delete makes room.
func TestAccountSettingsTheMostKept(t *testing.T) {
	_, h, _, as, _ := bugWorld(t)
	for _, name := range []string{"a", "b", "c", "d"} {
		if res, _ := settingsWrote(t, h, as, settingsSaveAsk(name, []byte(name))); res.status != settingsDone {
			t.Fatalf("%s: %+v", name, res)
		}
	}
	res, l := settingsWrote(t, h, as, settingsSaveAsk("e", []byte("e")))
	if res != (settingsOutcome{settingsSave, "e", settingsFull}) || len(l) != 4 || slices.Contains(entryNames(l), "e") {
		t.Fatalf("a fifth name: %+v, %v", res, l)
	}
	if got := settingsGot(t, h, as, "e"); len(got) != 0 {
		t.Fatalf("the refused e got %q", got)
	}
	if res, _ := settingsWrote(t, h, as, settingsSaveAsk("b", []byte("bigger b"))); res.status != settingsDone {
		t.Fatalf("overwriting b at the most: %+v", res)
	}
	if got := settingsGot(t, h, as, "b"); string(got) != "bigger b" {
		t.Fatalf("b got %q", got)
	}
	if res, _ := settingsWrote(t, h, as, settingsAsk(settingsDelete, "a")); res.status != settingsDone {
		t.Fatalf("delete a: %+v", res)
	}
	if res, l := settingsWrote(t, h, as, settingsSaveAsk("e", []byte("e"))); res.status != settingsDone || len(l) != 4 {
		t.Fatalf("e after a delete: %+v, %v", res, l)
	}
}

// Refused with their status, each followed by the list, nothing kept: an
// empty set and one past the most (1; a count past the most with no bytes
// after it too); a name not 1-16 of [a-z0-9_-] (4), saved or deleted, its
// result naming it as sent. A get of a bad name is got empty. 16 characters
// and every kind of character allowed are taken.
func TestAccountSettingsRefusals(t *testing.T) {
	_, h, db, as, _ := bugWorld(t)
	for i, body := range [][]byte{
		settingsSaveAsk("pc", nil),
		settingsSaveAsk("pc", make([]byte, database.AccountSettingsMost+1)),
		binary.LittleEndian.AppendUint32(settingsAsk(settingsSave, "pc"), 0xFFFFFFFF),
	} {
		if res, l := settingsWrote(t, h, as, body); res != (settingsOutcome{settingsSave, "pc", settingsBadSize}) || len(l) != 0 {
			t.Errorf("size %d: %+v, %v", i, res, l)
		}
	}
	for _, name := range []string{"", "PC", "p c", "pc!", "abcdefghijklmnopq", "é", "pc\x00"} {
		if res, _ := settingsWrote(t, h, as, settingsSaveAsk(name, []byte("x"))); res != (settingsOutcome{settingsSave, name, settingsBadName}) {
			t.Errorf("save %q: %+v", name, res)
		}
		if res, _ := settingsWrote(t, h, as, settingsAsk(settingsDelete, name)); res != (settingsOutcome{settingsDelete, name, settingsBadName}) {
			t.Errorf("delete %q: %+v", name, res)
		}
		if got := settingsGot(t, h, as, name); len(got) != 0 {
			t.Errorf("get %q: %d bytes", name, len(got))
		}
	}
	var n int
	if err := db.QueryRow(`SELECT COUNT(*) FROM account_settings`).Scan(&n); err != nil || n != 0 {
		t.Fatalf("%d sets kept after the refusals (%v)", n, err)
	}
	for _, name := range []string{"abcdefghijklmnop", "a-b_9"} {
		if res, _ := settingsWrote(t, h, as, settingsSaveAsk(name, []byte("x"))); res.status != settingsDone {
			t.Errorf("save %q: %+v", name, res)
		}
	}
}

// A save or delete that does not read is answered 5, naming what was read of
// its name, then the list; a list or get that does not read, an empty
// message and an unknown sub-op are answered nothing. Nothing is kept.
func TestAccountSettingsMessagesThatDoNotRead(t *testing.T) {
	_, h, db, as, _ := bugWorld(t)
	for i, c := range []struct {
		body []byte
		want settingsOutcome
	}{
		{[]byte{settingsSave}, settingsOutcome{settingsSave, "", settingsNotKept}},
		{[]byte{settingsSave, 5, 'p', 'c'}, settingsOutcome{settingsSave, "", settingsNotKept}},
		{settingsAsk(settingsSave, "pc"), settingsOutcome{settingsSave, "pc", settingsNotKept}},
		{append(binary.LittleEndian.AppendUint32(settingsAsk(settingsSave, "pc"), 100), "short"...), settingsOutcome{settingsSave, "pc", settingsNotKept}},
		{[]byte{settingsDelete}, settingsOutcome{settingsDelete, "", settingsNotKept}},
		{[]byte{settingsDelete, 3, 'p'}, settingsOutcome{settingsDelete, "", settingsNotKept}},
	} {
		if res, l := settingsWrote(t, h, as, c.body); res != c.want || len(l) != 0 {
			t.Errorf("%d (% x): %+v, %v", i, c.body, res, l)
		}
	}
	for i, body := range [][]byte{nil, {settingsGet}, {settingsGet, 9, 'p', 'c'}, {0}, {5, 2, 'p', 'c'}, {9}} {
		if got := settingsSend(t, h, as, body); len(got) != 0 {
			t.Errorf("%d (% x) answered % x", i, body, got)
		}
	}
	var n int
	if err := db.QueryRow(`SELECT COUNT(*) FROM account_settings`).Scan(&n); err != nil || n != 0 {
		t.Fatalf("%d sets kept (%v)", n, err)
	}
}

// With no account or no store every save and delete is not kept (5), a list
// is empty and a get empty.
func TestAccountSettingsWithNoStore(t *testing.T) {
	c := newChatWorld(t)
	h := NewSupportHandler(c.gw, nil)
	as, _ := c.join(1, "Ann", 100, 100, 0)
	as.SetAccountID(2)
	if res, l := settingsWrote(t, h, as, settingsSaveAsk("pc", []byte("x"))); res.status != settingsNotKept || len(l) != 0 {
		t.Fatalf("no store, a save: %+v, %v", res, l)
	}
	if got := settingsGot(t, h, as, "pc"); len(got) != 0 {
		t.Fatalf("no store, a get: %d bytes", len(got))
	}

	_, h2, _, bs, _ := bugWorld(t)
	bs.SetAccountID(0)
	if res, l := settingsWrote(t, h2, bs, settingsAsk(settingsDelete, "pc")); res.status != settingsNotKept || len(l) != 0 {
		t.Fatalf("no account, a delete: %+v, %v", res, l)
	}
	if l := settingsListed(t, h2, bs); len(l) != 0 {
		t.Fatalf("no account, a list: %v", l)
	}
}

// An account, a GM's too, may save and delete 30 times an hour, one right
// after another: the 31st is refused (3) and still followed by the list, and
// changes nothing; an hour on it may again. Lists and gets are counted apart,
// 120 an hour, one right after another; past them they are not answered. The
// list after a save is not counted.
func TestAccountSettingsLimits(t *testing.T) {
	_, h, _, as, bs := bugWorld(t) // Bob (account 1) a GM
	for i := range accountSettingsWritesPerHour {
		body := settingsSaveAsk("pc", []byte{byte(i)})
		if i == accountSettingsWritesPerHour-1 {
			body = settingsAsk(settingsDelete, "pc")
		}
		if res, _ := settingsWrote(t, h, bs, body); res.status != settingsDone {
			t.Fatalf("write %d: %+v", i, res)
		}
	}
	for _, body := range [][]byte{settingsSaveAsk("pc", []byte("late")), settingsAsk(settingsDelete, "pc")} {
		res, l := settingsWrote(t, h, bs, body)
		if res.status != settingsTooMany || len(l) != 0 {
			t.Fatalf("past the limit: %+v, %v", res, l)
		}
	}
	if res, _ := settingsWrote(t, h, as, settingsSaveAsk("pc", []byte("ann"))); res.status != settingsDone {
		t.Fatalf("another account's save: %+v", res)
	}
	if l := settingsListed(t, h, bs); len(l) != 0 {
		t.Fatalf("Bob's lists, after the refusals: %v", l)
	}
	h.settingsWrites.mu.Lock()
	for k, ts := range h.settingsWrites.seen {
		for j := range ts {
			ts[j] = ts[j].Add(-time.Hour)
		}
		h.settingsWrites.seen[k] = ts
	}
	h.settingsWrites.mu.Unlock()
	if res, l := settingsWrote(t, h, bs, settingsSaveAsk("pc", []byte("later"))); res.status != settingsDone || len(l) != 1 {
		t.Fatalf("an hour on: %+v, %v", res, l)
	}

	// Ann: her save above sent her a list, not counted
	for i := range accountSettingsReadsPerHour {
		var got [][]byte
		if i%2 == 0 {
			got = settingsSend(t, h, as, settingsAsk(settingsList, ""))
		} else {
			got = settingsSend(t, h, as, settingsAsk(settingsGet, "pc"))
		}
		if len(got) != 1 {
			t.Fatalf("read %d answered %d messages", i, len(got))
		}
	}
	for _, body := range [][]byte{settingsAsk(settingsList, ""), settingsAsk(settingsGet, "pc")} {
		if got := settingsSend(t, h, as, body); len(got) != 0 {
			t.Fatalf("a read past the limit answered % x", got)
		}
	}
	if res, l := settingsWrote(t, h, as, settingsAsk(settingsDelete, "pc")); res.status != settingsDone || len(l) != 0 {
		t.Fatalf("a delete past the reads' limit: %+v, %v", res, l)
	}
}
