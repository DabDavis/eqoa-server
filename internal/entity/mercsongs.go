package entity

import (
	"slices"
	"sort"
	"time"
)

// mercsongs.go — a bard merc's songs and an enchanter merc's gifts to its
// team (the owner, 2026-11-11: "enchanter cast procs on party members and
// power. bard merc keeps buffs up since they are a lower cooldown").
//
// A bard's book's group songs (its anthems, dirges, Concerto to Harmony, the
// Power Jig line: two minutes and less, mostly, which a merc's book left out
// as a fight's buffs, mercBuffLasts) are kept up on its team, in a fight and
// out of one: each, the best rank of its line, cast again as it is about to
// run out on the bard (mercSongLead before its end, or gone), the first of
// them that is ready by its level, so they come round in turn on their short
// recasts, while it has the power for them (its power's return is what it
// sings with). Its arts only above half its power (mercBardSpare): until then its songs
// went once and its arts took the rest, its songs gone two minutes on.
//
// Its songs are kept up, never sung to a need (the owner, 2026-11-29: "Bard
// songs aren't meant to be reactive, just continous. The bard merc should
// focus on keeping songs going once the buffs expire"; Heirloom petition
// 3664): a heal song (Hymn of Vigor, a heal over time of its team) is one of
// them, not a heal waiting for a team mate under mercEmergencyPct
// (mercBardSongHeal). Of one line its songs are tried the strongest first
// (mercSongFigure), so a power path song (Power Vibe: PoT 134 a tick for 24 s
// on a 48 s recast) goes each time it is ready, over the line's weaker song,
// which a stronger song of its line still on keeps back (mercSongCovered);
// and a weaker song of the line stays in the book while the stronger cannot
// hold the line up alone and the weaker can (mercSongHolds), so its gaps are sung too (the
// owner: "it should keep mana songs up and use the power path off cooldown
// also"): Harmony, Power Vibe's line at 30 a tick for 150 s, between them.
//
// An enchanter's procs (the Chaotic line: a melee proc) and its power over
// time (the Clarity line, Empathy) go on each player of its team that lacks
// them, its owner first, in reach, in a fight or out of one, while half its
// power or more is left (mercBuffSpare): a proc on a player alone (a merc's
// swings run no procs), power on any with power. In a fight its power bursts
// (Power Flow to Power Flood: 24 s of power) go on the one of its team lowest
// in power, under half of it.
//
// Its team for these is its buffs' (merccall.go's mercBuffTeamLocked, a GM's
// request of 2026-11-28): on assist or aggressive, in a group that is no raid,
// the whole group: its owner's own, the other players and their mercs. In a
// raid, and on passive, its owner's own alone (the owner, 2026-11-13), but an
// aggressive bard's group songs in a raid land on its owner's group number
// (petition 2805).

// mercBardSpare is the share of its power a bard keeps for its songs: its
// arts only above it.
const mercBardSpare = 50

// mercSongLead is how long before a song runs out a bard sings it again.
const mercSongLead = 6 * time.Second

// mercPowerLow is the share of its power under which a team mate is given an
// enchanter's power burst in a fight.
const mercPowerLow = 50

// classBard is the bard's class id.
const classBard = 5

// mercKeepsShort is whether a class's merc keeps a buff of under
// mercBuffLasts in its book: a bard's songs of its team (scope 1 or 2), an
// enchanter's power bursts (scope 1, power over time).
func mercKeepsShort(class int, s *CastSpell) bool {
	if s.Def.Duration <= 0 {
		return false
	}
	switch class {
	case classBard:
		return s.Scope == 1 || s.Scope == 2
	case classEnchanter:
		return s.Scope == 1 && mercGivesPower(s)
	}
	return false
}

// mercBardSongHeal is whether a spell of a bard's book is a heal song it
// keeps up (the file's doc): one that heals its team over time (scope 1 or 2,
// lasting) and that mercUseOf reads as a heal of the hurt.
func mercBardSongHeal(class int, s *CastSpell, u mercUse) bool {
	if class != classBard || u != useGroupHeal && u != useHoT || s.Scope != 1 && s.Scope != 2 || s.Def.Duration <= 0 {
		return false
	}
	for _, e := range s.Def.Effects {
		if !e.Self && e.Kind == EffectHPTick && e.Amount > 0 {
			return true
		}
	}
	return false
}

