package handlers

import (
	"testing"
	"time"

	"github.com/eqoa/server/internal/entity"
	"github.com/eqoa/server/internal/session"
)

// Heirloom petition 5022: the Rune of the Bonewing, a summoning rune of table itemspell that also has a
// familiars row, calls the Thexian Bonewing as a familiar: beside the player's own pet (which stays), its
// gift (table familiars' gift) on its owner while it is out and off it as it goes, a charge a call and none
// while it is out. The control: the same summoning from a rune with no familiars row is a pet, as before.
func TestBonewingRuneCallsAFamiliar(t *testing.T) {
	f := newScribeFixture(t)
	SetFamiliars(true)
	t.Cleanup(func() { SetFamiliars(false) })
	w := entity.NewWorld()
	w.SessionManager = session.NewManager()
	f.player.HP, f.player.MaxHP, f.player.Level, f.player.Power, f.player.MaxPower = 1000, 1000, 60, 10, 5000
	w.Players[f.player.ServerID] = f.player
	f.sess.SetECSEntity(f.player)
	f.h.gameWorld = w
	f.h.familiars = NewFamiliars(w, f.db)
	w.NPCs[900] = &entity.NPC{ServerID: 900, Name: "Thexian Bonewing", Level: 55, HP: 100, MaxHP: 100, ModelID: 0x6AF98A83,
		Size: 1, NPCType: 0x80, X: 20000, Z: 20000}
	const summon, gift = 760353, 760354
	for _, s := range []struct {
		id               int
		name, line, effs string
	}{
		{summon, "Summon Thexian Bonewing", "Summons a Thexian Bonewing, a familiar",
			`{"v":1,"scope":"self","target_type":"Self","harmful":false,"stack":0,"level":55,"min_level":1,"req_equipment":"Any","sheet_type":"Summon Pet","effects":[{"id":"V001","type":"Summon Pet","kind":"summon","pet":{"sheet_pet_id":"VALK","name":"Thexian Bonewing"}}]}`},
		{gift, "Thexian Bonewing", "Self, Increase PR by 45, 10min", ""},
	} {
		if _, err := f.db.Exec(`INSERT INTO spellpattern (spellid, abilitylvl, unk2, unk3, range, casttime, power,
			iconColor, icon, scope, recast, eqprequire, spellname, spelldesc)
			VALUES (?, 55, 0, 0, 16880, 0, 300, 0, 0, 0, 0, -1, ?, '')`, s.id, s.name); err != nil {
			t.Fatal(err)
		}
		if _, err := f.db.Exec(`INSERT INTO spelleffect (spellid, line, fxdict, source, effects) VALUES (?, ?, 0, 'test', ?)`,
			s.id, s.line, s.effs); err != nil {
			t.Fatal(err)
		}
	}
	bonewing := f.item("Rune of the Bonewing", false, 0x7FFF, 55, 1)
	servant := f.item("Rune of the Servant", false, 0x7FFF, 55, 1) // the control: no familiars row
	for _, it := range []int{bonewing, servant} {
		if _, err := f.db.Exec(`INSERT INTO itemeffect (patternid, line, name, charges, source) VALUES (?, 'Self, Increase PR by 1', 'x', 100, 'test')`, it); err != nil {
			t.Fatal(err)
		}
		if _, err := f.db.Exec(`INSERT INTO itemspell (patternid, spellid, rest_s) VALUES (?, ?, 0)`, it, summon); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := f.db.Exec(`INSERT INTO familiars (patternid, name, model, size, hp, regen, cast_ms, heal, gift)
		VALUES (?, 'Thexian Bonewing', 1794738819, 1, 4540, 0, 0, 0, ?)`, bonewing, gift); err != nil {
		t.Fatal(err)
	}
	f.own(bonewing, 1)
	f.own(servant, 1)
	f.loadList()
	key := func(pattern int) uint32 {
		t.Helper()
		for i, r := range f.rowsOf() {
			if r.Pattern.PatternID == pattern {
				return uint32(i)
			}
		}
		t.Fatalf("no item %d", pattern)
		return 0
	}
	charges := func(pattern int) int {
		for _, r := range f.rowsOf() {
			if r.Pattern.PatternID == pattern {
				return r.Charges
			}
		}
		return -1
	}
	giftOn := func() bool {
		for _, e := range f.player.Effects {
			if e.SpellID == gift {
				return true
			}
		}
		return false
	}

	// the control: a rune with no familiars row calls a pet
	f.use(key(servant))
	if name, ok := w.PetName(f.sess); !ok || name != "thexian bonewing" {
		t.Fatalf("the control rune: pet %q %v", name, ok)
	}
	if charges(servant) != 99 {
		t.Errorf("the control rune: %d charges", charges(servant))
	}
	// the Bonewing's rune: a familiar's cast, then the familiar beside the pet, its gift on its owner
	start := time.Now()
	f.use(key(bonewing))
	if f.player.Casting == nil {
		t.Fatal("the rune began no familiar's cast")
	}
	w.Tick(start.Add(1500 * time.Millisecond)) // cast_ms 0: it comes as the cast lands (castLand), as the pet came at once
	if name, item, ok := w.FamiliarOf(f.sess); !ok || name != "Thexian Bonewing" || item != bonewing {
		t.Fatalf("after the cast: familiar %q %d %v", name, item, ok)
	}
	if _, ok := w.PetName(f.sess); !ok {
		t.Error("the familiar took the pet's place")
	}
	if !giftOn() {
		t.Error("the familiar's gift is not on its owner")
	}
	if charges(bonewing) != 99 {
		t.Errorf("after a call: %d charges, want 99", charges(bonewing))
	}
	// out already: nothing spent, no new cast
	f.player.Casting = nil
	if f.use(key(bonewing)); charges(bonewing) != 99 || f.player.Casting != nil {
		t.Errorf("with it out: %d charges, a cast %v", charges(bonewing), f.player.Casting != nil)
	}
	// it goes: its gift with it, the pet stays
	if _, ok := w.DismissFamiliar(f.sess); !ok {
		t.Fatal("no familiar to dismiss")
	}
	if giftOn() {
		t.Error("the gift stayed after the familiar went")
	}
	if _, ok := w.PetName(f.sess); !ok {
		t.Error("the pet went with the familiar")
	}
}
