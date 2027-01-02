package entity

import "maps"

func (w *World) SetTargetSpellImpacts(impacts map[uint32]uint32) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.targetSpellImpacts = maps.Clone(impacts)
}

// spellImpactLocked selects the patch art for a cast aimed at a recipient.
// A target-centered area has the same primary anchor, with its normal
// secondary targets still sent separately. Self and caster-centered casts
// reuse the original art, even when only one creature is in range.
func (w *World) spellImpactLocked(caster, target EntityID, area AreaCentre, fx uint32) uint32 {
	if target == caster || (area != AreaNone && area != AreaOnTarget) {
		return 0
	}
	return w.targetSpellImpacts[fx]
}