// mercSongHolds is whether a song alone keeps its line up: sung again as it
// runs out, its recast no longer than it lasts.
func mercSongHolds(s *CastSpell) bool {
	return s.Recast <= s.Def.Duration
}

// mercSongUp is mercBuffUp for a bard's song: s, or a song of its line as
// strong, on effects with more than lead to run. A song of the book is weighed
// by what it gives (mercSongFigure), as the line's verdict weighs it
// (lineVerdict, since 2026-11-14), not by rank: by rank Harmony (55, PoT 30)
// on its owner read as Power Vibe (49, PoT 134) up, and Power Vibe was never
// sung again; one of no book's (another bard's) by mercBuffUp's rank.
func mercSongUp(book []mercSpell, effects []*ActiveEffect, s *CastSpell, now time.Time, lead time.Duration) bool {
	line, fig := BuffLine(s), mercSongFigure(s)
	for _, e := range effects {
		if e.SpellID != s.SpellID && !sameLine(e.Line, line) {
			continue
		}
		if !e.Until.IsZero() && e.Until.Sub(now) <= lead {
			continue
		}
		if e.SpellID == s.SpellID {
			return true
		}
		if o := mercBookSpell(book, e.SpellID); o != nil {
			if mercSongFigure(o) >= fig {
				return true
			}
			continue
		}
		if e.Rank >= lineRank(s) {
			return true
		}
	}
	return false
}

// mercBookSpell is the book's spell of that id, nil for none.
func mercBookSpell(book []mercSpell, id int) *CastSpell {
	for _, sp := range book {
		if sp.s.SpellID == id {
			return sp.s
		}
	}
	return nil
}

// mercSongCovered is whether a stronger song of s's line in the book is on
// effects (the file's doc): s, the weaker, waits for it to end.
func mercSongCovered(book []mercSpell, effects []*ActiveEffect, s *CastSpell, now time.Time) bool {
	line, fig := EffectLine(s), mercSongFigure(s)
	for _, sp := range book {
		if sp.s == s || sp.use != useBuff || mercSongFigure(sp.s) <= fig || !sameLine(line, EffectLine(sp.s)) {
			continue
		}
		if mercSongUp(book, effects, sp.s, now, 0) {
			return true
		}
	}
	return false
}

// mercGivesPower is whether a spell gives power over time; mercGivesProc
// whether it puts a melee proc on its target.
func mercGivesPower(s *CastSpell) bool {
	for _, e := range s.Def.Effects {
		if !e.Self && (e.Kind == EffectStat && e.Stat == StatPoT && e.Amount > 0 || e.Kind == EffectPowerTick && e.Amount > 0) {
			return true
		}
	}
	return false
}

func mercGivesProc(s *CastSpell) bool {
	for _, e := range s.Def.Effects {
		if !e.Self && e.Kind == EffectProc {
			return true
		}
	}
	return false
}

// mercBuffUp is whether s (or a rank as good of its line) is on effects with
// more than lead to run.
func mercBuffUp(effects []*ActiveEffect, s *CastSpell, now time.Time, lead time.Duration) bool {
	line := BuffLine(s)
	for _, e := range effects {
		if e.SpellID == s.SpellID || sameLine(e.Line, line) && e.Rank >= lineRank(s) {
			if e.Until.IsZero() || e.Until.Sub(now) > lead {
				return true
			}
		}
	}
	return false
}

// mercCastingLocked is whether the merc has s on its way.
func (w *World) mercCastingLocked(ms *mercState, s *CastSpell) bool {
	for _, c := range w.mercCasts {
		if c.ms == ms && c.life == ms.life && c.spell.SpellID == s.SpellID {
			return true
		}
	}
	return false
}

