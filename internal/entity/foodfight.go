package entity

import "time"

// Food never heals in a fight or a duel (the owner, 2026-12-03: "food should
// not ever heal in combat or duels", after a paladin's meal, eaten 24 s
// before a duel's start, ran its 880 a tick through the duel). A meal's or a
// drink's heal over time (its Mods.HoT) gives no hit points while its eater
// fights (foodHeldLocked): its regen ticks (regenSystem) pause, its effect
// kept: out of the fight they run again until it runs out, unless a hostile
// act ended it (consumableSystem). Its first tick, at its cast's end, lands
// in a fight too (the owner, 2026-12-03 later: "the BUFF it gives AFTER the
// initial heal or mana tick dispels on any hostile inbound or outbound
// action"). Power over time (PoT) is not healing and still runs.

// foodHeldLocked reports a player whose food heals nothing now: its
// auto-attack on, a blow given or taken within CombatMusicHold of now (the
// battle music's in-combat test, statesync.go), or in a duel accepted
// (counting down or fighting) or Mr. Moogie's challenge. Must be called with
// the lock held.
func (w *World) foodHeldLocked(p *Player, now time.Time) bool {
	return p.inCombatForMusic(now) || w.duelEngagedLocked(p.ServerID) || w.metalDuelOfLocked(p.ServerID)
}

// foodHoT is what a player's meals and drinks add to its HoT (Mods.HoT):
// their heals over time above nothing.
func (p *Player) foodHoT() int {
	n := 0
	for _, ae := range p.Effects {
		if ae != nil && ae.Mods.HoT > 0 && (ae.Food != nil || ae.SpellID == FoodEffectID || ae.SpellID == DrinkEffectID) {
			n += ae.Mods.HoT
		}
	}
	return n
}
