package entity

import (
	"bytes"
	"testing"

	"github.com/eqoa/pkg/pkg/buffer"
	"github.com/eqoa/server/internal/database"
)

// totemRow is the Totemcaller's row as the data tool writes it (the owner,
// 2026-11-28: wire class Shaman, the Shaman's formulas).
func totemRow() database.ClassDefRow {
	return database.ClassDefRow{ID: 15, Name: "Totemcaller", ShortName: "TOT", WireClass: 8, LikeClass: 8,
		Bonus: [7]int{-10, 10, 0, -5, 15, -10, 0}, Races: 1<<10 | ((1<<23)-1)<<11}
}

// withClassDefs makes rows the classes for the test.
func withClassDefs(t *testing.T, rows ...database.ClassDefRow) {
	t.Helper()
	SetClassDefs(rows)
	t.Cleanup(func() { SetClassDefs(nil) })
}

// With no row every class is itself everywhere: the wire, the formulas, the
// names, the masks (a class past 14 too, as a GM's hand could set one before:
// on the wire as it is, its formulas the caster's as before).
func TestNoClassDefsRowChangesNothing(t *testing.T) {
	SetClassDefs(nil)
	for c := -1; c <= 31; c++ {
		if WireClass(c) != c || LikeClass(c) != c || IsCustomClass(c) {
			t.Fatalf("class %d: wire %d like %d custom %v", c, WireClass(c), LikeClass(c), IsCustomClass(c))
		}
	}
	for c := 0; c <= 14; c++ {
		if hpFactor(c) != gameHPFactor(c) || ClassName(c) != classNames[c] {
			t.Errorf("class %d: hp %d name %q", c, hpFactor(c), ClassName(c))
		}
		if !ClassInMask(32767, c) || ClassInMask(32767&^(1<<c), c) {
			t.Errorf("class %d in the masks", c)
		}
	}
	if ClassInMask(32767, 15) || ClassName(15) != "#15" || hpFactor(15) != 10 {
		t.Errorf("class 15 with no row: in every-class %v, name %q, hp %d", ClassInMask(32767, 15), ClassName(15), hpFactor(15))
	}
	// a class-15 character on the channel, with no row: 15 as before
	p := &Player{Name: "Oddball", Class: 15, Race: 0, Level: 10}
	if b := SerializePlayerUpdate(1, p); b[145] != 15 {
		t.Errorf("byte 145 of a class 15 with no row: %d", b[145])
	}
	if database.ClassKnown(15) || database.WireClassOf(15) != 15 {
		t.Error("the database's hooks take 15 with no row")
	}
}

