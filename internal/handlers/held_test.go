package handlers

import (
	"testing"
	"time"

	"github.com/eqoa/server/internal/entity"
	"github.com/eqoa/server/internal/protocol"
)

// Petition 1435 (a wizard holding Swampstench, punched for 1; the GM
// a GM: hitting with a held item is "supposed to be no"): hands holding a
// held item and no weapon never swing, and the press is refused with a red
// line, said once however fast the presses come. The control: the same orb
// with a blade in the primary hand fights.
func TestAHeldItemAloneCannotFight(t *testing.T) {
	f := newSwitchFixture(t, ClassWizard)
	f.own(f.pattern("Test Orb", 18, 0, 0), equipHeldOff)
	f.loadList()
	s := swingOf(f.w, f.inv, f.sess, f.player)
	if !s.Never || s.Held != "Test Orb" {
		t.Fatalf("the orb alone: swing %+v, want it never in reach with the orb named", s)
	}
	f.sess.Queue().GetPending()
	now := time.Now()
	if f.w.EngageAttack(f.sess, f.npcO, s, now) || f.player.AttackTarget != 0 {
		t.Fatalf("the press engaged (fighting %d) with an orb alone", f.player.AttackTarget)
	}
	if got := heard(t, f.sess); len(got) != 1 || got[0].op != protocol.OpcodeColoredChat || got[0].text != "You can't fight while holding Test Orb." {
		t.Fatalf("told %+v", got)
	}
	f.sess.Queue().GetPending()
	f.w.EngageAttack(f.sess, f.npcO, s, now.Add(time.Second))
	if got := heard(t, f.sess); len(got) != 0 {
		t.Fatalf("a second press a second on was told again: %+v", got)
	}

	// the control: a blade in the primary hand beside the orb fights
	f.own(f.pattern("Test Blade", 14, 1, 0), equipPrimary)
	f.loadList()
	s = swingOf(f.w, f.inv, f.sess, f.player)
	if s.Never || s.Held != "" {
		t.Fatalf("a blade and the orb: swing %+v, want a blade's", s)
	}
	if !f.w.EngageAttack(f.sess, f.npcO, s, now.Add(3*time.Second)) || f.player.AttackTarget != f.npc.ServerID {
		t.Fatalf("a blade and the orb did not engage (fighting %d)", f.player.AttackTarget)
	}
}

// Heirloom petition 2680 (2026-11-22): a press on a corpse (a loot press as the
// creature falls) holding a held item alone is said nothing; the living
// creature's is still refused aloud.
func TestAHeldItemsLootPressIsQuiet(t *testing.T) {
	f := newSwitchFixture(t, ClassWizard)
	f.own(f.pattern("Test Orb", 18, 0, 0), equipHeldOff)
	f.loadList()
	s := swingOf(f.w, f.inv, f.sess, f.player)
	f.sess.Queue().GetPending()
	f.npc.Dead, f.npc.HP = true, 0
	now := time.Now()
	if f.w.EngageAttack(f.sess, f.npcO, s, now) {
		t.Fatal("a press on a corpse engaged")
	}
	if got := heard(t, f.sess); len(got) != 0 {
		t.Fatalf("a press on a corpse was told %+v, want nothing", got)
	}
	f.npc.Dead, f.npc.HP = false, f.npc.MaxHP
	f.w.EngageAttack(f.sess, f.npcO, s, now.Add(3*time.Second))
	if got := heard(t, f.sess); len(got) != 1 || got[0].text != "You can't fight while holding Test Orb." {
		t.Fatalf("a press on the living creature: told %+v", got)
	}
}

// Heirloom petition 4934 (2026-12-19: "when using two held items or
// Shield+held, the error message doesn't show in chat that you cannot
// attack"): hands changed in a fight to hold a held item and no weapon (two
// held items, a shield and one, or one alone) ended no fight and said
// nothing, its rounds never swinging. The next round's start, the button
// held, ends the fight with the press's red line.
func TestHandsChangedToAHeldItemInAFightSayItCannotFight(t *testing.T) {
	for _, c := range []struct {
		name  string
		items []string
		slots []int
	}{
		{"two held items", []string{"Orb A", "Orb B"}, []int{equipHeldMain, equipHeldOff}},
		{"a shield and a held item", []string{"Buckler", "Orb A"}, []int{equipShield, equipHeldMain}},
		{"a held item alone", []string{"Orb A"}, []int{equipHeldOff}},
	} {
		t.Run(c.name, func(t *testing.T) {
			f := newSwitchFixture(t, ClassWizard)
			f.own(f.pattern("Test Blade", 14, 1, 0), equipPrimary)
			f.loadList()
			now := time.Now()
			if !f.w.EngageAttack(f.sess, f.npcO, swingOf(f.w, f.inv, f.sess, f.player), now) {
				t.Fatal("the blade did not engage")
			}
			if _, err := f.db.Exec(`UPDATE charinventory SET equiploc = -1`); err != nil {
				t.Fatal(err)
			}
			for i, name := range c.items {
				f.own(f.pattern(name, 18, 0, 0), c.slots[i])
			}
			f.loadList()
			handsChanged(f.w, f.inv, f.sess, f.player)
			f.sess.Queue().GetPending()
			for i := 1; i <= 12; i++ {
				at := now.Add(time.Duration(i) * 500 * time.Millisecond)
				f.w.ApplyClientUpdate(f.player.ServerID, entity.ClientUpdate{X: f.player.X, Y: f.player.Y, Z: f.player.Z,
					HasAutoAttack: true, AutoAttack: true, At: at})
				f.w.TickCount = 0
				f.w.Tick(at)
			}
			if f.player.AttackTarget != 0 {
				t.Errorf("still fighting %d with %v", f.player.AttackTarget, c.items)
			}
			got := heard(t, f.sess)
			if len(got) == 0 || got[0].op != protocol.OpcodeColoredChat || got[0].text != "You can't fight while holding Orb A." {
				t.Fatalf("told %+v, want the held item's refusal", got)
			}
		})
	}
}
