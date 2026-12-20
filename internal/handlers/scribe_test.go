package handlers

import (
	"bytes"
	"encoding/hex"
	"reflect"
	"slices"
	"testing"

	"github.com/eqoa/pkg/pkg/buffer"
	"github.com/eqoa/server/internal/database"
	"github.com/eqoa/server/internal/entity"
	"github.com/eqoa/server/internal/protocol"
	"github.com/eqoa/server/internal/session"
)

// Scribing against a temporary database, held to what the reference server sent a druid
// of level 23 (eqoa harvest, 2026-10-21): the scroll 39th in a full list, an
// ability at display index 18 with id 458, level 4 and range 30. The spells'
// names and other fields are made up.

type scribeFixture struct {
	t      *testing.T
	db     *database.SQLiteDB
	inv    *database.InventoryStore
	spells *database.SpellbookStore
	h      *EquipHandler
	sess   *session.Session
	player *entity.Player
	sid    uint32
}

const (
	classDruid  = 7
	classCleric = 9
	raceHalfing = 7
	druidMask   = 1 << classDruid
	healerMask  = 0x380 // druid, shaman, cleric
)

func newScribeFixture(t *testing.T) *scribeFixture {
	t.Helper()
	db, err := database.NewSQLite(t.TempDir() + "/scribe.db")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	f := &scribeFixture{t: t, db: db, inv: database.NewInventoryStore(db), spells: database.NewSpellbookStore(db)}
	rec := &database.CharacterRecord{CharName: "Scribe", AccountID: 1}
	if err := database.NewSQLiteCharacterStore(db).Create(rec); err != nil {
		t.Fatal(err)
	}
	f.sid = rec.ServerID
	f.player = &entity.Player{ServerID: 1001, CharServerID: f.sid, Name: "Scribe", Class: classDruid, Race: raceHalfing, Level: 23}
	f.sess = testSession()
	f.h = NewEquipHandler(nil, f.inv, f.spells, nil)
	f.h.playerOf = func(*session.Session) *entity.Player { return f.player }
	return f
}

// spell adds a spell pattern under its own id: level 4, range 30.0 (high
// half 0x41F0), made-up rest.
func (f *scribeFixture) spell(id int, name string, level int) {
	f.t.Helper()
	if _, err := f.db.Exec(`INSERT INTO spellpattern (spellid, abilitylvl, unk2, unk3, range, casttime, power,
		iconColor, icon, scope, recast, eqprequire, spellname, spelldesc)
		VALUES (?, ?, 0, 0, 16880, 2, 15, 1234, -5678, 1, 1, -1, ?, 'A made-up spell.')`, id, level, name); err != nil {
		f.t.Fatal(err)
	}
}

// know puts a spell in the book at a display index, off the bar.
func (f *scribeFixture) know(id, order int) {
	f.t.Helper()
	if _, err := f.db.Exec(`INSERT INTO spells (serverid, spellid, addedorder, onHotBar, whereonBar, unk1, showhide)
		VALUES (?, ?, ?, 0, -1, 0, -1)`, f.sid, id, order); err != nil {
		f.t.Fatal(err)
	}
}

// item adds an item pattern: a scroll (the scroll's art, worn nowhere) or not.
func (f *scribeFixture) item(name string, scroll bool, classes, level, maxStack int) int {
	f.t.Helper()
	icon := int64(scrollIcon)
	if !scroll {
		icon = 209763529
	}
	res, err := f.db.Exec(`INSERT INTO itempattern
		(itemcost, unk1, itemicon, unk2, equipslot, unk3, trade, rent, unk4, attacktype,
		 weapondamage, unk5, levelreq, maxstack, maxhp, duration, classuse, raceuse,
		 procanim, lore, unk6, craft, itemname, itemdesc, model, color)
		VALUES (24, 0, ?, 0, -1, 0, 0, 1, 0, 0, 0, 0, ?, ?, 0, 0, ?, 1023, 2, 0, 0, 0, ?, '', 0, 0)`,
		icon, level, maxStack, classes, name)
	if err != nil {
		f.t.Fatal(err)
	}
	id, _ := res.LastInsertId()
	return int(id)
}

