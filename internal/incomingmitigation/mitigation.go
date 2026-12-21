// Package incomingmitigation implements the Evolved K1000 incoming NPC
// melee mitigation layer. It does not know about the world, entities,
// NPC templates, player attack calculations or a server's damage pipeline.
package incomingmitigation

import "math"

const (
	ArmorCoefficient        = 1000.0
	FirstSoftCap            = 4500
	SecondSoftCap           = 7500
	ArmorHardCap            = 10500
	SecondTierEffectiveness = 0.90
	ThirdTierEffectiveness  = 0.60
	MinArmorMultiplier      = 0.10
	MinLevelMultiplier      = 0.05

	// Independent incoming roll tuning from Evolved. Neither is implicitly
	// applied by Multiplier. Integrate them only once at their own stages.
	RetainedMeleeSpread      = 0.40
	RelativeAGIEffectiveness = 0.60
)

// EffectiveAC uses marginal tiers, not a reduction to all previous AC.
// Negative AC is returned unchanged. The final damage multiplier, not the
// display stat, is clamped at the hard cap.
func EffectiveAC(ac int) float64 {
	a := float64(ac)
	if ac <= FirstSoftCap {
		return a
	}
	if ac <= SecondSoftCap {
		return FirstSoftCap + (a-FirstSoftCap)*SecondTierEffectiveness
	}
	return FirstSoftCap + (SecondSoftCap-FirstSoftCap)*SecondTierEffectiveness +
		(a-SecondSoftCap)*ThirdTierEffectiveness
}

// ArmorMultiplier returns the portion of an otherwise unarmored melee hit
// that survives AC. Negative player AC uses linear vulnerability.
func ArmorMultiplier(ac int) float64 {
	if ac < 0 {
		return 1 - float64(ac)/ArmorCoefficient
	}
	return math.Max(MinArmorMultiplier, ArmorCoefficient/(ArmorCoefficient+EffectiveAC(ac)))
}

// LevelMultiplier returns the portion of an incoming melee hit surviving
// the player's level advantage over an ordinary NPC. Use actual levels,
// never an OFF/DEF-adjusted attack level.
func LevelMultiplier(playerLevel, npcLevel int) float64 {
	if npcLevel <= 0 || playerLevel <= npcLevel {
		return 1
	}
	factors := [...]float64{1, .95, .90, .80, .70, .60, .45, .30, .20, .10, MinLevelMultiplier}
	gap := playerLevel - npcLevel
	if gap >= len(factors) {
		gap = len(factors) - 1
	}
	return factors[gap]
}

// Multiplier combines armor and level defense. Call only for incoming
// ordinary NPC melee on a real player, including raid NPC melee for AC.
// Set allowLevelAdvantage false for curated raid bosses. Training dummies,
// player-originating attacks, pets as targets, mercs as targets, fixed special
// damage and spells must bypass this helper entirely (legacy behavior).
func Multiplier(ac, playerLevel, npcLevel int, allowLevelAdvantage bool) float64 {
	armor := ArmorMultiplier(ac)
	level := 1.0
	if allowLevelAdvantage {
		level = LevelMultiplier(playerLevel, npcLevel)
	}
	if ac < 0 {
		// A vulnerability is a penalty, not an additional mitigation.
		return armor * level
	}
	return math.Min(armor, level)
}

// CompressRoll narrows a sampled, already floor-resolved melee roll around
// the actual mean of that distribution. It does not reroll, change the
// distribution's pre-rounding mean, or apply armor. The caller supplies the
// mean of its own roll distribution (not necessarily the endpoint midpoint).
func CompressRoll(sample, mean float64) float64 {
	return mean + (sample-mean)*RetainedMeleeSpread
}
