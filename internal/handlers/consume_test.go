package handlers

import (
	"bytes"
	"database/sql"
	"testing"
	"time"

	"github.com/eqoa/server/internal/database"
	"github.com/eqoa/server/internal/entity"
	"github.com/eqoa/server/internal/protocol"
	"github.com/eqoa/server/internal/session"
)

// Using a grocer's meal or drink, against the scribe's fixture (a level 23
// druid) with the World's Consume stood in for: the meal or drink it is
// handed, and one taken off the stack by 0x003C as a used scroll is. The
// items' icons are made up.

const (
	mealText  = "A hearty meal that will increase health regeneration."
	drinkText = "A refreshing beverage that increases power regeneration."
)

// ware adds an item pattern worn at equipSlot (-1: nowhere) with its
// description, level and own HoT and PoT (NULL when below 0).
func (f *scribeFixture) ware(name, desc string, equipSlot, level, hot, pot int) int {
	f.t.Helper()
	null := func(v int) sql.NullInt64 { return sql.NullInt64{Int64: int64(v), Valid: v >= 0} }
	res, err := f.db.Exec(`INSERT INTO itempattern
		(itemcost, unk1, itemicon, unk2, equipslot, unk3, trade, rent, unk4, attacktype,
		 weapondamage, unk5, levelreq, maxstack, maxhp, duration, classuse, raceuse,
		 procanim, lore, unk6, craft, itemname, itemdesc, model, color, HoT, PoT)
		VALUES (0, 0, 1511586099, 0, ?, 0, 0, 1, 0, 0, 0, 0, ?, 50, 0, 50, 32767, 1023, 2, 0, 0, 0, ?, ?, 0, 0, ?, ?)`,
		equipSlot, level, name, desc, null(hot), null(pot))
	if err != nil {
		f.t.Fatal(err)
	}
	id, _ := res.LastInsertId()
	return int(id)
}

// eats stands in for the World's Consume: it records each meal and answers
// err.
func (f *scribeFixture) eats(err error) *[]entity.Consumable {
	var got []entity.Consumable
	f.h.eat = func(_ *session.Session, c entity.Consumable, _ time.Time) error {
		got = append(got, c)
		return err
	}
	return &got
}

func (f *scribeFixture) stackOf(name string) int {
	f.t.Helper()
	for _, r := range f.rowsOf() {
		if r.Pattern.ItemName == name {
			return r.StackLeft
		}
	}
	return 0
}

func TestUseMerchantMealKeepsTheStackOnDuelRefusal(t *testing.T) {
	f := newScribeFixture(t)
	ration := f.ware("Field Rations", "A field lunch.", -1, 1, 0, 0)
	water := f.ware("Market water", drinkText, -1, 1, 0, 8)
	other := f.ware("Crafted water", drinkText, -1, 1, 0, 8)
	if _, err := f.db.Exec(`INSERT INTO npcs (npc_id, npc_name) VALUES (5001, 'Heirloom Outfitter'), (5002, 'Grocer')`); err != nil {
		t.Fatal(err)
	}
	if _, err := f.db.Exec(`INSERT INTO npcitem (npcid, patternid) VALUES (5001, ?), (5002, ?)`, ration, water); err != nil {
		t.Fatal(err)
	}
	for _, id := range []int{ration, water, other} {
		f.own(id, 2)
	}
	f.loadList()
	var got []entity.Consumable
	f.h.eat = func(_ *session.Session, c entity.Consumable, _ time.Time) error {
		got = append(got, c)
		if c.Merchant {
			return entity.ErrConsumeDueling
		}
		return nil
	}
	for i, name := range []string{"Field Rations", "Market water"} {
		msgs := f.use(uint32(i))
		mustOps(t, msgs, protocol.OpcodeColoredChat)
		if !bytes.Contains(msgs[0], utf16le(consumeDueling)) || f.stackOf(name) != 2 {
			t.Fatalf("%s: missing refusal or stack changed", name)
		}
	}
	mustOps(t, f.use(2), protocol.OpcodeRemoveInvItem)
	if len(got) != 3 || !got[0].Merchant || !got[0].Genie || !got[0].Ration || !got[1].Merchant || got[1].Genie || got[2].Merchant || f.stackOf("Crafted water") != 1 {
		t.Fatalf("consumables classified as %+v", got)
	}
}

