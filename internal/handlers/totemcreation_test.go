package handlers

import (
	"bytes"
	"encoding/binary"
	"net"
	"testing"

	"github.com/eqoa/server/internal/database"
	"github.com/eqoa/server/internal/entity"
	"github.com/eqoa/server/internal/protocol"
	"github.com/eqoa/server/internal/session"
)

// totemRig is the creation rig with the Totemcaller's row (races: the froglok,
// 11 to 33), its first spells in classspells (Ember Totem at 1, Spirit of Red at
// 16), Return Home, the Shaman's start spot and items for the ogre (the hill
// giant's wire race).
func totemRig(t *testing.T, rules entity.CreationRules) *creationRig {
	t.Helper()
	r := newCreationRig(t, rules)
	for _, q := range []string{
		`INSERT INTO spellpattern (spellid, abilitylvl, unk2, unk3, range, casttime, power, iconColor, icon, scope, recast, eqprequire, spellname, spelldesc)
		 VALUES (9101, 1, 0, 0, 0, 2, 15, 1, 2, 0, 90, -1, 'Ember Totem', ''),
		        (9116, 16, 0, 0, 0, 3, 350, 1, 2, 0, 300, -1, 'Spirit of Red', ''),
		        (1623, 1, 0, 0, 0, 10, 0, 1, 2, 0, 0, -1, 'Return Home', '')`,
		`INSERT INTO classspells (class, spellid, source) VALUES (15, 9101, 'totemcaller_20261128'), (15, 9116, 'totemcaller_20261128')`,
		`INSERT INTO defaultcharacter (tclass, race, humType, level, tunar, bankTunar, unusedTP, totalTP, x, y, z, facing, world)
		 VALUES (8, 9, 0, 1, 0, 0, 0, 0, 9400.5, 53.2, 7400.5, 0, 1)`,
		`INSERT INTO itempattern (patternid, itemcost, unk1, itemicon, unk2, equipslot, unk3, trade, rent, unk4, attacktype,
			weapondamage, unk5, levelreq, maxstack, maxhp, duration, classuse, raceuse, procanim, lore, unk6, craft, itemname, itemdesc,
			model, color, str, AC, FR)
			VALUES (88001, 10, 0, 5, 0, 14, 0, 1, 1, 0, 1, 10, 0, 1, 1, 100, 0, 256, 1023, 0, 0, 0, 0, 'Shaman Spear', '', 9, 0, 0, 0, 0)`,
		`INSERT INTO startitems (race, class, humtype, patternid, count) VALUES (9, 8, 0, 88001, 1)`,
	} {
		if _, err := r.db.Exec(q); err != nil {
			t.Fatal(err)
		}
	}
	totemcallerRow(t, r.db)
	return r
}

// A Totemcaller is made only where world.custom_classes and world.open_races
// are on, of a race its row names (the froglok, a racedefs race: never a game
// race), with its level 1 spells and Return Home and no scroll, on its like
// class's start spot with its like class's items; refused otherwise.
func TestCreateATotemcaller(t *testing.T) {
	r := totemRig(t, entity.CreationRules{Races: true, AllClasses: true})
	s := r.session()
	if rec := r.createChar(s, "Notyet", 11, 15, 0, 0); rec != nil {
		t.Fatalf("world.custom_classes off: made %+v", rec)
	}
	r = totemRig(t, entity.CreationRules{Races: true, AllClasses: true, Classes: true})
	s = r.session()
	if rec := r.createChar(s, "Humantot", 0, 15, 0, 1); rec != nil {
		t.Fatalf("a human Totemcaller: made %+v", rec)
	}
	if rec := r.createChar(s, "Dragontot", 33, 15, 0, 0); rec != nil {
		t.Fatalf("a dragon (no racedefs row) Totemcaller: made %+v", rec)
	}
	if rec := r.createChar(s, "Sixteen", 11, 16, 0, 0); rec != nil {
		t.Fatalf("class 16 (no row): made %+v", rec)
	}
	g := r.createChar(s, "Totemgiant", 11, 15, 0, 0)
	if g == nil || g.TClass != 15 || g.Race != 11 {
		t.Fatalf("a hill giant Totemcaller: %+v (sent %v)", g, lookOpsQueued(s))
	}
	if g.X != 9400.5 || g.Z != 7400.5 || g.World != 1 {
		t.Errorf("its start: (%.1f, %.1f) world %d, want the ogre Shaman's", g.X, g.Z, g.World)
	}
	book, err := database.NewSpellbookStore(r.db).GetCharacterSpells(uint32(g.ServerID))
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, e := range book {
		names = append(names, e.Pattern.SpellName)
	}
	if len(names) != 2 || names[0] != "Ember Totem" || names[1] != "Return Home" {
		t.Errorf("its book: %v, want Ember Totem then Return Home (no Spirit of Red before 16)", names)
	}
	inv, err := database.NewInventoryStore(r.db).GetCharacterItems(uint32(g.ServerID))
	if err != nil {
		t.Fatal(err)
	}
	if len(inv) != 1 || inv[0].Pattern.PatternID != 88001 {
		t.Errorf("its items: %+v, want the Shaman's spear", inv)
	}
	frog := r.createChar(s, "Totemfrog", 10, 15, 0, 0)
	if frog == nil || frog.TClass != 15 {
		t.Fatalf("a froglok Totemcaller: %+v", frog)
	}
	// at level 16 it learns Spirit of Red, once, and is told
	sess := r.session()
	got := grantClassLevel(sess, r.store, uint32(g.ServerID), 15, 16, g.CharName)
	if len(got) != 1 || got[0] != 9116 || sentOp(sess, protocol.OpcodeAbilityAdd) == nil {
		t.Fatalf("level 16: granted %v, 0x%04X sent %v", got, uint16(protocol.OpcodeAbilityAdd), sentOp(sess, protocol.OpcodeAbilityAdd) != nil)
	}
	if again := grantClassLevel(sess, r.store, uint32(g.ServerID), 15, 17, g.CharName); len(again) != 0 {
		t.Errorf("level 17 granted again: %v", again)
	}
}

