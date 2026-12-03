package entity

import (
	"slices"
	"sort"

	"github.com/eqoa/server/internal/session"
)

// A mastery's stat requirement holds while it is held (a player's report,
// 2026-12-02): a rank's minstats are met when it is bought (cmBlockLocked), and
// a rehabilitator's reset of the stat points alone gave every training point
// back and left the ranks, so a character trained STR to 310, bought Brawn 6,
// had the points back and spent them on WIS and INT, keeping STR's raised cap
// on a base of 111. Now a training reset takes back, with the points, every
// rank the base it leaves no longer meets the minstats of, and what follows
// from it, each one's points given back as a mastery reset gives them
// (ResetCMs): bought again once the stats are trained back. Only what the
// reset itself undoes (trainingLapsesLocked): a rank the base did not hold up
// before it (a GM's grant, a hand's edit, one kept through such a reset before
// this) is left for a GM. A saved build used
// (respec.go) buys every rank again on the base it trains, so it never kept
// one; a GM's #rst_both resets every mastery first.

// statsMet is whether have (the stats cmBaseStats counts) meets what the rank
// needs of a character of the class: every stat MinStatsFor names, or of a
// group of either stats (CMClassStats.Any) one. cmBlockLocked's rule.
func (r *CMRank) statsMet(class int, have [7]int) bool {
	if g := r.classGroup(class); g != nil && g.Any && len(g.Order) > 0 {
		for _, i := range g.Order {
			if have[i] >= g.Stats[i] {
				return true
			}
		}
		return false
	}
	for i, need := range r.MinStatsFor(class) {
		if need > 0 && have[i] < need {
			return false
		}
	}
	return true
}

// cmFollowsLocked is the ranks of held that follow from id: those whose
// parent is it or that name it among their ranks (RequireRanks), and theirs in
// turn, id among them. Must be called with the lock held.
func (w *World) cmFollowsLocked(held map[int]bool, id int) map[int]bool {
	out := map[int]bool{id: true}
	for again := true; again; {
		again = false
		for oid := range held {
			o := w.cmRank(oid)
			if out[oid] || o == nil {
				continue
			}
			if out[o.Parent] || slices.ContainsFunc(o.RequireRanks, func(n int) bool { return out[n] }) {
				out[oid], again = true, true
			}
		}
	}
	return out
}

// cmStatLapsesLocked is the ranks p holds that base (its base stats, STR..CHA)
// no longer holds up, in id order: a rank whose minstats base and the other
// ranks' stats do not meet (cmBaseStats, without the ranks that follow from
// it, which it was bought before), and every rank then left without what it
// was bought on: the rank before it (Parent), a rank it names (RequireRanks),
// the points spent it needs (RemoveCM's count: each rank taken gives its points
// back) or a spell a rank taken gives (takesGiftOf). Must be called with the
// lock held.
func (w *World) cmStatLapsesLocked(p *Player, base [7]int) []int {
	if w.cms == nil || len(p.CMs) == 0 {
		return nil
	}
	held := make(map[int]bool, len(p.CMs))
	var ids []int
	for id := range p.CMs {
		held[id] = true
		ids = append(ids, id)
	}
	sort.Ints(ids)
	gone := map[int]bool{}
	spent := p.Mastery.Spent
	take := func(id int) {
		if held[id] {
			delete(held, id)
			gone[id] = true
			spent -= p.CMs[id]
		}
	}
	for again := true; again; {
		again = false
		for _, id := range ids {
			r := w.cmRank(id)
			if !held[id] || r == nil {
				continue
			}
			follows := w.cmFollowsLocked(held, id)
			have := base
			if p.Relive == nil { // a Relive's masteries sleep (refreshCMLocked)
				for oid := range held {
					if o := w.cmRank(oid); o != nil && !follows[oid] {
						for i := range have {
							have[i] += o.Effects[i]
						}
					}
				}
			}
			if !r.statsMet(p.Class, have) {
				for oid := range follows {
					take(oid)
				}
				again = true
			}
		}
		for _, id := range ids {
			r := w.cmRank(id)
			if !held[id] || r == nil {
				continue
			}
			lost := gone[r.Parent] || slices.ContainsFunc(r.RequireRanks, func(n int) bool { return gone[n] }) ||
				(r.Spent > 0 && spent-p.CMs[id] < r.Spent)
			for g := range gone {
				lost = lost || r.takesGiftOf(w.cmRank(g))
			}
			if lost {
				take(id)
				again = true
			}
		}
	}
	out := make([]int, 0, len(gone))
	for id := range gone {
		out = append(out, id)
	}
	sort.Ints(out)
	return out
}

// trainingLapsesLocked is the ranks a training reset leaving base takes from
// p: those base no longer holds up that p's base now does
// (cmStatLapsesLocked of each). Must be called with the lock held.
func (w *World) trainingLapsesLocked(p *Player, base [7]int) []int {
	now := [7]int{p.BaseStr, p.BaseSta, p.BaseAgi, p.BaseDex, p.BaseWis, p.BaseInt, p.BaseCha}
	before := map[int]bool{}
	for _, id := range w.cmStatLapsesLocked(p, now) {
		before[id] = true
	}
	var out []int
	for _, id := range w.cmStatLapsesLocked(p, base) {
		if !before[id] {
			out = append(out, id)
		}
	}
	return out
}

// takeLapsedCMsLocked takes the ranks away from p and gives back what they
// cost, as ResetCMs does all of them: what it did (Removed in id order, Paid,
// the points and the stats after). Nothing for none. Must be called with the
// lock held.
func (w *World) takeLapsedCMsLocked(p *Player, ids []int) CMResult {
	if len(ids) == 0 {
		return CMResult{}
	}
	back := 0
	for _, id := range ids {
		back += p.CMs[id]
		delete(p.CMs, id)
	}
	p.Mastery.Points += back
	p.Mastery.Spent = max(0, p.Mastery.Spent-back)
	w.cmChangedLocked(p)
	return CMResult{Paid: back, Mastery: p.Mastery, State: p.cmStateLocked(), Removed: ids}
}

// TrainingLapses is the ranks a training reset giving back spent (STR..CHA,
// as TakeBackTraining takes it) would take from the session's player
// (trainingLapsesLocked), changing nothing: what a rehabilitator says before it
// is done. False when it is not in the world.
func (w *World) TrainingLapses(sess *session.Session, spent [7]int) ([]*CMRank, bool) {
	w.mu.RLock()
	defer w.mu.RUnlock()
	p := w.sessionPlayerLocked(sess)
	if p == nil {
		return nil, false
	}
	var out []*CMRank
	for _, id := range w.trainingLapsesLocked(p, trainingTakenBase(p, spent)) {
		if r := w.cmRank(id); r != nil {
			out = append(out, r)
		}
	}
	return out, true
}

// trainingTakenBase is p's base stats with spent taken back (TakeBackTraining's
// rule: never below its race's and class's).
func trainingTakenBase(p *Player, spent [7]int) [7]int {
	bs := LookupBaseStats(p.Race, p.Class)
	floor := [7]int{bs.Str, bs.Sta, bs.Agi, bs.Dex, bs.Wis, bs.Int, bs.Cha}
	base := [7]int{p.BaseStr, p.BaseSta, p.BaseAgi, p.BaseDex, p.BaseWis, p.BaseInt, p.BaseCha}
	for i, v := range spent {
		base[i] = max(base[i]-v, floor[i])
	}
	return base
}