// A meal with no HoT of its own gives its level; one of a stack of five is
// eaten and leaves by 0x003C (index, sound 0, one); a drink gives its own
// PoT. The last of a stack leaves the list. Each is shown by its item's name
// and a buff's 32x32 icon, never the item's own (the wares here carry the
// 128x64 inventory tile's DictID 1511586099, which a meal must not show):
// the health-over-time icon for a drink too, as the reference server showed Elven
// Wine's.
func TestUseMealEatsOne(t *testing.T) {
	f := newScribeFixture(t)
	got := f.eats(nil)
	bread := f.ware("hearty bread", mealText, -1, 10, -1, -1)
	water := f.ware("well water", drinkText, -1, 2, -1, 7)
	f.own(bread, 5)
	f.own(water, 1)
	f.loadList()

	msgs := f.use(0)
	mustOps(t, msgs, protocol.OpcodeRemoveInvItem)
	if want := mustHex(t, "3c00000002"); !bytes.Equal(msgs[0], want) {
		t.Errorf("0x003C % X, want % X", msgs[0], want)
	}
	if len(*got) != 1 || (*got)[0] != (entity.Consumable{Name: "hearty bread", Icon: consumableEffectIcon, Amount: 10}) {
		t.Fatalf("eaten %+v", *got)
	}
	if n := f.stackOf("hearty bread"); n != 4 {
		t.Errorf("%d bread left, want 4", n)
	}

	msgs = f.use(1)
	mustOps(t, msgs, protocol.OpcodeRemoveInvItem)
	if want := mustHex(t, "3c00010002"); !bytes.Equal(msgs[0], want) {
		t.Errorf("0x003C % X, want % X", msgs[0], want)
	}
	if len(*got) != 2 || (*got)[1] != (entity.Consumable{Drink: true, Name: "well water", Icon: consumableEffectIcon, Amount: 7}) {
		t.Fatalf("drunk %+v", *got)
	}
	if n := f.stackOf("well water"); n != 0 || len(f.rowsOf()) != 1 {
		t.Errorf("the last water: %d left, %d rows", n, len(f.rowsOf()))
	}
	if l := sessionInvList(f.sess); l == nil || l.index(1) != -1 {
		t.Error("the last water is still in the client's list mirror")
	}
}

// With the item taken, and after its 0x003C, the eating-and-drinking visual
// is played (the World's Consumed: the reference server's 0x00B1 of 0xCF84F260 came in
// the same moment, after the 0x003C). The control: a use refused plays
// nothing.
func TestUseMealPlaysTheCheerAfterTheTake(t *testing.T) {
	f := newScribeFixture(t)
	f.eats(nil)
	var order []string
	f.h.consumed = func(*session.Session) {
		order = append(order, "cheer")
		for range f.sess.Queue().GetPending() {
			order = append(order, "0x003C before it")
		}
	}
	f.own(f.ware("hearty bread", mealText, -1, 10, -1, -1), 5)
	f.own(f.ware("levain", mealText, -1, 30, -1, -1), 1)
	f.loadList()
	f.use(0)
	if len(order) != 2 || order[0] != "cheer" || order[1] != "0x003C before it" {
		t.Fatalf("the cheer: %v, want it once, after the 0x003C", order)
	}
	order = nil
	f.use(1) // above the player's level: refused
	if len(order) != 0 {
		t.Errorf("a refused use played the cheer: %v", order)
	}
}

// Refused and kept: a meal above the player's level (the reference server's line for
// an item used too low) and one in a fight (ours); nothing is taken.
func TestUseMealRefusals(t *testing.T) {
	f := newScribeFixture(t)
	got := f.eats(entity.ErrConsumeFighting)
	f.own(f.ware("levain", mealText, -1, 30, -1, -1), 3)
	f.own(f.ware("hearty bread", mealText, -1, 10, -1, -1), 3)
	f.loadList()

	msgs := f.use(0)
	mustOps(t, msgs, protocol.OpcodeColoredChat)
	if !bytes.Contains(msgs[0], utf16le("You are not high enough level to equip that item.")) {
		t.Errorf("too low: % X", msgs[0])
	}
	msgs = f.use(1)
	mustOps(t, msgs, protocol.OpcodeColoredChat)
	if !bytes.Contains(msgs[0], utf16le(consumeFighting)) {
		t.Errorf("fighting: % X", msgs[0])
	}
	if len(*got) != 1 || f.stackOf("levain") != 3 || f.stackOf("hearty bread") != 3 {
		t.Errorf("%d meals tried, levain %d, bread %d; want 1, 3, 3", len(*got), f.stackOf("levain"), f.stackOf("hearty bread"))
	}
}

// A meal used again too soon (entity.ConsumeCooldown) is kept, with nothing
// sent and no cheer. The control: the same one once it may be used is taken.
func TestUseMealTooSoonIsKeptAndSilent(t *testing.T) {
	f := newScribeFixture(t)
	got := f.eats(entity.ErrConsumeCooling)
	cheers := 0
	f.h.consumed = func(*session.Session) { cheers++ }
	f.own(f.ware("hearty bread", mealText, -1, 10, -1, -1), 3)
	f.loadList()
	mustOps(t, f.use(0))
	if len(*got) != 1 || f.stackOf("hearty bread") != 3 || cheers != 0 {
		t.Fatalf("too soon: %d tried, %d bread left, %d cheers; want 1, 3, 0", len(*got), f.stackOf("hearty bread"), cheers)
	}
	f.eats(nil)
	mustOps(t, f.use(0), protocol.OpcodeRemoveInvItem)
	if f.stackOf("hearty bread") != 2 || cheers != 1 {
		t.Errorf("then: %d bread left, %d cheers; want 2, 1", f.stackOf("hearty bread"), cheers)
	}
}

