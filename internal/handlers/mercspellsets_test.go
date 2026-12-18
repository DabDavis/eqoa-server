package handlers

import (
	"encoding/binary"
	"slices"
	"strings"
	"testing"

	"github.com/eqoa/server/internal/database"
	"github.com/eqoa/server/internal/protocol"
	"github.com/eqoa/server/internal/session"
)

// mercspellsets.go: a merc's spell sets, saved by class; unmem.

// mercSpellsRead is OpcodeMercSpellsState read back past its book: the slot,
// the ten, the most sets kept, and the sets (name and ten); tail false when
// the state carries no sets (a server before them).
type mercSpellsRead struct {
	flags, slot, class byte
	slots              []int
	most               int
	sets               map[string][]int
	names              []string
	tail               bool
}

func readMercSpellsState(t *testing.T, d []byte) mercSpellsRead {
	t.Helper()
	i := 2 // the opcode
	u8 := func() byte {
		if i >= len(d) {
			t.Fatalf("the state ends at %d", i)
		}
		i++
		return d[i-1]
	}
	u32 := func() int {
		if i+4 > len(d) {
			t.Fatalf("the state ends at %d", i)
		}
		i += 4
		return int(binary.LittleEndian.Uint32(d[i-4:]))
	}
	name8 := func() string {
		n := int(u8())
		i += n
		return string(d[i-n : i])
	}
	varint := func() {
		for u8()&0x80 != 0 {
		}
	}
	wide := func() { i += 2 * u32() }
	var s mercSpellsRead
	if u8() != mercWindowLayout {
		t.Fatal("layout")
	}
	s.flags, s.slot = u8(), u8()
	name8()
	s.class = u8()
	u8()
	for range int(u8()) {
		for range 7 {
			varint()
		}
		u32()
		for range 7 {
			varint()
		}
		wide()
		wide()
		varint()
		name8()
		u8()
	}
	for range database.MercSpellSlotCount {
		s.slots = append(s.slots, u32())
	}
	if i == len(d) {
		return s
	}
	s.tail, s.most, s.sets = true, int(u8()), map[string][]int{}
	for range int(u8()) {
		n := name8()
		var ten []int
		for range database.MercSpellSlotCount {
			ten = append(ten, u32())
		}
		s.sets[n], s.names = ten, append(s.names, n)
	}
	if i != len(d) {
		t.Fatalf("%d bytes past the sets", len(d)-i)
	}
	return s
}

func lastMercSpells(t *testing.T, s *session.Session) mercSpellsRead {
	t.Helper()
	got := queuedWhole(s, protocol.OpcodeMercSpellsState)
	if len(got) == 0 {
		t.Fatal("no spells state")
	}
	return readMercSpellsState(t, got[len(got)-1])
}

func setAsk(_ byte, names ...string) []byte {
	var out []byte
	for _, n := range names {
		out = append(out, byte(len(n)))
		out = append(out, n...)
	}
	return out
}

// spellsAskOf is the client's OpcodeMercSpellsAsk of the merc of slot.
func spellsAskOf(t *testing.T, h *MercWindowHandler, s *session.Session, slot, op byte, fields []byte) [3]byte {
	t.Helper()
	if err := h.HandleSpellsAsk(s, incoming(protocol.OpcodeMercSpellsAsk, append([]byte{slot, op}, fields...))); err != nil {
		t.Fatal(err)
	}
	return lastMercResult(t, s)
}

func ten(at map[int]int) []int {
	out := make([]int, database.MercSpellSlotCount)
	for k, v := range at {
		out[k] = v
	}
	return out
}