// own gives the character n of an item in the inventory and returns its key
// once loadList has run (keys are positions after a MemoryDump).
func (f *scribeFixture) own(pattern, n int) {
	f.t.Helper()
	if _, err := f.inv.AddCharItem(f.sid, pattern, n, 0, 0, 0); err != nil {
		f.t.Fatal(err)
	}
}

// loadList is what SendMemoryDump leaves: the client's list, key = position.
func (f *scribeFixture) loadList() {
	f.t.Helper()
	rows, err := f.inv.GetCharacterItems(f.sid)
	if err != nil {
		f.t.Fatal(err)
	}
	f.sess.SetInventoryList(newInvList(rows))
}

// use sends UseItem(key, 0) as the item menu does, the target none.
func (f *scribeFixture) use(key uint32) [][]byte {
	f.t.Helper()
	payload := build(protocol.OpcodeInteractItem, 16, func(w *buffer.Writer) {
		w.WriteUint32(key)
		w.WriteUint32(0xFFFFFFFF)
		w.WriteByte(0)
	})[2:]
	msg := protocol.NewMessage(protocol.MessageTypeReliable, protocol.OpcodeInteractItem)
	msg.SetData(payload)
	r := NewRegistry()
	f.h.RegisterHandlers(r)
	h, ok := r.Get(protocol.OpcodeInteractItem)
	if !ok {
		f.t.Fatal("no handler for 0x003E")
	}
	if err := h(f.sess, msg); err != nil {
		f.t.Fatal(err)
	}
	var out [][]byte
	for _, m := range f.sess.Queue().GetPending() {
		out = append(out, append([]byte(nil), m.Data()...))
	}
	return out
}

func (f *scribeFixture) book() []database.SpellRow {
	f.t.Helper()
	rows, err := f.spells.GetSpellRows(f.sid)
	if err != nil {
		f.t.Fatal(err)
	}
	return rows
}

