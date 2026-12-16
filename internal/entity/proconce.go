package entity

import (
	"log"
	"time"
)

// proconce.go — a defensive proc that fires once (the owner's decision of
// 2026-12-16 on the master class audit, "work the whole batch"). Era
// abilities had buffs spent by their first proc, which nothing here could
// write: a defensive proc fired at every hit for the buff's whole time.
//   - the Savage's Battle Regeneration: "Adds defensive proc, only procs
//     once, adds 250 HoT for 120 seconds, stacks with healer tick" (Ronson's
//     master class tables, eqoa.forumotion.com t340, 2010);
//   - the Elder's Tribal Ward: "Increase HP per tic by 550 / Dispel Effect
//     Tribal Ward, 24 seconds" (Allakhazam's record 4038, 2004): its heal
//     set off by a hit, then the ward gone. A dispel_on_contact cannot write
//     it: contactPlayerLocked ends the ward at the hit before its proc is
//     rolled (defenceProcsLocked).
//
// The effects JSON's proc effect says `"once": true` (SpellDef.ProcOnce,
// EffectRules.ProcOnce). Its first defensive spell proc or defensive heal
// proc to fire at a creature's hit on its bearer, a player, a pet or a merc,
// ends the effect whole, as a dispel would, after that proc has landed: the
// heal over time it set off is its own effect, under the proc's id
// (procSpellID), and runs its time. Its other procs at that hit fire no more.
// A damage shield or a defensive proc of damage (dshield.go) is not spent by
// it (ours: no era ability is one). An offensive proc is never spent.

// procUsedLocked ends p's once-only effect ae, whose defensive proc just
// fired. Must be called with the lock held.
func (w *World) procUsedLocked(p *Player, ae *ActiveEffect, now time.Time) {
	if !ae.Rules.ProcOnce || !now.Before(ae.Until) {
		return
	}
	ae.Until = now // its other procs at this hit see it ended
	log.Printf("Proc: %q on %s is spent by its proc", ae.Name, p.Name)
	w.removeEffectLocked(p, ae.SpellID)
}

// procUsedOnNPCLocked is procUsedLocked on a pet or a merc: the effect ends
// now and its tick takes it off (petEffectsLocked, a merc's own). Must be called with the
// lock held.
func (w *World) procUsedOnNPCLocked(n *NPC, ae *ActiveEffect, now time.Time) {
	if !ae.Rules.ProcOnce || !now.Before(ae.Until) {
		return
	}
	ae.Until = now
	log.Printf("Proc: %q on %s is spent by its proc", ae.Name, n.Name)
}