// Save, list (the state's sets), load, rename and delete through the window's
// asks: a set saved is the ten as they stood, offered in every state of the
// merc, loaded back onto its slots (by its name in any case), renamed and
// deleted; each answered done.
func TestMercSpellSetsRoundTrip(t *testing.T) {
	r, m, db := newMercFixture(t)
	m.hireWith(r.anna, r.pa, 13, 0, 0, -1) // a wizard: Ice Bolt
	r.anna.SetMercWindow(1)
	h := NewMercWindowHandler(r.gw, m)
	r.drain()
	spellsAskOf(t, h, r.anna, 1, mercSpellsOpen, nil)
	if s := lastMercSpells(t, r.anna); !s.tail || s.most != database.MercSpellSetsMax || len(s.sets) != 0 || s.class != 13 {
		t.Fatalf("the open state's sets: %+v", s)
	}
	spellsAskOf(t, h, r.anna, 1, mercSpellsSet, []byte{3, 0xB6, 0x03, 0, 0})
	if got := spellsAskOf(t, h, r.anna, 1, mercSpellsSave, setAsk(0, "Nukes")); got != [3]byte{0x76, mercSpellsSave, 1} {
		t.Fatalf("save: % x", got)
	}
	want := ten(map[int]int{3: 950})
	if s := lastMercSpells(t, r.anna); !slices.Equal(s.sets["Nukes"], want) {
		t.Fatalf("the state after the save: %v", s.sets)
	}
	r.drain()
	spellsAskOf(t, h, r.anna, 1, mercSpellsClear, nil)
	if s := lastMercSpells(t, r.anna); !slices.Equal(s.slots, ten(nil)) {
		t.Fatalf("cleared: %v", s.slots)
	}
	if got := spellsAskOf(t, h, r.anna, 1, mercSpellsLoad, setAsk(0, "nUKES")); got[2] != 1 {
		t.Fatal("load refused")
	}
	if s := lastMercSpells(t, r.anna); !slices.Equal(s.slots, want) || s.flags&mercStateSet == 0 {
		t.Fatalf("loaded: %v flags %d", s.slots, s.flags)
	}
	if row, _, _ := db.Merc(r.pa.CharServerID, 1); !slices.Equal(row.SpellSlots, want) {
		t.Fatalf("the row keeps %v", row.SpellSlots)
	}
	if b, slots, _, _ := r.gw.MercLoadout(r.anna, 1); !slices.Equal(slots, want) || len(b) == 0 {
		t.Fatalf("the merc out casts from %v", slots)
	}
	r.drain()
	if got := spellsAskOf(t, h, r.anna, 1, mercSpellsRename, setAsk(0, "nukes", "Ice Only")); got[2] != 1 {
		t.Fatal("rename refused")
	}
	if s := lastMercSpells(t, r.anna); s.sets["Ice Only"] == nil || s.sets["Nukes"] != nil {
		t.Fatalf("renamed: %v", s.names)
	}
	if got := spellsAskOf(t, h, r.anna, 1, mercSpellsDelete, setAsk(0, "ice only")); got[2] != 1 {
		t.Fatal("delete refused")
	}
	if s := lastMercSpells(t, r.anna); len(s.sets) != 0 {
		t.Fatalf("deleted: %v", s.names)
	}
	r.drain()
	if got := spellsAskOf(t, h, r.anna, 1, mercSpellsLoad, setAsk(0, "Ice Only")); got[2] != 0 {
		t.Fatal("a deleted set loaded")
	}
	if got := spellsAskOf(t, h, r.anna, 1, mercSpellsSave, []byte{9, 'a'}); got[2] != 0 {
		t.Fatal("a short name's ask was done")
	}
}

