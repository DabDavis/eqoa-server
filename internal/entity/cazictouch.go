package entity

import "time"

const (
	cazicBaseINT        = 150
	cazicTouchBaseBP    = 1000 // 10% a swing at his base INT, scaled by his current INT (1.66% at the Transmutive Potion's 25)
	cazicTouchMinimumBP = 150  // 1.5%, even under stacked INT debuffs
	cazicTouchRollRange = 10000
)

// cazicTouchOnSwingLocked rolls once per normal melee attempt after it resolves.
// A target that survives the swing can then be dropped to 10 HP by the Touch.
func (w *World) cazicTouchOnSwingLocked(npc *NPC, target EntityID, now time.Time) {
	if npc.tmpl == nil || npc.tmpl.cazicTouch == nil || npc.Dead || npc.CurrentEnemy != target || npcShoots(npc) {
		return
	}
	intel := cazicBaseINT + npc.creatureModsAt(now).Int
	chance := max(cazicTouchMinimumBP, min(cazicTouchRollRange, intel*cazicTouchBaseBP/cazicBaseINT))
	if bossMomentIntn(cazicTouchRollRange) < chance {
		w.setHPMomentLocked(npc, npc.tmpl.cazicTouch, now)
	}
}