// The controls: an unworn item that is no meal or drink is not eaten, and
// gear worn somewhere is no meal whatever its words.
func TestUseNotAMeal(t *testing.T) {
	f := newScribeFixture(t)
	got := f.eats(nil)
	f.own(f.ware("pebble", "A small grey pebble.", -1, 1, -1, -1), 1)
	f.loadList()
	f.use(0)
	if len(*got) != 0 || f.stackOf("pebble") != 1 {
		t.Errorf("eaten %+v, %d pebbles left", *got, f.stackOf("pebble"))
	}
	hot := 5
	worn := database.ItemPatternRecord{EquipSlot: 6, ItemName: "regen bracers", HoT: &hot,
		ItemDesc: "A hearty meal that will increase health regeneration."}
	if c, ok := consumableOf(&worn); ok {
		t.Errorf("worn bracers taken for a meal: %+v", c)
	}
	worn.EquipSlot = -1
	if _, ok := consumableOf(&worn); !ok {
		t.Error("the same words unworn: no meal")
	}
}

// A new character's rations (the reference server's records: CLIENT's usable type 2,
// described as the food they are, no stat) are eaten as meals of their level;
// one of type 0, which CLIENT files under Misc and offers no use of, is not
// taken for one, nor is an item of type 2 that is no ration.
func TestUseRationEatsOne(t *testing.T) {
	f := newScribeFixture(t)
	got := f.eats(nil)
	f.own(f.ware("Field Rations", "Wrapped tight in cloth is the basic lunch of a farmer.", -1, 1, -1, -1), 20)
	f.loadList()
	f.use(0)
	if len(*got) != 1 || (*got)[0].Drink || (*got)[0].Amount != 1 || (*got)[0].Icon != consumableEffectIcon ||
		(*got)[0].Name != "Food" || !(*got)[0].Ration || f.stackOf("Field Rations") != 19 {
		t.Fatalf("eaten %+v, %d left; want one ration called Food (Sandstorm's word for a ration), 19 left", *got, f.stackOf("Field Rations"))
	}
	// a grocer's meal is not a ration: its own figures
	f.own(f.ware("hearty stew", mealText, -1, 1, 7, -1), 2)
	f.loadList()
	for i, r := range f.rowsOf() {
		if r.Pattern.ItemName == "hearty stew" {
			f.use(uint32(i))
		}
	}
	if len(*got) != 2 || (*got)[1].Ration || (*got)[1].Amount != 7 {
		t.Fatalf("a grocer's meal: %+v, want 7 of its own and no ration", *got)
	}
	for _, r := range []database.ItemPatternRecord{
		{EquipSlot: -1, ProcAnim: 0, ItemName: "field rations", ItemDesc: "Simple field rations."},
		{EquipSlot: -1, ProcAnim: usableType, ItemName: "Grobb Teleportation Rune"},
	} {
		if c, ok := consumableOf(&r); ok {
			t.Errorf("%q (type %d) taken for a meal: %+v", r.ItemName, r.ProcAnim, c)
		}
	}
	for _, name := range []string{"travel cuisine", "toad snacks", "Gnomish Ration"} {
		r := database.ItemPatternRecord{EquipSlot: -1, ProcAnim: usableType, ItemName: name, LevelReq: 1}
		if c, ok := consumableOf(&r); !ok || c.Drink || c.Amount != 1 || c.Name != "Food" {
			t.Errorf("%q: %+v %v, want a meal of 1 called Food", name, c, ok)
		}
	}
}

func utf16le(s string) []byte {
	var b []byte
	for _, r := range s {
		b = append(b, byte(r), byte(r>>8))
	}
	return b
}

// An item's foodeffect row reaches the World's Consume with its time and
// rule, read at the use; an item with both a HoT and a PoT hands both on.
// The control: an item with no row hands neither.
func TestUseFoodTakesItsRow(t *testing.T) {
	f := newScribeFixture(t)
	got := f.eats(nil)
	fish := f.ware("blessed fish", "A blessed fish, a meal that will increase health regeneration and power regeneration.", -1, 10, 33, 33)
	bread := f.ware("hearty bread", mealText, -1, 10, 5, -1)
	if _, err := f.db.Exec(`INSERT INTO foodeffect (patternid, duration_s, ends_on_cast, ends_on_contact, source) VALUES (?, 180, 1, 0, 'test')`, fish); err != nil {
		t.Fatal(err)
	}
	f.own(fish, 1)
	f.own(bread, 1)
	f.loadList()
	f.use(0)
	f.loadList()
	f.use(0)
	if len(*got) != 2 {
		t.Fatalf("eaten %d", len(*got))
	}
	c := (*got)[0]
	if c.Amount != 33 || c.Also != 33 || c.Duration != 180*time.Second || c.Rule == nil || !c.Rule.EndsOnCast || c.Rule.EndsOnContact {
		t.Errorf("the fish handed on as %+v (rule %+v)", c, c.Rule)
	}
	if b := (*got)[1]; b.Also != 0 || b.Duration != 0 || b.Rule != nil {
		t.Errorf("the bread, with no row, handed on as %+v", b)
	}
}
