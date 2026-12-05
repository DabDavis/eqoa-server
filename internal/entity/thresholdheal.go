package entity

import (
	"log"

	"github.com/eqoa/server/internal/database"
)

// nextThresholdHeal returns the next full heal and the HP below which a hit
// cannot take the creature until that heal lands. Hits during the same tick
// cannot skip a phase or consume another heal.
func (n *NPC) nextThresholdHeal() (*database.TemplateAbility, int) {
	if n.tmpl == nil || len(n.tmpl.thresholdHeals) == 0 || n.Dead || n.Owner != 0 ||
		n.add != nil || n.Dummy != NotDummy || n.MaxHP <= 1 {
		return nil, 0
	}
	next := 0
	if n.tfight != nil {
		next = n.tfight.thresholdHealsUsed
	}
	if next >= len(n.tmpl.thresholdHeals) {
		return nil, 0
	}
	heal := &n.tmpl.thresholdHeals[next]
	return heal, max(1, n.MaxHP*heal.Below/100)
}

// thresholdHealLocked resolves one protected threshold in the fight's phase
// update, after the hit has been accounted for. It is independent of the usual
// spellcasting clock, including a cast already in progress.
func (w *World) thresholdHealLocked(n *NPC) {
	heal, thresholdHP := n.nextThresholdHeal()
	if heal == nil || n.HP > thresholdHP {
		return
	}
	amount := n.MaxHP - n.HP
	n.fight().thresholdHealsUsed++
	spell := shareHealSpell(*heal)
	w.broadcastNPCSwingLocked(n, n.ServerID, 0, spell.visual())
	n.HP = n.MaxHP
	n.selfHealed = true
	if sess := w.findSessionByEntityIDLocked(n.CurrentEnemy); sess != nil {
		w.tellNPCHealLocked(sess, n, amount)
	}
	if heal.Say != "" {
		w.sayNearLocked(n.Name, n.World, n.X, n.Z, heal.Say)
	}
	log.Printf("Template: %s heals itself with %q for %d (HP %d/%d)", n.Name, spell.Name, amount, n.HP, n.MaxHP)
}
