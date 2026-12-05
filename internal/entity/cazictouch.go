package entity

import "time"

const (
	cazicBaseINT        = 150
	cazicTouchBPPerINT  = 2  // 3% at 150 INT, 0.5% at 25 INT under Transmutive Potion
	cazicTouchMinimumBP = 20 // 0.2%, even under stacked INT debuffs
	cazicTouchRollRange = 10000
)

// cazicTouchOnSwingLocked rolls once per normal melee attempt after it resolves.
// A target that survives the swing can then be dropped to 10 HP by the Touch.
func (w *World) cazicTouchOnSwingLocked(npc *NPC, target EntityID, now time.Time) {
	if npc.tmpl == nil || npc.tmpl.cazicTouch == nil || npc.Dead || npc.CurrentEnemy != target || npcShoots(npc) {
		return
	}
	intel := cazicBaseINT + npc.creatureModsAt(now).Int
	chance := max(cazicTouchMinimumBP, min(cazicTouchRollRange, intel*cazicTouchBPPerINT))
	if bossMomentIntn(cazicTouchRollRange) < chance {
		w.setHPMomentLocked(npc, npc.tmpl.cazicTouch, now)
	}
}
