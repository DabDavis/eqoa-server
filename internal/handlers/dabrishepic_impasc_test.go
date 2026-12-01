package handlers

import (
	"strings"
	"testing"
)

// An imported copy of an Ascended epic (a transferred character's) is a
// version of the Ascended record's base: Dabrish exchanges it for an imported
// copy of the other's Ascended record, a level 49 path epic and a level 60
// pick's alike. Before, such a copy read as a base of its own, in no path and
// no pick, and he said the character held no path epic.
const (
	epImpAscSteelwind  = 990601 // the imported copy of the Ascended Steelwind
	epImpAscFoereaver  = 990602 // the imported copy of the Ascended Foereaver
	epImpAscGreatsword = 990603 // the imported copy of the Ascended Greatsword
	epImpAscBlade      = 990604 // the imported copy of the Ascended Blade
)

// ascendedCopy adds an imported copy of an Ascended record.
func (f *epicFixture) ascendedCopy(id, of int, name string, slot int) {
	f.t.Helper()
	f.item(id, name, 5, slot, 1)
	f.exec(`INSERT INTO itemimported (patternid, base) VALUES (?, ?)`, id, of)
}

// importedCopyOf is the imported copy of a record, 0 with none.
func (f *epicFixture) importedCopyOf(of int) int {
	var id int
	f.db.QueryRow(`SELECT patternid FROM itemimported WHERE base = ?`, of).Scan(&id)
	return id
}

// The level 49 path epic: the imported Ascended Steelwind is offered against
// the Ascended Foereaver, and given an imported copy of it (made, as none
// was), neither the Ascended record nor the regular one; then back for the
// imported Ascended Steelwind, the copy there already.
func TestDabrishExchangesAnImportedAscendedPathEpic(t *testing.T) {
	f := newEpicFixture(t)
	f.ascendedCopy(epImpAscSteelwind, epAscSteelwind, "Ascended Steelwind", 14)
	f.own(epImpAscSteelwind, 1, -1, 0)

	m := f.exchange()
	if q, a := asked(m); q != "Dabrish: 'Exchange the Ascended Steelwind for the Ascended Foereaver?'" ||
		strings.Join(a, "|") != "Yes, exchange it.|No." {
		t.Fatalf("his question: %q", m)
	}
	f.pick(0)
	copyID := f.importedCopyOf(epAscFoereaver)
	if copyID == 0 || f.held(copyID) != 1 || f.listHeld(copyID) != 1 || f.held(epImpAscSteelwind) != 0 ||
		f.held(epAscFoereaver) != 0 || f.held(itFoereaver) != 0 {
		t.Fatalf("after Yes: copy %d held %d, imported asc steelwind %d, asc foereaver %d, foereaver %d", copyID,
			f.held(copyID), f.held(epImpAscSteelwind), f.held(epAscFoereaver), f.held(itFoereaver))
	}

	m = f.exchange()
	if q, _ := asked(m); q != "Dabrish: 'Exchange the Ascended Foereaver for the Ascended Steelwind?'" {
		t.Fatalf("back: %q", m)
	}
	f.pick(0)
	if f.held(epImpAscSteelwind) != 1 || f.held(copyID) != 0 || f.held(epAscSteelwind) != 0 {
		t.Fatalf("back: imported asc steelwind %d, copy %d, asc steelwind %d", f.held(epImpAscSteelwind), f.held(copyID),
			f.held(epAscSteelwind))
	}
}

// The other's owned in its imported Ascended version: refused as owned.
func TestDabrishRefusesAnImportedAscendedOtherOwned(t *testing.T) {
	f := newEpicFixture(t)
	f.ascendedCopy(epImpAscSteelwind, epAscSteelwind, "Ascended Steelwind", 14)
	f.ascendedCopy(epImpAscFoereaver, epAscFoereaver, "Ascended Foereaver", 15)
	f.own(epImpAscSteelwind, 1, -1, 0)
	f.own(epImpAscFoereaver, 1, -1, 1) // banked

	m := f.exchange()
	if !rehabSays(m, "You own the Foereaver already.") {
		t.Fatalf("what he says: %q", m)
	}
	if f.held(epImpAscSteelwind) != 1 || f.held(epImpAscFoereaver) != 1 {
		t.Fatal("rows changed")
	}
}

// A level 60 epic of a pick: the imported Ascended Greatsword gets the
// others' imported Ascended copies, the Blade's that there is, the
// Chestplate's made.
func TestDabrishExchangesAnImportedAscendedLevel60Epic(t *testing.T) {
	f := newEpic60Fixture(t)
	f.ascendedCopy(epImpAscGreatsword, epGreatsword, "Ascended Warrior's Epic Greatsword", 15)
	f.ascendedCopy(epImpAscBlade, epAscBlade, "Ascended Warrior's Epic Blade", 14)
	f.own(epImpAscGreatsword, 1, -1, 0)

	m := f.exchange()
	if q, a := asked(m); q != "Dabrish: 'Which shall I give for your Ascended Warrior's Epic Greatsword?'" ||
		strings.Join(a, "|") != "Ascended Warrior's Epic Blade|Ascended Scintillating Chestplate" {
		t.Fatalf("which: %q", m)
	}
	f.pick(0)
	f.pick(0)
	if f.held(epImpAscBlade) != 1 || f.held(epAscBlade) != 0 || f.held(epImpAscGreatsword) != 0 {
		t.Fatalf("the blade: imported asc blade %d, asc blade %d, imported asc greatsword %d", f.held(epImpAscBlade),
			f.held(epAscBlade), f.held(epImpAscGreatsword))
	}

	f.exchange()
	f.pick(1) // the chestplate (the blade's others: the greatsword, the chestplate)
	f.pick(0)
	chest := f.importedCopyOf(epAscChest)
	if chest == 0 || f.held(chest) != 1 || f.held(epAscChest) != 0 || f.held(epImpAscBlade) != 0 {
		t.Fatalf("the chestplate: copy %d held %d, asc chest %d, imported asc blade %d", chest, f.held(chest),
			f.held(epAscChest), f.held(epImpAscBlade))
	}
}