// With the row, class 15 passes as the Shaman on the wire, takes the Shaman's
// formulas and its own bonus, name and masks; every game class is as it was.
func TestTotemcallerRow(t *testing.T) {
	withClassDefs(t, totemRow())
	if WireClass(15) != 8 || LikeClass(15) != 8 || !IsCustomClass(15) || ClassName(15) != "Totemcaller" || ClassShort(15) != "TOT" {
		t.Fatalf("wire %d like %d name %q", WireClass(15), LikeClass(15), ClassName(15))
	}
	for c := 0; c <= 14; c++ {
		if WireClass(c) != c || LikeClass(c) != c {
			t.Errorf("game class %d changed", c)
		}
	}
	if hpFactor(15) != 13 || archetypeOf(15) != archPriest || debuffArchetype(15) != "priest" {
		t.Errorf("formulas: hp %d arch %v debuff %q", hpFactor(15), archetypeOf(15), debuffArchetype(15))
	}
	if bs, sha := LookupBaseStats(0, 15), LookupBaseStats(0, 8); bs != sha {
		t.Errorf("the Shaman's bonus written as the row's: %+v vs %+v", bs, sha)
	}
	if p1, s1 := powerStats(15, 1, 2, 3, 4, 5, 6, 7); p1 != 5 || s1 != 2 {
		t.Errorf("power's stats: %d %d (WIS, STA)", p1, s1)
	}
	var worn [21]bool
	worn[14] = true
	if GetSwing(15, 30, worn) != GetSwing(8, 30, worn) {
		t.Error("the swing is not the Shaman's")
	}
	// masks: every class takes it in, its own bit does, the Shaman's alone does not
	if !ClassInMask(32767, 15) || !ClassInMask(1<<15, 15) || ClassInMask(1<<8, 15) || ClassInMask(0x7FFF&^1, 15) {
		t.Error("ClassInMask")
	}
	if !database.ClassKnown(15) || database.ClassKnown(16) || database.WireClassOf(15) != 8 {
		t.Error("the database's hooks")
	}
	if !ClassRaceAllowed(15, 10) || !ClassRaceAllowed(15, 11) || !ClassRaceAllowed(15, 33) || ClassRaceAllowed(15, 9) || ClassRaceAllowed(15, 34) {
		t.Error("the row's races: the froglok, 11-33, not 0-9")
	}
	p := &Player{Name: "Totem", Class: 15, Race: 11, Level: 10}
	if b := SerializePlayerUpdate(1, p); b[145] != 8 {
		t.Errorf("byte 145: %d, want the Shaman's 8", b[145])
	}
	sha := &Player{Name: "Totem", Class: 8, Race: 11, Level: 10}
	a, b := SerializePlayerUpdate(1, p), SerializePlayerUpdate(1, sha)
	if !bytes.Equal(a, b) {
		t.Error("the channel of a Totemcaller is not a Shaman's of the same figures")
	}
	// the buddy list's and a guild member's class
	var buf [256]byte
	wr := buffer.NewWriter(buf[:])
	writeBuddy(wr, buddyOf(p), true, "")
	got := append([]byte(nil), buf[:wr.Position()]...)
	wr = buffer.NewWriter(buf[:])
	writeBuddy(wr, buddyOf(sha), true, "")
	if !bytes.Equal(got, buf[:wr.Position()]) {
		t.Error("the buddy record is not a Shaman's")
	}
	if !bytes.Equal(BuildGuildMember(GuildMember{ID: 3, Name: "Totem", Class: 15, Race: 11, Level: 9}, true),
		BuildGuildMember(GuildMember{ID: 3, Name: "Totem", Class: 8, Race: 11, Level: 9}, true)) {
		t.Error("the guild member is not a Shaman's")
	}
	// the title line names the class on every client
	w := NewWorld()
	if title, _ := w.TargetInfoLines(nil, p); title != "Totemcaller" {
		t.Errorf("title %q", title)
	}
	if title, _ := w.TargetInfoLines(nil, sha); title != "" {
		t.Errorf("a Shaman's title %q", title)
	}
}

// A row the game cannot use is left out.
func TestClassDefRowsLeftOut(t *testing.T) {
	bad := []database.ClassDefRow{
		{ID: 14, Name: "x", WireClass: 8, LikeClass: 8},
		{ID: 31, Name: "x", WireClass: 8, LikeClass: 8},
		{ID: 16, Name: " ", WireClass: 8, LikeClass: 8},
		{ID: 17, Name: "x", WireClass: 15, LikeClass: 8},
		{ID: 18, Name: "x", WireClass: 8, LikeClass: -1},
	}
	withClassDefs(t, bad...)
	if len(ClassDefs()) != 0 {
		t.Fatalf("taken: %+v", ClassDefs())
	}
	withClassDefs(t, totemRow())
	if len(ClassDefs()) != 1 {
		t.Fatal("the control: a good row taken")
	}
}

// The class labels' list: by class, its id and wire class, its words, its
// characters' names with their tags' forms.
func TestClassLabelsFormat(t *testing.T) {
	withClassDefs(t, totemRow())
	body := encodeClassLabels(ClassDefs(), []database.ClassCharacter{{Name: "Ab", Class: 15}, {Name: "Cd", Class: 8}})
	names := ShownNamesOf("Ab", false, false, false, false)
	want := []byte{1, 15, 8, 11}
	want = append(want, "Totemcaller"...)
	want = append(want, 3)
	want = append(want, "TOT"...)
	want = append(want, byte(len(names)), 0)
	for _, n := range names {
		want = append(want, byte(len(n)))
		want = append(want, n...)
	}
	if !bytes.Equal(body, want) {
		t.Fatalf("%x\nwant %x", body, want)
	}
	if got := encodeClassLabels(ClassDefs(), nil); !bytes.Equal(got, []byte{0}) {
		t.Errorf("no character: %x", got)
	}
}