// A set is its class's: saved on one wizard, it is offered and loads on the
// character's other wizard, not on its cleric, and not to another character's
// wizard.
func TestMercSpellSetsByClass(t *testing.T) {
	r, m, _ := newMercFixture(t)
	m.hireWith(r.anna, r.pa, 13, 0, 0, -1) // slot 1, a wizard
	m.hireWith(r.anna, r.pa, 9, 0, 0, -1)  // slot 2, a cleric
	m.hireWith(r.anna, r.pa, 13, 0, 0, -1) // slot 3, a wizard
	r.pc.Level = 30
	m.hireWith(r.cora, r.pc, 13, 0, 0, -1) // Cora's wizard
	r.anna.SetMercWindow(1)
	r.cora.SetMercWindow(1)
	h := NewMercWindowHandler(r.gw, m)
	r.drain()
	spellsAskOf(t, h, r.anna, 1, mercSpellsSet, []byte{0, 0xB6, 0x03, 0, 0})
	if got := spellsAskOf(t, h, r.anna, 1, mercSpellsSave, setAsk(0, "Bolt")); got[2] != 1 {
		t.Fatal("save refused")
	}
	sets := func(s *session.Session, slot byte) []string {
		t.Helper()
		spellsAskOf(t, h, s, slot, mercSpellsOpen, nil)
		st := lastMercSpells(t, s)
		if st.flags&mercStateGone != 0 {
			t.Fatalf("slot %d is not out", slot)
		}
		return st.names
	}
	if got := sets(r.anna, 3); !slices.Equal(got, []string{"Bolt"}) {
		t.Errorf("her other wizard is offered %v", got)
	}
	if got := sets(r.anna, 2); len(got) != 0 {
		t.Errorf("her cleric is offered %v", got)
	}
	if got := sets(r.cora, 1); len(got) != 0 {
		t.Errorf("Cora's wizard is offered %v", got)
	}
	if got := spellsAskOf(t, h, r.anna, 3, mercSpellsLoad, setAsk(0, "Bolt")); got[2] != 1 {
		t.Fatal("her other wizard could not load it")
	}
	if s := lastMercSpells(t, r.anna); s.slots[0] != 950 {
		t.Errorf("loaded on slot 3: %v", s.slots)
	}
	if got := spellsAskOf(t, h, r.anna, 2, mercSpellsLoad, setAsk(0, "Bolt")); got[2] != 0 {
		t.Error("her cleric loaded a wizard's set")
	}
	if got := spellsAskOf(t, h, r.cora, 1, mercSpellsLoad, setAsk(0, "Bolt")); got[2] != 0 {
		t.Error("Cora loaded Anna's set")
	}
}

// Loading puts on the slots only the spells the merc can cast, where they
// stood in the set; the rest left empty, and the player told how many.
func TestMercSpellSetLoadDropsUnknown(t *testing.T) {
	r, m, db := newMercFixture(t)
	m.hireWith(r.anna, r.pa, 13, 0, 0, -1)
	r.anna.SetMercWindow(1)
	h := NewMercWindowHandler(r.gw, m)
	if _, err := db.SaveMercSpellSet(r.pa.CharServerID, 13, "Old", []int{4242, 0, 950, 0, 0, 0, 0, 0, 0, 7777}, m.now()); err != nil {
		t.Fatal(err)
	}
	r.drain()
	if got := spellsAskOf(t, h, r.anna, 1, mercSpellsLoad, setAsk(0, "Old")); got[2] != 1 {
		t.Fatal("load refused")
	}
	if s := lastMercSpells(t, r.anna); !slices.Equal(s.slots, ten(map[int]int{2: 950})) {
		t.Fatalf("loaded %v", s.slots)
	}
	if !saidIn(r.msgs(r.anna), "2 of its spells are not in") {
		t.Error("not told of the two dropped")
	}
	// all known: nothing said dropped
	if _, err := db.SaveMercSpellSet(r.pa.CharServerID, 13, "Good", []int{950}, m.now()); err != nil {
		t.Fatal(err)
	}
	spellsAskOf(t, h, r.anna, 1, mercSpellsLoad, setAsk(0, "Good"))
	if got := r.msgs(r.anna); saidIn(got, "not in") || !saidIn(got, "takes up your spell set \"Good\"") {
		t.Errorf("a whole set: %q", got)
	}
}

