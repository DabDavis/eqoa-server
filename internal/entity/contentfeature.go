package entity

import (
	"log"

	"github.com/eqoa/server/internal/content"
)

// A locked content pack's features (content.Vampire, content.Were) on a player:
// their forms are put on nobody, and one worn when the pack is locked comes off.

// featureCastLine answers a cast of a locked feature's ability: it says nothing
// of what is locked.
const featureCastLine = "You cannot use that ability."

// featureEffectLocked is whether the effect is a locked feature's: an infection,
// one of its abilities' or forms', or the body of a race of ours that is locked.
func featureEffectLocked(p *Player, ae *ActiveEffect) bool {
	return infectionEffect(ae.SpellID) && content.FeatureLocked(p.CharServerID, content.Were) ||
		content.FeatureSpellLocked(p.CharServerID, int64(ae.SpellID)) ||
		raceBodyLocked(p.CharServerID, ae.Form)
}

// ApplyFeatures takes a locked feature's effects off every player that wears
// one, its body and its bonuses with it. It reports how many came off.
func (w *World) ApplyFeatures() int {
	w.mu.Lock()
	defer w.mu.Unlock()
	n := 0
	for _, p := range w.Players {
		var off []*ActiveEffect
		for _, ae := range p.Effects {
			if featureEffectLocked(p, ae) {
				off = append(off, ae)
			}
		}
		for _, ae := range off {
			if w.removeEffectLocked(p, ae.SpellID) {
				n++
				log.Printf("Content: %q off %s, its pack locked", ae.Name, p.Name)
			}
		}
	}
	return n
}