func mustHex(t *testing.T, s string) []byte {
	t.Helper()
	b, err := hex.DecodeString(s)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

// A book of 18 (display indices 0..17) and a full list of 39 things before
// the scroll, as the reference server's druid had: the scroll leaves by 0x003C at index
// 39, and 0x00B3 starts with the reference server's bytes (stamp 0, flag 1, id 458,
// display index 18, off the bar, lockout 0, +0x14 -1, level 4, range 30).
func TestScribeIsSandstorms(t *testing.T) {
	f := newScribeFixture(t)
	for i := 0; i < 18; i++ {
		f.spell(1000+i, "Known "+string(rune('A'+i)), 1)
		f.know(1000+i, i)
	}
	f.spell(458, "Minor Remedy", 4)
	filler := f.item("Pebble", false, 0x7FFF, 1, 1)
	for i := 0; i < 39; i++ {
		f.own(filler, 1)
	}
	scroll := f.item("Minor Remedy", true, healerMask, 4, 1)
	f.own(scroll, 1)
	f.loadList()

	msgs := f.use(39)
	mustOps(t, msgs, protocol.OpcodeRemoveInvItem, protocol.OpcodeAbilityAdd)
	if want := mustHex(t, "3c00270002"); !bytes.Equal(msgs[0], want) {
		t.Errorf("0x003C % X, want Sandstorm's % X", msgs[0], want)
	}
	if want := mustHex(t, "b300000000000100000094072400010001080000f041"); !bytes.HasPrefix(msgs[1], want) {
		t.Errorf("0x00B3 starts % X\n           want % X", msgs[1][:len(want)], want)
	}

	// The book holds it as the dump will send it, and the scroll is gone
	// from the database and from the client's list.
	var got database.SpellRow
	for _, r := range f.book() {
		if r.SpellID == 458 {
			got = r
		}
	}
	if got != (database.SpellRow{SpellID: 458, AddedOrder: 18, OnHotBar: 0, WhereOnHotBar: -1}) {
		t.Errorf("spells row %+v", got)
	}
	entries, _ := f.spells.GetCharacterSpells(f.sid)
	last := entries[len(entries)-1]
	if last.Pattern.SpellID != 458 || last.Unk1 != 0 || last.ShowHide != -1 {
		t.Errorf("book's last %+v", last)
	}
	if !bytes.Equal(msgs[1], buildAbilityAdd(0, true, &last)) {
		t.Error("0x00B3 is not the record the next MemoryDump sends")
	}
	for _, r := range f.rowsOf() {
		if r.Pattern.PatternID == scroll {
			t.Error("the scroll is still in the database")
		}
	}
	if l := sessionInvList(f.sess); len(l.recs) != 39 || l.index(39) != -1 {
		t.Errorf("the client's list holds %d, key 39 at %d", len(l.recs), l.index(39))
	}
}

func (f *scribeFixture) rowsOf() []database.CharInventoryEntry {
	f.t.Helper()
	rows, err := f.inv.GetCharacterItems(f.sid)
	if err != nil {
		f.t.Fatal(err)
	}
	return rows
}

// The reference server's three refusals, byte for byte, each with the scroll kept and
// the book as it was: a cleric's scroll, one of level 24, one known.
func TestScribeRefusalsAreSandstorms(t *testing.T) {
	f := newScribeFixture(t)
	f.spell(1, "Smite", 1)
	f.spell(2, "Cure", 24)
	f.spell(3, "Mending", 1)
	f.know(3, 0)
	f.own(f.item("Smite", true, 1<<classCleric, 1, 1), 1)
	f.own(f.item("Cure", true, healerMask, 24, 1), 1)
	f.own(f.item("Mending", true, healerMask, 1, 1), 1)
	f.loadList()
	for key, want := range []string{
		// "This item can't be used by your class."
		"7b0a26000000540068006900730020006900740065006d002000630061006e002700740020006200650020007500730065006400200062007900200079006f0075007200200063006c006100730073002e00ff3f3f",
		// "You are not high enough level to equip that item."
		"7b0a3100000059006f007500200061007200650020006e006f00740020006800690067006800200065006e006f0075006700680020006c006500760065006c00200074006f002000650071007500690070002000740068006100740020006900740065006d002e00ff3f3f",
		// "You already know this spell."
		"7b0a1c00000059006f007500200061006c007200650061006400790020006b006e006f0077002000740068006900730020007300700065006c006c002e00ff3f3f",
	} {
		msgs := f.use(uint32(key))
		mustOps(t, msgs, protocol.OpcodeColoredChat)
		if w := mustHex(t, want); !bytes.Equal(msgs[0], w) {
			t.Errorf("key %d: % X\n want % X", key, msgs[0], w)
		}
	}
	if n := len(f.rowsOf()); n != 3 {
		t.Errorf("%d items left, want the 3 scrolls", n)
	}
	if b := f.book(); len(b) != 1 {
		t.Errorf("book %+v", b)
	}
}

// The control: a potion with a spell's name is not a scroll (no scroll
// art), so the request is the equip toggle's, which wears nothing worn
// nowhere: nothing is sent and nothing changes.
func TestScribeNeedsTheScrollsArt(t *testing.T) {
	f := newScribeFixture(t)
	f.spell(1, "Invisibility", 1)
	f.own(f.item("Invisibility", false, 0x7FFF, 1, 1), 1)
	f.loadList()
	if msgs := f.use(0); len(msgs) != 0 {
		t.Errorf("sent %s", ops(msgs))
	}
	if len(f.book()) != 0 || len(f.rowsOf()) != 1 {
		t.Error("a potion was scribed")
	}
}

// A scroll whose spell has no record here is refused with this server's
// own line, and kept.
func TestScribeWithoutARecord(t *testing.T) {
	f := newScribeFixture(t)
	f.own(f.item("Unwritten Verse", true, druidMask, 1, 1), 1)
	f.loadList()
	msgs := f.use(0)
	mustOps(t, msgs, protocol.OpcodeColoredChat)
	if !bytes.Equal(msgs[0], coloredChatPayload(scribeNoSpell, 255, 63, 63)) {
		t.Errorf("% X", msgs[0])
	}
	if len(f.rowsOf()) != 1 {
		t.Error("the scroll went")
	}
}

// One of a stack is taken: the row and the client's record keep the rest.
func TestScribeOneOfAStack(t *testing.T) {
	f := newScribeFixture(t)
	f.spell(7, "Barkskin", 1)
	f.own(f.item("Barkskin (DRD)", true, druidMask, 1, 9), 2)
	f.loadList()
	msgs := f.use(0)
	mustOps(t, msgs, protocol.OpcodeRemoveInvItem, protocol.OpcodeAbilityAdd)
	rows := f.rowsOf()
	if len(rows) != 1 || rows[0].StackLeft != 1 {
		t.Errorf("rows %+v", rows)
	}
	if l := sessionInvList(f.sess); len(l.recs) != 1 || l.recs[0].qty != 1 {
		t.Errorf("the client's list %+v", l.recs)
	}
}

func TestScrollSpellName(t *testing.T) {
	for in, want := range map[string]string{
		"Root (SHA/DRD)":          "root",
		"Invisibility (SHA, WIZ)": "invisibility",
		"Taunt (SK/PAL)":          "taunt",
		"Camouflage (DRD)":        "camouflage",
		"Selo`s Accelerando+":     "selo's accelerando",
		"  Fire Bolt$ ":           "fire bolt",
		"Illusion: Rat":           "illusion: rat",
		"Rage (of the Bear)":      "rage (of the bear)", // not a class tag
	} {
		if got := spellKey(in); got != want {
			t.Errorf("spellKey(%q) = %q, want %q", in, got, want)
		}
	}
	spells := []database.SpellName{
		{SpellID: 183, Name: "Taunt", Level: 5},
		{SpellID: 674, Name: "Provoke", Level: 24},
		{SpellID: 1606, Name: "Taunt", Level: 8},
		{SpellID: 1607, Name: "Provoke", Level: 24},
	}
	for _, c := range []struct {
		scroll string
		level  int
		want   int
	}{
		{"Taunt (SK/PAL)", 8, 1606}, // the one at the scroll's level
		{"Provoke", 24, 674},        // the same spell twice: the first
		{"Taunt", 30, 183},          // none at its level: the first of its name
	} {
		if s, ok := scrollSpell(spells, c.scroll, c.level); !ok || s.SpellID != c.want {
			t.Errorf("scrollSpell(%q, %d) = %d %v, want %d", c.scroll, c.level, s.SpellID, ok, c.want)
		}
	}
	if _, ok := scrollSpell(spells, "Bait", 34); ok {
		t.Error("a scroll of no spell found one")
	}
}

// Display indices from 252 are not shown; the next one follows the last shown.
func TestNextDisplayIndex(t *testing.T) {
	book := []database.CharSpellEntry{{AddedOrder: 0}, {AddedOrder: 252}, {AddedOrder: 3}, {AddedOrder: 1}}
	if n := nextDisplayIndex(book); n != 4 {
		t.Errorf("next %d, want 4", n)
	}
	if n := nextDisplayIndex(nil); n != 0 {
		t.Errorf("an empty book's next %d", n)
	}
}

// Heirloom petition 4156: Ranwulf's book, 85 abilities at display indices up
// to 251 after mastery resets, took no more: every grant went after the last
// one shown. Past 251 a new ability takes the lowest gap (a run of k for k at
// once); a book with room at its end is filled there as before; one with no
// gap of k says full (252).
func TestDisplayRunFillsTheGaps(t *testing.T) {
	ranwulf := []int{0, 1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11, 12, 13, 14, 15, 16, 18, 19, 20, 21, 23, 25, 26, 27, 28, 29, 30,
		31, 32, 33, 34, 36, 37, 41, 42, 44, 46, 49, 50, 51, 52, 53, 56, 59, 60, 62, 64, 67, 68, 69, 71, 73, 78, 79, 80,
		81, 82, 86, 87, 88, 89, 90, 93, 97, 98, 100, 101, 104, 105, 114, 116, 117, 120, 172, 173, 174, 204, 221, 222,
		223, 224, 225, 250, 251}
	book := make([]database.CharSpellEntry, len(ranwulf))
	for i, o := range ranwulf {
		book[i].AddedOrder = o
	}
	if n := nextDisplayIndex(book); n != 252 {
		t.Fatalf("the control: Ranwulf's book's next %d, want 252 (read as full)", n)
	}
	for _, c := range []struct{ k, want int }{{1, 17}, {2, 38}, {3, 38}, {4, 74}, {5, 106}, {9, 121}, {51, 121}, {52, 252}} {
		if s := displayRun(book, c.k); s != c.want {
			t.Errorf("displayRun(Ranwulf, %d) = %d, want %d", c.k, s, c.want)
		}
	}
	if got := freeDisplayIndices(book, 5); !reflect.DeepEqual(got, []int{17, 22, 24, 35, 38}) {
		t.Errorf("freeDisplayIndices(Ranwulf, 5) = %v", got)
	}
	short := []database.CharSpellEntry{{AddedOrder: 0}, {AddedOrder: 5}}
	if s := displayRun(short, 3); s != 6 {
		t.Errorf("a book with room at its end: %d, want 6 (after the last, as before)", s)
	}
	if got := freeDisplayIndices(short, 2); !reflect.DeepEqual(got, []int{6, 7}) {
		t.Errorf("a book with room at its end: %v, want [6 7]", got)
	}
	tail := []database.CharSpellEntry{{AddedOrder: 0}, {AddedOrder: 249}}
	if got := freeDisplayIndices(tail, 4); !reflect.DeepEqual(got, []int{250, 251, 1, 2}) {
		t.Errorf("the end's room first, then the gaps: %v", got)
	}
	full := make([]database.CharSpellEntry, 252)
	for i := range full {
		full[i].AddedOrder = i
	}
	if s, got := displayRun(full, 1), freeDisplayIndices(full, 1); s != 252 || len(got) != 0 {
		t.Errorf("a full book: %d %v, want 252 []", s, got)
	}
}

// The workbook import of 2026-11-01: a scroll's exact name before spellKey's
// (a "+" kept), and of several records of one name the one the scribing
// character's class has. The names are made up but for the shapes.
func TestScrollSpellExactNameAndClass(t *testing.T) {
	spells := []database.SpellName{
		{SpellID: 159, Name: "Anthem of Hope +", Level: 20},
		{SpellID: 162, Name: "Melodic Blades", Level: 20},
		{SpellID: 348, Name: "Camouflage", Level: 8},
		{SpellID: 900158, Name: "Anthem of Hope", Level: 20},
		{SpellID: 901141, Name: "Camouflage", Level: 34},
		{SpellID: 901163, Name: "Melodic Blades +", Level: 20},
	}
	ranger := func(id int) bool { return id == 901141 }
	druid := func(id int) bool { return id == 348 }
	for _, c := range []struct {
		scroll string
		level  int
		has    func(int) bool
		want   int
	}{
		{"Anthem of Hope", 20, nil, 900158},     // its exact name, not the "+" record before it
		{"Anthem of Hope +", 20, nil, 159},      // the "+" record by its own name
		{"Melodic Blades", 20, nil, 162},        // exact
		{"Melodic Blades+", 20, nil, 162},       // no record "Melodic Blades+": spellKey's, the first at the level
		{"Camouflage", 34, ranger, 901141},      // the ranger's record
		{"Camouflage", 34, druid, 348},          // the druid's, whatever the scroll's level
		{"Camouflage", 34, nil, 901141},         // no class: the one at the scroll's level
		{"Camouflage", 12, nil, 348},            // none at its level: the first
		{"Camouflage (DRD)", 8, ranger, 901141}, // a class tag is no part of the name
	} {
		if s, ok := scrollSpellFor(spells, c.scroll, c.level, c.has); !ok || s.SpellID != c.want {
			t.Errorf("scrollSpellFor(%q, %d) = %d %v, want %d", c.scroll, c.level, s.SpellID, ok, c.want)
		}
	}
	if exactKey("Selo`s  Accelerando + ") != "selo's accelerando +" {
		t.Errorf("exactKey %q", exactKey("Selo`s  Accelerando + "))
	}
}

// A scroll teaches the record its exact name names, and the class's of two
// of one name; a "+" record in the book does not make the base one known,
// the same name does.
func TestScribeExactNameAndClass(t *testing.T) {
	f := newScribeFixture(t)
	f.spell(159, "Thorn Song +", 20)
	f.spell(348, "Bark Hide", 8)
	f.spell(900158, "Thorn Song", 20)
	f.spell(901141, "Bark Hide", 20)
	f.know(159, 0)
	if _, err := f.db.Exec(`INSERT INTO classspells (class, spellid, source) VALUES (?, 901141, 'eqoaemu'), (1, 348, 'dump')`,
		classDruid); err != nil {
		t.Fatal(err)
	}
	song := f.item("Thorn Song", true, druidMask, 20, 1)
	hide := f.item("Bark Hide", true, druidMask, 8, 1)
	f.own(song, 1)
	f.own(hide, 1)
	f.loadList()
	mustOps(t, f.use(0), protocol.OpcodeRemoveInvItem, protocol.OpcodeAbilityAdd)
	f.loadList()
	mustOps(t, f.use(0), protocol.OpcodeRemoveInvItem, protocol.OpcodeAbilityAdd)
	got := map[int]bool{}
	for _, r := range f.book() {
		got[r.SpellID] = true
	}
	if !got[900158] || !got[901141] || got[348] {
		t.Errorf("the book holds %v: want the base song (900158) beside its + (159), and the druid's Bark Hide (901141)", got)
	}
	// the same exact name again: known
	again := f.item("Thorn Song", true, druidMask, 20, 1)
	f.own(again, 1)
	f.loadList()
	f.use(0)
	if rows := f.rowsOf(); len(rows) != 1 {
		t.Errorf("a scroll of a spell known was taken: %d rows left", len(rows))
	}
}

// A scroll asks for its spell's own level too (2026-11-01: a shadow knight's
// scroll of level 4 taught a spell of level 12 at 4): a level 4 knight with
// a scroll of level 4 whose spell is of level 12 is refused in the level's
// words, the scroll kept and the book as it was; the control, the same
// knight at 12, learns it. The names and numbers are made up.
func TestScribeAsksForTheSpellsLevel(t *testing.T) {
	f := newScribeFixture(t)
	f.player.Class, f.player.Level = int(ClassShadowKnight), 4
	f.spell(7, "Shroud of Ash", 12)
	if _, err := f.db.Exec(`INSERT INTO classspells (class, spellid, source) VALUES (?, 7, 'test')`, int(ClassShadowKnight)); err != nil {
		t.Fatal(err)
	}
	f.own(f.item("Shroud of Ash", true, 1<<int(ClassShadowKnight), 4, 1), 1)
	f.loadList()
	msgs := f.use(0)
	if !bytes.Contains(bytes.Join(msgs, nil), utf16le(scribeTooLow)) {
		t.Errorf("a level 4 knight: sent %s, want %q", ops(msgs), scribeTooLow)
	}
	if len(f.book()) != 0 || len(f.rowsOf()) != 1 {
		t.Fatalf("a level 4 knight: book %+v, %d items: want nothing learned, the scroll kept", f.book(), len(f.rowsOf()))
	}
	f.player.Level = 12
	f.loadList()
	f.use(0)
	if b := f.book(); len(b) != 1 || b[0].SpellID != 7 || len(f.rowsOf()) != 0 {
		t.Errorf("the control, a level 12 knight: book %+v, %d items left", b, len(f.rowsOf()))
	}
}

// With every class open to every race (world.all_classes) a scroll's race list does
// not refuse (petition 1237: "new race/classes need to be updated for spells":
// a gnome shadow knight was told "This item can't be used by your race." at every
// shadow knight's scroll): a halfling druid scribes a druid's scroll that lists no
// halfling. The control: with the classes as SOE had them, the same scroll is refused
// as before, and kept.
func TestScribeTakesAnyRaceWhenEveryClassIsOpen(t *testing.T) {
	was := entity.Creation()
	defer entity.SetCreationRules(was)
	for _, open := range []bool{false, true} {
		entity.SetCreationRules(entity.CreationRules{Races: open, AllClasses: open})
		f := newScribeFixture(t)
		f.spell(1, "Wolf Form", 1)
		id := f.item("Wolf Form", true, 1<<classDruid, 1, 1)
		if _, err := f.db.Exec(`UPDATE itempattern SET raceuse = ? WHERE patternid = ?`, 1023&^(1<<raceHalfing), id); err != nil {
			t.Fatal(err)
		}
		f.own(id, 1)
		f.loadList()
		msgs := f.use(0)
		book, left := f.book(), len(f.rowsOf())
		if open && (len(book) != 1 || left != 0) {
			t.Errorf("every class open: book %+v, %d items left; want the spell scribed and the scroll taken", book, left)
		}
		if !open {
			mustOps(t, msgs, protocol.OpcodeColoredChat)
			if len(book) != 0 || left != 1 || !bytes.Contains(msgs[0], utf16le(scribeWrongRace)) {
				t.Errorf("the control: book %+v, %d items left, sent % X; want the race refusal and the scroll kept", book, left, msgs)
			}
		}
	}
}

// A scroll of a spell a mastery rank the character owns took out of its book is known (Live petition
// 6285: Chardith's Boon 1 swaps Lifespike for Lifespike +, and a Lifespike scroll put it back beside
// it): refused, kept, the book as it was. The control: a rank that gives a "+" without taking the base
// out (a bard's Anthem of Hope beside Anthem of Hope +) leaves the base's scroll to teach.
func TestScribeRefusesASpellARankTookOut(t *testing.T) {
	f := newScribeFixture(t)
	f.spell(50, "Test Spike", 4)
	f.spell(51, "Test Spike +", 4)
	f.spell(52, "Test Hope", 4)
	f.spell(53, "Test Hope +", 4)
	f.know(51, 0)
	f.know(53, 1)
	if _, err := f.db.Exec(`INSERT INTO cmcatalog (id, classes, mastery, rank, name, adds, add_spells, removes, remove_spells)
		VALUES (9001, ?, 'Test Boon', 1, 'Test Boon 1', 'Test Spike +@4', '51', 'Test Spike@4', '50'),
		       (9002, ?, 'Test Song', 1, 'Test Song 1', 'Test Hope +@4', '53', '', '')`, druidMask, druidMask); err != nil {
		t.Fatal(err)
	}
	if _, err := f.db.Exec(`INSERT INTO charcms (serverid, cmid) VALUES (?, 9001), (?, 9002)`, f.sid, f.sid); err != nil {
		t.Fatal(err)
	}
	f.own(f.item("Test Spike", true, druidMask, 4, 1), 1)
	f.own(f.item("Test Hope", true, druidMask, 4, 1), 1)
	f.loadList()

	msgs := f.use(0)
	mustOps(t, msgs, protocol.OpcodeColoredChat)
	if want := mustHex(t, "7b0a1c00000059006f007500200061006c007200650061006400790020006b006e006f0077002000740068006900730020007300700065006c006c002e00ff3f3f"); !bytes.Equal(msgs[0], want) {
		t.Errorf("the base a rank took out: % X\n want \"You already know this spell.\" % X", msgs[0], want)
	}
	msgs = f.use(1)
	mustOps(t, msgs, protocol.OpcodeRemoveInvItem, protocol.OpcodeAbilityAdd)
	var ids []int
	for _, r := range f.book() {
		ids = append(ids, r.SpellID)
	}
	if len(ids) != 3 || slices.Contains(ids, 50) || !slices.Contains(ids, 52) {
		t.Errorf("book %v: want 51, 53 and the control's 52, not 50", ids)
	}
}