// Ten sets a class at most (saving over one by its name still goes); names
// are 1 to 24 printable characters, no |, their spaces trimmed and runs of
// them one.
func TestMercSpellSetLimitsAndNames(t *testing.T) {
	r, m, db := newMercFixture(t)
	m.hireWith(r.anna, r.pa, 13, 0, 0, -1)
	r.anna.SetMercWindow(1)
	h := NewMercWindowHandler(r.gw, m)
	// the names, while none is kept (so no refusal is the cap's)
	for _, bad := range []string{"", "   ", strings.Repeat("x", 25), "a|b", "bell\x07", "caf\u00e9"} {
		if got := spellsAskOf(t, h, r.anna, 1, mercSpellsSave, setAsk(0, bad)); got[2] != 0 {
			t.Errorf("the name %q kept", bad)
		}
	}
	if sets, _ := db.MercSpellSets(r.pa.CharServerID, 13); len(sets) != 0 {
		t.Fatalf("bad names kept: %+v", sets)
	}
	for name, want := range map[string]string{"  Set   A  ": "Set A", "tab\there": "tab here", strings.Repeat("y", 24): strings.Repeat("y", 24)} {
		got, why := cleanSpellSetName(name)
		if got != want || why != "" {
			t.Errorf("%q: %q %q", name, got, why)
		}
	}
	for i := range database.MercSpellSetsMax {
		if got := spellsAskOf(t, h, r.anna, 1, mercSpellsSave, setAsk(0, "Set "+string(rune('A'+i)))); got[2] != 1 {
			t.Fatalf("set %d refused", i)
		}
	}
	r.drain()
	if got := spellsAskOf(t, h, r.anna, 1, mercSpellsSave, setAsk(0, "One More")); got[2] != 0 {
		t.Error("an eleventh set kept")
	}
	if !saidIn(r.msgs(r.anna), "the most") {
		t.Error("not told the sets are full")
	}
	if got := spellsAskOf(t, h, r.anna, 1, mercSpellsSave, setAsk(0, "set c")); got[2] != 1 {
		t.Error("saving over a set while full refused")
	}
	if sets, _ := db.MercSpellSets(r.pa.CharServerID, 13); len(sets) != database.MercSpellSetsMax || sets[2].Name != "set c" {
		t.Errorf("after saving over: %d sets, the third %q", len(sets), sets[2].Name)
	}
}