// Version 2 of the creation races is version 1's with its first byte 2 and
// the classes after; a client that answers 1 is sent version 1, the same bytes
// whatever classdefs holds.
func TestCreationClassesVersion2(t *testing.T) {
	r := totemRig(t, entity.CreationRules{Races: true, Classes: true})
	v1 := encodeCreationRaces(entity.Creation(), entity.CreationRaces())
	old := r.session()
	r.h.SendCharacterSelectEQOA(old)
	r.answer(old, 1)
	if got := sentOp(old, protocol.OpcodeCreationRaces)[2:]; !bytes.Equal(got, v1) {
		t.Fatalf("answered 1: %x\nwant version 1 %x", got, v1)
	}
	entity.SetClassDefs(nil)
	if again := encodeCreationRaces(entity.Creation(), entity.CreationRaces()); !bytes.Equal(again, v1) {
		t.Fatal("version 1 depends on classdefs")
	}
	if err := entity.LoadClassDefs(r.db); err != nil {
		t.Fatal(err)
	}
	van := r.session()
	r.h.SendCharacterSelectEQOA(van)
	r.answer(van, 2)
	got := sentOp(van, protocol.OpcodeCreationRaces)[2:]
	if got[0] != 2 || !bytes.Equal(got[1:len(v1)], v1[1:]) {
		t.Fatalf("version 2's races: %x\nwant %x", got[:len(v1)], v1)
	}
	tail := got[len(v1):]
	races := uint64(1)<<10 | ((uint64(1)<<23)-1)<<11
	want := []byte{1, 15, 8, 8, 0xF6, 10, 0, 0xFB, 15, 0xF6, 0, 0x12}
	want = binary.LittleEndian.AppendUint64(want, races)
	want = append(want, 11)
	want = append(want, "Totemcaller"...)
	want = append(want, 3)
	want = append(want, "TOT"...)
	want = append(want, 8, 0)
	want = append(want, "Spirits."...)
	if !bytes.Equal(tail, want) {
		t.Fatalf("the classes: %x\nwant        %x", tail, want)
	}
	// switched off: version 2 with no class
	entity.SetCreationRules(entity.CreationRules{Races: true})
	if b := encodeCreationClasses(entity.Creation(), entity.CreationRaces(), entity.CreationClasses()); b[len(b)-1] != 0 {
		t.Errorf("world.custom_classes off: %x", b[len(v1):])
	}
}

// The class labels reach character select: a client that answered at its first
// list is sent a Totemcaller made since at its next list.
func TestClassLabelsAtSelectAfterACreation(t *testing.T) {
	r := totemRig(t, entity.CreationRules{Races: true, AllClasses: true, Classes: true})
	s := r.session()
	r.h.SendCharacterSelectEQOA(s)
	m := protocol.NewMessage(protocol.MessageTypeReliable, protocol.OpcodeClassLabels)
	m.SetData([]byte{1, 0, 0, 0})
	if err := NewClassLabelsHandler(r.h.gameWorld, r.db).HandleClassLabels(s, m); err != nil {
		t.Fatal(err)
	}
	if l := sentOp(s, protocol.OpcodeClassLabelsData); l == nil || l[2] != 0 {
		t.Fatalf("no Totemcaller yet: %x", l)
	}
	r.createChar(s, "Totemgiant", 11, 15, 0, 0)
	r.h.SendCharacterSelectEQOA(s)
	if l := sentOp(s, protocol.OpcodeClassLabelsData); l == nil || !bytes.Contains(l, []byte("Totemgiant")) {
		t.Fatalf("after the creation: %x", l)
	}
	_ = net.IPv4zero
	_ = session.StateCharacterSelect
}