// mercSongTurnLocked is a bard's song, if one is due (the file's doc). It
// reports a cast begun. Must be called with the lock held.
func (w *World) mercSongTurnLocked(ms *mercState, now time.Time) bool {
	m := ms.npc
	if ms.kit.Class != classBard || m.MaxPower <= 0 || w.ownFightLocked(ms.owner) {
		return false
	}
	book := ms.mercBook()
	// the strongest of each line first (the file's doc): a power path song
	// the moment it is ready
	songs := slices.Clone(book)
	sort.SliceStable(songs, func(i, j int) bool { return mercSongFigure(songs[i].s) > mercSongFigure(songs[j].s) })
	for _, sp := range songs {
		s := sp.s
		if sp.use != useBuff || s.Scope != 2 && s.Scope != 1 || !ms.mercReady(s, now) || w.mercCastingLocked(ms, s) {
			continue
		}
		if mercSongUp(book, m.Effects, s, now, s.CastTime+castLand+mercSongLead) || mercSongCovered(book, m.Effects, s, now) {
			continue
		}
		if s.Scope == 2 {
			w.mercCastLocked(ms, s, m.ServerID, true, now)
		} else {
			w.mercCastLocked(ms, s, m.ServerID, false, now)
		}
		return true
	}
	return false
}

// mercTeamBuffTurnLocked is an enchanter's proc or power on one of its team,
// or its power burst in a fight (the file's doc). It reports a cast begun.
// Must be called with the lock held.
func (w *World) mercTeamBuffTurnLocked(ms *mercState, now time.Time) bool {
	m := ms.npc
	if ms.kit.Class != classEnchanter || m.MaxPower <= 0 || w.ownFightLocked(ms.owner) {
		return false
	}
	team := w.mercBuffTeamLocked(ms) // its whole group, on assist or aggressive (merccall.go)
	book := ms.mercBook()
	reaches := func(s *CastSpell, mm mercMate) bool {
		x, y, z := mm.place()
		return mercReaches(m, s, x, y, z, 0)
	}
	// its power bursts in a fight: the lowest in power of its team in reach
	if w.mercInFightLocked(ms) {
		for _, sp := range book {
			s := sp.s
			if sp.use != useBuff || !sp.short || !mercGivesPower(s) || !ms.mercReady(s, now) || w.mercCastingLocked(ms, s) {
				continue
			}
			var low *mercMate
			lowShare := float64(mercPowerLow) / 100
			for i := range team {
				mm := team[i]
				pw, top := mm.power()
				if top <= 0 || mm.tooLow(s) || !reaches(s, mm) {
					continue
				}
				if sh := float64(pw) / float64(top); sh < lowShare {
					low, lowShare = &team[i], sh
				}
			}
			if low == nil || buffOn(low.effects(), s) {
				continue
			}
			w.mercCastLocked(ms, s, low.id(), false, now)
			return true
		}
	}
	if m.Power*100 < m.MaxPower*mercBuffSpare {
		return false
	}
	for _, sp := range book {
		s := sp.s
		if sp.use != useBuff || sp.short || s.Scope != 1 || !ms.mercReady(s, now) || w.mercCastingLocked(ms, s) {
			continue
		}
		proc, power := mercGivesProc(s), mercGivesPower(s)
		if !proc && !power {
			continue
		}
		for _, mm := range team {
			if proc && mm.p == nil {
				continue // a merc's swings run no procs
			}
			if _, top := mm.power(); power && !proc && top <= 0 {
				continue
			}
			id := mm.id()
			if mm.p != nil && mm.tooLow(s) || !reaches(s, mm) || ms.mateBuffHeld(s, id, now) {
				continue
			}
			if buffOn(mm.effects(), s) || w.mercBuffComingLocked(ms, s, id) {
				continue
			}
			w.mercMateBuffedLocked(ms, s, id, now)
			w.mercCastLocked(ms, s, id, false, now)
			return true
		}
	}
	return false
}

// power is a team mate's power and its most.
func (mm mercMate) power() (pw, top int) {
	if mm.p != nil {
		return mm.p.Power, mm.p.MaxPowerNow()
	}
	return mm.n.Power, mm.n.MaxPower
}
