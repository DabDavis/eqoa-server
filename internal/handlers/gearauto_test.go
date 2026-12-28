package handlers

import (
	"maps"
	"testing"
	"time"

	"github.com/eqoa/pkg/pkg/buffer"
	"github.com/eqoa/server/internal/entity"
	"github.com/eqoa/server/internal/protocol"
)

// Auto Weapon Swap (gearauto.go) on made-up items, spells and names. Each
// test that swaps checks that every charinventory row is the same after the
// casts as before them, but for equiploc: nothing is made, split, merged or
// lost.

// use uses the art from the bar at the creature, with vanilla's Auto Weapon
// Swap byte when auto, and returns what was sent, each message opcode first;
// the cast's busy time is let pass after it.
func (f *switchFixture) use(name string, auto bool) [][]byte {
	f.t.Helper()
	f.sb.SetAutoWeaponSwap(f.h.AutoSetFor) // as registry.go wires it
	msg := protocol.NewMessage(protocol.MessageTypeReliable, protocol.OpcodeUseSkill)
	msg.SetData(build(protocol.OpcodeUseSkill, 16, func(w *buffer.Writer) {
		w.WriteUint32(0)
		w.WriteByte(f.bar[name])
		w.WriteUint32(f.npcO)
		if auto {
			w.WriteByte(useSkillAutoSwap)
		}
	})[2:])
	if err := f.sb.handleUseSkill(f.sess, msg); err != nil {
		f.t.Fatal(err)
	}
	var out [][]byte
	for _, m := range f.sess.Queue().GetPending() {
		out = append(out, append([]byte(nil), m.Data()...))
	}
	f.player.Casting, f.player.Lockouts = nil, nil // its busy time and lockout over
	return out
}

// setOf makes weapon set n of these rows worn in these slots, the rest of the
// hands off, and takes every hand off after.
func (f *switchFixture) setOf(n byte, name string, rows ...[2]int) {
	f.t.Helper()
	f.handsOff()
	f.wear(rows...)
	f.makeSet(n, name)
	f.handsOff()
}

// handsOff takes every hand row off, in the database alone.
func (f *switchFixture) handsOff() {
	f.t.Helper()
	for slot, id := range f.worn() {
		if slot >= 14 && slot <= 20 {
			f.wear([2]int{id, -1})
		}
	}
}

// autoFixture is a ranger with its blades on set 1 (a sword and a second
// sword), its bow on set 2, and holding its blades; an arrow art and a blade
// art on its bar.
type autoFixture struct {
	*switchFixture
	swordA, swordB, bow int
}

func newAutoFixture(t *testing.T) *autoFixture {
	t.Helper()
	f := &autoFixture{switchFixture: newSwitchFixture(t, ClassRanger)}
	swordP := f.weapon("Test Blade", 14, 1, 100, 0)
	f.swordA, f.swordB = f.own(swordP, -1), f.own(swordP, -1)
	f.bow = f.own(f.weapon("Test Longbow", 16, 7, 150, 30), -1)
	f.loadList()
	f.setOf(0, "Blades", [2]int{f.swordA, 14}, [2]int{f.swordB, 15})
	f.setOf(1, "Bow", [2]int{f.bow, 18})
	f.wear([2]int{f.swordA, 14}, [2]int{f.swordB, 15})
	f.quiver(entity.AmmoArrows, 20)
	f.art(1820, "Test Shot", "Range")
	f.art(1821, "Test Slash", "1HS")
	f.look()
	f.sess.Queue().GetPending()
	return f
}

// The request's case: holding blades, an arrow art takes the bow's set up and
// goes; a blade art then takes the blades' set up again and goes; and so on.
func TestAutoWeaponSwapTakesUpTheArtsSet(t *testing.T) {
	f := newAutoFixture(t)
	start := f.rows()
	for round := 0; round < 3; round++ {
		out := f.use("Test Shot", true)
		if !began(out) || toldWeapon(out) || !switched(out) {
			t.Fatalf("round %d, the arrow art: %x, want the bow's set taken up and the cast", round, out)
		}
		if w := f.worn(); w[18] != f.bow || len(w) != 1 {
			t.Fatalf("round %d, the arrow art: worn %v, want the bow alone", round, w)
		}
		out = f.use("Test Slash", true)
		if !began(out) || toldWeapon(out) || !switched(out) {
			t.Fatalf("round %d, the blade art: %x, want the blades' set taken up and the cast", round, out)
		}
		if w := f.worn(); w[14] != f.swordA || w[15] != f.swordB || len(w) != 2 {
			t.Fatalf("round %d, the blade art: worn %v, want the blades", round, w)
		}
	}
	if got := f.rows(); got != start {
		t.Fatalf("rows changed:\n%s\nwant\n%s", got, start)
	}
	// an art the hands already hold moves nothing
	if out := f.use("Test Slash", true); !began(out) || switched(out) {
		t.Fatalf("the blade art in blades: %x, want the cast alone", out)
	}
}

