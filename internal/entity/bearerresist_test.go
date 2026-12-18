package entity

import (
	"strings"
	"testing"

	"github.com/eqoa/server/internal/protocol"
)

// A pet's or merc's spell proc is cast as its owner, but a resist of it is not
// told the owner, who cast nothing (Heirloom petition 4856: a merc Shadow
// Knight's Shroud of Death proc's "resisted" on its owner's bard); the
// owner's own spell still says so. The control: the same resist, the proc
// flag off, is told.
func TestABearersProcResistIsNotToldItsOwner(t *testing.T) {
	defer func(f func(int) int) { procIntn = f }(procIntn)
	procIntn = func(int) int { return 0 } // every effect resisted
	c := newCaster(t)
	c.npc.Level = 70
	told := func(bearer bool) bool {
		drain(c.sess)
		cs := &castState{spell: CastSpell{SpellID: 9001, Name: "Shroud of Death", Level: 1, Scope: 1,
			Def: SpellDef{Effects: []SpellEffect{{Kind: EffectHP, Amount: -50, Resist: StatDR}}, Harmful: true, Workbook: true}},
			caster: c.p.ServerID, targets: []EntityID{c.npc.ServerID}, bearerProc: bearer}
		c.w.mu.Lock()
		c.w.resistLocked(cs, c.p, c.sess, c.npc, c.t0)
		c.w.mu.Unlock()
		for _, m := range drain(c.sess) {
			if opOfMsg(m) == protocol.OpcodeColoredChat && strings.Contains(chatText(m), "resisted the Shroud of Death") {
				return true
			}
		}
		return false
	}
	if !told(false) {
		t.Fatal("the control: the owner's own spell resisted is told")
	}
	if told(true) {
		t.Error("a bearer's proc resisted was told its owner")
	}
}
