package entity

import (
	"math"
	"strings"
)

// ConfigureLowLevelMelee selects the shard at startup. Default worlds, tools
// and shards with no ID retain the existing balance.
func (w *World) ConfigureLowLevelMelee(shard string) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.lowLevelMelee = strings.EqualFold(strings.TrimSpace(shard), "live")
}

// creatureHitPlayerLocked takes the one roll already made against the player's
// defenses. Keep the usual balance for pets, adds and authored encounter hits.
// The caller still handles sharing, the operator's formula and mitigation.
func (w *World) creatureHitPlayerLocked(n *NPC, p *Player, raw int, ramp bool) int {
	if !w.lowLevelMelee || !balanced(n) || n.Level < 1 || raw <= 0 || ramp ||
		p.mercBody || n.Owner != 0 || n.petOf != 0 || n.Summoned() ||
		n.lavaWave || n.mythic != nil || n.listedRaidBoss || w.raidBossLocked(n) {
		return w.npcHitPlayerLocked(n, p, raw)
	}
	if t := n.tmpl; t != nil && (t.MeleePct != 100 || t.MeleeFixed > 0 || t.MeleeMin > 0 || t.lastStand != nil) {
		return w.npcHitPlayerLocked(n, p, raw)
	}
	return lowLevelHit(n.Level, p.Level, raw, w.balance.Level(n.Level).DamagePct)
}

// lowLevelHit keeps the roll's variation above the creature's ordinary floor
// and introduces the level table gradually. AC, agility, archetype and combat
// modifiers already contributed to raw. All classes take the same share.
func lowLevelHit(level, playerLevel, raw int, damagePct float64) int {
	hit := float64(raw) * damagePct / 100
	const fullLevel = 35
	if level < fullLevel {
		// Scale the part above ceil(level/2) by two percent per level.
		// A fifth power keeps most of the transition in levels 21–34.
		l := float64(level)
		early := l/2 + float64(raw-(level+1)/2)*l/50
		x := l / fullLevel
		weight := x * x * x * x * x
		hit = (1-weight)*early + weight*hit
	}

	// Only the level difference bonus stops growing. Round once, after
	// applying it, so a small hit keeps the fractional part of the roll.
	gap := level - playerLevel
	factor := 100 + 2*min(gap, 25)
	if gap < 0 {
		factor = max(50, 100+10*gap)
	}
	return max(1, int(math.Round(hit*float64(factor)/100)))
}