// Without the byte (the option off, a PS2) the art is refused as before, the
// hands as they were.
func TestAutoWeaponSwapOffRefusesAsBefore(t *testing.T) {
	f := newAutoFixture(t)
	before := f.worn()
	out := f.use("Test Shot", false)
	if began(out) || switched(out) || !toldLine(out, "You need a ranged weapon equipped to use Test Shot.") {
		t.Fatalf("%x: want the refusal alone", out)
	}
	if !maps.Equal(f.worn(), before) {
		t.Errorf("worn %v, was %v", f.worn(), before)
	}
}

// The earliest set on the bar that holds the art's weapon wins, in either
// hand: set 1's off-hand sword over set 2's main-hand one.
func TestAutoWeaponSwapTakesTheEarliestSet(t *testing.T) {
	f := newSwitchFixture(t, ClassWarrior)
	club := f.own(f.weapon("Test Club", 14, 3, 100, 0), -1)
	swordA := f.own(f.weapon("Test Blade", 14, 1, 100, 0), -1)
	swordB := f.own(f.weapon("Test Sabre", 14, 1, 200, 0), -1)
	bow := f.own(f.weapon("Test Longbow", 16, 7, 150, 30), 18)
	f.loadList()
	f.setOf(0, "Club", [2]int{club, 14}, [2]int{swordA, 15})
	f.setOf(1, "Sabre", [2]int{swordB, 14})
	f.setOf(2, "Bow", [2]int{bow, 18})
	f.wear([2]int{bow, 18})
	f.art(1822, "Test Slash", "1HS")
	f.look()
	f.sess.Queue().GetPending()
	out := f.use("Test Slash", true)
	if !began(out) || !switched(out) {
		t.Fatalf("%x: want a set taken up and the cast", out)
	}
	if w := f.worn(); w[14] != club || w[15] != swordA || len(w) != 2 {
		t.Fatalf("worn %v, want set 1's club and sword", w)
	}
}

// A weapon in no set is never taken from the pack (petition 5161's case, with
// the option on): the art is refused as before.
func TestAutoWeaponSwapNeverTakesFromThePack(t *testing.T) {
	f := newSwitchFixture(t, ClassWarrior)
	dachi := f.own(f.weapon("Test No Dachi", 15, 2, 300, 0), 16)
	f.own(f.weapon("Test Club", 14, 3, 120, 0), -1)
	f.loadList()
	f.setOf(0, "Dachi", [2]int{dachi, 16})
	f.wear([2]int{dachi, 16})
	f.art(1810, "Test Crush", "1HB,2HB")
	f.look()
	f.sess.Queue().GetPending()
	out := f.use("Test Crush", true)
	if began(out) || switched(out) || !toldLine(out, "You need a blunt weapon equipped to use Test Crush.") {
		t.Fatalf("%x: want the refusal alone", out)
	}
	if w := f.worn(); w[16] != dachi || len(w) != 1 {
		t.Fatalf("worn %v, want the dachi alone", w)
	}
}

// A set whose weapon the player may not wear (here its level) is passed over
// for the next that holds the art's weapon.
func TestAutoWeaponSwapPassesOverASetItMayNotWear(t *testing.T) {
	f := newSwitchFixture(t, ClassWarrior)
	high := f.weapon("Test High Blade", 14, 1, 900, 0)
	if _, err := f.db.Exec(`UPDATE itempattern SET levelreq = 50 WHERE patternid = ?`, high); err != nil {
		t.Fatal(err)
	}
	highRow := f.own(high, -1)
	low := f.own(f.weapon("Test Blade", 14, 1, 100, 0), -1)
	club := f.own(f.weapon("Test Club", 14, 3, 100, 0), 14)
	f.loadList()
	f.setOf(0, "High", [2]int{highRow, 14}) // made before: the database alone
	f.setOf(1, "Low", [2]int{low, 14})
	f.wear([2]int{club, 14})
	f.art(1823, "Test Slash", "1HS")
	f.look()
	f.sess.Queue().GetPending()
	out := f.use("Test Slash", true)
	if !began(out) || toldLine(out, scribeTooLow) {
		t.Fatalf("%x: want set 2 taken up and the cast", out)
	}
	if w := f.worn(); w[14] != low || len(w) != 1 {
		t.Fatalf("worn %v, want set 2's blade", w)
	}
}

// An art that wants empty hands takes up bare hands, the bar's fifth entry.
func TestAutoWeaponSwapBareHandsForAPunch(t *testing.T) {
	f := newSwitchFixture(t, ClassMonk)
	mace := f.own(f.weapon("Test Mace", 14, 3, 100, 0), 14)
	f.loadList()
	f.setOf(0, "Mace", [2]int{mace, 14})
	f.wear([2]int{mace, 14})
	f.art(1824, "Test Punch", "None")
	f.look()
	f.sess.Queue().GetPending()
	out := f.use("Test Punch", true)
	if !began(out) || !switched(out) {
		t.Fatalf("%x: want bare hands and the cast", out)
	}
	if w := f.worn(); len(w) != 0 {
		t.Fatalf("worn %v, want nothing", w)
	}
}

