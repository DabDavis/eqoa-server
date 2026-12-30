package entity

import (
	"slices"

	"github.com/eqoa/server/internal/database"
	"github.com/eqoa/server/internal/session"
)

// CraftView is a player as the tradeskills see it (handlers/craft.go): who it
// is, and the seven stats a craft's roll reads, as the stat channel carries
// them (StatNow: the base and what items and spells add, capped).
type CraftView struct {
	Name         string
	CharServerID uint32
	Level        int
	Dead         bool
	// Stats is STR, STA, AGI, DEX, WIS, INT and CHA, in that order
	// (CraftStatOrder).
	Stats [7]int
	// XPPct is the share of a tradeskill's XP the player gets, XPTag its line's words: the towns'
	// boon and the GM's reward, as a kill's (gmrewardxp.go xpPctLocked; the owner, 2026-11-14: "the
	// boon 6x bonus xp for live and heirloom applies to crafting also"). 0 is 100.
	XPPct int
	XPTag string
	// FirstMakeXP is how many times a make's XP the first make of a recipe pays
	// (world.craft_first_make_xp); 0 is unset, the handlers' own ten.
	FirstMakeXP int
	// RankXP is, by skill, how many times 100 x level XP a rank costs (world.craft_rank_xp; 0:
	// once), LevelCaps the character level each craft level needs (world.craft_level_caps;
	// none: any).
	RankXP    [database.CraftSkills]int
	LevelCaps []int
	// Progress is whether a craft that gave XP says how far the next rank is
	// (world.craft_progress).
	Progress bool
}

// SetCraftFirstMakeXP is how many times a make's XP the first make of a recipe
// pays (world.craft_first_make_xp): 1 no bonus, 0 or less unset.
func (w *World) SetCraftFirstMakeXP(times int) {
	w.mu.Lock()
	w.craftFirstMakeXP = max(0, times)
	w.mu.Unlock()
}

// SetCraftPace is how many times 100 x level XP a rank of each tradeskill
// costs (world.craft_rank_xp; 0: once) and the character level each craft level
// needs (world.craft_level_caps; nil: any).
func (w *World) SetCraftPace(rankXP [database.CraftSkills]int, levelCaps []int) {
	w.mu.Lock()
	w.craftRankXP, w.craftCaps = rankXP, slices.Clone(levelCaps)
	w.mu.Unlock()
}

// SetCraftProgress is whether a craft that gave XP says in chat how far the next
// rank is (world.craft_progress).
func (w *World) SetCraftProgress(on bool) {
	w.mu.Lock()
	w.craftProgress = on
	w.mu.Unlock()
}

// CraftStatOrder is the stats of a CraftView's Stats, in their order.
var CraftStatOrder = [7]Stat{StatStr, StatSta, StatAgi, StatDex, StatWis, StatInt, StatCha}

// CraftView is the session's player as the tradeskills see it, false when
// the session has none in the world.
func (w *World) CraftView(sess *session.Session) (CraftView, bool) {
	w.mu.RLock()
	defer w.mu.RUnlock()
	p := w.sessionPlayerLocked(sess)
	if p == nil {
		return CraftView{}, false
	}
	v := CraftView{Name: p.Name, CharServerID: p.CharServerID, Level: p.Level, Dead: p.IsDead(),
		FirstMakeXP: w.craftFirstMakeXP, RankXP: w.craftRankXP, LevelCaps: w.craftCaps,
		Progress: w.craftProgress}
	boon := 100 // the towns' boon left out (world.boon_tradeskills)
	if !w.boonNoCrafts {
		boon = w.boonPctLocked(p)
	}
	v.XPPct, v.XPTag = w.xpPctOfBoonLocked(p, boon) // and a GM's reward's (gmrewardxp.go)
	for i, st := range CraftStatOrder {
		v.Stats[i] = p.StatNow(st)
	}
	return v, true
}