// The chat's road, a PS2's (no window): /merc spellset save, list, load,
// rename ... to ..., delete; unmem one slot and all.
func TestMercSpellSetsChat(t *testing.T) {
	r, m, db := newMercFixture(t)
	m.hireWith(r.anna, r.pa, 13, 0, 0, -1)
	r.drain()
	cmd := func(line string) []string {
		t.Helper()
		m.Command(r.anna, r.pa, line)
		return r.msgs(r.anna)
	}
	if got := cmd("spellset list"); !saidIn(got, "no wizard spell sets") {
		t.Errorf("list of none: %q", got)
	}
	cmd("spells") // the Spells box: its default ten
	row, _, _ := db.Merc(r.pa.CharServerID, 1)
	_, def, _, _ := r.gw.MercLoadout(r.anna, 1)
	if got := cmd("spellset save Go To Camp"); !saidIn(got, "as your wizard spell set \"Go To Camp\"") {
		t.Fatalf("save: %q", got)
	}
	if s, ok, _ := db.MercSpellSet(r.pa.CharServerID, 13, "go to camp"); !ok || !slices.Equal(s.Slots, def) {
		t.Fatalf("kept %v %v, want %v (row %v)", ok, s.Slots, def, row.SpellSlots)
	}
	name := strings.ToLower(row.Name)
	if got := cmd(name + " spellset rename go to camp to Camp"); !saidIn(got, "is now \"Camp\"") {
		t.Fatalf("rename: %q", got)
	}
	if got := cmd("spellsets list"); !saidIn(got, "(1 of 10): Camp.") {
		t.Errorf("list: %q", got)
	}
	if got := cmd("unmem 1"); !saidIn(got, "slot 1 is empty") {
		t.Fatalf("unmem 1: %q", got)
	}
	if row, _, _ = db.Merc(r.pa.CharServerID, 1); row.SpellSlots == nil || row.SpellSlots[0] != 0 {
		t.Fatalf("unmem 1 kept %v", row.SpellSlots)
	}
	if got := cmd("spellset load camp"); !saidIn(got, "takes up your spell set \"Camp\"") {
		t.Fatalf("load: %q", got)
	}
	if row, _, _ = db.Merc(r.pa.CharServerID, 1); !slices.Equal(row.SpellSlots, def) {
		t.Fatalf("loaded %v", row.SpellSlots)
	}
	if got := cmd("unmem all"); !saidIn(got, "spell slots are empty") {
		t.Fatalf("unmem all: %q", got)
	}
	if row, _, _ = db.Merc(r.pa.CharServerID, 1); !slices.Equal(row.SpellSlots, ten(nil)) {
		t.Fatalf("unmem all kept %v (all ten empty, not none set)", row.SpellSlots)
	}
	if _, slots, set, _ := r.gw.MercLoadout(r.anna, 1); !set || !slices.Equal(slots, ten(nil)) {
		t.Errorf("the merc out after unmem all: set %v %v", set, slots)
	}
	for _, bad := range []string{"unmem 0", "unmem 11", "unmem"} {
		if got := cmd(bad); !saidIn(got, "unmem all, or unmem <1-10>") {
			t.Errorf("%s: %q", bad, got)
		}
	}
	if got := cmd("spellset delete camp"); !saidIn(got, "You delete your wizard spell set \"Camp\"") {
		t.Fatalf("delete: %q", got)
	}
	if got := cmd("spellset load camp"); !saidIn(got, "no wizard spell set") {
		t.Errorf("load of a deleted set: %q", got)
	}
	if !mercWords("spellset list") || !mercWords("1 unmem all") || !mercWords("kel spellset save x") {
		t.Error("a tell to a merc of the new words is not /merc's")
	}
	if n := len(queued(r.anna, protocol.OpcodeMercSpellsState)); n != 0 {
		t.Errorf("a PS2 was sent %d spell states", n)
	}
}

// Unmemorize in the window: a slot's set to spell 0 empties it alone;
// Unmemorize All (clear) empties all ten, which is not none set (default).
func TestMercWindowUnmemorize(t *testing.T) {
	r, m, db := newMercFixture(t)
	m.hireWith(r.anna, r.pa, 13, 0, 0, -1)
	r.anna.SetMercWindow(1)
	h := NewMercWindowHandler(r.gw, m)
	spellsAskOf(t, h, r.anna, 1, mercSpellsSet, []byte{4, 0xB6, 0x03, 0, 0})
	if got := spellsAskOf(t, h, r.anna, 1, mercSpellsSet, []byte{4, 0, 0, 0, 0}); got[2] != 1 {
		t.Fatal("unmemorize one refused")
	}
	if row, _, _ := db.Merc(r.pa.CharServerID, 1); !slices.Equal(row.SpellSlots, ten(nil)) {
		t.Fatalf("after unmemorize: %v", row.SpellSlots)
	}
	spellsAskOf(t, h, r.anna, 1, mercSpellsDefault, nil)
	spellsAskOf(t, h, r.anna, 1, mercSpellsClear, nil)
	if row, _, _ := db.Merc(r.pa.CharServerID, 1); row.SpellSlots == nil || !slices.Equal(row.SpellSlots, ten(nil)) {
		t.Fatalf("unmemorize all kept %v", row.SpellSlots)
	}
	if s := lastMercSpells(t, r.anna); s.flags&mercStateSet == 0 {
		t.Error("unmemorize all reads as the default")
	}
}

// saidIn is whether a line sent holds the words.
func saidIn(msgs []string, words string) bool {
	return slices.ContainsFunc(msgs, func(m string) bool { return strings.Contains(m, words) })
}