// A set taken up a quarter second after the last at the soonest
// (gearSwapCooldown), by an art or a press: one sooner is let go, the art
// refused as with no set; at the quarter second it goes.
func TestAutoWeaponSwapCooldown(t *testing.T) {
	f := newAutoFixture(t)
	f.h.now = func() time.Time { return f.at }
	f.at = f.at.Add(time.Minute)
	if out := f.use("Test Shot", true); !began(out) || !switched(out) {
		t.Fatalf("the first: %x, want the bow's set and the cast", out)
	}
	f.at = f.at.Add(100 * time.Millisecond)
	out := f.use("Test Slash", true)
	if began(out) || switched(out) || !toldWeapon(out) {
		t.Fatalf("100 ms after: %x, want the refusal alone", out)
	}
	if w := f.worn(); w[18] != f.bow || len(w) != 1 {
		t.Fatalf("100 ms after: worn %v, want the bow still", w)
	}
	// a press of the blades' set within the quarter second is let go too
	f.at = f.at.Add(100 * time.Millisecond)
	if out := f.press(0, false); switched(out) {
		t.Fatalf("a press 200 ms after: %x, want nothing", out)
	}
	f.at = f.at.Add(gearSwapCooldown)
	if out := f.use("Test Slash", true); !began(out) || !switched(out) {
		t.Fatalf("after the cooldown: %x, want the blades' set and the cast", out)
	}
	// and a press within it of that one is let go
	f.at = f.at.Add(gearSwapCooldown - time.Millisecond)
	if out := f.press(1, false); switched(out) {
		t.Fatalf("a press within the cooldown: %x, want nothing", out)
	}
	f.at = f.at.Add(time.Millisecond)
	if out := f.press(1, false); !switched(out) {
		t.Fatalf("a press at the cooldown: %x, want the bow's set", out)
	}
}

// An art's set is remembered as a press's is: with Weapon Swap Back, the bow's
// set pressed after an arrow art took it up puts back the hands it took off,
// here blades in no set.
func TestAutoWeaponSwapIsRememberedForSwapBack(t *testing.T) {
	f := newSwitchFixture(t, ClassRanger)
	swordP := f.weapon("Test Blade", 14, 1, 100, 0)
	a, b := f.own(swordP, -1), f.own(swordP, -1)
	bow := f.own(f.weapon("Test Longbow", 16, 7, 150, 30), -1)
	f.loadList()
	f.setOf(0, "Bow", [2]int{bow, 18})
	f.wear([2]int{a, 14}, [2]int{b, 15})
	f.quiver(entity.AmmoArrows, 20)
	f.art(1825, "Test Shot", "Range")
	f.look()
	f.sess.Queue().GetPending()
	start := f.rows()
	if out := f.use("Test Shot", true); !began(out) || !switched(out) {
		t.Fatalf("the arrow art: %x, want the bow's set and the cast", out)
	}
	f.press(0, true)
	if w := f.worn(); w[14] != a || w[15] != b || len(w) != 2 {
		t.Fatalf("swapped back: worn %v, want the blades", w)
	}
	if got := f.rows(); got != start {
		t.Fatalf("rows changed:\n%s\nwant\n%s", got, start)
	}
}

// Only one byte after the target is the option: a 0x0032 that carries the
// reference server's 11-byte record of the pad there (whose first byte may
// have bit 0) is the ability alone, refused as before.
func TestAutoWeaponSwapReadsOneByteAlone(t *testing.T) {
	f := newAutoFixture(t)
	f.sb.SetAutoWeaponSwap(f.h.AutoSetFor)
	before := f.worn()
	msg := protocol.NewMessage(protocol.MessageTypeReliable, protocol.OpcodeUseSkill)
	msg.SetData(build(protocol.OpcodeUseSkill, 32, func(w *buffer.Writer) {
		w.WriteUint32(0)
		w.WriteByte(f.bar["Test Shot"])
		w.WriteUint32(f.npcO)
		for i := 0; i < 11; i++ {
			w.WriteByte(0x77)
		}
	})[2:])
	if err := f.sb.handleUseSkill(f.sess, msg); err != nil {
		t.Fatal(err)
	}
	var out [][]byte
	for _, m := range f.sess.Queue().GetPending() {
		out = append(out, append([]byte(nil), m.Data()...))
	}
	if began(out) || switched(out) || !toldWeapon(out) {
		t.Fatalf("%x: want the refusal alone", out)
	}
	if !maps.Equal(f.worn(), before) {
		t.Errorf("worn %v, was %v", f.worn(), before)
	}
}
